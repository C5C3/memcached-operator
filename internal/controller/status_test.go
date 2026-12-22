// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

func TestComputeConditions(t *testing.T) {
	tests := []struct {
		name           string
		replicas       *int32
		sts            *appsv1.StatefulSet
		wantAvailable  metav1.ConditionStatus
		availReason    string
		wantProgress   metav1.ConditionStatus
		progressReason string
		wantDegraded   metav1.ConditionStatus
		degradeReason  string
		wantReady      metav1.ConditionStatus
		readyReason    string
	}{
		{
			name:           "fully available",
			replicas:       int32Ptr(3),
			sts:            stsWithStatus(3, 3, 3),
			wantAvailable:  metav1.ConditionTrue,
			availReason:    ConditionReasonAvailable,
			wantProgress:   metav1.ConditionFalse,
			progressReason: ConditionReasonProgressingComplete,
			wantDegraded:   metav1.ConditionFalse,
			degradeReason:  ConditionReasonNotDegraded,
			wantReady:      metav1.ConditionTrue,
			readyReason:    ConditionReasonReady,
		},
		{
			name:           "zero replicas desired",
			replicas:       int32Ptr(0),
			sts:            stsWithStatus(0, 0, 0),
			wantAvailable:  metav1.ConditionFalse,
			availReason:    ConditionReasonUnavailable,
			wantProgress:   metav1.ConditionFalse,
			progressReason: ConditionReasonProgressingComplete,
			wantDegraded:   metav1.ConditionFalse,
			degradeReason:  ConditionReasonNotDegraded,
			wantReady:      metav1.ConditionFalse,
			readyReason:    ConditionReasonNotReady,
		},
		{
			name:           "nil replicas defaults to 1, fully available",
			replicas:       nil,
			sts:            stsWithStatus(1, 1, 1),
			wantAvailable:  metav1.ConditionTrue,
			availReason:    ConditionReasonAvailable,
			wantProgress:   metav1.ConditionFalse,
			progressReason: ConditionReasonProgressingComplete,
			wantDegraded:   metav1.ConditionFalse,
			degradeReason:  ConditionReasonNotDegraded,
			wantReady:      metav1.ConditionTrue,
			readyReason:    ConditionReasonReady,
		},
		{
			name:           "partially available (1/3 ready, all updated)",
			replicas:       int32Ptr(3),
			sts:            stsWithStatus(1, 3, 3),
			wantAvailable:  metav1.ConditionTrue,
			availReason:    ConditionReasonAvailable,
			wantProgress:   metav1.ConditionFalse,
			progressReason: ConditionReasonProgressingComplete,
			wantDegraded:   metav1.ConditionTrue,
			degradeReason:  ConditionReasonDegraded,
			wantReady:      metav1.ConditionFalse,
			readyReason:    ConditionReasonNotReady,
		},
		{
			name:           "no replicas ready",
			replicas:       int32Ptr(3),
			sts:            stsWithStatus(0, 3, 3),
			wantAvailable:  metav1.ConditionFalse,
			availReason:    ConditionReasonUnavailable,
			wantProgress:   metav1.ConditionFalse,
			progressReason: ConditionReasonProgressingComplete,
			wantDegraded:   metav1.ConditionTrue,
			degradeReason:  ConditionReasonDegraded,
			wantReady:      metav1.ConditionFalse,
			readyReason:    ConditionReasonNotReady,
		},
		{
			name:           "rolling update (1/3 updated)",
			replicas:       int32Ptr(3),
			sts:            stsWithStatus(3, 1, 3),
			wantAvailable:  metav1.ConditionTrue,
			availReason:    ConditionReasonAvailable,
			wantProgress:   metav1.ConditionTrue,
			progressReason: ConditionReasonProgressing,
			wantDegraded:   metav1.ConditionFalse,
			degradeReason:  ConditionReasonNotDegraded,
			wantReady:      metav1.ConditionTrue,
			readyReason:    ConditionReasonReady,
		},
		{
			name:           "scaling up (3 ready, desired 5, total 3)",
			replicas:       int32Ptr(5),
			sts:            stsWithStatus(3, 3, 3),
			wantAvailable:  metav1.ConditionTrue,
			availReason:    ConditionReasonAvailable,
			wantProgress:   metav1.ConditionTrue,
			progressReason: ConditionReasonProgressing,
			wantDegraded:   metav1.ConditionTrue,
			degradeReason:  ConditionReasonDegraded,
			wantReady:      metav1.ConditionFalse,
			readyReason:    ConditionReasonNotReady,
		},
		{
			name:           "nil StatefulSet",
			replicas:       int32Ptr(3),
			sts:            nil,
			wantAvailable:  metav1.ConditionFalse,
			availReason:    ConditionReasonUnavailable,
			wantProgress:   metav1.ConditionTrue,
			progressReason: ConditionReasonProgressing,
			wantDegraded:   metav1.ConditionTrue,
			degradeReason:  ConditionReasonDegraded,
			wantReady:      metav1.ConditionFalse,
			readyReason:    ConditionReasonNotReady,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &memcachedv1beta1.Memcached{
				Spec: memcachedv1beta1.MemcachedSpec{
					Replicas: tt.replicas,
				},
			}

			conditions := computeConditions(mc, tt.sts, false, reconcileFindings{})

			assertCondition(t, conditions, ConditionTypeAvailable, tt.wantAvailable, tt.availReason)
			assertCondition(t, conditions, ConditionTypeProgressing, tt.wantProgress, tt.progressReason)
			assertCondition(t, conditions, ConditionTypeDegraded, tt.wantDegraded, tt.degradeReason)
			assertCondition(t, conditions, ConditionTypeReady, tt.wantReady, tt.readyReason)
		})
	}
}

func TestComputeConditions_ReturnsFourConditions(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(1),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(1, 1, 1), false, reconcileFindings{})

	if len(conditions) != 4 {
		t.Fatalf("expected 4 conditions, got %d", len(conditions))
	}

	types := map[string]bool{}
	for _, c := range conditions {
		types[c.Type] = true
	}
	for _, ct := range []string{ConditionTypeAvailable, ConditionTypeProgressing, ConditionTypeDegraded, ConditionTypeReady} {
		if !types[ct] {
			t.Errorf("missing condition type %q", ct)
		}
	}
}

func TestComputeConditions_MessagesAreNonEmpty(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(1, 2, 3), false, reconcileFindings{})

	for _, c := range conditions {
		if c.Message == "" {
			t.Errorf("condition %q has empty message", c.Type)
		}
	}
}

func TestComputeConditions_ObservedGeneration(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Generation: 5,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(2, 3, 3), false, reconcileFindings{})

	for _, c := range conditions {
		if c.ObservedGeneration != 5 {
			t.Errorf("condition %q: observedGeneration = %d, want 5", c.Type, c.ObservedGeneration)
		}
	}
}

func TestComputeConditions_ObservedGeneration_NilStatefulSet(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{
			Generation: 3,
		},
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(1),
		},
	}

	conditions := computeConditions(mc, nil, false, reconcileFindings{})

	for _, c := range conditions {
		if c.ObservedGeneration != 3 {
			t.Errorf("condition %q: observedGeneration = %d, want 3", c.Type, c.ObservedGeneration)
		}
	}
}

// stsWithStatus creates a StatefulSet with the given replica counts for test setup.
func stsWithStatus(ready, updated, total int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		Status: appsv1.StatefulSetStatus{
			ReadyReplicas:   ready,
			UpdatedReplicas: updated,
			Replicas:        total,
		},
	}
}

func TestComputeConditions_SecretNotFound_SingleMissing(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{missingSecrets: []string{testSASLSecretName}})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonSecretNotFound)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
	assertConditionMessageContains(t, conditions, ConditionTypeDegraded, "sasl-secret")
}

func TestComputeConditions_SecretNotFound_MultipleMissing(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{missingSecrets: []string{testSASLSecretName, testTLSSecretName}})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonSecretNotFound)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
	assertConditionMessageContains(t, conditions, ConditionTypeDegraded, "sasl-secret")
	assertConditionMessageContains(t, conditions, ConditionTypeDegraded, "tls-secret")
}

func TestComputeConditions_SecretNotFound_PrecedenceOverReplica(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	// All replicas ready, but missing secrets should still trigger Degraded=True with SecretNotFound.
	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{missingSecrets: []string{testReferencedSecretName}})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonSecretNotFound)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
}

func TestComputeConditions_CertManagerNotAvailable_PrecedenceOverSecretNotFound(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(1, 3, 3), false, reconcileFindings{missingSecrets: []string{testTLSSecretName}, certManagerMissing: true})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonCertManagerNotAvailable)
	degraded := meta.FindStatusCondition(conditions, ConditionTypeDegraded)
	want := "spec.security.tls.issuerRef is set, but the cert-manager.io/v1 Certificate API was not found " +
		"when the operator started; install cert-manager and restart the operator"
	if degraded.Message != want {
		t.Errorf("Degraded message = %q, want %q", degraded.Message, want)
	}
	// The other conditions still follow the replica counts.
	assertCondition(t, conditions, ConditionTypeAvailable, metav1.ConditionTrue, ConditionReasonAvailable)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionFalse, ConditionReasonNotReady)
}

func TestComputeConditions_ServiceMonitorNotAvailable(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{serviceMonitorMissing: true})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonServiceMonitorNotAvailable)
	degraded := meta.FindStatusCondition(conditions, ConditionTypeDegraded)
	want := "spec.monitoring.serviceMonitor is set, but the monitoring.coreos.com/v1 ServiceMonitor API was not found " +
		"when the operator started; install the Prometheus Operator CRDs and restart the operator"
	if degraded.Message != want {
		t.Errorf("Degraded message = %q, want %q", degraded.Message, want)
	}
	// The other conditions are those of an instance without a missing ServiceMonitor.
	without := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{})
	for _, condType := range []string{ConditionTypeAvailable, ConditionTypeProgressing, ConditionTypeReady} {
		got, want := meta.FindStatusCondition(conditions, condType), meta.FindStatusCondition(without, condType)
		if got.Status != want.Status || got.Reason != want.Reason || got.Message != want.Message {
			t.Errorf("condition %q = %+v, want %+v", condType, got, want)
		}
	}
}

func TestComputeConditions_ServiceMonitorNotAvailable_Rank(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}
	tests := []struct {
		name               string
		sts                *appsv1.StatefulSet
		missingSecrets     []string
		certManagerMissing bool
		wantReason         string
	}{
		{
			name:               "cert-manager missing",
			sts:                stsWithStatus(3, 3, 3),
			certManagerMissing: true,
			wantReason:         ConditionReasonCertManagerNotAvailable,
		},
		{
			name:           "Secret missing",
			sts:            stsWithStatus(3, 3, 3),
			missingSecrets: []string{testTLSSecretName},
			wantReason:     ConditionReasonSecretNotFound,
		},
		{name: "1 of 3 replicas ready", sts: stsWithStatus(1, 3, 3), wantReason: ConditionReasonDegraded},
		{name: "StatefulSet not created yet", wantReason: ConditionReasonDegraded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conditions := computeConditions(mc, tt.sts, false, reconcileFindings{missingSecrets: tt.missingSecrets, certManagerMissing: tt.certManagerMissing, serviceMonitorMissing: true})

			assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, tt.wantReason)
		})
	}
}

func TestComputeConditions_ServiceMonitorNotAvailable_ZeroReplicas(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(0),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(0, 0, 0), false, reconcileFindings{serviceMonitorMissing: true})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonServiceMonitorNotAvailable)
}

// nameConflict returns the conflict of an object of the given kind named like the Memcached "my-cache".
func nameConflict(kind string) *notControlledError {
	return &notControlledError{kind: kind, namespace: testDefaultNamespace, name: testInstanceNameMyCache, memcached: testInstanceNameMyCache}
}

func TestComputeConditions_NameConflict(t *testing.T) {
	tests := []struct {
		name     string
		replicas int32
		sts      *appsv1.StatefulSet
		findings reconcileFindings
	}{
		{name: "nothing else degrades the instance", replicas: 3, sts: stsWithStatus(3, 3, 3)},
		{
			name: "Secrets missing", replicas: 3, sts: stsWithStatus(3, 3, 3),
			findings: reconcileFindings{missingSecrets: []string{testTLSSecretName}},
		},
		{
			name: "cert-manager missing", replicas: 3, sts: stsWithStatus(3, 3, 3),
			findings: reconcileFindings{certManagerMissing: true},
		},
		{
			name: "ServiceMonitor API missing", replicas: 3, sts: stsWithStatus(3, 3, 3),
			findings: reconcileFindings{serviceMonitorMissing: true},
		},
		{name: "1 of 3 replicas ready", replicas: 3, sts: stsWithStatus(1, 3, 3)},
		{name: "zero desired replicas", replicas: 0, sts: stsWithStatus(0, 0, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &memcachedv1beta1.Memcached{Spec: memcachedv1beta1.MemcachedSpec{Replicas: &tt.replicas}}
			tt.findings.conflicts = []*notControlledError{nameConflict(testKindPDB), nameConflict(testKindNetworkPolicy)}

			conditions := computeConditions(mc, tt.sts, false, tt.findings)

			assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonAlreadyExists)
			want := "Objects this Memcached needs exist but are not controlled by it: " +
				"PodDisruptionBudget my-cache, NetworkPolicy my-cache; delete or rename them"
			if got := meta.FindStatusCondition(conditions, ConditionTypeDegraded).Message; got != want {
				t.Errorf("Degraded message = %q, want %q", got, want)
			}
		})
	}
}

func TestComputeConditions_ConflictBlocksReady(t *testing.T) {
	tests := []struct {
		name        string
		kind        string
		sts         *appsv1.StatefulSet
		wantStatus  metav1.ConditionStatus
		wantReason  string
		wantMessage string
	}{
		{
			name: "Service at 3/3", kind: serviceKind, sts: stsWithStatus(3, 3, 3),
			wantStatus: metav1.ConditionFalse, wantReason: ConditionReasonNotReady, wantMessage: "Service is not controlled by this Memcached",
		},
		{
			name: "Service at 1/3", kind: serviceKind, sts: stsWithStatus(1, 3, 3),
			wantStatus: metav1.ConditionFalse, wantReason: ConditionReasonNotReady, wantMessage: "1/3 replicas are ready",
		},
		{
			// The StatefulSet step was skipped, so 3/3 describes the pods of an older generation.
			name: "Certificate at 3/3", kind: certificateKind, sts: stsWithStatus(3, 3, 3),
			wantStatus: metav1.ConditionFalse, wantReason: ConditionReasonNotReady, wantMessage: "Certificate is not controlled by this Memcached",
		},
		{
			name: "PodDisruptionBudget at 3/3", kind: testKindPDB, sts: stsWithStatus(3, 3, 3),
			wantStatus: metav1.ConditionTrue, wantReason: ConditionReasonReady, wantMessage: "All 3 replicas are ready",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &memcachedv1beta1.Memcached{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
			}

			conditions := computeConditions(mc, tt.sts, false, reconcileFindings{conflicts: []*notControlledError{nameConflict(tt.kind)}})

			assertCondition(t, conditions, ConditionTypeReady, tt.wantStatus, tt.wantReason)
			ready := meta.FindStatusCondition(conditions, ConditionTypeReady)
			if ready.Message != tt.wantMessage {
				t.Errorf("Ready message = %q, want %q", ready.Message, tt.wantMessage)
			}
			if ready.ObservedGeneration != 2 {
				t.Errorf("Ready observedGeneration = %d, want 2", ready.ObservedGeneration)
			}
		})
	}
}

func TestReconcileFindings_RecordConflict(t *testing.T) {
	var findings reconcileFindings
	if err := findings.recordConflict(nil); err != nil {
		t.Errorf("recordConflict(nil) = %v, want nil", err)
	}
	other := apierrors.NewServiceUnavailable("x")
	if err := findings.recordConflict(other); err == nil || err.Error() != other.Error() {
		t.Errorf("recordConflict returned %v, want the error unchanged", err)
	}
	if len(findings.conflicts) != 0 {
		t.Fatalf("conflicts = %v, want none", findings.conflicts)
	}
	if err := findings.conflictError(); err != nil {
		t.Errorf("conflictError() = %v, want nil", err)
	}

	for _, kind := range []string{testKindPDB, testKindNetworkPolicy} {
		if err := findings.recordConflict(fmt.Errorf("reconciling %s: %w", kind, nameConflict(kind))); err != nil {
			t.Errorf("recordConflict for %s = %v, want nil", kind, err)
		}
	}
	want := "PodDisruptionBudget default/my-cache exists but is not controlled by Memcached my-cache\n" +
		"NetworkPolicy default/my-cache exists but is not controlled by Memcached my-cache"
	if err := findings.conflictError(); err == nil || err.Error() != want {
		t.Errorf("conflictError() = %v, want %q", err, want)
	}
}

func TestComputeConditions_NoMissingSecrets_NilSlice(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionFalse, ConditionReasonNotDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
}

func TestComputeConditions_NoMissingSecrets_EmptySlice(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{missingSecrets: []string{}})

	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionFalse, ConditionReasonNotDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
}

func TestComputeConditions_HPAActive_UsesStatefulSetReplicas(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(2), // CR says 2, but HPA scaled to 5
		},
	}

	// StatefulSet has 5 total replicas (HPA-managed), all ready and updated.
	conditions := computeConditions(mc, stsWithStatus(5, 5, 5), true, reconcileFindings{})

	// When HPA is active, desired=5 (from sts.Status.Replicas), not 2 (from spec).
	assertCondition(t, conditions, ConditionTypeAvailable, metav1.ConditionTrue, ConditionReasonAvailable)
	assertCondition(t, conditions, ConditionTypeProgressing, metav1.ConditionFalse, ConditionReasonProgressingComplete)
	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionFalse, ConditionReasonNotDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
	assertConditionMessageContains(t, conditions, ConditionTypeAvailable, "HPA-managed")
}

func TestComputeConditions_HPAActive_PartiallyReady(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(2),
		},
	}

	// HPA scaled to 5, only 3 ready.
	conditions := computeConditions(mc, stsWithStatus(3, 5, 5), true, reconcileFindings{})

	assertCondition(t, conditions, ConditionTypeAvailable, metav1.ConditionTrue, ConditionReasonAvailable)
	assertCondition(t, conditions, ConditionTypeProgressing, metav1.ConditionFalse, ConditionReasonProgressingComplete)
	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionFalse, ConditionReasonNotReady)
	assertConditionMessageContains(t, conditions, ConditionTypeAvailable, "HPA-managed")
}

func TestComputeConditions_HPAActive_NilStatefulSet(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(2),
		},
	}

	// HPA active but StatefulSet not yet created: falls back to spec replicas.
	conditions := computeConditions(mc, nil, true, reconcileFindings{})

	assertCondition(t, conditions, ConditionTypeAvailable, metav1.ConditionFalse, ConditionReasonUnavailable)
	assertCondition(t, conditions, ConditionTypeProgressing, metav1.ConditionTrue, ConditionReasonProgressing)
	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionTrue, ConditionReasonDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionFalse, ConditionReasonNotReady)
}

func TestComputeConditions_HPAInactive_IgnoresStatefulSetTotal(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		Spec: memcachedv1beta1.MemcachedSpec{
			Replicas: int32Ptr(3),
		},
	}

	// HPA inactive, spec says 3, sts has 3 ready.
	conditions := computeConditions(mc, stsWithStatus(3, 3, 3), false, reconcileFindings{})

	assertCondition(t, conditions, ConditionTypeAvailable, metav1.ConditionTrue, ConditionReasonAvailable)
	assertCondition(t, conditions, ConditionTypeProgressing, metav1.ConditionFalse, ConditionReasonProgressingComplete)
	assertCondition(t, conditions, ConditionTypeDegraded, metav1.ConditionFalse, ConditionReasonNotDegraded)
	assertCondition(t, conditions, ConditionTypeReady, metav1.ConditionTrue, ConditionReasonReady)
	// Should NOT have "HPA-managed" in message when HPA is inactive.
	for _, c := range conditions {
		if c.Type == ConditionTypeAvailable && strings.Contains(c.Message, "HPA-managed") {
			t.Error("Available message should not mention HPA-managed when HPA is inactive")
		}
	}
}

func TestBuildServerList(t *testing.T) {
	tests := []struct {
		name         string
		workloadName string
		serviceName  string
		namespace    string
		replicas     int32
		want         []string
	}{
		{
			name:         "three replicas in index order",
			workloadName: "c",
			serviceName:  "c",
			namespace:    "ns",
			replicas:     3,
			want:         []string{"c-0.c.ns.svc:11211", "c-1.c.ns.svc:11211", "c-2.c.ns.svc:11211"},
		},
		{
			name:         "one replica",
			workloadName: testWorkloadNameCache,
			serviceName:  testServiceNameCache,
			namespace:    testDefaultNamespace,
			replicas:     1,
			want:         []string{"cache-0.cache.default.svc:11211"},
		},
		{
			name:         "workload name differs from service name",
			workloadName: "short",
			serviceName:  "service",
			namespace:    "ns",
			replicas:     2,
			want:         []string{"short-0.service.ns.svc:11211", "short-1.service.ns.svc:11211"},
		},
		{
			name:         "zero replicas returns nil",
			workloadName: "c",
			serviceName:  "c",
			namespace:    "ns",
			replicas:     0,
			want:         nil,
		},
		{
			name:         "negative replicas returns nil",
			workloadName: "c",
			serviceName:  "c",
			namespace:    "ns",
			replicas:     -1,
			want:         nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildServerList(tt.workloadName, tt.serviceName, tt.namespace, tt.replicas)
			if tt.want == nil {
				if got != nil {
					t.Errorf("buildServerList = %v, want nil", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildServerList = %v, want %v", got, tt.want)
			}
		})
	}
}

// newStatusTestClient returns a fake client that serves the Memcached status subresource.
func newStatusTestClient(objs ...client.Object) client.WithWatch {
	return fake.NewClientBuilder().
		WithScheme(testScheme()).
		WithStatusSubresource(&memcachedv1beta1.Memcached{}).
		WithObjects(objs...).
		Build()
}

// statusTestStatefulSet returns a StatefulSet named name in namespace "ns" with the given
// spec.replicas and status.readyReplicas.
func statusTestStatefulSet(name string, replicas *int32, ready int32) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns"},
		Spec:       appsv1.StatefulSetSpec{Replicas: replicas},
		Status:     appsv1.StatefulSetStatus{ReadyReplicas: ready},
	}
}

// runReconcileStatus calls reconcileStatus with findings for the Memcached stored in c, fails the test unless
// it returns a zero result and no error, and returns the Memcached as stored after the status update.
func runReconcileStatus(t *testing.T, c client.Client, key client.ObjectKey, findings reconcileFindings) *memcachedv1beta1.Memcached {
	t.Helper()
	mc := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), key, mc); err != nil {
		t.Fatalf("failed to get Memcached: %v", err)
	}
	result, err := newTestReconciler(c).reconcileStatus(context.Background(), mc, findings)
	if err != nil {
		t.Fatalf("reconcileStatus: unexpected error: %v", err)
	}
	if result != (ctrl.Result{}) {
		t.Fatalf("reconcileStatus: result = %+v, want %+v", result, ctrl.Result{})
	}
	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), key, stored); err != nil {
		t.Fatalf("failed to get Memcached after status update: %v", err)
	}
	return stored
}

func TestReconcileStatus_ServerListIgnoresReadiness(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
	}
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 0)))

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	want := []string{
		testFirstServerListEntry,
		"cache-1.cache.ns.svc:11211",
		"cache-2.cache.ns.svc:11211",
	}
	if !reflect.DeepEqual(got.Status.ServerList, want) {
		t.Errorf("serverList = %v, want %v", got.Status.ServerList, want)
	}
	ready := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
	if ready == nil {
		t.Fatal("Ready condition not found")
	}
	if ready.Status != metav1.ConditionFalse {
		t.Errorf("Ready = %q, want %q", ready.Status, metav1.ConditionFalse)
	}
	if got.Status.ReadyReplicas != 0 {
		t.Errorf("readyReplicas = %d, want 0", got.Status.ReadyReplicas)
	}
}

func TestReconcileStatus_ZeroReplicasClearsServerList(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(0)},
		Status: memcachedv1beta1.MemcachedStatus{
			ServerList: []string{testFirstServerListEntry},
		},
	}
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(0), 0)))

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	if got.Status.ServerList != nil {
		t.Errorf("serverList = %v, want nil", got.Status.ServerList)
	}
	ready := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeReady)
	if ready == nil {
		t.Fatal("Ready condition not found")
	}
	if ready.Status != metav1.ConditionFalse {
		t.Errorf("Ready = %q, want %q", ready.Status, metav1.ConditionFalse)
	}
	if ready.Message != "Instance has zero desired replicas" {
		t.Errorf("Ready message = %q, want %q", ready.Message, "Instance has zero desired replicas")
	}
}

func TestReconcileStatus_NilReplicasYieldsOneEntry(t *testing.T) {
	// The Memcached asks for 3 replicas, so the single entry can only come from the
	// StatefulSet's nil spec.replicas counting as 1.
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
	}
	// The fake client does not default spec.replicas, so it stays nil.
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", nil, 0)))

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	want := []string{testFirstServerListEntry}
	if !reflect.DeepEqual(got.Status.ServerList, want) {
		t.Errorf("serverList = %v, want %v", got.Status.ServerList, want)
	}
}

func TestReconcileStatus_LongNameUsesStatefulSetNameAsHost(t *testing.T) {
	name := strings.Repeat("s", 60)
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(2)},
	}
	stsName := statefulSetName(name)
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet(stsName, int32Ptr(2), 0)))

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	want := []string{
		stsName + "-0." + name + ".ns.svc:11211",
		stsName + "-1." + name + ".ns.svc:11211",
	}
	if !reflect.DeepEqual(got.Status.ServerList, want) {
		t.Errorf("serverList = %v, want %v", got.Status.ServerList, want)
	}
}

func TestReconcileStatus_NoStatefulSet(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
		Status: memcachedv1beta1.MemcachedStatus{
			ServerList:    []string{testFirstServerListEntry},
			ReadyReplicas: 1,
		},
	}
	c := newStatusTestClient(mc)

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	if got.Status.ServerList != nil {
		t.Errorf("serverList = %v, want nil", got.Status.ServerList)
	}
	if got.Status.ReadyReplicas != 0 {
		t.Errorf("readyReplicas = %d, want 0", got.Status.ReadyReplicas)
	}
	progressing := meta.FindStatusCondition(got.Status.Conditions, ConditionTypeProgressing)
	if progressing == nil {
		t.Fatal("Progressing condition not found")
	}
	if progressing.Message != "Waiting for StatefulSet to be created" {
		t.Errorf("Progressing message = %q, want %q", progressing.Message, "Waiting for StatefulSet to be created")
	}
}

func TestReconcileStatus_IgnoresUncontrolledStatefulSet(t *testing.T) {
	mc := statusWriteTestMemcached()
	c := newStatusTestClient(mc, statusTestStatefulSet("cache", int32Ptr(3), 3))

	got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{})

	if got.Status.ReadyReplicas != 0 {
		t.Errorf("readyReplicas = %d, want 0", got.Status.ReadyReplicas)
	}
	if got.Status.ServerList != nil {
		t.Errorf("serverList = %v, want nil", got.Status.ServerList)
	}
	assertCondition(t, got.Status.Conditions, ConditionTypeAvailable, metav1.ConditionFalse, ConditionReasonUnavailable)
}

func TestReconcileStatus_ServiceConflictClearsServerList(t *testing.T) {
	for _, stored := range [][]string{nil, {testFirstServerListEntry}} {
		t.Run(fmt.Sprintf("%d entries stored before", len(stored)), func(t *testing.T) {
			mc := statusWriteTestMemcached()
			mc.Status.ServerList = stored
			c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 3)))

			got := runReconcileStatus(t, c, client.ObjectKeyFromObject(mc), reconcileFindings{
				conflicts: []*notControlledError{nameConflict(serviceKind)},
			})

			if got.Status.ServerList != nil {
				t.Errorf("serverList = %v, want nil", got.Status.ServerList)
			}
			if got.Status.ReadyReplicas != 3 {
				t.Errorf("readyReplicas = %d, want 3", got.Status.ReadyReplicas)
			}
		})
	}
}

func TestReconcileStatus_StatefulSetGetError(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
	}
	injected := errors.New("injected get error")
	var statusUpdates int
	c := interceptor.NewClient(newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 3))), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*appsv1.StatefulSet); ok {
				return injected
			}
			return c.Get(ctx, key, obj, opts...)
		},
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			statusUpdates++
			return c.SubResource(subResourceName).Update(ctx, obj, opts...)
		},
	})

	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(mc), stored); err != nil {
		t.Fatalf("failed to get Memcached: %v", err)
	}
	result, err := newTestReconciler(c).reconcileStatus(context.Background(), stored, reconcileFindings{})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if result != (ctrl.Result{}) {
		t.Errorf("result = %+v, want %+v", result, ctrl.Result{})
	}
	if !strings.HasPrefix(err.Error(), "fetching StatefulSet for status: ") {
		t.Errorf("error = %q, want prefix %q", err.Error(), "fetching StatefulSet for status: ")
	}
	if !errors.Is(err, injected) {
		t.Errorf("error %v does not wrap the injected error", err)
	}
	if statusUpdates != 0 {
		t.Errorf("status updates = %d, want 0", statusUpdates)
	}
}

func TestReconcileStatus_ServerListStableAcrossReconciles(t *testing.T) {
	mc := &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
	}
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 1)))
	key := client.ObjectKeyFromObject(mc)

	first := runReconcileStatus(t, c, key, reconcileFindings{})
	second := runReconcileStatus(t, c, key, reconcileFindings{})

	if len(first.Status.ServerList) != 3 {
		t.Fatalf("serverList = %v, want 3 entries", first.Status.ServerList)
	}
	if !reflect.DeepEqual(first.Status.ServerList, second.Status.ServerList) {
		t.Errorf("serverList changed between reconciles: %v, then %v", first.Status.ServerList, second.Status.ServerList)
	}
}

// conflictLogMsg is the JSON field of the Info line reconcileStatus logs on a status update conflict.
const conflictLogMsg = `"msg":"Status update conflict, requeueing"`

// statusWriteTestMemcached returns the Memcached "cache" in namespace "ns" with three desired
// replicas that the status write tests reconcile.
func statusWriteTestMemcached() *memcachedv1beta1.Memcached {
	return &memcachedv1beta1.Memcached{
		ObjectMeta: metav1.ObjectMeta{Name: testInstanceNameCache, Namespace: "ns", UID: testStatusInstanceUID},
		Spec:       memcachedv1beta1.MemcachedSpec{Replicas: int32Ptr(3)},
	}
}

// newFailingStatusWriteClient returns a client that serves mc and a StatefulSet "cache" with three
// ready replicas, fails every status write with updateErr, and counts the writes in *writes.
func newFailingStatusWriteClient(t *testing.T, mc *memcachedv1beta1.Memcached, updateErr error, writes *int) client.WithWatch {
	t.Helper()
	return interceptor.NewClient(newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 3))), interceptor.Funcs{
		SubResourceUpdate: func(_ context.Context, _ client.Client, _ string, _ client.Object, _ ...client.SubResourceUpdateOption) error {
			*writes++
			return updateErr
		},
	})
}

// countLogLines returns the number of non-empty lines in out that contain every one of substrings.
func countLogLines(out string, substrings ...string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		matches := true
		for _, s := range substrings {
			if !strings.Contains(line, s) {
				matches = false
				break
			}
		}
		if matches {
			n++
		}
	}
	return n
}

func TestReconcileStatus_ConflictRequeuesWithoutError(t *testing.T) {
	if statusConflictRequeueAfter != time.Second {
		t.Fatalf("statusConflictRequeueAfter = %v, want %v", statusConflictRequeueAfter, time.Second)
	}
	mc := statusWriteTestMemcached()
	conflict := apierrors.NewConflict(schema.GroupResource{Group: "memcached.c5c3.io", Resource: "memcacheds"}, "cache", errors.New("the object has been modified"))
	var statusUpdates int
	c := newFailingStatusWriteClient(t, mc, conflict, &statusUpdates)
	var buf bytes.Buffer
	ctx := log.IntoContext(context.Background(), zap.New(zap.WriteTo(&buf)))

	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(mc), stored); err != nil {
		t.Fatalf("failed to get Memcached: %v", err)
	}
	result, err := newTestReconciler(c).reconcileStatus(ctx, stored, reconcileFindings{})
	if err != nil {
		t.Fatalf("reconcileStatus: unexpected error: %v", err)
	}
	if want := (ctrl.Result{RequeueAfter: statusConflictRequeueAfter}); result != want {
		t.Errorf("result = %+v, want %+v", result, want)
	}
	if statusUpdates != 1 {
		t.Errorf("status updates = %d, want 1", statusUpdates)
	}
	out := buf.String()
	if n := countLogLines(out, conflictLogMsg); n != 1 {
		t.Errorf("log lines with %s = %d, want 1; log:\n%s", conflictLogMsg, n, out)
	}
	if n := countLogLines(out, conflictLogMsg, `"level":"info"`, `"requeueAfter":"1s"`); n != 1 {
		t.Errorf("conflict log lines at info level with requeueAfter 1s = %d, want 1; log:\n%s", n, out)
	}
	if n := countLogLines(out, `"level":"error"`); n != 0 {
		t.Errorf("error-level log lines = %d, want 0; log:\n%s", n, out)
	}
}

func TestReconcileStatus_StaleReadConflictKeepsNewerStatus(t *testing.T) {
	mc := statusWriteTestMemcached()
	c := newStatusTestClient(mc, controlled(t, mc, statusTestStatefulSet("cache", int32Ptr(3), 3)))
	key := client.ObjectKeyFromObject(mc)

	stale := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), key, stale); err != nil {
		t.Fatalf("failed to get Memcached: %v", err)
	}
	newer := stale.DeepCopy()
	newer.Status.ReadyReplicas = 7
	if err := c.Status().Update(context.Background(), newer); err != nil {
		t.Fatalf("failed to write the newer status: %v", err)
	}

	result, err := newTestReconciler(c).reconcileStatus(context.Background(), stale, reconcileFindings{})
	if err != nil {
		t.Fatalf("reconcileStatus: unexpected error: %v", err)
	}
	if want := (ctrl.Result{RequeueAfter: statusConflictRequeueAfter}); result != want {
		t.Errorf("result = %+v, want %+v", result, want)
	}

	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(context.Background(), key, stored); err != nil {
		t.Fatalf("failed to get Memcached after the conflict: %v", err)
	}
	if stored.Status.ReadyReplicas != 7 {
		t.Errorf("readyReplicas = %d, want 7", stored.Status.ReadyReplicas)
	}
	if len(stored.Status.Conditions) != 0 {
		t.Errorf("conditions = %v, want none", stored.Status.Conditions)
	}
}

func TestReconcileStatus_NonConflictUpdateErrorKeepsErrorPath(t *testing.T) {
	mc := statusWriteTestMemcached()
	var statusUpdates int
	c := newFailingStatusWriteClient(t, mc, apierrors.NewInternalError(errors.New("injected status error")), &statusUpdates)
	var buf bytes.Buffer
	ctx := log.IntoContext(context.Background(), zap.New(zap.WriteTo(&buf)))

	stored := &memcachedv1beta1.Memcached{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(mc), stored); err != nil {
		t.Fatalf("failed to get Memcached: %v", err)
	}
	result, err := newTestReconciler(c).reconcileStatus(ctx, stored, reconcileFindings{})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if result != (ctrl.Result{}) {
		t.Errorf("result = %+v, want %+v", result, ctrl.Result{})
	}
	if !strings.HasPrefix(err.Error(), "updating Memcached status: ") {
		t.Errorf("error = %q, want prefix %q", err.Error(), "updating Memcached status: ")
	}
	if !apierrors.IsInternalError(err) {
		t.Errorf("apierrors.IsInternalError(%v) = false, want true", err)
	}
	if statusUpdates != 1 {
		t.Errorf("status updates = %d, want 1", statusUpdates)
	}
	if n := countLogLines(buf.String(), conflictLogMsg); n != 0 {
		t.Errorf("log lines with %s = %d, want 0; log:\n%s", conflictLogMsg, n, buf.String())
	}
}

func TestConditionReasonSecretNotFound_Constant(t *testing.T) {
	if ConditionReasonSecretNotFound != "SecretNotFound" {
		t.Errorf("ConditionReasonSecretNotFound = %q, want %q", ConditionReasonSecretNotFound, "SecretNotFound")
	}
}

// assertConditionMessageContains checks that a condition's message contains the given substring.
func assertConditionMessageContains(t *testing.T, conditions []metav1.Condition, condType, substr string) {
	t.Helper()
	for _, c := range conditions {
		if c.Type == condType {
			if !strings.Contains(c.Message, substr) {
				t.Errorf("condition %q: message %q does not contain %q", condType, c.Message, substr)
			}
			return
		}
	}
	t.Errorf("condition %q not found", condType)
}

// assertCondition checks that a condition with the given type, status, and reason exists.
func assertCondition(t *testing.T, conditions []metav1.Condition, condType string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	for _, c := range conditions {
		if c.Type == condType {
			if c.Status != status {
				t.Errorf("condition %q: status = %q, want %q", condType, c.Status, status)
			}
			if c.Reason != reason {
				t.Errorf("condition %q: reason = %q, want %q", condType, c.Reason, reason)
			}
			return
		}
	}
	t.Errorf("condition %q not found", condType)
}
