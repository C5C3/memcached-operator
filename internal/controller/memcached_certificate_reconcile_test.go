package controller_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
	"github.com/c5c3/memcached-operator/internal/controller"
)

var testCertificateGVK = schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Certificate"}

// certificateReconciler returns a reconciler that found the Certificate API at startup.
func certificateReconciler() *controller.MemcachedReconciler {
	return &controller.MemcachedReconciler{
		Client:               k8sClient,
		Scheme:               scheme.Scheme,
		CertManagerAvailable: true,
	}
}

// issuerMemcached returns a valid Memcached with TLS enabled and issuerRef set to ref.
func issuerMemcached(name string, ref memcachedv1beta1.TLSIssuerRef) *memcachedv1beta1.Memcached {
	mc := validMemcached(name)
	mc.Spec.Security = &memcachedv1beta1.SecuritySpec{
		TLS: &memcachedv1beta1.TLSSpec{Enabled: true, IssuerRef: &ref},
	}
	return mc
}

// certificateFor returns an empty Certificate named <name>-tls in the namespace of mc.
func certificateFor(mc *memcachedv1beta1.Memcached) *unstructured.Unstructured {
	cert := &unstructured.Unstructured{}
	cert.SetGroupVersionKind(testCertificateGVK)
	cert.SetName(mc.Name + "-tls")
	cert.SetNamespace(mc.Namespace)
	return cert
}

// fetchCertificate reads the Certificate <name>-tls of mc.
func fetchCertificate(mc *memcachedv1beta1.Memcached) *unstructured.Unstructured {
	cert := certificateFor(mc)
	ExpectWithOffset(1, k8sClient.Get(ctx, client.ObjectKeyFromObject(cert), cert)).To(Succeed())
	return cert
}

func reconcileWith(r *controller.MemcachedReconciler, mc *memcachedv1beta1.Memcached) error {
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(mc)})
	return err
}

func nestedField(obj *unstructured.Unstructured, path ...string) any {
	v, found, err := unstructured.NestedFieldNoCopy(obj.Object, path...)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, found).To(BeTrue(), "field %v not found", path)
	return v
}

var _ = Describe("Certificate reconciliation for spec.security.tls.issuerRef", func() {

	It("should create a Certificate <name>-tls controlled by the Memcached", func() {
		mc := issuerMemcached(uniqueName("cert-create"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())

		Expect(reconcileWith(certificateReconciler(), mc)).To(Succeed())

		cert := fetchCertificate(mc)
		Expect(metav1.IsControlledBy(cert, mc)).To(BeTrue())
		Expect(cert.GetLabels()).To(HaveKeyWithValue(testLabelKeyAppManagedBy, testLabelValueAppManagedBy))
		Expect(nestedField(cert, "spec", "secretName")).To(Equal(mc.Name + "-tls"))
		Expect(nestedField(cert, "spec", "dnsNames")).To(Equal([]any{
			mc.Name,
			mc.Name + ".default",
			mc.Name + ".default.svc",
			mc.Name + ".default.svc.cluster.local",
			"*." + mc.Name + ".default.svc",
			"*." + mc.Name + ".default.svc.cluster.local",
		}))
		Expect(nestedField(cert, "spec", "issuerRef")).To(Equal(map[string]any{
			"name": testIssuerName, "kind": "Issuer", "group": "cert-manager.io",
		}))
		Expect(nestedField(cert, "spec", "usages")).To(Equal([]any{
			"digital signature", "key encipherment", "server auth",
		}))
	})

	It("should copy an explicit ClusterIssuer kind and a custom group", func() {
		mc := issuerMemcached(uniqueName("cert-cluster"), memcachedv1beta1.TLSIssuerRef{
			Name: testIssuerName, Kind: "ClusterIssuer", Group: "example.com",
		})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())

		Expect(reconcileWith(certificateReconciler(), mc)).To(Succeed())

		Expect(nestedField(fetchCertificate(mc), "spec", "issuerRef")).To(Equal(map[string]any{
			"name": testIssuerName, "kind": "ClusterIssuer", "group": "example.com",
		}))
	})

	It("should leave the Certificate unchanged on a second reconcile and keep a field set by someone else", func() {
		mc := issuerMemcached(uniqueName("cert-idem"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())
		r := certificateReconciler()

		Expect(reconcileWith(r, mc)).To(Succeed())
		resourceVersion := fetchCertificate(mc).GetResourceVersion()

		Expect(reconcileWith(r, mc)).To(Succeed())
		Expect(fetchCertificate(mc).GetResourceVersion()).To(Equal(resourceVersion))

		patch := []byte(`{"spec":{"duration":"2160h"}}`)
		Expect(k8sClient.Patch(ctx, certificateFor(mc), client.RawPatch(types.MergePatchType, patch))).To(Succeed())

		Expect(reconcileWith(r, mc)).To(Succeed())
		Expect(nestedField(fetchCertificate(mc), "spec", "duration")).To(Equal("2160h"))
	})

	It("should add the client auth usage with monitoring and clientAuth required, and remove it without monitoring", func() {
		mc := issuerMemcached(uniqueName("cert-usages"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		required := memcachedv1beta1.TLSClientAuthRequired
		mc.Spec.Security.TLS.ClientAuth = &required
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())
		r := certificateReconciler()
		setMonitoring := func(enabled bool) {
			GinkgoHelper()
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mc), mc)).To(Succeed())
			mc.Spec.Monitoring = &memcachedv1beta1.MonitoringSpec{Enabled: enabled}
			Expect(k8sClient.Update(ctx, mc)).To(Succeed())
		}

		Expect(reconcileWith(r, mc)).To(Succeed())
		Expect(nestedField(fetchCertificate(mc), "spec", "usages")).NotTo(ContainElement("client auth"))

		setMonitoring(true)
		Expect(reconcileWith(r, mc)).To(Succeed())
		Expect(nestedField(fetchCertificate(mc), "spec", "usages")).To(Equal([]any{
			"digital signature", "key encipherment", "server auth", "client auth",
		}))

		setMonitoring(false)
		Expect(reconcileWith(r, mc)).To(Succeed())
		Expect(nestedField(fetchCertificate(mc), "spec", "usages")).NotTo(ContainElement("client auth"))
	})

	It("should delete the Certificate when issuerRef is replaced by certificateSecretRef", func() {
		mc := issuerMemcached(uniqueName("cert-switch"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())
		r := certificateReconciler()
		Expect(reconcileWith(r, mc)).To(Succeed())
		fetchCertificate(mc)

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mc), mc)).To(Succeed())
		mc.Spec.Security.TLS.IssuerRef = nil
		mc.Spec.Security.TLS.CertificateSecretRef = corev1.LocalObjectReference{Name: mc.Name + "-tls"}
		Expect(k8sClient.Update(ctx, mc)).To(Succeed())

		Expect(reconcileWith(r, mc)).To(Succeed())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(certificateFor(mc)), certificateFor(mc))
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected NotFound, got %v", err)
	})

	It("should delete the Certificate when TLS is disabled", func() {
		mc := issuerMemcached(uniqueName("cert-disable"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())
		r := certificateReconciler()
		Expect(reconcileWith(r, mc)).To(Succeed())
		fetchCertificate(mc)

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mc), mc)).To(Succeed())
		mc.Spec.Security.TLS.Enabled = false
		Expect(k8sClient.Update(ctx, mc)).To(Succeed())

		Expect(reconcileWith(r, mc)).To(Succeed())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(certificateFor(mc)), certificateFor(mc))
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected NotFound, got %v", err)
	})

	Context("with a Certificate <name>-tls the Memcached does not control", func() {
		var foreign *unstructured.Unstructured

		createForeign := func(mc *memcachedv1beta1.Memcached) {
			foreign = certificateFor(mc)
			Expect(unstructured.SetNestedField(foreign.Object, "someone-else", "spec", "secretName")).To(Succeed())
			Expect(unstructured.SetNestedField(foreign.Object, "other", "spec", "issuerRef", "name")).To(Succeed())
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
		}

		It("should refuse to adopt it with issuerRef, with an error and an AlreadyExists Warning event", func() {
			mc := issuerMemcached(uniqueName("cert-foreign"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
			createForeign(mc)
			Expect(k8sClient.Create(ctx, mc)).To(Succeed())
			recorder := events.NewFakeRecorder(100)
			r := certificateReconciler()
			r.Recorder = recorder

			err := reconcileWith(r, mc)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("exists but is not controlled by Memcached"))
			Expect(takeEvents(recorder)).To(ContainElement(
				"Warning AlreadyExists Certificate " + mc.Name + "-tls exists and is not controlled by this Memcached; not adopting it"))

			cert := fetchCertificate(mc)
			Expect(cert.GetResourceVersion()).To(Equal(foreign.GetResourceVersion()))
			Expect(cert.GetOwnerReferences()).To(BeEmpty())
		})

		It("should leave it alone without issuerRef", func() {
			mc := validMemcached(uniqueName("cert-foreign-noissuer"))
			mc.Spec.Security = &memcachedv1beta1.SecuritySpec{
				TLS: &memcachedv1beta1.TLSSpec{
					Enabled:              true,
					CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSSecretName},
				},
			}
			createForeign(mc)
			Expect(k8sClient.Create(ctx, mc)).To(Succeed())

			Expect(reconcileWith(certificateReconciler(), mc)).To(Succeed())

			Expect(fetchCertificate(mc).GetResourceVersion()).To(Equal(foreign.GetResourceVersion()))
		})
	})

	It("should report Degraded with reason CertManagerNotAvailable ahead of SecretNotFound without the Certificate API", func() {
		mc := issuerMemcached(uniqueName("cert-nocm"), memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
		Expect(k8sClient.Create(ctx, mc)).To(Succeed())
		r := certificateReconciler()
		r.CertManagerAvailable = false

		Expect(reconcileWith(r, mc)).To(Succeed())

		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(certificateFor(mc)), certificateFor(mc))
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected NotFound, got %v", err)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mc), mc)).To(Succeed())
		degraded := meta.FindStatusCondition(mc.Status.Conditions, controller.ConditionTypeDegraded)
		Expect(degraded).NotTo(BeNil())
		Expect(degraded.Status).To(Equal(metav1.ConditionTrue))
		Expect(degraded.Reason).To(Equal(controller.ConditionReasonCertManagerNotAvailable))
		Expect(degraded.Message).To(ContainSubstring("install cert-manager and restart the operator"))
	})
})
