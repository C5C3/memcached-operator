# Status Conditions and ObservedGeneration

Reference documentation for the status reconciliation logic that updates
conditions, `readyReplicas`, `serverList`, and `observedGeneration` on the
Memcached CR after every reconciliation cycle whose resource steps succeed or
end in a [name conflict](#name-conflicts).

**Source**: `internal/controller/status.go`, `internal/controller/memcached_controller.go`

## Overview

After reconciling the StatefulSet, the Service, and the optional resources, the
reconciler updates the Memcached CR's status subresource with four pieces of
information:

1. **`observedGeneration`**: the CR's `metadata.generation` at the time of
   reconciliation, so operators can detect stale status.
2. **`readyReplicas`**: the number of ready pods from the owned StatefulSet,
   surfaced at the CR level for convenience.
3. **`serverList`**: one `host:port` entry per pod, built from the
   StatefulSet's `spec.replicas` (see [serverList](#serverlist)).
4. **Conditions**: four standard conditions (`Available`, `Progressing`,
   `Degraded`, `Ready`) derived from the StatefulSet's status and from what the
   resource steps found.

The status reads the StatefulSet named `statefulSetName(<cr-name>)`, which is
the CR name unless the CR name has more than 52 characters (see
[StatefulSet Reconciliation](deployment-reconciliation.md#statefulset-name)).
A StatefulSet of that name that the CR does not control counts as missing, so a
foreign workload never fills the status.

Status is always updated via the status subresource (`r.Status().Update`) to
avoid conflicts with spec writes.

---

## ObservedGeneration

`status.observedGeneration` is set to `metadata.generation` on every status
write. This follows the Kubernetes convention for detecting whether the
controller has processed the latest spec.

| Scenario                                    | Meaning                                                 |
|---------------------------------------------|---------------------------------------------------------|
| `observedGeneration == metadata.generation` | Controller has acted on the latest spec                 |
| `observedGeneration < metadata.generation`  | Controller has not yet processed the latest spec change |

During a name conflict the two are equal although part of the spec is not
applied; `Degraded` with reason `AlreadyExists` says so.

The field is updated unconditionally on every reconcile — not just when the spec
changes — so it always reflects the most recent reconciliation pass.

---

## ReadyReplicas

`status.readyReplicas` mirrors the owned StatefulSet's `status.readyReplicas`.

| StatefulSet State                    | `readyReplicas` Value      |
|--------------------------------------|----------------------------|
| StatefulSet exists                   | `sts.Status.ReadyReplicas` |
| StatefulSet not found                | `0`                        |
| StatefulSet not controlled by the CR | `0`                        |

This field is also exposed as the `Ready` printer column via the
`+kubebuilder:printcolumn` marker on the Memcached type, so `kubectl get memcached`
displays it directly.

---

## serverList

`status.serverList` holds one `host:port` entry per pod of the StatefulSet,
ordered by pod index `i` from 0:

```text
<statefulset>-<i>.<cr-name>.<namespace>.svc:11211
```

`<statefulset>-<i>` is the pod name and `<cr-name>` is the headless Service
that governs the StatefulSet, so each entry is the pod's stable DNS name (see
[Per-Pod DNS Names](headless-service-reconciliation.md#per-pod-dns-names)). The
port is `PortMemcached` (11211), also when TLS is enabled.

`buildServerList` in `internal/controller/status.go` builds the list:

```go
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
```

`reconcileStatus` calls it with the StatefulSet's name, the CR name, the CR
namespace, and the StatefulSet's `spec.replicas`:

| StatefulSet State                    | `serverList` Value                                                                          |
|--------------------------------------|---------------------------------------------------------------------------------------------|
| StatefulSet not found                | `nil` (field absent)                                                                        |
| StatefulSet not controlled by the CR | `nil` (field absent)                                                                        |
| `spec.replicas: 0`                   | `nil` (field absent)                                                                        |
| `spec.replicas` nil                  | One entry, `<statefulset>-0.<cr-name>.<namespace>.svc:11211` (Kubernetes defaults nil to 1) |
| `spec.replicas: N`                   | N entries, for `i` from 0 to N-1                                                            |

The list is also `nil` when the pass finds the headless Service in conflict (see
[Name Conflicts](#name-conflicts)), because the operator then cannot vouch that
the per-pod names resolve.

The list follows the StatefulSet's `spec.replicas`, never pod readiness. Apart
from a name conflict, it changes only when the replica count changes, including
a change the HPA makes, and stays the same while pods restart or a rolling
update replaces them. A client library that hashes keys over the list therefore
keeps each key on the same server while pods come and go. An entry for a pod that is not ready yet
stays in the list; its DNS name resolves once the pod is ready.

For a CR named `my-cache` in namespace `default` with `replicas: 3`:

```yaml
status:
  serverList:
    - my-cache-0.my-cache.default.svc:11211
    - my-cache-1.my-cache.default.svc:11211
    - my-cache-2.my-cache.default.svc:11211
```

For a CR name longer than 52 characters, the host starts with the shortened
StatefulSet name, `statefulSetName(<cr-name>)`, while the Service part keeps the
full CR name.

---

## Name Conflicts

A name conflict is an existing object that carries the name of an object the CR
needs, while the CR is not its controller. The operator leaves such an object
alone (see [Ownership Check](idempotent-create-or-update.md#ownership-check)) and
reports it here.

`reconcileResources` records each conflict in `findings.conflicts` instead of
returning it. The kind decides what runs next:

| Kind in conflict                                                                     | Remaining resource steps                                                                                 |
|--------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------|
| Certificate, StatefulSet                                                             | Skipped: the StatefulSet mounts the Certificate's Secret, and an HPA would scale the foreign StatefulSet |
| HorizontalPodAutoscaler, Service, PodDisruptionBudget, ServiceMonitor, NetworkPolicy | Run: none of them builds on another, so one pass reports every conflict among these kinds                |

The status then reports the conflict:

| Field         | Effect                                                                                                  |
|---------------|---------------------------------------------------------------------------------------------------------|
| `Degraded`    | `True` with reason `AlreadyExists`, ahead of every other reason; the message names each object          |
| `Ready`       | `False` while the Certificate or the Service is in conflict; other kinds leave it to the replica counts |
| `Available`   | Follows the replica counts                                                                              |
| `Progressing` | Follows the replica counts                                                                              |
| `serverList`  | `nil` while the StatefulSet is in conflict or the pass finds the Service in conflict                    |

A Certificate conflict skips the StatefulSet, so pods that are ready can run an
older spec. A Service conflict leaves the per-pod names in `serverList` without
the Service that resolves them. A StatefulSet in conflict counts as missing, so
the instance reports no ready replicas even if the pods of that StatefulSet run. A
conflict on the HorizontalPodAutoscaler, PodDisruptionBudget, ServiceMonitor, or
NetworkPolicy does not mark a running cache as down.

A Certificate conflict also skips the Service step. A Service conflict behind it
reaches `Degraded` and `serverList` only after the Certificate conflict is
resolved.

After the status write, `Reconcile` returns the conflicts as one error, with one
line `<Kind> <namespace>/<name> exists but is not controlled by Memcached <name>`
for each. The pass counts as `result="error"` in
`memcached_operator_reconcile_total`, and controller-runtime retries it with
backoff, at most 1000 s (about 17 minutes) apart. Deleting an object that names no
Memcached as controller triggers no reconcile; the retry finds the name free. Any
change to the CR, such as an annotation, starts a pass at once.

---

## Conditions

Four conditions are computed on every reconciliation and applied using
`apimachinery/pkg/api/meta.SetStatusCondition`, which correctly handles
`lastTransitionTime` — the timestamp only changes when the condition's `Status`
value changes.

Each condition includes `ObservedGeneration` matching the CR's
`metadata.generation` at the time of computation (set in `computeConditions`).

### Available

Indicates whether the Memcached instance has minimum availability.

| Status  | Reason        | When                                                         |
|---------|---------------|--------------------------------------------------------------|
| `True`  | `Available`   | StatefulSet has `readyReplicas >= 1`                         |
| `False` | `Unavailable` | StatefulSet has `readyReplicas == 0`, also when desired is 0 |
| `False` | `Unavailable` | StatefulSet does not exist, or the CR does not control it    |

**Message format**: `"<ready>/<desired> replicas are ready"`

### Progressing

Indicates whether a rollout or scaling operation is in progress.

| Status  | Reason                | When                                                            |
|---------|-----------------------|-----------------------------------------------------------------|
| `True`  | `Progressing`         | StatefulSet does not exist, or the CR does not control it       |
| `True`  | `Progressing`         | `updatedReplicas < desired` (rollout in progress)               |
| `True`  | `Progressing`         | `totalReplicas != desired` (scaling in/out)                     |
| `False` | `ProgressingComplete` | `updatedReplicas == desired` **and** `totalReplicas == desired` |

**Message format**:
- When StatefulSet is nil: `"Waiting for StatefulSet to be created"`
- When progressing: `"Rollout in progress: <updated>/<desired> replicas updated"`
- When complete: `"All <desired> replicas are updated"`

### Degraded

Indicates whether the instance has fewer ready replicas than desired, whether
referenced Secrets are missing, whether an object the CR needs exists but is not
controlled by it, or whether the CR needs a cert-manager Certificate or requests
a ServiceMonitor that the operator cannot create.

| Status  | Reason                       | When                                                                                                                                               |
|---------|------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| `True`  | `AlreadyExists`              | An object the CR needs exists, and the CR does not control it (see [Name Conflicts](#name-conflicts)); also when `desired == 0`                    |
| `True`  | `CertManagerNotAvailable`    | `spec.security.tls.issuerRef` is set with TLS enabled, and the operator found no cert-manager at startup                                           |
| `True`  | `SecretNotFound`             | One or more referenced Secrets are missing                                                                                                         |
| `True`  | `Degraded`                   | `readyReplicas < desired` and `desired > 0`                                                                                                        |
| `True`  | `Degraded`                   | StatefulSet does not exist and `desired > 0`                                                                                                       |
| `True`  | `ServiceMonitorNotAvailable` | `spec.monitoring.serviceMonitor` is set with monitoring enabled, and the operator found no ServiceMonitor API at startup; also when `desired == 0` |
| `False` | `NotDegraded`                | None of the above and `readyReplicas == desired`                                                                                                   |
| `False` | `NotDegraded`                | None of the above and `desired == 0` (intentionally scaled to zero)                                                                                |

The reasons are checked in the table's order. `AlreadyExists` comes first: it is
the only reason that fails the pass, and a Certificate or StatefulSet conflict
can be the cause of a missing Secret or of missing replicas.
`CertManagerNotAvailable` takes precedence over `SecretNotFound`: without
cert-manager the Secret `<name>-tls` is usually missing as well, and
`CertManagerNotAvailable` names the cause. `SecretNotFound` takes precedence over replica-based degraded
status. When any referenced Secret
(SASL credentials, or the TLS certificate Secret that `TLSSecretName` names)
is missing, the Degraded condition is set to `SecretNotFound` regardless of
replica counts. With `issuerRef`, that includes the time between the creation
of the Certificate and cert-manager issuing its Secret; the Certificate's own
status and events say why issuance is pending, and the operator does not copy
them. `ServiceMonitorNotAvailable` ranks last: a missing ServiceMonitor causes
none of the other problems and must not hide them. It does not affect `Ready`.

**Message format**:
- When objects are in conflict: `"Objects this Memcached needs exist but are not controlled by it: <Kind> <name>, <Kind> <name>; delete or rename them"`, in reconcile order, so an unchanged conflict causes no status change
- When cert-manager is missing: `"spec.security.tls.issuerRef is set, but the cert-manager.io/v1 Certificate API was not found when the operator started; install cert-manager and restart the operator"` (the constant `msgCertManagerNotAvailable`)
- When the ServiceMonitor API is missing: `"spec.monitoring.serviceMonitor is set, but the monitoring.coreos.com/v1 ServiceMonitor API was not found when the operator started; install the Prometheus Operator CRDs and restart the operator"` (the constant `msgServiceMonitorNotAvailable`)
- When Secrets missing: `"Referenced Secrets not found: <name1>, <name2>"`
- When StatefulSet is nil: `"Waiting for StatefulSet to be created"`
- When degraded: `"Only <ready>/<desired> replicas are ready"`
- When not degraded: `"All <desired> desired replicas are ready"`

The `"Waiting for StatefulSet to be created"` text is the constant
`msgWaitingForStatefulSet`, shared by the Progressing, Degraded, and Ready
conditions.

### Ready

Indicates whether every desired replica is ready and neither the Certificate nor
the Service is in conflict.

| Status  | Reason              | When                                                                                                |
|---------|---------------------|-----------------------------------------------------------------------------------------------------|
| `True`  | `MemcachedReady`    | `desired > 0` **and** `readyReplicas == desired`, without a Certificate or Service conflict         |
| `False` | `MemcachedNotReady` | A Certificate or Service that the CR needs is not controlled by it, whatever the replica counts are |
| `False` | `MemcachedNotReady` | `desired == 0`                                                                                      |
| `False` | `MemcachedNotReady` | StatefulSet does not exist, or the CR does not control it                                           |
| `False` | `MemcachedNotReady` | `readyReplicas < desired`                                                                           |

**Message format**:
- When ready: `"All <desired> replicas are ready"`
- When all replicas are ready but a conflict blocks `Ready`: `"Certificate is not controlled by this Memcached"` or `"Service is not controlled by this Memcached"`; with fewer ready replicas the messages below stay
- When desired is 0: `"Instance has zero desired replicas"`
- When StatefulSet is nil: `"Waiting for StatefulSet to be created"`
- Otherwise: `"<ready>/<desired> replicas are ready"`

`Ready` does not affect `serverList`: the list depends on the StatefulSet and on
the Service, not on `Ready`.

---

## Edge Cases

### Scaled to Zero

When `spec.replicas` is `0`, the cluster is intentionally empty:

| Condition   | Status  | Reason                | Rationale                 |
|-------------|---------|-----------------------|---------------------------|
| Available   | `False` | `Unavailable`         | No replica serves traffic |
| Progressing | `False` | `ProgressingComplete` | Nothing to progress       |
| Degraded    | `False` | `NotDegraded`         | Desired state is met      |
| Ready       | `False` | `MemcachedNotReady`   | No replica to be ready    |

`Degraded` is still `True` when one of the reasons that do not depend on replicas
applies: `AlreadyExists`, `CertManagerNotAvailable`, `SecretNotFound`, or
`ServiceMonitorNotAvailable`.

`serverList` is absent, because the StatefulSet has `spec.replicas: 0`.

### Nil StatefulSet

If the StatefulSet does not exist when status is computed (a Certificate conflict
that skips it, or a race condition), or if the CR does not control it:

| Condition   | Status  | Reason              | Rationale                                                                        |
|-------------|---------|---------------------|----------------------------------------------------------------------------------|
| Available   | `False` | `Unavailable`       | No replicas serving traffic                                                      |
| Progressing | `True`  | `Progressing`       | Creation is an in-progress operation                                             |
| Degraded    | `True`  | `Degraded`          | 0 ready replicas with desired > 0 (default 1); `AlreadyExists` during a conflict |
| Ready       | `False` | `MemcachedNotReady` | 0 ready replicas with desired > 0 (default 1)                                    |

`readyReplicas` is `0` and `serverList` is absent.

---

## Condition Constants

Defined in `internal/controller/status.go`:

### Type Constants

| Constant                   | Value           |
|----------------------------|-----------------|
| `ConditionTypeAvailable`   | `"Available"`   |
| `ConditionTypeProgressing` | `"Progressing"` |
| `ConditionTypeDegraded`    | `"Degraded"`    |
| `ConditionTypeReady`       | `"Ready"`       |

### Reason Constants

| Constant                                    | Value                          |
|---------------------------------------------|--------------------------------|
| `ConditionReasonAvailable`                  | `"Available"`                  |
| `ConditionReasonUnavailable`                | `"Unavailable"`                |
| `ConditionReasonProgressing`                | `"Progressing"`                |
| `ConditionReasonProgressingComplete`        | `"ProgressingComplete"`        |
| `ConditionReasonDegraded`                   | `"Degraded"`                   |
| `ConditionReasonNotDegraded`                | `"NotDegraded"`                |
| `ConditionReasonSecretNotFound`             | `"SecretNotFound"`             |
| `ConditionReasonCertManagerNotAvailable`    | `"CertManagerNotAvailable"`    |
| `ConditionReasonServiceMonitorNotAvailable` | `"ServiceMonitorNotAvailable"` |
| `ConditionReasonAlreadyExists`              | `"AlreadyExists"`              |
| `ConditionReasonReady`                      | `"MemcachedReady"`             |
| `ConditionReasonNotReady`                   | `"MemcachedNotReady"`          |

---

## Reconciliation Method

`reconcileStatus` on `MemcachedReconciler` performs the status update. Its
`findings` parameter holds what the resource steps of the same pass found:

| `reconcileFindings` Field | Set From                  | Meaning                                                            |
|---------------------------|---------------------------|--------------------------------------------------------------------|
| `missingSecrets`          | `reconcileStatefulSet`    | Names of referenced Secrets that do not exist                      |
| `certManagerMissing`      | `reconcileCertificate`    | The CR needs a cert-manager Certificate the operator cannot create |
| `serviceMonitorMissing`   | `reconcileServiceMonitor` | The CR requests a ServiceMonitor the operator cannot create        |
| `conflicts`               | Every resource step       | Objects the CR needs but does not control, in reconcile order      |

```go
func (r *MemcachedReconciler) reconcileStatus(ctx context.Context, mc *memcachedv1beta1.Memcached, findings reconcileFindings) (ctrl.Result, error) {
    // 1. Fetch the StatefulSet named statefulSetName(mc.Name) (nil if not found or not controlled by mc)
    // 2. Compute conditions from StatefulSet status and findings
    // 3. Apply conditions via meta.SetStatusCondition
    // 4. Set serverList via buildServerList from the StatefulSet's spec.replicas (nil without a StatefulSet or during a Service conflict)
    // 5. Set readyReplicas from StatefulSet (0 if nil)
    // 6. Set observedGeneration from mc.Generation
    // 7. Update via r.Status().Update(ctx, mc); a 409 Conflict requeues after 1s without an error
}
```

### Error Handling

| Error Scenario                         | Behavior                                                                                                                 |
|----------------------------------------|--------------------------------------------------------------------------------------------------------------------------|
| StatefulSet fetch fails (not NotFound) | `fetching StatefulSet for status: %w`, returned without an update                                                        |
| Status update conflict                 | Computed status dropped, Info line `Status update conflict, requeueing`, `ctrl.Result{RequeueAfter: 1s}` and a nil error |
| Status update fails (not 409)          | `updating Memcached status: %w` returned, controller-runtime requeues with backoff                                       |

When a name conflict and a status update conflict meet in one pass, `Reconcile`
returns the error of the name conflict, and the write that caused the 409
enqueues the next pass through the watch.

Status update errors do not affect resource reconciliation. The StatefulSet and
Service are reconciled before status, so they converge independently.

`computeConditions` passes the findings on to the `Degraded` and `Ready`
conditions:

```go
func computeConditions(mc *memcachedv1beta1.Memcached, sts *appsv1.StatefulSet, hpaActive bool, findings reconcileFindings) []metav1.Condition

func (rs replicaState) degradedCondition(findings reconcileFindings) metav1.Condition

func (rs replicaState) readyCondition(blockedBy string) metav1.Condition
```

`reconcileStatus` passes `mc.IsAutoscalingEnabled()` as `hpaActive`. `blockedBy`
is `findings.readyBlocker()`: `Certificate` or `Service` when that object is in
conflict, otherwise empty.

---

## Reconcile Integration

The `Reconcile` method runs the resource steps through `reconcileResources`, then
calls `reconcileStatus`:

```go
func (r *MemcachedReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    // 1. Fetch Memcached CR
    // 2. findings, err := reconcileResources(ctx, mc)            ← any error but a name conflict ends the pass here
    // 3. result, err := reconcileStatus(ctx, mc, findings)       ← status update
    // 4. return findings.conflictError() when it is not nil      ← a name conflict fails the pass after the status write
}

func (r *MemcachedReconciler) reconcileResources(ctx context.Context, mc *memcachedv1beta1.Memcached) (reconcileFindings, error) {
    // 1. findings.certManagerMissing, err = reconcileCertificate       ← a conflict skips the steps below
    // 2. findings.missingSecrets, err = reconcileStatefulSet           ← a conflict skips the steps below
    // 3. reconcileHPA, reconcileService, reconcilePDB                  ← a conflict is recorded, the next step runs
    // 4. findings.serviceMonitorMissing, err = reconcileServiceMonitor ← as in step 3
    // 5. reconcileNetworkPolicy                                        ← as in step 3
}
```

Each step's error goes through `findings.recordConflict`, which stores a name
conflict and returns `nil` for it, and returns any other error unchanged. Such an
error ends the pass at once, without a status write.

This ordering ensures:
- Resources converge even if status update fails on a subsequent requeue.
- Status reflects the state after the latest resource reconciliation, including a name conflict that stopped it.
- A status update that fails with a 409 Conflict requeues the pass after 1 s without an error unless the pass also found a name conflict, and the next pass recomputes the status from a fresh read. Any other failed status update returns an error, and controller-runtime requeues with backoff.

---

## Reconciliation Flow

```text
  Memcached CR created/updated
            │
            ▼
  ┌─────────────────────────────┐
  │  Reconcile                  │
  │  1. Fetch Memcached CR      │
  │  2. reconcileResources      │
  │     ├─ reconcileCertificate │
  │     ├─ reconcileStatefulSet │
  │     └─ reconcileHPA,        │
  │        reconcileService, ...│
  └────────────┬────────────────┘
               │ findings
               │ (any error but a name
               │  conflict ends the pass)
               ▼
  ┌─────────────────────────────┐
  │  reconcileStatus            │
  │                             │
  │  1. Fetch StatefulSet       │
  │     ├─ Controlled by the CR │
  │     │  → use status         │
  │     └─ NotFound or not      │
  │        controlled → nil     │
  │                             │
  │  2. computeConditions       │
  │     (with findings)         │
  │     ├─ Available            │
  │     ├─ Progressing          │
  │     ├─ Degraded /           │
  │     │  AlreadyExists /      │
  │     │  CertManagerNot-      │
  │     │  Available /          │
  │     │  SecretNotFound /     │
  │     │  ServiceMonitorNot-   │
  │     │  Available            │
  │     └─ Ready                │
  │                             │
  │  3. meta.SetStatusCondition │
  │     (preserves transition   │
  │      timestamps)            │
  │                             │
  │  4. Set serverList          │
  │     (buildServerList from   │
  │      spec.replicas; nil in  │
  │      a Service conflict)    │
  │  5. Set readyReplicas       │
  │  6. Set observedGeneration  │
  │  7. r.Status().Update()     │
  │     ├─ 409 → requeue        │
  │     │  after 1s             │
  │     └─ other error → return │
  └────────────┬────────────────┘
               │
               ▼
  ┌─────────────────────────────┐
  │  Reconcile                  │
  │  3. Return the name         │
  │     conflicts as an error,  │
  │     if there are any        │
  └─────────────────────────────┘
```

---

## Status Example

A Memcached CR with 3 replicas where 2 are ready:

```yaml
apiVersion: memcached.c5c3.io/v1alpha1
kind: Memcached
metadata:
  name: my-cache
  namespace: default
  generation: 2
spec:
  replicas: 3
status:
  observedGeneration: 2
  readyReplicas: 2
  serverList:
    - my-cache-0.my-cache.default.svc:11211
    - my-cache-1.my-cache.default.svc:11211
    - my-cache-2.my-cache.default.svc:11211
  conditions:
    - type: Available
      status: "True"
      reason: Available
      message: "2/3 replicas are ready"
      lastTransitionTime: "2024-01-15T10:30:00Z"
      observedGeneration: 2
    - type: Progressing
      status: "True"
      reason: Progressing
      message: "Rollout in progress: 3/3 replicas updated"
      lastTransitionTime: "2024-01-15T10:29:00Z"
      observedGeneration: 2
    - type: Degraded
      status: "True"
      reason: Degraded
      message: "Only 2/3 replicas are ready"
      lastTransitionTime: "2024-01-15T10:29:00Z"
      observedGeneration: 2
    - type: Ready
      status: "False"
      reason: MemcachedNotReady
      message: "2/3 replicas are ready"
      lastTransitionTime: "2024-01-15T10:29:00Z"
      observedGeneration: 2
```

`serverList` already holds all three entries, although only two pods are ready.

### Fully Ready State

```yaml
status:
  observedGeneration: 2
  readyReplicas: 3
  serverList:
    - my-cache-0.my-cache.default.svc:11211
    - my-cache-1.my-cache.default.svc:11211
    - my-cache-2.my-cache.default.svc:11211
  conditions:
    - type: Available
      status: "True"
      reason: Available
      message: "3/3 replicas are ready"
    - type: Progressing
      status: "False"
      reason: ProgressingComplete
      message: "All 3 replicas are updated"
    - type: Degraded
      status: "False"
      reason: NotDegraded
      message: "All 3 desired replicas are ready"
    - type: Ready
      status: "True"
      reason: MemcachedReady
      message: "All 3 replicas are ready"
```
