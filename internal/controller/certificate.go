// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/log"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

// certificateKind is the kind of a cert-manager Certificate, and the resource kind
// reconcileResource logs, wraps errors with, and records in its metric.
const certificateKind = "Certificate"

// certificateGVK is the group, version, and kind of a cert-manager Certificate. The
// operator handles Certificates as unstructured objects and does not import
// cert-manager's Go types.
var certificateGVK = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: certificateKind}

// certificateUsages are the key usages of every server certificate the operator requests.
// constructCertificate adds "client auth" when the exporter presents that certificate.
var certificateUsages = []string{"digital signature", "key encipherment", "server auth"}

// certManagerAvailable reports whether mapper knows the cert-manager Certificate kind.
// A no-match error means cert-manager is not installed; any other error is returned.
func certManagerAvailable(mapper meta.RESTMapper) (bool, error) {
	if _, err := mapper.RESTMapping(certificateGVK.GroupKind(), certificateGVK.Version); err != nil {
		if meta.IsNoMatchError(err) {
			return false, nil
		}
		return false, fmt.Errorf("checking for the cert-manager Certificate API: %w", err)
	}
	return true, nil
}

// certificateDNSNames returns the DNS names of the server certificate for the Memcached
// named name in namespace: the Service's names, and wildcards for the per-pod names in
// status.serverList. The wildcards name no replica count, so scaling keeps the
// certificate.
func certificateDNSNames(name, namespace string) []string {
	return []string{
		name,
		name + "." + namespace,
		name + "." + namespace + ".svc",
		name + "." + namespace + ".svc.cluster.local",
		"*." + name + "." + namespace + ".svc",
		"*." + name + "." + namespace + ".svc.cluster.local",
	}
}

// constructCertificate sets the desired state of the Certificate for mc on cert: the
// labels, and spec.secretName, spec.dnsNames, spec.issuerRef, and spec.usages. It sets
// those fields one by one, so fields it does not set, such as spec.duration, survive.
// An empty issuerRef kind or group becomes Issuer or cert-manager.io. spec.usages also
// holds "client auth" when ExporterNeedsClientCert is true, because memcached refuses a
// client certificate without it.
func constructCertificate(mc *memcachedv1beta1.Memcached, cert *unstructured.Unstructured) error {
	issuerRef := mc.Spec.Security.TLS.IssuerRef
	kind := issuerRef.Kind
	if kind == "" {
		kind = memcachedv1beta1.DefaultIssuerKind
	}
	group := issuerRef.Group
	if group == "" {
		group = memcachedv1beta1.DefaultIssuerGroup
	}

	usages := certificateUsages
	if mc.ExporterNeedsClientCert() {
		usages = slices.Concat(certificateUsages, []string{"client auth"})
	}

	cert.SetLabels(labelsForMemcached(mc.Name))
	if err := errors.Join(
		unstructured.SetNestedField(cert.Object, mc.TLSSecretName(), "spec", "secretName"),
		unstructured.SetNestedStringSlice(cert.Object, certificateDNSNames(mc.Name, mc.Namespace), "spec", "dnsNames"),
		unstructured.SetNestedField(cert.Object, issuerRef.Name, "spec", "issuerRef", "name"),
		unstructured.SetNestedField(cert.Object, kind, "spec", "issuerRef", "kind"),
		unstructured.SetNestedField(cert.Object, group, "spec", "issuerRef", "group"),
		unstructured.SetNestedStringSlice(cert.Object, usages, "spec", "usages"),
	); err != nil {
		return fmt.Errorf("setting the Certificate spec: %w", err)
	}
	return nil
}

// reconcileCertificate ensures the cert-manager Certificate <name>-tls for mc when
// spec.security.tls.issuerRef is set and TLS is enabled, and deletes a Certificate of
// that name that mc controls otherwise. It returns certManagerMissing true when mc needs
// a Certificate but the operator found no Certificate API at startup; it touches no
// Certificate then. A Certificate of that name that mc does not control is never
// adopted: reconcileCertificate emits a Warning event and returns an error.
func (r *MemcachedReconciler) reconcileCertificate(ctx context.Context, mc *memcachedv1beta1.Memcached) (certManagerMissing bool, err error) {
	if !r.CertManagerAvailable {
		return mc.IsTLSIssuerEnabled(), nil
	}
	if !mc.IsTLSIssuerEnabled() {
		return false, r.deleteOwnedCertificate(ctx, mc)
	}

	cert := &unstructured.Unstructured{}
	cert.SetGroupVersionKind(certificateGVK)
	cert.SetName(mc.Name + memcachedv1beta1.TLSSecretSuffix)
	cert.SetNamespace(mc.Namespace)

	_, err = r.reconcileResource(ctx, mc, cert, func() error {
		if cert.GetResourceVersion() != "" && !metav1.IsControlledBy(cert, mc) {
			if r.Recorder != nil {
				r.Recorder.Eventf(mc, nil, corev1.EventTypeWarning, "AlreadyExists", "Reconcile",
					"%s %s exists and is not controlled by this Memcached; not adopting it", certificateKind, cert.GetName())
			}
			return fmt.Errorf("%s %s/%s exists and is not controlled by Memcached %s",
				certificateKind, cert.GetNamespace(), cert.GetName(), mc.Name)
		}
		return constructCertificate(mc, cert)
	}, certificateKind)
	return false, err
}

// deleteOwnedCertificate deletes the Certificate <name>-tls when mc controls it. A
// Certificate of that name that mc does not control is left alone, because a user may
// have created one. It reads the Certificate's metadata only, which the controller's
// metadata watch serves from the cache.
func (r *MemcachedReconciler) deleteOwnedCertificate(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	logger := log.FromContext(ctx)

	cert := &metav1.PartialObjectMetadata{}
	cert.SetGroupVersionKind(certificateGVK)
	if err := r.Get(ctx, types.NamespacedName{Name: mc.Name + memcachedv1beta1.TLSSecretSuffix, Namespace: mc.Namespace}, cert); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("fetching Certificate: %w", err)
	}

	if !metav1.IsControlledBy(cert, mc) {
		logger.V(1).Info("Skipping Certificate not controlled by this Memcached", "name", cert.Name)
		return nil
	}

	if err := r.Delete(ctx, cert); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("deleting Certificate: %w", err)
	}

	logger.Info("Deleted Certificate", "name", cert.Name)
	if r.Recorder != nil {
		r.Recorder.Eventf(mc, nil, corev1.EventTypeNormal, "Deleted", "Reconcile", "Deleted %s %s", certificateKind, cert.Name)
	}
	return nil
}
