package controller

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

const testCertificateName = testInstanceNameCache + "-tls"

// testCertificatesResource is the group and resource of cert-manager Certificates.
var testCertificatesResource = schema.GroupResource{Group: testCertManagerGroup, Resource: "certificates"}

// testServerCertificateUsages are the usages of a Certificate that only serves TLS.
var testServerCertificateUsages = []string{"digital signature", "key encipherment", "server auth"}

// errRESTMapper is a RESTMapper whose RESTMapping returns err.
type errRESTMapper struct {
	meta.RESTMapper
	err error
}

func (m errRESTMapper) RESTMapping(schema.GroupKind, ...string) (*meta.RESTMapping, error) {
	return nil, m.err
}

// certificateMemcached returns a Memcached named testInstanceNameCache with TLS enabled
// and spec.security.tls.issuerRef set to issuerRef.
func certificateMemcached(issuerRef *memcachedv1beta1.TLSIssuerRef) *memcachedv1beta1.Memcached {
	return &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: testDefaultNamespace, UID: testOwnerUID},
		Spec: memcachedv1beta1.MemcachedSpec{
			Security: &memcachedv1beta1.SecuritySpec{
				TLS: &memcachedv1beta1.TLSSpec{Enabled: true, IssuerRef: issuerRef},
			},
		},
	}
}

// newCertificate returns an empty Certificate named testCertificateName in the
// namespace of mc.
func newCertificate(mc *memcachedv1beta1.Memcached) *unstructured.Unstructured {
	cert := &unstructured.Unstructured{}
	cert.SetGroupVersionKind(certificateGVK)
	cert.SetName(testCertificateName)
	cert.SetNamespace(mc.Namespace)
	return cert
}

// controlledCertificate returns a Certificate named testCertificateName that mc controls.
func controlledCertificate(t *testing.T, mc *memcachedv1beta1.Memcached) *unstructured.Unstructured {
	t.Helper()
	cert := newCertificate(mc)
	if err := controllerutil.SetControllerReference(mc, cert, testScheme()); err != nil {
		t.Fatalf("failed to set controller reference: %v", err)
	}
	return cert
}

func nestedString(t *testing.T, obj *unstructured.Unstructured, path ...string) string {
	t.Helper()
	v, found, err := unstructured.NestedString(obj.Object, path...)
	if err != nil || !found {
		t.Fatalf("%s: found=%v err=%v", strings.Join(path, "."), found, err)
	}
	return v
}

func nestedStringSlice(t *testing.T, obj *unstructured.Unstructured, path ...string) []string {
	t.Helper()
	v, found, err := unstructured.NestedStringSlice(obj.Object, path...)
	if err != nil || !found {
		t.Fatalf("%s: found=%v err=%v", strings.Join(path, "."), found, err)
	}
	return v
}

// isCertificate reports whether obj is a cert-manager Certificate, in any form.
func isCertificate(obj client.Object) bool {
	return obj.GetObjectKind().GroupVersionKind().GroupKind() == certificateGVK.GroupKind()
}

func TestCertManagerAvailable(t *testing.T) {
	known := meta.NewDefaultRESTMapper(nil)
	known.Add(certificateGVK, meta.RESTScopeNamespace)
	unavailable := apierrors.NewServiceUnavailable("discovery is down")

	tests := []struct {
		name    string
		mapper  meta.RESTMapper
		want    bool
		wantErr error
	}{
		{name: "mapper knows the kind", mapper: known, want: true},
		{name: "no match", mapper: meta.NewDefaultRESTMapper(nil)},
		{
			name: "group version not found during discovery",
			mapper: errRESTMapper{err: &apiutil.ErrResourceDiscoveryFailed{
				certificateGVK.GroupVersion(): apierrors.NewNotFound(schema.GroupResource{Group: testCertManagerGroup}, certificateGVK.Version),
			}},
		},
		{
			name:    "discovery fails with another error",
			mapper:  errRESTMapper{err: &apiutil.ErrResourceDiscoveryFailed{certificateGVK.GroupVersion(): unavailable}},
			wantErr: unavailable,
		},
		{name: "other error", mapper: errRESTMapper{err: unavailable}, wantErr: unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := certManagerAvailable(tt.mapper)
			if got != tt.want {
				t.Errorf("certManagerAvailable() = %v, want %v", got, tt.want)
			}
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("expected an error wrapping %v, got %v", tt.wantErr, err)
			}
			if want := "checking for the cert-manager Certificate API: "; !strings.HasPrefix(err.Error(), want) {
				t.Errorf("expected the message to start with %q, got %q", want, err.Error())
			}
		})
	}
}

func TestCertificateDNSNames(t *testing.T) {
	got := certificateDNSNames(testInstanceNameCache, testNamespaceProduction)
	want := []string{
		"cache",
		"cache.production",
		"cache.production.svc",
		"cache.production.svc.cluster.local",
		"*.cache.production.svc",
		"*.cache.production.svc.cluster.local",
	}
	if !slices.Equal(got, want) {
		t.Errorf("certificateDNSNames() = %v, want %v", got, want)
	}
}

func TestConstructCertificate_DefaultsKindAndGroup(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	cert := newCertificate(mc)

	if err := constructCertificate(mc, cert); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := cert.GetLabels(); !equalStringMaps(got, labelsForMemcached(mc.Name)) {
		t.Errorf("labels = %v, want %v", got, labelsForMemcached(mc.Name))
	}
	for _, f := range []struct {
		path string
		want string
	}{
		{"spec.secretName", testCertificateName},
		{"spec.issuerRef.name", testIssuerName},
		{"spec.issuerRef.kind", "Issuer"},
		{"spec.issuerRef.group", testCertManagerGroup},
	} {
		if got := nestedString(t, cert, strings.Split(f.path, ".")...); got != f.want {
			t.Errorf("%s = %q, want %q", f.path, got, f.want)
		}
	}
	if got := nestedStringSlice(t, cert, "spec", "dnsNames"); !slices.Equal(got, certificateDNSNames(mc.Name, mc.Namespace)) {
		t.Errorf("spec.dnsNames = %v, want %v", got, certificateDNSNames(mc.Name, mc.Namespace))
	}
	if got := nestedStringSlice(t, cert, "spec", "usages"); !slices.Equal(got, testServerCertificateUsages) {
		t.Errorf("spec.usages = %v, want %v", got, testServerCertificateUsages)
	}
}

func TestConstructCertificate_CopiesKindAndGroup(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName, Kind: "ClusterIssuer", Group: "example.com"})
	cert := newCertificate(mc)

	if err := constructCertificate(mc, cert); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := nestedString(t, cert, "spec", "issuerRef", "kind"); got != "ClusterIssuer" {
		t.Errorf("spec.issuerRef.kind = %q, want %q", got, "ClusterIssuer")
	}
	if got := nestedString(t, cert, "spec", "issuerRef", "group"); got != "example.com" {
		t.Errorf("spec.issuerRef.group = %q, want %q", got, "example.com")
	}
}

func TestConstructCertificate_KeepsFieldsItDoesNotSet(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	cert := newCertificate(mc)
	cert.Object["spec"] = map[string]any{
		"duration":  "2160h",
		"issuerRef": map[string]any{"name": "old", "kind": "Issuer", "group": testCertManagerGroup},
		"privateKey": map[string]any{
			"rotationPolicy": "Always",
		},
	}

	if err := constructCertificate(mc, cert); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := nestedString(t, cert, "spec", "duration"); got != "2160h" {
		t.Errorf("spec.duration = %q, want %q", got, "2160h")
	}
	if got := nestedString(t, cert, "spec", "privateKey", "rotationPolicy"); got != "Always" {
		t.Errorf("spec.privateKey.rotationPolicy = %q, want %q", got, "Always")
	}
	if got := nestedString(t, cert, "spec", "issuerRef", "name"); got != testIssuerName {
		t.Errorf("spec.issuerRef.name = %q, want %q", got, testIssuerName)
	}
}

// monitoredCertificateMemcached returns a Memcached with an issuerRef, monitoring set to
// monitoring, and clientAuth set to mode.
func monitoredCertificateMemcached(monitoring bool, mode memcachedv1beta1.TLSClientAuth) *memcachedv1beta1.Memcached {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	mc.Spec.Monitoring = &memcachedv1beta1.MonitoringSpec{Enabled: monitoring}
	mc.Spec.Security.TLS.ClientAuth = &mode
	return mc
}

func TestConstructCertificate_Usages(t *testing.T) {
	serverAndClient := []string{"digital signature", "key encipherment", "server auth", "client auth"}
	enableClientCert := monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthRequired)
	enableClientCert.Spec.Security.TLS.ClientAuth = nil
	enableClientCert.Spec.Security.TLS.EnableClientCert = true
	monitoringNil := monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthRequired)
	monitoringNil.Spec.Monitoring = nil
	clientAuthUnset := monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthRequired)
	clientAuthUnset.Spec.Security.TLS.ClientAuth = nil

	// The cases share the package variable certificateUsages, so a case without
	// "client auth" that follows one with it fails when the variable was modified.
	tests := []struct {
		name string
		mc   *memcachedv1beta1.Memcached
		want []string
	}{
		{"monitoring and clientAuth required", monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthRequired), serverAndClient},
		{"clientAuth required with monitoring disabled", monitoredCertificateMemcached(false, memcachedv1beta1.TLSClientAuthRequired), testServerCertificateUsages},
		{"clientAuth required with monitoring nil", monitoringNil, testServerCertificateUsages},
		{"monitoring and enableClientCert", enableClientCert, serverAndClient},
		{"monitoring and clientAuth unset", clientAuthUnset, testServerCertificateUsages},
		{"monitoring and clientAuth optional", monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthOptional), testServerCertificateUsages},
		{"monitoring and clientAuth none", monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthNone), testServerCertificateUsages},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert := newCertificate(tt.mc)

			if err := constructCertificate(tt.mc, cert); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got := nestedStringSlice(t, cert, "spec", "usages"); !slices.Equal(got, tt.want) {
				t.Errorf("spec.usages = %v, want %v", got, tt.want)
			}
			if !slices.Equal(certificateUsages, testServerCertificateUsages) {
				t.Errorf("certificateUsages = %v, want %v", certificateUsages, testServerCertificateUsages)
			}
		})
	}
}

func TestConstructCertificate_SpecNotAMap(t *testing.T) {
	tests := []struct {
		name string
		mc   *memcachedv1beta1.Memcached
	}{
		{"server certificate", certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})},
		{"server and client certificate", monitoredCertificateMemcached(true, memcachedv1beta1.TLSClientAuthRequired)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert := newCertificate(tt.mc)
			cert.Object["spec"] = "not a map"

			err := constructCertificate(tt.mc, cert)
			if err == nil || !strings.HasPrefix(err.Error(), "setting the Certificate spec: ") {
				t.Fatalf("expected a %q error, got %v", "setting the Certificate spec: ", err)
			}
		})
	}
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// --- reconcileCertificate ---

func TestReconcileCertificate_CertManagerNotAvailable(t *testing.T) {
	tests := []struct {
		name string
		mc   *memcachedv1beta1.Memcached
		want bool
	}{
		{name: "issuerRef set", mc: certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName}), want: true},
		{name: "issuerRef set, TLS disabled", mc: func() *memcachedv1beta1.Memcached {
			mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
			mc.Spec.Security.TLS.Enabled = false
			return mc
		}()},
		{name: "no issuerRef", mc: certificateMemcached(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := interceptor.NewClient(newFakeClient(tt.mc), failingFuncs(t))

			missing, err := newTestReconciler(c).reconcileCertificate(context.Background(), tt.mc)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if missing != tt.want {
				t.Errorf("certManagerMissing = %v, want %v", missing, tt.want)
			}
		})
	}
}

// failingFuncs returns interceptor functions that fail the test on any request.
func failingFuncs(t *testing.T) interceptor.Funcs {
	t.Helper()
	fail := func(verb string, obj client.Object) error {
		t.Errorf("unexpected %s of %T %s", verb, obj, obj.GetName())
		return errors.New("unexpected request")
	}
	return interceptor.Funcs{
		Get: func(_ context.Context, _ client.WithWatch, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
			return fail("get", obj)
		},
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			return fail("create", obj)
		},
		Update: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.UpdateOption) error {
			return fail("update", obj)
		},
		Delete: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.DeleteOption) error {
			return fail("delete", obj)
		},
	}
}

func TestReconcileCertificate_CreatesCertificate(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	c := newFakeClient(mc)
	r := newTestReconciler(c)
	r.CertManagerAvailable = true

	missing, err := r.reconcileCertificate(context.Background(), mc)
	if err != nil || missing {
		t.Fatalf("reconcileCertificate() = %v, %v, want false, nil", missing, err)
	}

	cert := newCertificate(mc)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(cert), cert); err != nil {
		t.Fatalf("failed to get the Certificate: %v", err)
	}
	if !metav1.IsControlledBy(cert, mc) {
		t.Errorf("expected the Certificate to be controlled by the Memcached, got owner references %v", cert.GetOwnerReferences())
	}
	if got := nestedString(t, cert, "spec", "secretName"); got != testCertificateName {
		t.Errorf("spec.secretName = %q, want %q", got, testCertificateName)
	}
}

func TestReconcileCertificate_RefusesUncontrolledCertificate(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	foreign := newCertificate(mc)
	foreign.Object["spec"] = map[string]any{"secretName": "someone-else"}
	c := newFakeClient(mc, foreign)
	recorder := events.NewFakeRecorder(10)
	r := newTestReconcilerWithRecorder(c, recorder)
	r.CertManagerAvailable = true

	_, err := r.reconcileCertificate(context.Background(), mc)
	if err == nil || !strings.Contains(err.Error(), "exists but is not controlled by Memcached") {
		t.Fatalf("expected an %q error, got %v", "exists but is not controlled by Memcached", err)
	}
	if want := "reconciling Certificate: Certificate default/cache-tls exists but is not controlled by Memcached cache"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	want := "Warning AlreadyExists Certificate cache-tls exists and is not controlled by this Memcached; not adopting it"
	if got := drainEvents(recorder); len(got) != 1 || got[0] != want {
		t.Errorf("expected one event %q, got %v", want, got)
	}

	stored := newCertificate(mc)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(stored), stored); err != nil {
		t.Fatalf("failed to get the Certificate: %v", err)
	}
	if got := nestedString(t, stored, "spec", "secretName"); got != "someone-else" {
		t.Errorf("spec.secretName = %q, want the foreign Certificate unchanged", got)
	}
}

func TestReconcileCertificate_DeletesCertificateWithoutIssuerRef(t *testing.T) {
	mc := certificateMemcached(nil)
	c := newFakeClient(mc, controlledCertificate(t, mc))
	r := newTestReconciler(c)
	r.CertManagerAvailable = true

	missing, err := r.reconcileCertificate(context.Background(), mc)
	if err != nil || missing {
		t.Fatalf("reconcileCertificate() = %v, %v, want false, nil", missing, err)
	}
	cert := newCertificate(mc)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(cert), cert); !apierrors.IsNotFound(err) {
		t.Errorf("expected the Certificate to be deleted, got %v", err)
	}
}

// --- deleteOwnedCertificate ---

func TestDeleteOwnedCertificate_NoCertificate(t *testing.T) {
	mc := certificateMemcached(nil)

	if err := newTestReconciler(newFakeClient(mc)).deleteOwnedCertificate(context.Background(), mc); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestDeleteOwnedCertificate_DeletesControlledCertificate(t *testing.T) {
	mc := certificateMemcached(nil)
	c := newFakeClient(mc, controlledCertificate(t, mc))
	recorder := events.NewFakeRecorder(10)

	if err := newTestReconcilerWithRecorder(c, recorder).deleteOwnedCertificate(context.Background(), mc); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cert := newCertificate(mc)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(cert), cert); !apierrors.IsNotFound(err) {
		t.Errorf("expected the Certificate to be deleted, got %v", err)
	}
	if got := drainEvents(recorder); len(got) != 1 || got[0] != "Normal Deleted Deleted Certificate cache-tls" {
		t.Errorf("expected one Deleted event, got %v", got)
	}
}

func TestDeleteOwnedCertificate_LeavesUncontrolledCertificate(t *testing.T) {
	mc := certificateMemcached(nil)
	c := newFakeClient(mc, newCertificate(mc))

	if err := newTestReconciler(c).deleteOwnedCertificate(context.Background(), mc); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cert := newCertificate(mc)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(cert), cert); err != nil {
		t.Errorf("expected the Certificate to stay, got %v", err)
	}
}

func TestDeleteOwnedCertificate_ReadError(t *testing.T) {
	mc := certificateMemcached(nil)
	readErr := apierrors.NewServiceUnavailable("x")
	c := interceptor.NewClient(newFakeClient(mc), interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return readErr
		},
	})

	err := newTestReconciler(c).deleteOwnedCertificate(context.Background(), mc)
	if !errors.Is(err, readErr) {
		t.Fatalf("expected an error wrapping %v, got %v", readErr, err)
	}
	if want := "fetching Certificate: "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("expected the message to start with %q, got %q", want, err.Error())
	}
}

func TestDeleteOwnedCertificate_DeleteError(t *testing.T) {
	mc := certificateMemcached(nil)
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{name: "forbidden", err: apierrors.NewForbidden(testCertificatesResource, testCertificateName, errors.New("denied")), wantErr: true},
		{name: "not found", err: apierrors.NewNotFound(testCertificatesResource, testCertificateName)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := interceptor.NewClient(newFakeClient(mc, controlledCertificate(t, mc)), interceptor.Funcs{
				Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error {
					return tt.err
				},
			})

			err := newTestReconciler(c).deleteOwnedCertificate(context.Background(), mc)
			if !tt.wantErr {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("expected an error wrapping %v, got %v", tt.err, err)
			}
			if want := "deleting Certificate: "; !strings.HasPrefix(err.Error(), want) {
				t.Errorf("expected the message to start with %q, got %q", want, err.Error())
			}
		})
	}
}

// --- Reconcile ---

// newReconcileTestClient returns a fake client for a full Reconcile of objs: it serves
// the Memcached status subresource and knows the ServiceMonitor kind.
func newReconcileTestClient(objs ...client.Object) client.WithWatch {
	return fake.NewClientBuilder().
		WithScheme(testSchemeWithMonitoring()).
		WithStatusSubresource(&memcachedv1beta1.Memcached{}).
		WithObjects(objs...).
		Build()
}

func reconcileRequest(mc *memcachedv1beta1.Memcached) ctrl.Request {
	return ctrl.Request{NamespacedName: client.ObjectKeyFromObject(mc)}
}

func TestReconcile_CertManagerNotAvailable_NoCertificateRequest(t *testing.T) {
	mc := certificateMemcached(nil)
	mc.Spec.Security.TLS.CertificateSecretRef.Name = testTLSSecretName
	var requests []string
	record := func(verb string, obj client.Object) {
		if isCertificate(obj) {
			requests = append(requests, verb)
		}
	}
	c := interceptor.NewClient(newReconcileTestClient(mc), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			record("get", obj)
			return c.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if list.GetObjectKind().GroupVersionKind().Group == certificateGVK.Group {
				requests = append(requests, "list")
			}
			return c.List(ctx, list, opts...)
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			record("create", obj)
			return c.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			record("update", obj)
			return c.Update(ctx, obj, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			record("delete", obj)
			return c.Delete(ctx, obj, opts...)
		},
	})
	r := newTestReconcilerWithMonitoring(c)

	if _, err := r.Reconcile(context.Background(), reconcileRequest(mc)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(requests) != 0 {
		t.Errorf("expected no request for the Certificate kind, got %v", requests)
	}
}

func TestReconcile_CertManagerNotAvailable_DegradedAheadOfSecretNotFound(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	c := newReconcileTestClient(mc)

	if _, err := newTestReconcilerWithMonitoring(c).Reconcile(context.Background(), reconcileRequest(mc)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(mc), stored); err != nil {
		t.Fatalf("failed to get the Memcached: %v", err)
	}
	assertCondition(t, stored.Status.Conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonCertManagerNotAvailable)
}

func TestReconcile_CertificateCreateError_LeavesStatefulSetUntouched(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	createErr := apierrors.NewForbidden(testCertificatesResource, testCertificateName, errors.New("denied"))
	base := newReconcileTestClient(mc)
	c := interceptor.NewClient(base, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if isCertificate(obj) {
				return createErr
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	r := newTestReconcilerWithMonitoring(c)
	r.CertManagerAvailable = true

	_, err := r.Reconcile(context.Background(), reconcileRequest(mc))
	if !errors.Is(err, createErr) {
		t.Fatalf("expected an error wrapping %v, got %v", createErr, err)
	}
	if want := "reconciling Certificate: "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("expected the message to start with %q, got %q", want, err.Error())
	}

	stsList := &appsv1.StatefulSetList{}
	if err := base.List(context.Background(), stsList); err != nil {
		t.Fatalf("failed to list StatefulSets: %v", err)
	}
	if len(stsList.Items) != 0 {
		t.Errorf("expected no StatefulSet, got %d", len(stsList.Items))
	}
}

func TestReconcile_CertificateConflictSkipsStatefulSet(t *testing.T) {
	mc := certificateMemcached(&memcachedv1beta1.TLSIssuerRef{Name: testIssuerName})
	c := newReconcileTestClient(mc, newCertificate(mc))
	r := newTestReconcilerWithMonitoring(c)
	r.CertManagerAvailable = true

	_, err := r.Reconcile(context.Background(), reconcileRequest(mc))
	if want := "Certificate default/cache-tls exists but is not controlled by Memcached cache"; err == nil || err.Error() != want {
		t.Errorf("Reconcile error = %v, want %q", err, want)
	}

	stsList := &appsv1.StatefulSetList{}
	if err := c.List(context.Background(), stsList); err != nil {
		t.Fatalf("failed to list StatefulSets: %v", err)
	}
	if len(stsList.Items) != 0 {
		t.Errorf("expected no StatefulSet, got %d", len(stsList.Items))
	}
	if got := degradedStatus(t, c, mc).Reason; got != ConditionReasonAlreadyExists {
		t.Errorf("Degraded reason = %q, want %q", got, ConditionReasonAlreadyExists)
	}
}
