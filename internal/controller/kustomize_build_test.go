// Package controller_test contains kustomize build validation tests for config/default/ and config/prometheus/.
package controller_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

// Each overlay is rendered once, on first use, so that a missing binary or a broken
// overlay fails only the tests that read it.
var (
	buildDefaultOverlay         = kustomizeBuild("default")
	buildNamespaceScopedOverlay = kustomizeBuild("namespace-scoped")
	buildPrometheusOverlay      = kustomizeBuild("prometheus")
)

// kustomizeBuild returns a function that renders config/<overlay> with bin/kustomize
// on its first call and returns the same result on every later one.
func kustomizeBuild(overlay string) func() (string, error) {
	return sync.OnceValues(func() (string, error) {
		_, thisFile, _, ok := runtime.Caller(0)
		if !ok {
			return "", errors.New("unable to determine test file location")
		}
		root := filepath.Join(filepath.Dir(thisFile), "..", "..")
		bin := filepath.Join(root, "bin", "kustomize")
		if _, err := os.Stat(bin); err != nil {
			return "", fmt.Errorf("kustomize binary not found, run 'make kustomize': %w", err)
		}
		out, err := exec.Command(bin, "build", filepath.Join(root, "config", overlay)).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("kustomize build config/%s: %w\n%s", overlay, err, out)
		}
		return string(out), nil
	})
}

// kustomizeOutput returns the output of build and fails the test when there is none.
func kustomizeOutput(t *testing.T, build func() (string, error)) string {
	t.Helper()
	out, err := build()
	if err != nil {
		t.Fatal(err)
	}
	if out == "" {
		t.Fatal("kustomize build produced empty output")
	}
	return out
}

func TestKustomizeBuildDefault_SucceedsWithoutErrors(t *testing.T) {
	kustomizeOutput(t, buildDefaultOverlay)
}

func TestKustomizeBuildDefault_IncludesCertManagerResources(t *testing.T) {
	output := kustomizeOutput(t, buildDefaultOverlay)

	tests := []struct {
		name    string
		keyword string
	}{
		{"Issuer resource present", "\nkind: Issuer\n"},
		{"Certificate resource present", "\nkind: Certificate\n"},
		{"Issuer is self-signed", "selfSigned: {}"},
		{"Issuer in operator namespace", "namespace: memcached-operator-system"},
		{"Certificate has webhook-server-cert secret", "secretName: webhook-server-cert"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(output, tt.keyword) {
				t.Errorf("kustomize build output does not contain %q", tt.keyword)
			}
		})
	}
}

func TestKustomizeBuildDefault_WebhookConfigsHaveCAInjectionAnnotation(t *testing.T) {
	docs := strings.Split(kustomizeOutput(t, buildDefaultOverlay), "\n---\n")

	for _, kind := range []string{"MutatingWebhookConfiguration", "ValidatingWebhookConfiguration"} {
		t.Run(kind, func(t *testing.T) {
			for _, doc := range docs {
				if !strings.Contains(doc, "kind: "+kind) {
					continue
				}
				if !strings.Contains(doc, "cert-manager.io/inject-ca-from:") {
					t.Errorf("%s is missing cert-manager.io/inject-ca-from annotation", kind)
				}
				if !strings.Contains(doc, "memcached-operator-system/memcached-operator-serving-cert") {
					t.Errorf("%s has incorrect inject-ca-from value", kind)
				}
				return
			}
			t.Errorf("kustomize build output does not contain %s", kind)
		})
	}
}

func TestKustomizeBuildDefault_ManagerHasCertVolumeAndWebhookPort(t *testing.T) {
	docs := strings.Split(kustomizeOutput(t, buildDefaultOverlay), "\n---\n")

	for _, doc := range docs {
		if strings.Contains(doc, "kind: Deployment") && strings.Contains(doc, "controller-manager") {
			// Verify webhook-server port.
			if !strings.Contains(doc, "containerPort: 9443") {
				t.Error("manager Deployment is missing containerPort 9443")
			}
			if !strings.Contains(doc, "name: webhook-server") {
				t.Error("manager Deployment is missing webhook-server port name")
			}

			// Verify cert volume mount.
			if !strings.Contains(doc, "mountPath: /tmp/k8s-webhook-server/serving-certs") {
				t.Error("manager Deployment is missing cert volume mount path")
			}
			if !strings.Contains(doc, "readOnly: true") {
				t.Error("manager Deployment cert volume mount should be readOnly")
			}

			// Verify cert volume from secret.
			if !strings.Contains(doc, "secretName: webhook-server-cert") {
				t.Error("manager Deployment is missing cert volume from webhook-server-cert secret")
			}
			return
		}
	}
	t.Error("kustomize build output does not contain manager Deployment")
}

func TestKustomizeBuildDefault_WebhookServicePortMapping(t *testing.T) {
	docs := strings.Split(kustomizeOutput(t, buildDefaultOverlay), "\n---\n")

	for _, doc := range docs {
		if strings.Contains(doc, "kind: Service") && strings.Contains(doc, "webhook-service") {
			if !strings.Contains(doc, "port: 443") {
				t.Error("webhook Service should expose port 443")
			}
			if !strings.Contains(doc, "targetPort: 9443") {
				t.Error("webhook Service should route to targetPort 9443")
			}
			if !strings.Contains(doc, "control-plane: controller-manager") {
				t.Error("webhook Service selector should match controller-manager pods")
			}
			return
		}
	}
	t.Error("kustomize build output does not contain webhook Service")
}

// The two directories are applied separately, so nothing but this test ties
// the ServiceMonitor in config/prometheus to the Service in config/default.
func TestKustomizeBuildPrometheus_MonitorSelectsMetricsService(t *testing.T) {
	var monitor monitoringv1.ServiceMonitor
	if err := yaml.Unmarshal([]byte(kustomizeOutput(t, buildPrometheusOverlay)), &monitor); err != nil {
		t.Fatalf("cannot unmarshal the config/prometheus output: %v", err)
	}
	if len(monitor.Spec.Endpoints) != 1 {
		t.Fatalf("ServiceMonitor has %d endpoints, want 1", len(monitor.Spec.Endpoints))
	}

	monitorSelector := labels.SelectorFromSet(monitor.Spec.Selector.MatchLabels)
	var selected []corev1.Service
	var deployment appsv1.Deployment
	for _, doc := range strings.Split(kustomizeOutput(t, buildDefaultOverlay), "\n---\n") {
		// The newlines keep "kind: ServiceAccount" from matching.
		if strings.Contains(doc, "\nkind: Service\n") {
			var service corev1.Service
			if err := yaml.Unmarshal([]byte(doc), &service); err != nil {
				t.Fatalf("cannot unmarshal a Service of config/default: %v", err)
			}
			if service.Namespace == monitor.Namespace && monitorSelector.Matches(labels.Set(service.Labels)) {
				selected = append(selected, service)
			}
		}
		if strings.Contains(doc, "\nkind: Deployment\n") {
			if err := yaml.Unmarshal([]byte(doc), &deployment); err != nil {
				t.Fatalf("cannot unmarshal the Deployment of config/default: %v", err)
			}
		}
	}
	if len(selected) != 1 {
		t.Fatalf("ServiceMonitor selects %d Services in config/default, want 1", len(selected))
	}
	service := selected[0]

	if len(service.Spec.Ports) != 1 {
		t.Fatalf("Service %s has %d ports, want 1", service.Name, len(service.Spec.Ports))
	}
	port := service.Spec.Ports[0]
	if want := monitor.Spec.Endpoints[0].Port; port.Name != want {
		t.Errorf("Service port is named %q, but the ServiceMonitor scrapes %q", port.Name, want)
	}

	podLabels := deployment.Spec.Template.Labels
	if len(service.Spec.Selector) == 0 || !labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(podLabels)) {
		t.Errorf("Service selector %v does not match the manager pod labels %v", service.Spec.Selector, podLabels)
	}

	var args []string
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name == "manager" {
			args = container.Args
		}
	}
	if want := "--metrics-bind-address=:" + port.TargetPort.String(); !slices.Contains(args, want) {
		t.Errorf("manager args %v do not contain %q", args, want)
	}
}
