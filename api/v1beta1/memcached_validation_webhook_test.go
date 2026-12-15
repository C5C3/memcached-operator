// Package v1beta1 contains unit tests for the Memcached validation webhook.
package v1beta1

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// --- Core validator lifecycle ---

func TestValidateCreate_ValidMinimalCR(t *testing.T) {
	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), &Memcached{})
	if err != nil {
		t.Errorf("expected no error for minimal CR, got: %v", err)
	}
}

func TestValidateUpdate_ValidMinimalCR(t *testing.T) {
	mc := &Memcached{}
	v := &MemcachedCustomValidator{}
	_, err := v.ValidateUpdate(context.Background(), mc, mc)
	if err != nil {
		t.Errorf("expected no error for minimal CR update, got: %v", err)
	}
}

func TestValidateDelete_AlwaysSucceeds(t *testing.T) {
	// REQ-009: Delete is always allowed, even for invalid configs.
	mc := &Memcached{
		Spec: MemcachedSpec{
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true}, // invalid but should not matter for delete
			},
		},
	}
	v := &MemcachedCustomValidator{}
	_, err := v.ValidateDelete(context.Background(), mc)
	if err != nil {
		t.Errorf("expected no error for delete, got: %v", err)
	}
}

// --- Fully populated valid CR (REQ-010) ---

func TestValidateCreate_FullyPopulatedValidCR(t *testing.T) {
	replicas := int32(3)
	image := DefaultImage
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Image:     &image,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("128Mi"),
				},
			},
			HighAvailability: &HighAvailabilitySpec{
				PodDisruptionBudget: &PDBSpec{
					Enabled:      true,
					MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 2},
				},
				GracefulShutdown: &GracefulShutdownSpec{
					Enabled:                       true,
					PreStopDelaySeconds:           10,
					TerminationGracePeriodSeconds: 30,
				},
			},
			Security: &SecuritySpec{
				SASL: &SASLSpec{
					Enabled:              true,
					CredentialsSecretRef: corev1.LocalObjectReference{Name: testSASLSecretName},
				},
				TLS: &TLSSpec{
					Enabled:              true,
					CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSCertSecretName},
				},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err != nil {
		t.Errorf("expected no error for fully valid CR, got: %v", err)
	}
}

// --- REQ-001: Memory limit validation (REQ-006) ---

func TestValidateMemoryLimit(t *testing.T) {
	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "sufficient memory limit",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("128Mi"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "exact boundary (64Mi + 32Mi overhead)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("96Mi"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "insufficient memory limit",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("64Mi"),
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "no memory limit specified",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
				},
			},
			wantError: false,
		},
		{
			name:      "nil resources and memcached config",
			mc:        &Memcached{},
			wantError: false,
		},
		// Task 1.3 additions: boundary conditions for memory limit.
		{
			name: "one byte below boundary rejected (95Mi for 64MB max)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							// 95Mi = 99614720 bytes; required = 64Mi + 32Mi = 96Mi = 100663296 bytes.
							corev1.ResourceMemory: resource.MustParse("95Mi"),
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "large maxMemoryMB with sufficient limit",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 4096},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("4200Mi"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "large maxMemoryMB with insufficient limit",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 4096},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("4096Mi"),
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "resources with CPU limit only (no memory limit)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("500m"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "nil memcached config with resources set",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("64Mi"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "resources with empty limits map",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Memcached: &MemcachedConfig{MaxMemoryMB: 64},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{},
					},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

func TestValidateMemoryLimit_ErrorMessage(t *testing.T) {
	mc := &Memcached{
		Spec: MemcachedSpec{
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("64Mi"),
				},
			},
		},
	}
	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for insufficient memory limit")
	}
	errMsg := err.Error()
	if !strings.Contains(errMsg, "memory") {
		t.Errorf("expected error to reference memory, got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "96Mi") {
		t.Errorf("expected error to include required minimum (96Mi), got: %s", errMsg)
	}
}

// --- REQ-002, REQ-003: PDB validation ---

func TestValidatePDB(t *testing.T) {
	replicas3 := int32(3)

	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "minAvailable only",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "maxUnavailable only",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:        true,
							MaxUnavailable: &intstr.IntOrString{Type: intstr.String, StrVal: "25%"},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "minAvailable as percentage",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.String, StrVal: "50%"},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "both minAvailable and maxUnavailable set (REQ-003)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:        true,
							MinAvailable:   &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
							MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "neither minAvailable nor maxUnavailable set",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled: true,
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "disabled bypasses validation",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled: false,
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "nil PDB spec",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{},
				},
			},
			wantError: false,
		},
		{
			name:      "nil HighAvailability (ValidateCreate)",
			mc:        &Memcached{},
			wantError: false,
		},
		{
			name: "minAvailable valid (< replicas) (REQ-002)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas3,
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 2},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "minAvailable equals replicas (REQ-002)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas3,
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 3},
						},
					},
				},
			},
			wantError: true,
		},
		// Task 1.4 additions: PDB edge cases.
		{
			name: "minAvailable exceeds replicas",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas3,
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 5},
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "minAvailable percentage skips replicas check",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas3,
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.String, StrVal: "100%"},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "minAvailable with nil replicas skips replicas check",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:      true,
							MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 5},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "maxUnavailable integer value valid",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						PodDisruptionBudget: &PDBSpec{
							Enabled:        true,
							MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
						},
					},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

func TestValidatePDB_ErrorMessages(t *testing.T) {
	replicas3 := int32(3)

	t.Run("mutual exclusivity error message", func(t *testing.T) {
		mc := &Memcached{
			Spec: MemcachedSpec{
				HighAvailability: &HighAvailabilitySpec{
					PodDisruptionBudget: &PDBSpec{
						Enabled:        true,
						MinAvailable:   &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
						MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
					},
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for mutual exclusivity")
		}
		if !strings.Contains(err.Error(), "mutually exclusive") {
			t.Errorf("expected error to mention 'mutually exclusive', got: %s", err.Error())
		}
	})

	t.Run("minAvailable >= replicas error includes both values", func(t *testing.T) {
		mc := &Memcached{
			Spec: MemcachedSpec{
				Replicas: &replicas3,
				HighAvailability: &HighAvailabilitySpec{
					PodDisruptionBudget: &PDBSpec{
						Enabled:      true,
						MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 3},
					},
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for minAvailable >= replicas")
		}
		errMsg := err.Error()
		if !strings.Contains(errMsg, "3") {
			t.Errorf("expected error to include both values, got: %s", errMsg)
		}
	})
}

// --- REQ-004, REQ-005: Security secret reference validation ---

func TestValidateSecuritySecretRefs(t *testing.T) {
	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "SASL enabled with secret",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						SASL: &SASLSpec{
							Enabled:              true,
							CredentialsSecretRef: corev1.LocalObjectReference{Name: testSASLSecretName},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "SASL enabled without secret (REQ-004)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						SASL: &SASLSpec{Enabled: true},
					},
				},
			},
			wantError: true,
		},
		{
			name: "SASL disabled without secret",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						SASL: &SASLSpec{Enabled: false},
					},
				},
			},
			wantError: false,
		},
		{
			name: "TLS enabled with secret",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						TLS: &TLSSpec{
							Enabled:              true,
							CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSCertSecretName},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "TLS enabled without secret (REQ-005)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						TLS: &TLSSpec{Enabled: true},
					},
				},
			},
			wantError: true,
		},
		{
			name: "TLS disabled without secret",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						TLS: &TLSSpec{Enabled: false},
					},
				},
			},
			wantError: false,
		},
		{
			name: "both SASL and TLS enabled with secrets",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						SASL: &SASLSpec{
							Enabled:              true,
							CredentialsSecretRef: corev1.LocalObjectReference{Name: testSASLSecretName},
						},
						TLS: &TLSSpec{
							Enabled:              true,
							CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSCertSecretName},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "both SASL and TLS enabled without secrets",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{
						SASL: &SASLSpec{Enabled: true},
						TLS:  &TLSSpec{Enabled: true},
					},
				},
			},
			wantError: true,
		},
		{
			name:      "nil security spec",
			mc:        &Memcached{},
			wantError: false,
		},
		{
			name: "nil SASL and TLS",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Security: &SecuritySpec{},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

// --- REQ-006: Graceful shutdown timing validation ---

func TestValidateGracefulShutdown(t *testing.T) {
	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "valid timing (terminationGrace > preStop)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: &GracefulShutdownSpec{
							Enabled:                       true,
							PreStopDelaySeconds:           10,
							TerminationGracePeriodSeconds: 30,
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "invalid timing (terminationGrace == preStop)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: &GracefulShutdownSpec{
							Enabled:                       true,
							PreStopDelaySeconds:           10,
							TerminationGracePeriodSeconds: 10,
						},
					},
				},
			},
			wantError: true,
		},
		// Task 1.5 additions: graceful shutdown edge cases.
		{
			name: "invalid timing (terminationGrace < preStop)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: &GracefulShutdownSpec{
							Enabled:                       true,
							PreStopDelaySeconds:           30,
							TerminationGracePeriodSeconds: 10,
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "disabled graceful shutdown bypasses timing validation",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: &GracefulShutdownSpec{
							Enabled:                       false,
							PreStopDelaySeconds:           30,
							TerminationGracePeriodSeconds: 10,
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "nil graceful shutdown spec",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: nil,
					},
				},
			},
			wantError: false,
		},
		{
			name:      "nil highAvailability skips graceful shutdown validation",
			mc:        &Memcached{},
			wantError: false,
		},
		{
			name: "valid timing with minimal margin (grace = preStop + 1)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					HighAvailability: &HighAvailabilitySpec{
						GracefulShutdown: &GracefulShutdownSpec{
							Enabled:                       true,
							PreStopDelaySeconds:           10,
							TerminationGracePeriodSeconds: 11,
						},
					},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

func TestValidateGracefulShutdown_ErrorMessage(t *testing.T) {
	mc := &Memcached{
		Spec: MemcachedSpec{
			HighAvailability: &HighAvailabilitySpec{
				GracefulShutdown: &GracefulShutdownSpec{
					Enabled:                       true,
					PreStopDelaySeconds:           30,
					TerminationGracePeriodSeconds: 10,
				},
			},
		},
	}
	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for invalid graceful shutdown timing")
	}
	errMsg := err.Error()
	if !strings.Contains(errMsg, "terminationGracePeriodSeconds") {
		t.Errorf("expected error to reference terminationGracePeriodSeconds, got: %s", errMsg)
	}
}

func TestValidateSecuritySecretRefs_ErrorMessages(t *testing.T) {
	t.Run("SASL error includes field path", func(t *testing.T) {
		mc := &Memcached{
			Spec: MemcachedSpec{
				Security: &SecuritySpec{
					SASL: &SASLSpec{Enabled: true},
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for SASL without secret")
		}
		if !strings.Contains(err.Error(), "credentialsSecretRef") {
			t.Errorf("expected error to reference credentialsSecretRef, got: %s", err.Error())
		}
	})

	t.Run("TLS error includes field path", func(t *testing.T) {
		mc := &Memcached{
			Spec: MemcachedSpec{
				Security: &SecuritySpec{
					TLS: &TLSSpec{Enabled: true},
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for TLS without secret")
		}
		if !strings.Contains(err.Error(), "certificateSecretRef") {
			t.Errorf("expected error to reference certificateSecretRef, got: %s", err.Error())
		}
	})
}

// --- REQ-008: Multiple errors collected ---

func TestValidation_MultipleErrorsCollected(t *testing.T) {
	replicas := int32(3)
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("64Mi"),
				},
			},
			HighAvailability: &HighAvailabilitySpec{
				PodDisruptionBudget: &PDBSpec{
					Enabled:      true,
					MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 3},
				},
			},
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for multiple violations")
	}
	errMsg := err.Error()
	// Verify multiple errors are present, not just the first one.
	checks := []struct {
		desc   string
		needle string
	}{
		{"memory limit", "memory"},
		{"PDB minAvailable", "minAvailable"},
		{"SASL secret", "credentialsSecretRef"},
	}
	for _, c := range checks {
		if !strings.Contains(errMsg, c.needle) {
			t.Errorf("expected error to contain %s (%q), got: %s", c.desc, c.needle, errMsg)
		}
	}
}

// --- Update propagates validation ---

func TestValidateUpdate_PropagatesErrors(t *testing.T) {
	old := &Memcached{}
	mc := &Memcached{
		Spec: MemcachedSpec{
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateUpdate(context.Background(), old, mc)
	if err == nil {
		t.Error("expected error on update with invalid config")
	}
}

// --- Task 1.6: Error aggregation, delete bypass, and update propagation (REQ-010) ---

func TestValidation_FourSimultaneousViolations(t *testing.T) {
	replicas := int32(3)
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("64Mi"),
				},
			},
			HighAvailability: &HighAvailabilitySpec{
				PodDisruptionBudget: &PDBSpec{
					Enabled:      true,
					MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 3},
				},
				GracefulShutdown: &GracefulShutdownSpec{
					Enabled:                       true,
					PreStopDelaySeconds:           30,
					TerminationGracePeriodSeconds: 10,
				},
			},
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for four simultaneous violations")
	}
	errMsg := err.Error()

	// Verify all four errors are present.
	checks := []struct {
		desc   string
		needle string
	}{
		{"memory limit", "memory"},
		{"PDB minAvailable", "minAvailable"},
		{"graceful shutdown", "terminationGracePeriodSeconds"},
		{"SASL secret", "credentialsSecretRef"},
	}
	for _, c := range checks {
		if !strings.Contains(errMsg, c.needle) {
			t.Errorf("expected error to contain %s (%q), got: %s", c.desc, c.needle, errMsg)
		}
	}
}

func TestValidation_StatusErrorFormat(t *testing.T) {
	mc := &Memcached{
		Spec: MemcachedSpec{
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for SASL without secret")
	}

	// Verify the error is a Kubernetes StatusError (apierrors.StatusError).
	var statusErr *apierrors.StatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected *apierrors.StatusError, got %T", err)
	}
	if statusErr.Status().Status != metav1.StatusFailure {
		t.Errorf("expected Status=Failure, got %s", statusErr.Status().Status)
	}
	if statusErr.Status().Reason != metav1.StatusReasonInvalid {
		t.Errorf("expected Reason=Invalid, got %s", statusErr.Status().Reason)
	}
}

func TestValidateUpdate_ValidToInvalid(t *testing.T) {
	replicas := int32(3)
	image := DefaultImage

	old := &Memcached{
		Spec: MemcachedSpec{
			Replicas: &replicas,
			Image:    &image,
		},
	}
	newObj := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Image:     &image,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("64Mi"),
				},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateUpdate(context.Background(), old, newObj)
	if err == nil {
		t.Error("expected error when updating from valid to invalid config")
	}
	if !strings.Contains(err.Error(), "memory") {
		t.Errorf("expected error to reference memory limit, got: %s", err.Error())
	}
}

func TestValidateUpdate_ValidCRAccepted(t *testing.T) {
	replicas := int32(3)
	image := DefaultImage

	old := &Memcached{
		Spec: MemcachedSpec{
			Replicas: &replicas,
			Image:    &image,
		},
	}
	newObj := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Image:     &image,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("128Mi"),
				},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateUpdate(context.Background(), old, newObj)
	if err != nil {
		t.Errorf("expected no error for valid update, got: %v", err)
	}
}

func TestValidateDelete_InvalidCRStillDeletes(t *testing.T) {
	// Verify that a CR with multiple violations can still be deleted.
	replicas := int32(3)
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("32Mi"),
				},
			},
			HighAvailability: &HighAvailabilitySpec{
				PodDisruptionBudget: &PDBSpec{
					Enabled:      true,
					MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 3},
				},
			},
			Security: &SecuritySpec{
				SASL: &SASLSpec{Enabled: true},
				TLS:  &TLSSpec{Enabled: true},
			},
		},
	}

	v := &MemcachedCustomValidator{}
	warnings, err := v.ValidateDelete(context.Background(), mc)
	if err != nil {
		t.Errorf("expected no error for delete, got: %v", err)
	}
	if warnings != nil {
		t.Errorf("expected no warnings for delete, got: %v", warnings)
	}
}

// --- REQ-005: Replicas/autoscaling mutual exclusivity ---

func TestValidateAutoscalingReplicasMutualExclusivity(t *testing.T) {
	replicas := int32(3)
	zeroReplicas := int32(0)

	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "replicas set + autoscaling enabled (rejected)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas,
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
					},
				},
			},
			wantError: true,
		},
		{
			name: "replicas nil + autoscaling enabled (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
					},
				},
			},
			wantError: false,
		},
		{
			name: "replicas set + autoscaling disabled (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas,
					Autoscaling: &AutoscalingSpec{
						Enabled: false,
					},
				},
			},
			wantError: false,
		},
		{
			name: "replicas set + autoscaling nil (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &replicas,
				},
			},
			wantError: false,
		},
		{
			name: "replicas=0 pointer + autoscaling enabled (rejected, pointer is non-nil)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Replicas: &zeroReplicas,
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
					},
				},
			},
			wantError: true,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

// --- REQ-006: Autoscaling minReplicas/maxReplicas validation ---

func TestValidateAutoscalingMinMaxReplicas(t *testing.T) {
	min1 := int32(1)
	min3 := int32(3)
	min5 := int32(5)

	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "min > max (rejected)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MinReplicas: &min5,
						MaxReplicas: 3,
					},
				},
			},
			wantError: true,
		},
		{
			name: "min == max (accepted, fixed scaling)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MinReplicas: &min3,
						MaxReplicas: 3,
					},
				},
			},
			wantError: false,
		},
		{
			name: "min < max (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MinReplicas: &min1,
						MaxReplicas: 10,
					},
				},
			},
			wantError: false,
		},
		{
			name: "min nil (accepted, HPA defaults min to 1)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
					},
				},
			},
			wantError: false,
		},
		{
			name: "autoscaling disabled skips min/max check",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     false,
						MinReplicas: &min5,
						MaxReplicas: 3,
					},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

// --- REQ-007: CPU metric requires CPU requests ---

func TestValidateAutoscalingCPURequests(t *testing.T) {
	cpuUtilization := int32(80)
	cpuMetric := []autoscalingv2.MetricSpec{
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceCPU,
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.UtilizationMetricType,
					AverageUtilization: &cpuUtilization,
				},
			},
		},
	}
	memoryMetric := []autoscalingv2.MetricSpec{
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceMemory,
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.UtilizationMetricType,
					AverageUtilization: &cpuUtilization,
				},
			},
		},
	}
	cpuAverageValue := resource.MustParse("500m")
	cpuAverageValueMetric := []autoscalingv2.MetricSpec{
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceCPU,
				Target: autoscalingv2.MetricTarget{
					Type:         autoscalingv2.AverageValueMetricType,
					AverageValue: &cpuAverageValue,
				},
			},
		},
	}

	tests := []struct {
		name      string
		mc        *Memcached
		wantError bool
	}{
		{
			name: "CPU metric + no resources (rejected)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     cpuMetric,
					},
				},
			},
			wantError: true,
		},
		{
			name: "CPU metric + no requests (rejected)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     cpuMetric,
					},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("500m"),
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "CPU metric + no CPU request (rejected)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     cpuMetric,
					},
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceMemory: resource.MustParse("128Mi"),
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "CPU metric + CPU request set (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     cpuMetric,
					},
					Resources: &corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("100m"),
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "memory metric only + no CPU request (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     memoryMetric,
					},
				},
			},
			wantError: false,
		},
		{
			name: "no metrics (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
					},
				},
			},
			wantError: false,
		},
		{
			name: "CPU AverageValue metric + no CPU request (accepted, only Utilization requires it)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled:     true,
						MaxReplicas: 10,
						Metrics:     cpuAverageValueMetric,
					},
				},
			},
			wantError: false,
		},
		{
			name: "autoscaling disabled with CPU metric (accepted)",
			mc: &Memcached{
				Spec: MemcachedSpec{
					Autoscaling: &AutoscalingSpec{
						Enabled: false,
						Metrics: cpuMetric,
					},
				},
			},
			wantError: false,
		},
	}

	v := &MemcachedCustomValidator{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := v.ValidateCreate(context.Background(), tt.mc)
			if (err != nil) != tt.wantError {
				t.Errorf("wantError=%v, got err=%v", tt.wantError, err)
			}
		})
	}
}

// --- REQ-008: Multiple autoscaling errors collected ---

func TestValidation_AutoscalingMultipleErrors(t *testing.T) {
	replicas := int32(3)
	min5 := int32(5)
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas: &replicas,
			Autoscaling: &AutoscalingSpec{
				Enabled:     true,
				MinReplicas: &min5,
				MaxReplicas: 3,
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for multiple autoscaling violations")
	}
	errMsg := err.Error()
	// Both mutual exclusivity and min > max errors should be present.
	if !strings.Contains(errMsg, "mutually exclusive") {
		t.Errorf("expected error to mention 'mutually exclusive', got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "minReplicas") {
		t.Errorf("expected error to mention 'minReplicas', got: %s", errMsg)
	}
}

func TestValidation_AutoscalingWithExistingErrors(t *testing.T) {
	replicas := int32(3)
	mc := &Memcached{
		Spec: MemcachedSpec{
			Replicas:  &replicas,
			Memcached: &MemcachedConfig{MaxMemoryMB: 64},
			Resources: &corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					corev1.ResourceMemory: resource.MustParse("64Mi"),
				},
			},
			Autoscaling: &AutoscalingSpec{
				Enabled:     true,
				MaxReplicas: 10,
			},
		},
	}

	v := &MemcachedCustomValidator{}
	_, err := v.ValidateCreate(context.Background(), mc)
	if err == nil {
		t.Fatal("expected error for combined violations")
	}
	errMsg := err.Error()
	// Both memory limit and autoscaling mutual exclusivity errors should be present.
	if !strings.Contains(errMsg, "memory") {
		t.Errorf("expected error to contain 'memory', got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "mutually exclusive") {
		t.Errorf("expected error to contain 'mutually exclusive', got: %s", errMsg)
	}
}

func TestValidateAutoscaling_ErrorMessages(t *testing.T) {
	t.Run("mutual exclusivity error includes field path", func(t *testing.T) {
		replicas := int32(3)
		mc := &Memcached{
			Spec: MemcachedSpec{
				Replicas: &replicas,
				Autoscaling: &AutoscalingSpec{
					Enabled:     true,
					MaxReplicas: 10,
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for mutual exclusivity")
		}
		errMsg := err.Error()
		if !strings.Contains(errMsg, "spec.replicas") {
			t.Errorf("expected error to reference spec.replicas, got: %s", errMsg)
		}
		if !strings.Contains(errMsg, "mutually exclusive") {
			t.Errorf("expected error to mention 'mutually exclusive', got: %s", errMsg)
		}
	})

	t.Run("minReplicas error includes both values", func(t *testing.T) {
		min5 := int32(5)
		mc := &Memcached{
			Spec: MemcachedSpec{
				Autoscaling: &AutoscalingSpec{
					Enabled:     true,
					MinReplicas: &min5,
					MaxReplicas: 3,
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for min > max")
		}
		errMsg := err.Error()
		if !strings.Contains(errMsg, "spec.autoscaling.minReplicas") {
			t.Errorf("expected error to reference spec.autoscaling.minReplicas, got: %s", errMsg)
		}
		if !strings.Contains(errMsg, "5") || !strings.Contains(errMsg, "3") {
			t.Errorf("expected error to include both values (5 and 3), got: %s", errMsg)
		}
	})

	t.Run("CPU request error includes field path", func(t *testing.T) {
		cpuUtilization := int32(80)
		mc := &Memcached{
			Spec: MemcachedSpec{
				Autoscaling: &AutoscalingSpec{
					Enabled:     true,
					MaxReplicas: 10,
					Metrics: []autoscalingv2.MetricSpec{
						{
							Type: autoscalingv2.ResourceMetricSourceType,
							Resource: &autoscalingv2.ResourceMetricSource{
								Name: corev1.ResourceCPU,
								Target: autoscalingv2.MetricTarget{
									Type:               autoscalingv2.UtilizationMetricType,
									AverageUtilization: &cpuUtilization,
								},
							},
						},
					},
				},
			},
		}
		v := &MemcachedCustomValidator{}
		_, err := v.ValidateCreate(context.Background(), mc)
		if err == nil {
			t.Fatal("expected error for CPU metric without CPU request")
		}
		errMsg := err.Error()
		if !strings.Contains(errMsg, "spec.resources.requests.cpu") {
			t.Errorf("expected error to reference spec.resources.requests.cpu, got: %s", errMsg)
		}
		if !strings.Contains(errMsg, "CPU utilization") {
			t.Errorf("expected error to mention CPU utilization, got: %s", errMsg)
		}
	})
}

// --- spec.security.tls: issuerRef, clientAuth, and the image check ---

// tlsCR returns a Memcached named testObjectName with spec.security.tls set to tls
// and spec.image set to image, or left nil when image is "".
func tlsCR(image string, tls *TLSSpec) *Memcached {
	mc := &Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testObjectName, Namespace: testNamespaceDefault},
		Spec:       MemcachedSpec{Security: &SecuritySpec{TLS: tls}},
	}
	if image != "" {
		mc.Spec.Image = &image
	}
	return mc
}

func clientAuthPtr(mode TLSClientAuth) *TLSClientAuth { return &mode }

func TestValidateTLS(t *testing.T) {
	secretRef := corev1.LocalObjectReference{Name: testTLSCertSecretName}
	issuer := &TLSIssuerRef{Name: testIssuerName}
	type wantErr struct {
		field  string
		typ    field.ErrorType
		detail string
	}
	tests := []struct {
		name string
		mc   *Memcached
		want []wantErr
	}{
		{name: "nil security", mc: &Memcached{}},
		{name: "nil tls", mc: &Memcached{Spec: MemcachedSpec{Security: &SecuritySpec{}}}},
		{name: "TLS disabled without either reference", mc: tlsCR("", &TLSSpec{})},
		{name: "TLS enabled with certificateSecretRef", mc: tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef})},
		{name: "TLS enabled with issuerRef", mc: tlsCR("", &TLSSpec{Enabled: true, IssuerRef: issuer})},
		{
			name: "TLS enabled with neither reference",
			mc:   tlsCR("", &TLSSpec{Enabled: true}),
			want: []wantErr{{
				"spec.security.tls.certificateSecretRef.name", field.ErrorTypeRequired,
				"certificateSecretRef.name or issuerRef is required when TLS is enabled",
			}},
		},
		{
			name: "TLS enabled with both references",
			mc:   tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, IssuerRef: issuer}),
			want: []wantErr{{
				"spec.security.tls.issuerRef", field.ErrorTypeInvalid,
				"issuerRef and certificateSecretRef.name are mutually exclusive",
			}},
		},
		{
			name: "enableClientCert with clientAuth none",
			mc: tlsCR("", &TLSSpec{
				Enabled: true, CertificateSecretRef: secretRef,
				EnableClientCert: true, ClientAuth: clientAuthPtr(TLSClientAuthNone),
			}),
			want: []wantErr{{
				"spec.security.tls.clientAuth", field.ErrorTypeInvalid,
				`clientAuth "none" contradicts enableClientCert: true; remove enableClientCert`,
			}},
		},
		{
			name: "enableClientCert with clientAuth optional and TLS disabled",
			mc:   tlsCR("", &TLSSpec{EnableClientCert: true, ClientAuth: clientAuthPtr(TLSClientAuthOptional)}),
			want: []wantErr{{
				"spec.security.tls.clientAuth", field.ErrorTypeInvalid,
				`clientAuth "optional" contradicts enableClientCert: true; remove enableClientCert`,
			}},
		},
		{
			name: "enableClientCert with clientAuth required",
			mc: tlsCR("", &TLSSpec{
				Enabled: true, CertificateSecretRef: secretRef,
				EnableClientCert: true, ClientAuth: clientAuthPtr(TLSClientAuthRequired),
			}),
		},
		{
			name: "enableClientCert with clientAuth unset",
			mc:   tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, EnableClientCert: true}),
		},
		{
			name: "TLS enabled with an unsupported image",
			mc:   tlsCR(testImageMemcachedNoTLS, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
			want: []wantErr{{
				"spec.image", field.ErrorTypeInvalid,
				"TLS needs memcached 1.5.13 or later; the image tag names 1.4.39",
			}},
		},
		{
			name: "TLS disabled with an unsupported image",
			mc:   tlsCR(testImageMemcachedNoTLS, &TLSSpec{CertificateSecretRef: secretRef}),
		},
		{
			name: "TLS enabled with spec.image nil",
			mc:   tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
		},
		{
			name: "TLS enabled with an unknown image",
			mc:   tlsCR(testImageMemcachedLatest, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateTLS(tt.mc)
			if len(errs) != len(tt.want) {
				t.Fatalf("validateTLS() returned %d errors, want %d: %v", len(errs), len(tt.want), errs)
			}
			for i, want := range tt.want {
				if errs[i].Field != want.field || errs[i].Type != want.typ || errs[i].Detail != want.detail {
					t.Errorf("error %d = %s %s %q, want %s %s %q",
						i, errs[i].Field, errs[i].Type, errs[i].Detail, want.field, want.typ, want.detail)
				}
			}
		})
	}
}

func TestTLSImageSupport(t *testing.T) {
	const digest = "@sha256:4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"
	tests := []struct {
		image       string
		wantVerdict tlsImageVerdict
		wantVersion string
	}{
		{testImageMemcachedNoTLS, tlsImageUnsupported, "1.4.39"},
		{"memcached:1.5.12", tlsImageUnsupported, "1.5.12"},
		{"docker.io/library/memcached:1.5.12-alpine", tlsImageUnsupported, "1.5.12"},
		{"memcached:1.5.13", tlsImageSupported, "1.5.13"},
		{"memcached:1.6", tlsImageSupported, "1.6"},
		{"memcached:1.6.45-alpine", tlsImageSupported, "1.6.45"},
		{"registry:5000/mirror/memcached:v1.6.39", tlsImageSupported, "1.6.39"},
		{"memcached:1.10.0", tlsImageSupported, "1.10.0"},
		{"memcached:2.0", tlsImageSupported, "2.0"},
		{"memcached:0.9", tlsImageUnsupported, "0.9"},
		{testImageMemcachedNoTag, tlsImageUnknown, ""},
		{testImageMemcachedLatest, tlsImageUnknown, ""},
		{"memcached:1.5", tlsImageUnknown, "1.5"},
		{"registry:5000/memcached", tlsImageUnknown, ""},
		{testImageMemcachedNoTag + digest, tlsImageUnknown, ""},
		{testImageMemcachedNoTLS + digest, tlsImageUnknown, ""},
		{"registry.example/cache-build:0.3.1", tlsImageUnknown, ""},
		{"", tlsImageUnknown, ""},
	}
	for _, tt := range tests {
		t.Run(tt.image, func(t *testing.T) {
			verdict, version := tlsImageSupport(tt.image)
			if verdict != tt.wantVerdict || version != tt.wantVersion {
				t.Errorf("tlsImageSupport(%q) = %d, %q, want %d, %q", tt.image, verdict, version, tt.wantVerdict, tt.wantVersion)
			}
		})
	}
}

func TestValidationWarnings(t *testing.T) {
	secretRef := corev1.LocalObjectReference{Name: testTLSCertSecretName}
	deprecation := "spec.security.tls.enableClientCert is deprecated; use clientAuth: required"
	unknownImage := `spec.image "memcached:latest": cannot tell from the image reference whether memcached ` +
		"supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls"
	exporterCert := `spec.monitoring.enabled: with clientAuth "required" the exporter presents tls.crt from Secret "tls-cert" ` +
		"to memcached; unless that certificate allows client authentication and is signed by the Secret's ca.crt, " +
		"the exporter reports memcached_up 0"
	required := &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, ClientAuth: clientAuthPtr(TLSClientAuthRequired)}
	monitoringWithSASL := newTestMemcached(withMonitoring(true), withSASL(true))
	everyWarning := tlsCR(testImageMemcachedLatest, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, EnableClientCert: true})
	withMonitoring(true)(everyWarning)
	withSASL(true)(everyWarning)
	tests := []struct {
		name string
		old  *Memcached
		mc   *Memcached
		want admission.Warnings
	}{
		{name: "nil security", mc: &Memcached{}},
		{name: "nil tls", mc: &Memcached{Spec: MemcachedSpec{Security: &SecuritySpec{}}}},
		{name: "no enableClientCert", mc: tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef})},
		{
			name: "enableClientCert",
			mc:   tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, EnableClientCert: true}),
			want: admission.Warnings{deprecation},
		},
		{
			name: "TLS enabled with an unknown image",
			mc:   tlsCR(testImageMemcachedLatest, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
			want: admission.Warnings{unknownImage},
		},
		{
			name: "TLS disabled with an unknown image",
			mc:   tlsCR(testImageMemcachedLatest, &TLSSpec{CertificateSecretRef: secretRef}),
		},
		{
			name: "TLS enabled with spec.image nil",
			mc:   tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
		},
		{
			name: "TLS enabled with an unsupported image is an error, not a warning",
			mc:   tlsCR(testImageMemcachedNoTLS, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}),
		},
		{
			name: "enableClientCert and an unknown image",
			mc:   tlsCR(testImageMemcachedLatest, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef, EnableClientCert: true}),
			want: admission.Warnings{deprecation, unknownImage},
		},
		{
			name: "monitoring with SASL on create is an error, not a warning",
			mc:   monitoringWithSASL,
		},
		{
			name: "monitoring with SASL introduced by an update is an error, not a warning",
			old:  newTestMemcached(withMonitoring(true)),
			mc:   monitoringWithSASL,
		},
		{
			name: "monitoring with SASL before and after an update, tls nil",
			old:  monitoringWithSASL,
			mc:   monitoringWithSASL,
			want: admission.Warnings{monitoringWithSASLWarning},
		},
		{
			name: "monitoring with SASL removed by an update",
			old:  monitoringWithSASL,
			mc:   newTestMemcached(withMonitoring(true)),
		},
		{
			name: "every warning, in order",
			old:  monitoringWithSASL,
			mc:   everyWarning,
			want: admission.Warnings{monitoringWithSASLWarning, deprecation, unknownImage, exporterCert},
		},
		{
			name: "monitoring and clientAuth required with certificateSecretRef",
			mc:   newTestMemcached(withMonitoring(true), withTLSSpec(required)),
			want: admission.Warnings{exporterCert},
		},
		{
			name: "monitoring and clientAuth required with issuerRef",
			mc: newTestMemcached(withMonitoring(true), withTLSSpec(&TLSSpec{
				Enabled: true, IssuerRef: &TLSIssuerRef{Name: testIssuerName}, ClientAuth: clientAuthPtr(TLSClientAuthRequired),
			})),
		},
		{
			name: "monitoring and clientAuth required with both references is an error, not a warning",
			mc: newTestMemcached(withMonitoring(true), withTLSSpec(&TLSSpec{
				Enabled: true, CertificateSecretRef: secretRef, IssuerRef: &TLSIssuerRef{Name: testIssuerName},
				ClientAuth: clientAuthPtr(TLSClientAuthRequired),
			})),
		},
		{
			name: "monitoring and clientAuth optional with certificateSecretRef",
			mc: newTestMemcached(withMonitoring(true), withTLSSpec(&TLSSpec{
				Enabled: true, CertificateSecretRef: secretRef, ClientAuth: clientAuthPtr(TLSClientAuthOptional),
			})),
		},
		{
			name: "monitoring disabled and clientAuth required with certificateSecretRef",
			mc:   newTestMemcached(withMonitoring(false), withTLSSpec(required)),
		},
		{
			name: "monitoring and clientAuth required with an empty Secret name",
			mc: newTestMemcached(withMonitoring(true), withTLSSpec(&TLSSpec{
				Enabled: true, ClientAuth: clientAuthPtr(TLSClientAuthRequired),
			})),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validationWarnings(tt.old, tt.mc); !slices.Equal(got, tt.want) {
				t.Errorf("validationWarnings() = %q, want %q", got, tt.want)
			}
		})
	}
}

// monitoringWithSASLWarning is the warning for an instance that has monitoring and SASL
// enabled before and after an update.
const monitoringWithSASLWarning = "spec.monitoring.enabled: memcached-exporter cannot authenticate to memcached, " +
	"so this instance reports no metrics while spec.security.sasl is enabled; disable one of the two"

// monitoringAndSASL returns a Memcached that no rule but the one for monitoring with
// SASL rejects, with each feature enabled as given.
func monitoringAndSASL(monitoring, sasl bool, opts ...func(*Memcached)) *Memcached {
	mc := newTestMemcached(withMonitoring(monitoring), withSASL(sasl))
	mc.Spec.Security.SASL.CredentialsSecretRef = corev1.LocalObjectReference{Name: testSASLSecretName}
	for _, opt := range opts {
		opt(mc)
	}
	return mc
}

// requireMonitoringWithSASLError fails the test unless err holds exactly the error for
// monitoring with SASL.
func requireMonitoringWithSASLError(t *testing.T, err error) {
	t.Helper()
	const want = "monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate " +
		"to memcached, so it would report no metrics; disable one of the two"

	var status *apierrors.StatusError
	if !errors.As(err, &status) {
		t.Fatalf("error = %v, want a StatusError", err)
	}
	causes := status.ErrStatus.Details.Causes
	if len(causes) != 1 {
		t.Fatalf("got %d errors, want 1: %v", len(causes), causes)
	}
	if causes[0].Field != "spec.monitoring.enabled" || causes[0].Type != metav1.CauseType(field.ErrorTypeInvalid) {
		t.Errorf("error at %s of type %s, want spec.monitoring.enabled of type %s", causes[0].Field, causes[0].Type, field.ErrorTypeInvalid)
	}
	if causes[0].Message != "Invalid value: true: "+want {
		t.Errorf("error message = %q, want %q", causes[0].Message, "Invalid value: true: "+want)
	}
}

func TestValidateMonitoringWithSASL(t *testing.T) {
	v := &MemcachedCustomValidator{}
	ctx := context.Background()
	tls := withTLSSpec(&TLSSpec{Enabled: true, CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSCertSecretName}})

	for name, mc := range map[string]*Memcached{
		"without TLS": monitoringAndSASL(true, true),
		"with TLS":    monitoringAndSASL(true, true, tls),
	} {
		t.Run("create with both is rejected without a warning, "+name, func(t *testing.T) {
			warnings, err := v.ValidateCreate(ctx, mc)
			requireMonitoringWithSASLError(t, err)
			if warnings != nil {
				t.Errorf("warnings = %q, want none", warnings)
			}
		})
	}

	monitoringNil := monitoringAndSASL(false, true)
	monitoringNil.Spec.Monitoring = nil
	for name, mc := range map[string]*Memcached{
		"monitoring with security nil":  newTestMemcached(withMonitoring(true)),
		"monitoring with sasl nil":      newTestMemcached(withMonitoring(true), withSecurity()),
		"monitoring with SASL disabled": monitoringAndSASL(true, false),
		"SASL with monitoring nil":      monitoringNil,
		"SASL with monitoring disabled": monitoringAndSASL(false, true),
	} {
		t.Run("create is admitted, "+name, func(t *testing.T) {
			if warnings, err := v.ValidateCreate(ctx, mc); err != nil || warnings != nil {
				t.Errorf("ValidateCreate() = %q, %v, want no warning and no error", warnings, err)
			}
		})
	}

	for name, oldObj := range map[string]*Memcached{
		"neither feature":  newTestMemcached(),
		"only monitoring":  monitoringAndSASL(true, false),
		"only SASL":        monitoringAndSASL(false, true),
		"no stored object": nil,
	} {
		t.Run("update is rejected, old has "+name, func(t *testing.T) {
			warnings, err := v.ValidateUpdate(ctx, oldObj, monitoringAndSASL(true, true))
			requireMonitoringWithSASLError(t, err)
			if warnings != nil {
				t.Errorf("warnings = %q, want none", warnings)
			}
		})
	}

	for name, mc := range map[string]*Memcached{
		"without TLS": monitoringAndSASL(true, true),
		"with TLS":    monitoringAndSASL(true, true, tls),
	} {
		t.Run("update of an instance that had both is admitted with a warning, "+name, func(t *testing.T) {
			warnings, err := v.ValidateUpdate(ctx, monitoringAndSASL(true, true), mc)
			if err != nil {
				t.Fatalf("ValidateUpdate() error = %v, want nil", err)
			}
			if !slices.Equal(warnings, admission.Warnings{monitoringWithSASLWarning}) {
				t.Errorf("ValidateUpdate() warnings = %q, want %q", warnings, monitoringWithSASLWarning)
			}
		})
	}

	t.Run("update of an instance that had both still fails on another rule", func(t *testing.T) {
		mc := monitoringAndSASL(true, true)
		mc.Spec.Security.SASL.CredentialsSecretRef.Name = ""

		_, err := v.ValidateUpdate(ctx, monitoringAndSASL(true, true), mc)
		if err == nil || !strings.Contains(err.Error(), "spec.security.sasl.credentialsSecretRef.name") {
			t.Fatalf("ValidateUpdate() error = %v, want one at spec.security.sasl.credentialsSecretRef.name", err)
		}
		if strings.Contains(err.Error(), "spec.monitoring.enabled") {
			t.Errorf("ValidateUpdate() error = %v, want none at spec.monitoring.enabled", err)
		}
	})
}

func TestValidateCreateAndUpdate_ReturnTLSWarnings(t *testing.T) {
	v := &MemcachedCustomValidator{}
	unknown := tlsCR(testImageMemcachedLatest, &TLSSpec{
		Enabled:              true,
		CertificateSecretRef: corev1.LocalObjectReference{Name: testTLSCertSecretName},
	})

	warnings, err := v.ValidateCreate(context.Background(), unknown)
	if err != nil {
		t.Fatalf("ValidateCreate() error = %v, want nil", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cannot tell from the image reference") {
		t.Errorf("ValidateCreate() warnings = %q, want the image warning", warnings)
	}

	warnings, err = v.ValidateUpdate(context.Background(), unknown, unknown)
	if err != nil {
		t.Fatalf("ValidateUpdate() error = %v, want nil", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cannot tell from the image reference") {
		t.Errorf("ValidateUpdate() warnings = %q, want the image warning", warnings)
	}
}

func TestValidateCreate_TLSImage(t *testing.T) {
	v := &MemcachedCustomValidator{}
	secretRef := corev1.LocalObjectReference{Name: testTLSCertSecretName}

	t.Run("unsupported image with TLS enabled is rejected at spec.image", func(t *testing.T) {
		_, err := v.ValidateCreate(context.Background(), tlsCR(testImageMemcachedNoTLS, &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}))
		if err == nil {
			t.Fatal("expected an error for TLS on memcached:1.4.39")
		}
		if !strings.Contains(err.Error(), "spec.image") || !strings.Contains(err.Error(), "1.5.13") {
			t.Errorf("error = %q, want spec.image and 1.5.13", err.Error())
		}
	})

	t.Run("unsupported image with TLS disabled is admitted without a warning", func(t *testing.T) {
		warnings, err := v.ValidateCreate(context.Background(), tlsCR(testImageMemcachedNoTLS, &TLSSpec{CertificateSecretRef: secretRef}))
		if err != nil || warnings != nil {
			t.Errorf("ValidateCreate() = %q, %v, want no warning and no error", warnings, err)
		}
	})

	t.Run("nil image with TLS enabled is admitted without a warning", func(t *testing.T) {
		warnings, err := v.ValidateCreate(context.Background(), tlsCR("", &TLSSpec{Enabled: true, CertificateSecretRef: secretRef}))
		if err != nil || warnings != nil {
			t.Errorf("ValidateCreate() = %q, %v, want no warning and no error", warnings, err)
		}
	})
}
