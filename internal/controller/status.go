// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

// Condition type constants following Kubernetes API conventions.
const (
	// ConditionTypeAvailable indicates the Memcached instance has ready replicas serving traffic.
	ConditionTypeAvailable = "Available"

	// ConditionTypeProgressing indicates a rollout or scaling operation is in progress.
	ConditionTypeProgressing = "Progressing"

	// ConditionTypeDegraded indicates the Memcached instance has fewer ready replicas than desired.
	ConditionTypeDegraded = "Degraded"

	// ConditionTypeReady indicates all desired replicas are ready and the instance is fully operational.
	ConditionTypeReady = "Ready"
)

// Condition reason constants.
const (
	ConditionReasonAvailable                  = "Available"
	ConditionReasonUnavailable                = "Unavailable"
	ConditionReasonProgressing                = "Progressing"
	ConditionReasonProgressingComplete        = "ProgressingComplete"
	ConditionReasonDegraded                   = "Degraded"
	ConditionReasonNotDegraded                = "NotDegraded"
	ConditionReasonSecretNotFound             = "SecretNotFound"
	ConditionReasonCertManagerNotAvailable    = "CertManagerNotAvailable"
	ConditionReasonServiceMonitorNotAvailable = "ServiceMonitorNotAvailable"
	ConditionReasonAlreadyExists              = "AlreadyExists"
	ConditionReasonReady                      = "MemcachedReady"
	ConditionReasonNotReady                   = "MemcachedNotReady"
)

const msgWaitingForStatefulSet = "Waiting for StatefulSet to be created"

const msgCertManagerNotAvailable = "spec.security.tls.issuerRef is set, but the cert-manager.io/v1 Certificate API " +
	"was not found when the operator started; install cert-manager and restart the operator"

const msgServiceMonitorNotAvailable = "spec.monitoring.serviceMonitor is set, but the monitoring.coreos.com/v1 ServiceMonitor API " +
	"was not found when the operator started; install the Prometheus Operator CRDs and restart the operator"

// statusConflictRequeueAfter is the delay before the pass that follows a 409 Conflict
// on the status write.
const statusConflictRequeueAfter = time.Second

// reconcileFindings holds what the resource steps of one pass found and the status reports.
type reconcileFindings struct {
	missingSecrets        []string              // referenced Secrets that do not exist
	certManagerMissing    bool                  // mc needs a Certificate, but the API was not found at startup
	serviceMonitorMissing bool                  // mc requests a ServiceMonitor, but the API was not found at startup
	conflicts             []*notControlledError // objects mc needs but does not control, in reconcile order
}

// recordConflict appends err to conflicts and returns nil when err wraps a
// *notControlledError. It returns any other err unchanged.
func (f *reconcileFindings) recordConflict(err error) error {
	var conflict *notControlledError
	if errors.As(err, &conflict) {
		f.conflicts = append(f.conflicts, conflict)
		return nil
	}
	return err
}

// conflictError joins the conflicts into one error. It returns nil when there are none.
func (f *reconcileFindings) conflictError() error {
	errs := make([]error, 0, len(f.conflicts))
	for _, conflict := range f.conflicts {
		errs = append(errs, conflict)
	}
	return errors.Join(errs...)
}

// conflictsWith reports whether the object of the given kind is in conflict.
func (f *reconcileFindings) conflictsWith(kind string) bool {
	return slices.ContainsFunc(f.conflicts, func(c *notControlledError) bool { return c.kind == kind })
}

// readyBlocker returns the kind whose conflict keeps mc from being ready whatever the
// replica counts say, or "" when there is none. A Certificate conflict skips the
// StatefulSet, so the pods may run an older spec. The per-pod names resolve through the
// Service, which mc must control to vouch for them.
func (f *reconcileFindings) readyBlocker() string {
	for _, kind := range []string{certificateKind, serviceKind} {
		if f.conflictsWith(kind) {
			return kind
		}
	}
	return ""
}

// replicaState holds the computed replica counts used across condition builders.
type replicaState struct {
	desired     int32
	ready       int32
	updated     int32
	total       int32
	hasWorkload bool
	hpaMode     bool
	gen         int64
	now         metav1.Time
}

// newReplicaState computes the replica state from the Memcached spec and StatefulSet status.
func newReplicaState(mc *memcachedv1beta1.Memcached, sts *appsv1.StatefulSet, hpaActive bool) replicaState {
	rs := replicaState{
		hasWorkload: sts != nil,
		hpaMode:     hpaActive,
		gen:         mc.Generation,
		now:         metav1.Now(),
	}

	if hpaActive && sts != nil {
		rs.desired = sts.Status.Replicas
	} else {
		rs.desired = int32(1)
		if mc.Spec.Replicas != nil {
			rs.desired = *mc.Spec.Replicas
		}
	}

	if sts != nil {
		rs.ready = sts.Status.ReadyReplicas
		rs.updated = sts.Status.UpdatedReplicas
		rs.total = sts.Status.Replicas
	}

	return rs
}

func (rs replicaState) availableCondition() metav1.Condition {
	available := rs.ready > 0
	status, reason := metav1.ConditionFalse, ConditionReasonUnavailable
	if available {
		status, reason = metav1.ConditionTrue, ConditionReasonAvailable
	}
	msg := fmt.Sprintf("%d/%d replicas are ready", rs.ready, rs.desired)
	if rs.hpaMode {
		msg += " (HPA-managed)"
	}
	return metav1.Condition{
		Type: ConditionTypeAvailable, Status: status, Reason: reason,
		Message: msg, LastTransitionTime: rs.now, ObservedGeneration: rs.gen,
	}
}

func (rs replicaState) progressingCondition() metav1.Condition {
	progressing := !rs.hasWorkload || rs.updated < rs.desired || rs.total != rs.desired
	status, reason := metav1.ConditionFalse, ConditionReasonProgressingComplete
	msg := fmt.Sprintf("All %d replicas are updated", rs.desired)
	if progressing {
		status, reason = metav1.ConditionTrue, ConditionReasonProgressing
		msg = msgWaitingForStatefulSet
		if rs.hasWorkload {
			msg = fmt.Sprintf("Rollout in progress: %d/%d replicas updated", rs.updated, rs.desired)
		}
	}
	return metav1.Condition{
		Type: ConditionTypeProgressing, Status: status, Reason: reason,
		Message: msg, LastTransitionTime: rs.now, ObservedGeneration: rs.gen,
	}
}

// degradedCondition checks the reasons in the order of their rank. A name conflict ranks
// first: it alone fails the pass, and it can be the cause of a missing Secret or missing
// replicas. A missing ServiceMonitor causes none of the others, so it ranks last and hides
// none of them.
func (rs replicaState) degradedCondition(findings reconcileFindings) metav1.Condition {
	var status metav1.ConditionStatus
	var reason, msg string
	switch {
	case len(findings.conflicts) > 0:
		objects := make([]string, 0, len(findings.conflicts))
		for _, c := range findings.conflicts {
			objects = append(objects, c.kind+" "+c.name)
		}
		status = metav1.ConditionTrue
		reason = ConditionReasonAlreadyExists
		msg = fmt.Sprintf("Objects this Memcached needs exist but are not controlled by it: %s; delete or rename them", strings.Join(objects, ", "))
	case findings.certManagerMissing:
		status = metav1.ConditionTrue
		reason = ConditionReasonCertManagerNotAvailable
		msg = msgCertManagerNotAvailable
	case len(findings.missingSecrets) > 0:
		status = metav1.ConditionTrue
		reason = ConditionReasonSecretNotFound
		msg = fmt.Sprintf("Referenced Secrets not found: %s", strings.Join(findings.missingSecrets, ", "))
	case rs.desired > 0 && rs.ready < rs.desired:
		status = metav1.ConditionTrue
		reason = ConditionReasonDegraded
		msg = msgWaitingForStatefulSet
		if rs.hasWorkload {
			msg = fmt.Sprintf("Only %d/%d replicas are ready", rs.ready, rs.desired)
		}
	case findings.serviceMonitorMissing:
		status = metav1.ConditionTrue
		reason = ConditionReasonServiceMonitorNotAvailable
		msg = msgServiceMonitorNotAvailable
	default:
		status = metav1.ConditionFalse
		reason = ConditionReasonNotDegraded
		msg = fmt.Sprintf("All %d desired replicas are ready", rs.desired)
	}
	return metav1.Condition{
		Type: ConditionTypeDegraded, Status: status, Reason: reason,
		Message: msg, LastTransitionTime: rs.now, ObservedGeneration: rs.gen,
	}
}

// readyCondition follows the replica counts. blockedBy, when set, is the kind of an object
// in conflict that keeps the instance from being ready although all replicas are.
func (rs replicaState) readyCondition(blockedBy string) metav1.Condition {
	ready := rs.desired > 0 && rs.ready == rs.desired
	status, reason := metav1.ConditionFalse, ConditionReasonNotReady
	var msg string
	if ready && blockedBy != "" {
		msg = blockedBy + " is not controlled by this Memcached"
	} else if ready {
		status, reason = metav1.ConditionTrue, ConditionReasonReady
		msg = fmt.Sprintf("All %d replicas are ready", rs.desired)
	} else if rs.desired == 0 {
		msg = "Instance has zero desired replicas"
	} else if !rs.hasWorkload {
		msg = msgWaitingForStatefulSet
	} else {
		msg = fmt.Sprintf("%d/%d replicas are ready", rs.ready, rs.desired)
	}
	return metav1.Condition{
		Type: ConditionTypeReady, Status: status, Reason: reason,
		Message: msg, LastTransitionTime: rs.now, ObservedGeneration: rs.gen,
	}
}

// computeConditions derives status conditions from the Memcached spec, the current StatefulSet status,
// and what the resource steps found.
// If sts is nil (StatefulSet not yet created, or not controlled by mc), it reports
// unavailable/progressing/degraded.
// degradedCondition and readyCondition say how findings change the result.
// When hpaActive is true, the desired replica count is sourced from the StatefulSet status (HPA-managed)
// rather than from mc.Spec.Replicas.
func computeConditions(mc *memcachedv1beta1.Memcached, sts *appsv1.StatefulSet, hpaActive bool, findings reconcileFindings) []metav1.Condition {
	rs := newReplicaState(mc, sts, hpaActive)
	return []metav1.Condition{
		rs.availableCondition(),
		rs.progressingCondition(),
		rs.degradedCondition(findings),
		rs.readyCondition(findings.readyBlocker()),
	}
}

// buildServerList returns one "host:port" entry per pod of the StatefulSet named workloadName,
// ordered by pod index: "<workloadName>-<i>.<serviceName>.<namespace>.svc:11211" for i from 0 to
// replicas-1. It returns nil when replicas is zero or negative.
func buildServerList(workloadName, serviceName, namespace string, replicas int32) []string {
	if replicas <= 0 {
		return nil
	}
	servers := make([]string, 0, replicas)
	for i := range replicas {
		servers = append(servers, fmt.Sprintf("%s-%d.%s.%s.svc:%d", workloadName, i, serviceName, namespace, PortMemcached))
	}
	return servers
}

// reconcileStatus fetches the StatefulSet, computes conditions, and updates the Memcached status.
// findings is what the resource steps of this pass found. A StatefulSet that mc does not control
// counts as missing, so a foreign workload never fills the status.
// A 409 Conflict on the status write drops the computed status and returns
// RequeueAfter: statusConflictRequeueAfter without an error. Any other failure returns a wrapped error
// with a zero result.
func (r *MemcachedReconciler) reconcileStatus(ctx context.Context, mc *memcachedv1beta1.Memcached, findings reconcileFindings) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// Fetch the current StatefulSet.
	sts := &appsv1.StatefulSet{}
	err := r.Get(ctx, types.NamespacedName{Name: statefulSetName(mc.Name), Namespace: mc.Namespace}, sts)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("fetching StatefulSet for status: %w", err)
	}
	if err != nil || !metav1.IsControlledBy(sts, mc) {
		sts = nil
	}

	// Compute new conditions.
	newConditions := computeConditions(mc, sts, mc.IsAutoscalingEnabled(), findings)
	for _, c := range newConditions {
		meta.SetStatusCondition(&mc.Status.Conditions, c)
	}

	// Publish one entry per pod. The list follows the StatefulSet's replica count, which the HPA
	// may change, and does not depend on pod readiness. The names resolve through the Service, so
	// there is no list when this pass found that mc does not control it. A Certificate conflict
	// skips the Service step, so a Service conflict behind it does not show here yet.
	if sts != nil && !findings.conflictsWith(serviceKind) {
		replicas := memcachedv1beta1.DefaultReplicas
		if sts.Spec.Replicas != nil {
			replicas = *sts.Spec.Replicas
		}
		mc.Status.ServerList = buildServerList(sts.Name, mc.Name, mc.Namespace, replicas)
	} else {
		mc.Status.ServerList = nil
	}

	// Set readyReplicas.
	if sts != nil {
		mc.Status.ReadyReplicas = sts.Status.ReadyReplicas
	} else {
		mc.Status.ReadyReplicas = 0
	}

	// Set observedGeneration.
	mc.Status.ObservedGeneration = mc.Generation

	logger.Info("Updating Memcached status",
		"readyReplicas", mc.Status.ReadyReplicas,
		"observedGeneration", mc.Status.ObservedGeneration,
		"serverList", mc.Status.ServerList)

	if err := r.Status().Update(ctx, mc); err != nil {
		if apierrors.IsConflict(err) {
			logger.Info("Status update conflict, requeueing", "requeueAfter", statusConflictRequeueAfter.String())
			return ctrl.Result{RequeueAfter: statusConflictRequeueAfter}, nil
		}
		return ctrl.Result{}, fmt.Errorf("updating Memcached status: %w", err)
	}

	return ctrl.Result{}, nil
}
