// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

const testReleaseLabel = "prometheus"

func TestServiceMonitorAvailable(t *testing.T) {
	known := meta.NewDefaultRESTMapper(nil)
	known.Add(serviceMonitorGVK, meta.RESTScopeNamespace)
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
				serviceMonitorGVK.GroupVersion(): apierrors.NewNotFound(schema.GroupResource{Group: serviceMonitorGVK.Group}, serviceMonitorGVK.Version),
			}},
		},
		{
			name:    "discovery fails with another error",
			mapper:  errRESTMapper{err: &apiutil.ErrResourceDiscoveryFailed{serviceMonitorGVK.GroupVersion(): unavailable}},
			wantErr: unavailable,
		},
		{name: "other error", mapper: errRESTMapper{err: unavailable}, wantErr: unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := serviceMonitorAvailable(tt.mapper)
			if got != tt.want {
				t.Errorf("serviceMonitorAvailable() = %v, want %v", got, tt.want)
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
			if want := "checking for the ServiceMonitor API: "; !strings.HasPrefix(err.Error(), want) {
				t.Errorf("expected the message to start with %q, got %q", want, err.Error())
			}
		})
	}
}

func TestConstructServiceMonitor(t *testing.T) {
	tests := []struct {
		name              string
		monitoringSpec    *memcachedv1beta1.MonitoringSpec
		wantInterval      monitoringv1.Duration
		wantScrapeTimeout monitoringv1.Duration
		wantEndpointPort  string
	}{
		{
			name: "default interval and scrapeTimeout",
			monitoringSpec: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
			},
			wantInterval:      "30s",
			wantScrapeTimeout: "10s",
			wantEndpointPort:  testMetricsPort,
		},
		{
			name: "custom interval",
			monitoringSpec: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					Interval: testScrapeInterval60s,
				},
			},
			wantInterval:      testScrapeInterval60s,
			wantScrapeTimeout: "10s",
			wantEndpointPort:  testMetricsPort,
		},
		{
			name: "custom scrapeTimeout",
			monitoringSpec: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					ScrapeTimeout: "20s",
				},
			},
			wantInterval:      "30s",
			wantScrapeTimeout: "20s",
			wantEndpointPort:  testMetricsPort,
		},
		{
			name: "custom interval and scrapeTimeout",
			monitoringSpec: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					Interval:      testScrapeInterval15s,
					ScrapeTimeout: "5s",
				},
			},
			wantInterval:      testScrapeInterval15s,
			wantScrapeTimeout: "5s",
			wantEndpointPort:  testMetricsPort,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &memcachedv1beta1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      testInstanceNameMyCache,
					Namespace: testDefaultNamespace,
				},
				Spec: memcachedv1beta1.MemcachedSpec{
					Monitoring: tt.monitoringSpec,
				},
			}
			sm := &monitoringv1.ServiceMonitor{}

			constructServiceMonitor(mc, sm)

			if len(sm.Spec.Endpoints) != 1 {
				t.Fatalf("expected 1 endpoint, got %d", len(sm.Spec.Endpoints))
			}

			ep := sm.Spec.Endpoints[0]
			if ep.Port != tt.wantEndpointPort {
				t.Errorf("endpoint port = %q, want %q", ep.Port, tt.wantEndpointPort)
			}
			if ep.Interval != tt.wantInterval {
				t.Errorf("interval = %q, want %q", ep.Interval, tt.wantInterval)
			}
			if ep.ScrapeTimeout != tt.wantScrapeTimeout {
				t.Errorf("scrapeTimeout = %q, want %q", ep.ScrapeTimeout, tt.wantScrapeTimeout)
			}
		})
	}
}

func TestConstructServiceMonitor_Labels(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testInstanceNameLabelTest,
			Namespace: testDefaultNamespace,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Monitoring: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
			},
		},
	}
	sm := &monitoringv1.ServiceMonitor{}

	constructServiceMonitor(mc, sm)

	expectedLabels := labelsForMemcached("label-test")

	// Metadata labels.
	if len(sm.Labels) != len(expectedLabels) {
		t.Errorf("expected %d metadata labels, got %d", len(expectedLabels), len(sm.Labels))
	}
	for k, v := range expectedLabels {
		if sm.Labels[k] != v {
			t.Errorf("label %q = %q, want %q", k, sm.Labels[k], v)
		}
	}

	// Selector labels — should use base labels (no additional labels).
	baseLabels := labelsForMemcached("label-test")
	if len(sm.Spec.Selector.MatchLabels) != len(baseLabels) {
		t.Errorf("expected %d selector labels, got %d", len(baseLabels), len(sm.Spec.Selector.MatchLabels))
	}
	for k, v := range baseLabels {
		if sm.Spec.Selector.MatchLabels[k] != v {
			t.Errorf("selector %q = %q, want %q", k, sm.Spec.Selector.MatchLabels[k], v)
		}
	}
}

func TestConstructServiceMonitor_AdditionalLabels(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "addl-labels",
			Namespace: testDefaultNamespace,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Monitoring: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					AdditionalLabels: map[string]string{
						testLabelKeyRelease: testReleaseLabel,
						"team":              testLabelValueTeam,
					},
				},
			},
		},
	}
	sm := &monitoringv1.ServiceMonitor{}

	constructServiceMonitor(mc, sm)

	// Should have base labels + additional labels on metadata.
	if sm.Labels["release"] != testReleaseLabel {
		t.Errorf("expected additional label release=prometheus, got %q", sm.Labels["release"])
	}
	if sm.Labels["team"] != testLabelValueTeam {
		t.Errorf("expected additional label team=platform, got %q", sm.Labels["team"])
	}
	// Base labels still present.
	if sm.Labels["app.kubernetes.io/name"] != testPortName {
		t.Errorf("expected base label app.kubernetes.io/name=memcached, got %q", sm.Labels["app.kubernetes.io/name"])
	}

	// Selector should NOT have additional labels (only base labels for matching).
	if _, exists := sm.Spec.Selector.MatchLabels["release"]; exists {
		t.Error("selector should not contain additional labels")
	}
}

func TestConstructServiceMonitor_AdditionalLabelsConflict(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "conflict-labels",
			Namespace: testDefaultNamespace,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Monitoring: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					AdditionalLabels: map[string]string{
						testLabelKeyAppName: "override",
						testLabelKeyRelease: testReleaseLabel,
					},
				},
			},
		},
	}
	sm := &monitoringv1.ServiceMonitor{}

	constructServiceMonitor(mc, sm)

	// Standard label must win over the additionalLabels override attempt.
	if sm.Labels["app.kubernetes.io/name"] != testPortName {
		t.Errorf("standard label app.kubernetes.io/name = %q, want %q (standard must take precedence)", sm.Labels["app.kubernetes.io/name"], "memcached")
	}
	if sm.Labels["app.kubernetes.io/instance"] != "conflict-labels" {
		t.Errorf("standard label app.kubernetes.io/instance = %q, want %q", sm.Labels["app.kubernetes.io/instance"], "conflict-labels")
	}
	if sm.Labels["app.kubernetes.io/managed-by"] != testLabelValueAppManagedBy {
		t.Errorf("standard label app.kubernetes.io/managed-by = %q, want %q", sm.Labels["app.kubernetes.io/managed-by"], "memcached-operator")
	}
	// Non-conflicting additional label should still be present.
	if sm.Labels["release"] != testReleaseLabel {
		t.Errorf("additional label release = %q, want %q", sm.Labels["release"], testReleaseLabel)
	}
}

func TestConstructServiceMonitor_NamespaceSelector(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ns-test",
			Namespace: testNamespaceProduction,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Monitoring: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
			},
		},
	}
	sm := &monitoringv1.ServiceMonitor{}

	constructServiceMonitor(mc, sm)

	if len(sm.Spec.NamespaceSelector.MatchNames) != 1 {
		t.Fatalf("expected 1 namespace in selector, got %d", len(sm.Spec.NamespaceSelector.MatchNames))
	}
	if sm.Spec.NamespaceSelector.MatchNames[0] != testNamespaceProduction {
		t.Errorf("namespace selector = %q, want %q", sm.Spec.NamespaceSelector.MatchNames[0], "production")
	}
}

func TestConstructServiceMonitor_InstanceScopedSelector(t *testing.T) {
	tests := []struct {
		name         string
		instanceName string
	}{
		{name: testInstanceNameAlpha, instanceName: testInstanceNameAlpha},
		{name: testInstanceNameBeta, instanceName: testInstanceNameBeta},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &memcachedv1beta1.Memcached{
				ObjectMeta: metav1.ObjectMeta{
					Name:      tt.instanceName,
					Namespace: testDefaultNamespace,
				},
				Spec: memcachedv1beta1.MemcachedSpec{
					Monitoring: &memcachedv1beta1.MonitoringSpec{
						Enabled: true,
					},
				},
			}
			sm := &monitoringv1.ServiceMonitor{}

			constructServiceMonitor(mc, sm)

			got := sm.Spec.Selector.MatchLabels["app.kubernetes.io/instance"]
			if got != tt.instanceName {
				t.Errorf("selector app.kubernetes.io/instance = %q, want %q", got, tt.instanceName)
			}
		})
	}
}

func TestIsServiceMonitorEnabled(t *testing.T) {
	tests := []struct {
		name string
		mc   *memcachedv1beta1.Memcached
		want bool
	}{
		{
			name: "nil Monitoring",
			mc: &memcachedv1beta1.Memcached{
				Spec: memcachedv1beta1.MemcachedSpec{Monitoring: nil},
			},
			want: false,
		},
		{
			name: "monitoring disabled (IsServiceMonitorEnabled)",
			mc: &memcachedv1beta1.Memcached{
				Spec: memcachedv1beta1.MemcachedSpec{
					Monitoring: &memcachedv1beta1.MonitoringSpec{Enabled: false},
				},
			},
			want: false,
		},
		{
			name: "monitoring enabled but serviceMonitor nil",
			mc: &memcachedv1beta1.Memcached{
				Spec: memcachedv1beta1.MemcachedSpec{
					Monitoring: &memcachedv1beta1.MonitoringSpec{Enabled: true},
				},
			},
			want: false,
		},
		{
			name: "monitoring enabled with ServiceMonitor spec",
			mc: &memcachedv1beta1.Memcached{
				Spec: memcachedv1beta1.MemcachedSpec{
					Monitoring: &memcachedv1beta1.MonitoringSpec{
						Enabled: true,
						ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
							Interval: testScrapeInterval60s,
						},
					},
				},
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.mc.IsServiceMonitorEnabled()
			if got != tt.want {
				t.Errorf("IsServiceMonitorEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConstructServiceMonitor_Idempotent(t *testing.T) {
	releaseLabel := testReleaseLabel
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "idem-test",
			Namespace: "monitoring",
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Monitoring: &memcachedv1beta1.MonitoringSpec{
				Enabled: true,
				ServiceMonitor: &memcachedv1beta1.ServiceMonitorSpec{
					AdditionalLabels: map[string]string{
						testLabelKeyRelease: releaseLabel,
						"team":              testLabelValueTeam,
					},
					Interval:      "45s",
					ScrapeTimeout: testScrapeTimeout15s,
				},
			},
		},
	}

	sm := &monitoringv1.ServiceMonitor{}

	// First call.
	constructServiceMonitor(mc, sm)

	// Capture the state after the first call.
	labelsAfterFirst := make(map[string]string, len(sm.Labels))
	for k, v := range sm.Labels {
		labelsAfterFirst[k] = v
	}
	endpointsAfterFirst := make([]monitoringv1.Endpoint, len(sm.Spec.Endpoints))
	copy(endpointsAfterFirst, sm.Spec.Endpoints)
	selectorAfterFirst := sm.Spec.Selector.DeepCopy()
	nsSelectorAfterFirst := sm.Spec.NamespaceSelector.DeepCopy()

	// Second call on the same object.
	constructServiceMonitor(mc, sm)

	// Verify labels are identical.
	if !reflect.DeepEqual(sm.Labels, labelsAfterFirst) {
		t.Errorf("labels after second call = %v, want %v", sm.Labels, labelsAfterFirst)
	}

	// Verify endpoints are identical.
	if !reflect.DeepEqual(sm.Spec.Endpoints, endpointsAfterFirst) {
		t.Errorf("endpoints after second call = %v, want %v", sm.Spec.Endpoints, endpointsAfterFirst)
	}

	// Verify selector is identical.
	if !reflect.DeepEqual(sm.Spec.Selector, *selectorAfterFirst) {
		t.Errorf("selector after second call = %v, want %v", sm.Spec.Selector, *selectorAfterFirst)
	}

	// Verify namespaceSelector is identical.
	if !reflect.DeepEqual(sm.Spec.NamespaceSelector, *nsSelectorAfterFirst) {
		t.Errorf("namespaceSelector after second call = %v, want %v", sm.Spec.NamespaceSelector, *nsSelectorAfterFirst)
	}

	// Sanity check: verify the values are what we expect (not just that two calls match).
	if sm.Labels["release"] != releaseLabel {
		t.Errorf("expected additional label release=%s, got %q", releaseLabel, sm.Labels["release"])
	}
	if sm.Labels["team"] != testLabelValueTeam {
		t.Errorf("expected additional label team=platform, got %q", sm.Labels["team"])
	}
	if sm.Labels["app.kubernetes.io/name"] != testPortName {
		t.Errorf("expected standard label app.kubernetes.io/name=memcached, got %q", sm.Labels["app.kubernetes.io/name"])
	}
	if len(sm.Spec.Endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(sm.Spec.Endpoints))
	}
	ep := sm.Spec.Endpoints[0]
	if ep.Interval != "45s" {
		t.Errorf("interval = %q, want %q", ep.Interval, "45s")
	}
	if ep.ScrapeTimeout != testScrapeTimeout15s {
		t.Errorf("scrapeTimeout = %q, want %q", ep.ScrapeTimeout, "15s")
	}
	if ep.Port != testMetricsPort {
		t.Errorf("endpoint port = %q, want %q", ep.Port, "metrics")
	}
	if len(sm.Spec.NamespaceSelector.MatchNames) != 1 || sm.Spec.NamespaceSelector.MatchNames[0] != "monitoring" {
		t.Errorf("namespaceSelector = %v, want [monitoring]", sm.Spec.NamespaceSelector.MatchNames)
	}
}
