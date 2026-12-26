// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
	"github.com/c5c3/memcached-operator/internal/metrics"
)

// MemcachedReconciler reconciles a Memcached object.
type MemcachedReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder
	// APIReader reads from the API server without going through the cache. It serves
	// the reads whose objects the cache does not hold in full, such as Secret payloads.
	// SetupWithManager sets it from the manager when it is nil.
	APIReader client.Reader
	// CertManagerAvailable reports whether the cert-manager Certificate API was found.
	// SetupWithManager sets it at startup. Without it, a CR with
	// spec.security.tls.issuerRef gets no Certificate and reports Degraded.
	CertManagerAvailable bool
	// ServiceMonitorAvailable reports whether the Prometheus Operator ServiceMonitor API
	// was found. SetupWithManager sets it at startup. Without it, a CR with
	// spec.monitoring.serviceMonitor gets no ServiceMonitor and reports Degraded.
	ServiceMonitorAvailable bool
}

// liveReader returns the reader for reads that must not go through the cache.
func (r *MemcachedReconciler) liveReader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// +kubebuilder:rbac:groups=memcached.c5c3.io,resources=memcacheds,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=memcached.c5c3.io,resources=memcacheds/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=memcached.c5c3.io,resources=memcacheds/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=monitoring.coreos.com,resources=servicemonitors,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=cert-manager.io,resources=certificates,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile handles a reconciliation request for a Memcached resource.
func (r *MemcachedReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	memcached := &memcachedv1beta1.Memcached{}
	if err := r.Get(ctx, req.NamespacedName, memcached); err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("Memcached resource not found; ignoring since it must have been deleted")
			metrics.ResetInstanceMetrics(req.Name, req.Namespace)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Memcached resource")
		return ctrl.Result{}, err
	}

	logger.Info("Reconciling Memcached", "name", memcached.Name, "namespace", memcached.Namespace)

	reconcileStart := time.Now()
	var reconcileErr error
	defer func() {
		result := "success"
		if reconcileErr != nil {
			result = "error"
		}
		metrics.RecordReconciliation(memcached.Name, memcached.Namespace, result, time.Since(reconcileStart))
	}()

	// Record instance info gauge with current spec values.
	image := memcachedv1beta1.DefaultImage
	if memcached.Spec.Image != nil {
		image = *memcached.Spec.Image
	}
	desiredReplicas := memcachedv1beta1.DefaultReplicas
	if memcached.Spec.Replicas != nil {
		desiredReplicas = *memcached.Spec.Replicas
	}
	metrics.RecordInstanceInfo(memcached.Name, memcached.Namespace, image, desiredReplicas)

	var findings reconcileFindings
	findings, reconcileErr = r.reconcileResources(ctx, memcached)
	if reconcileErr != nil {
		return ctrl.Result{}, reconcileErr
	}

	var statusResult ctrl.Result
	statusResult, reconcileErr = r.reconcileStatus(ctx, memcached, findings)
	if reconcileErr != nil {
		return ctrl.Result{}, reconcileErr
	}

	metrics.RecordReadyReplicas(memcached.Name, memcached.Namespace, memcached.Status.ReadyReplicas)

	// A name conflict fails the pass only now, so that the status reports it.
	if reconcileErr = findings.conflictError(); reconcileErr != nil {
		return ctrl.Result{}, reconcileErr
	}

	return statusResult, nil
}

// reconcileResources runs the steps that create, update, or delete the owned resources of mc.
// A name conflict, an existing object that mc does not control, is recorded in the findings and
// is not returned as an error. After a Certificate or StatefulSet conflict the remaining steps
// are skipped, because the StatefulSet mounts the Certificate's Secret and the HPA would scale
// the foreign StatefulSet. None of the later steps builds on another, so they all run. Any other
// error ends the method at once.
func (r *MemcachedReconciler) reconcileResources(ctx context.Context, mc *memcachedv1beta1.Memcached) (reconcileFindings, error) {
	var findings reconcileFindings
	var err error

	findings.certManagerMissing, err = r.reconcileCertificate(ctx, mc)
	if err = findings.recordConflict(err); err != nil || len(findings.conflicts) > 0 {
		return findings, err
	}

	findings.missingSecrets, err = r.reconcileStatefulSet(ctx, mc)
	if err = findings.recordConflict(err); err != nil || len(findings.conflicts) > 0 {
		return findings, err
	}

	if err = findings.recordConflict(r.reconcileHPA(ctx, mc)); err != nil {
		return findings, err
	}

	if err = findings.recordConflict(r.reconcileService(ctx, mc)); err != nil {
		return findings, err
	}

	if err = findings.recordConflict(r.reconcilePDB(ctx, mc)); err != nil {
		return findings, err
	}

	findings.serviceMonitorMissing, err = r.reconcileServiceMonitor(ctx, mc)
	if err = findings.recordConflict(err); err != nil {
		return findings, err
	}

	if err = findings.recordConflict(r.reconcileNetworkPolicy(ctx, mc)); err != nil {
		return findings, err
	}

	return findings, nil
}

// reconcileStatefulSet ensures the StatefulSet for the Memcached CR matches the desired state.
// It fetches referenced Secrets, computes a hash for rolling-update annotations, reads the
// restart-trigger annotation from the CR, and passes everything to constructStatefulSet.
// setStatefulSetServerDefaults then adds the values the API server would default, so a
// StatefulSet with nothing to change is reported as unchanged and not updated.
// Once the StatefulSet is reconciled, it deletes the Deployment that earlier operator
// releases ran the pods in. It returns the names of any missing Secrets for use by status
// reconciliation. A Secret read that fails for any reason other than NotFound is returned
// before the StatefulSet is touched, so the stored secret hash stays as it is.
func (r *MemcachedReconciler) reconcileStatefulSet(ctx context.Context, mc *memcachedv1beta1.Memcached) ([]string, error) {
	found, missing, err := fetchReferencedSecrets(ctx, r.liveReader(), mc)
	if err != nil {
		return nil, err
	}
	secretHash := computeSecretHash(found...)
	restartTrigger := mc.Annotations[AnnotationRestartTrigger]

	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      statefulSetName(mc.Name),
			Namespace: mc.Namespace,
		},
	}

	if _, err := r.reconcileResource(ctx, mc, sts, func() error {
		// constructStatefulSet replaces the spec, so this slice keeps the stored containers.
		storedContainers := sts.Spec.Template.Spec.Containers
		constructStatefulSet(mc, sts, secretHash, restartTrigger)
		setStatefulSetServerDefaults(sts, storedContainers)
		return nil
	}, "StatefulSet"); err != nil {
		return missing, err
	}
	return missing, r.deleteLegacyDeployment(ctx, mc)
}

// deleteLegacyDeployment deletes the Deployment named like the Memcached CR when the CR
// controls it. Operator releases before the StatefulSet ran the Memcached pods in that
// Deployment; it is removed once the StatefulSet has been reconciled. A Deployment with
// the same name that the CR does not control is left alone.
func (r *MemcachedReconciler) deleteLegacyDeployment(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	logger := log.FromContext(ctx)

	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: mc.Name, Namespace: mc.Namespace}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("fetching legacy Deployment: %w", err)
	}

	if !metav1.IsControlledBy(dep, mc) {
		logger.V(1).Info("Skipping Deployment not controlled by this Memcached", "name", dep.Name)
		return nil
	}

	if err := r.Delete(ctx, dep, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("deleting legacy Deployment: %w", err)
	}

	logger.Info("Deleted legacy Deployment after migrating to StatefulSet", "name", dep.Name)
	if r.Recorder != nil {
		r.Recorder.Eventf(mc, nil, corev1.EventTypeNormal, "Deleted", "Reconcile", "Deleted legacy Deployment %s", dep.Name)
	}
	return nil
}

// reconcileHPA ensures the HorizontalPodAutoscaler for the Memcached CR matches the desired state.
// When autoscaling is disabled, it deletes any existing HPA owned by the CR.
func (r *MemcachedReconciler) reconcileHPA(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	if !mc.IsAutoscalingEnabled() {
		return r.deleteOwnedResource(ctx, mc, &autoscalingv2.HorizontalPodAutoscaler{
			ObjectMeta: metav1.ObjectMeta{Name: mc.Name, Namespace: mc.Namespace},
		}, "HorizontalPodAutoscaler")
	}

	hpa := &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mc.Name,
			Namespace: mc.Namespace,
		},
	}

	_, err := r.reconcileResource(ctx, mc, hpa, func() error {
		constructHPA(mc, hpa)
		return nil
	}, "HorizontalPodAutoscaler")
	return err
}

// reconcileService ensures the headless Service for the Memcached CR matches the desired state.
// It uses reconcileResource for idempotent create/update with conflict retries.
func (r *MemcachedReconciler) reconcileService(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mc.Name,
			Namespace: mc.Namespace,
		},
	}

	_, err := r.reconcileResource(ctx, mc, svc, func() error {
		constructService(mc, svc)
		return nil
	}, serviceKind)
	return err
}

// reconcilePDB ensures the PodDisruptionBudget for the Memcached CR matches the desired state.
// When PDB is disabled, it deletes any existing PDB owned by the CR.
func (r *MemcachedReconciler) reconcilePDB(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	if !mc.IsPDBEnabled() {
		return r.deleteOwnedResource(ctx, mc, &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: mc.Name, Namespace: mc.Namespace},
		}, "PodDisruptionBudget")
	}

	pdb := &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mc.Name,
			Namespace: mc.Namespace,
		},
	}

	_, err := r.reconcileResource(ctx, mc, pdb, func() error {
		constructPDB(mc, pdb)
		return nil
	}, "PodDisruptionBudget")
	return err
}

// reconcileServiceMonitor ensures the ServiceMonitor for the Memcached CR matches the desired state.
// When monitoring is disabled, it deletes any existing ServiceMonitor owned by the CR.
// When the operator found no ServiceMonitor API at startup, it sends no request for the kind.
// If mc requests a ServiceMonitor then, it records a Warning event and returns
// serviceMonitorMissing true without an error, so the steps after it still run.
func (r *MemcachedReconciler) reconcileServiceMonitor(ctx context.Context, mc *memcachedv1beta1.Memcached) (serviceMonitorMissing bool, err error) {
	if !r.ServiceMonitorAvailable {
		if !mc.IsServiceMonitorEnabled() {
			return false, nil
		}
		if r.Recorder != nil {
			r.Recorder.Eventf(mc, nil, corev1.EventTypeWarning, ConditionReasonServiceMonitorNotAvailable, "Reconcile", msgServiceMonitorNotAvailable)
		}
		return true, nil
	}
	if !mc.IsServiceMonitorEnabled() {
		return false, r.deleteOwnedResource(ctx, mc, &monitoringv1.ServiceMonitor{
			ObjectMeta: metav1.ObjectMeta{Name: mc.Name, Namespace: mc.Namespace},
		}, "ServiceMonitor")
	}

	sm := &monitoringv1.ServiceMonitor{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mc.Name,
			Namespace: mc.Namespace,
		},
	}

	_, err = r.reconcileResource(ctx, mc, sm, func() error {
		constructServiceMonitor(mc, sm)
		return nil
	}, "ServiceMonitor")
	return false, err
}

// reconcileNetworkPolicy ensures the NetworkPolicy for the Memcached CR matches the desired state.
// When NetworkPolicy is disabled, it deletes any existing NetworkPolicy owned by the CR.
func (r *MemcachedReconciler) reconcileNetworkPolicy(ctx context.Context, mc *memcachedv1beta1.Memcached) error {
	if !mc.IsNetworkPolicyEnabled() {
		return r.deleteOwnedResource(ctx, mc, &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: mc.Name, Namespace: mc.Namespace},
		}, "NetworkPolicy")
	}

	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      mc.Name,
			Namespace: mc.Namespace,
		},
	}

	_, err := r.reconcileResource(ctx, mc, np, func() error {
		constructNetworkPolicy(mc, np)
		return nil
	}, "NetworkPolicy")
	return err
}

// SetupWithManager sets up the controller with the Manager. A reconciler built without
// an APIReader gets the manager's API reader, so a manager-run reconciler always reads
// Secrets live. Secrets are watched as metadata only: the watch needs only the name and
// namespace of a changed Secret, and a typed Secret read through the cached client
// would start a second, full Secret informer.
//
// SetupWithManager looks up the cert-manager Certificate API once and sets
// CertManagerAvailable. Only when the API is found does the controller watch
// Certificates, as metadata only; an operator started before cert-manager was installed
// reconciles no Certificate until it restarts. It looks up the ServiceMonitor API the same
// way and sets ServiceMonitorAvailable: without the Prometheus Operator CRDs the controller
// watches and reconciles no ServiceMonitor until the operator restarts.
func (r *MemcachedReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}

	var err error
	if r.CertManagerAvailable, err = certManagerAvailable(mgr.GetRESTMapper()); err != nil {
		return err
	}
	if r.ServiceMonitorAvailable, err = serviceMonitorAvailable(mgr.GetRESTMapper()); err != nil {
		return err
	}
	setupLog := mgr.GetLogger().WithName("memcached")
	if r.CertManagerAvailable {
		setupLog.Info("cert-manager Certificate API found; reconciling spec.security.tls.issuerRef")
	} else {
		setupLog.Info("cert-manager Certificate API not found; spec.security.tls.issuerRef will not be reconciled until the operator restarts")
	}
	if r.ServiceMonitorAvailable {
		setupLog.Info("ServiceMonitor API found; reconciling spec.monitoring.serviceMonitor")
	} else {
		setupLog.Info("ServiceMonitor API not found; spec.monitoring.serviceMonitor will not be reconciled until the operator restarts")
	}

	b := ctrl.NewControllerManagedBy(mgr).
		For(&memcachedv1beta1.Memcached{}).
		Owns(&appsv1.StatefulSet{}).
		Owns(&autoscalingv2.HorizontalPodAutoscaler{}).
		Owns(&corev1.Service{}).
		Owns(&policyv1.PodDisruptionBudget{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(mapSecretToMemcached(mgr.GetClient())), builder.OnlyMetadata)
	if r.CertManagerAvailable {
		cert := &metav1.PartialObjectMetadata{}
		cert.SetGroupVersionKind(certificateGVK)
		b = b.Owns(cert, builder.OnlyMetadata)
	}
	if r.ServiceMonitorAvailable {
		b = b.Owns(&monitoringv1.ServiceMonitor{})
	}
	return b.Named("memcached").Complete(r)
}
