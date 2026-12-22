# Idempotent Create-or-Update Pattern

Reference documentation for the generic `reconcileResource` helper that provides
idempotent create-or-update semantics with conflict retries and event emission
for all managed Kubernetes resources.

**Source**: `internal/controller/reconcile_resource.go`

## Overview

Every managed resource (the StatefulSet, the Service, the HPA, and the optional
resources) is reconciled through a single `reconcileResource` method on
`MemcachedReconciler`.
This method wraps `controllerutil.CreateOrUpdate` with:

- **Ownership check** before every write to an existing object
- **Controller owner reference** set automatically on every resource
- **Conflict retry loop** for HTTP 409 errors (up to 5 attempts)
- **Structured logging** distinguishing Created, Updated, and Unchanged operations
- **Kubernetes event emission** for Created and Updated operations

This ensures consistent, idempotent behavior across all resource types and
eliminates duplicated create-or-update boilerplate.

---

## Function Signature

```go
func (r *MemcachedReconciler) reconcileResource(
    ctx          context.Context,
    mc           *memcachedv1beta1.Memcached,
    obj          client.Object,
    mutate       func() error,
    resourceKind string,
) (controllerutil.OperationResult, error)
```

| Parameter      | Type              | Description                                                                                      |
|----------------|-------------------|--------------------------------------------------------------------------------------------------|
| `ctx`          | `context.Context` | Request context with logger                                                                      |
| `mc`           | `*Memcached`      | The owning Memcached CR (used for the ownership check, the owner reference, and event recording) |
| `obj`          | `client.Object`   | Target resource with Name and Namespace set; populated in-place on success                       |
| `mutate`       | `func() error`    | Sets the desired spec on `obj`; called before every create/update attempt                        |
| `resourceKind` | `string`          | Human-readable kind for logs and errors (e.g. `"StatefulSet"`, `"Service"`)                      |

### Return Values

| Value                                   | Meaning                                                 |
|-----------------------------------------|---------------------------------------------------------|
| `controllerutil.OperationResultCreated` | Resource did not exist and was created                  |
| `controllerutil.OperationResultUpdated` | Resource existed with different spec and was updated    |
| `controllerutil.OperationResultNone`    | Resource existed with matching spec; no API call made   |
| `error`                                 | Non-nil on failure; wrapped with resource kind and name |

---

## Conflict Retry Mechanism

When `controllerutil.CreateOrUpdate` returns an HTTP 409 Conflict error
(typically caused by a stale `resourceVersion` from concurrent modifications),
`reconcileResource` retries the entire CreateOrUpdate operation. On retry,
CreateOrUpdate re-fetches the resource with a fresh `resourceVersion` before
calling the mutate function again.

```go
const maxConflictRetries = 5
```

| Attempt | Action                                                                     |
|---------|----------------------------------------------------------------------------|
| 1       | Call CreateOrUpdate; if 409 Conflict, log and retry                        |
| 2       | Re-enter CreateOrUpdate (re-Get with fresh resourceVersion); if 409, retry |
| ...     | Continue retrying                                                          |
| 5       | Final attempt; if still 409, return conflict error                         |

Non-conflict errors (e.g. 500 Internal Server Error, validation failures) are
returned immediately without retrying.

### Sequence Diagram

```text
Reconciler              CreateOrUpdate         API Server
    │                        │                      │
    ├──── attempt 1 ────────►│                      │
    │                        ├─── Get obj ─────────►│
    │                        │◄── obj (rv=100) ─────┤
    │                        │                      │
    │                        │  mutate() sets spec  │
    │                        │                      │
    │                        ├─── Update (rv=100) ──►│
    │                        │◄── 409 Conflict ─────┤  (rv changed to 101 by
    │◄── conflict error ─────┤                      │   another controller)
    │                        │                      │
    │  log: "Conflict retrying reconciliation",     │
    │       kind=StatefulSet, attempt=1             │
    │                        │                      │
    ├──── attempt 2 ────────►│                      │
    │                        ├─── Get obj ─────────►│
    │                        │◄── obj (rv=101) ─────┤
    │                        │                      │
    │                        │  mutate() sets spec  │
    │                        │                      │
    │                        ├─── Update (rv=101) ──►│
    │                        │◄── 200 OK ───────────┤
    │◄── OperationResultUpdated                     │
    │                        │                      │
    │  log: "Resource reconciled", kind=StatefulSet, operation=updated
    │  event: "Normal Updated Updated StatefulSet my-cache"
```

---

## Ownership Check

`reconcileResource` writes to an existing object only when the Memcached CR
controls it. `metav1.IsControlledBy` decides: it compares the UID in the
object's controller owner reference with the UID of the CR. Labels do not count,
because anyone who may write in the namespace can copy them.

The check is the first step of `mutateWithOwner`, the function that
`reconcileResource` passes to `CreateOrUpdate` in place of the caller's `mutate`:

```go
mutateWithOwner := func() error {
    // Only an object that was read carries a resourceVersion.
    if obj.GetResourceVersion() != "" && !metav1.IsControlledBy(obj, mc) {
        return r.refuseAdoption(mc, obj, resourceKind)
    }
    if err := mutate(); err != nil {
        return err
    }
    return controllerutil.SetControllerReference(mc, obj, r.Scheme)
}
```

It refuses these objects, whatever labels they carry:

- An object without a controller, such as one created by hand or one left behind
  by `kubectl delete memcached <name> --cascade=orphan`.
- An object whose controller has another UID, such as a Memcached of the same
  name that was deleted and created again. Garbage collection removes that
  object, and the retry then creates a new one.
- An object that names the CR as an owner but not as its controller.

A refused object is not modified. `refuseAdoption` emits the event and returns a
`*notControlledError`:

| Output | Text                                                                                                                    |
|--------|-------------------------------------------------------------------------------------------------------------------------|
| Error  | `<Kind> <namespace>/<name> exists but is not controlled by Memcached <cr-name>`                                         |
| Event  | `Warning`, reason `AlreadyExists`, note `<Kind> <name> exists and is not controlled by this Memcached; not adopting it` |

The event names the refused object as its `related` object. The event recorder
merges events that differ only in their note, so without it two refused objects
in one pass would show as one event.

`reconcileResource` returns the error as `reconciling <Kind>: ...`. `Reconcile`
finds the `*notControlledError` in it, reports the object in the `Degraded`
condition, and returns the bare text of the table after the status write (see
[Name Conflicts](status-conditions-observedgeneration.md#name-conflicts)).

### Deleting a Disabled Resource

`deleteOwnedResource` removes the HPA, the PodDisruptionBudget, the
ServiceMonitor, or the NetworkPolicy when its feature is disabled. It applies the
same check:

| Step | Action                                                                                                                                             |
|------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| 1    | Read the object through the cache. NotFound returns `nil`; any other error returns `fetching <Kind>: <err>`                                        |
| 2    | If the CR does not control the object, log `Skipping resource not controlled by this Memcached` at `V(1)` with `kind` and `name`, and return `nil` |
| 3    | Delete the object with the UID that was read as a precondition. NotFound returns `nil`; any other error returns `deleting <Kind>: <err>`           |
| 4    | Log `Resource deleted` with `kind` and `name`                                                                                                      |

An instance with nothing to delete therefore sends no request. A foreign object
next to a disabled feature is no conflict, because the CR needs nothing under
that name: it causes no event and no condition.

The UID precondition covers a stale cache. When someone else has deleted and
re-created the object since the read, the API server answers 409 Conflict
instead of deleting it, and the retry sees the new object.

The cache holds only objects with the managed-by label. An owned object that
lost the label before its feature was disabled is not found and stays until
garbage collection removes it with the CR.

---

## AlreadyExists: Objects the Cache Cannot See

The manager caches owned objects only when they carry
`app.kubernetes.io/managed-by: memcached-operator` (see
[Manager Cache](manager-cache.md)). An object without the label is NotFound in
the cache while it exists on the API server, so `CreateOrUpdate` calls Create and
the API server answers AlreadyExists. The same happens, rarely, when the cache
lags behind an object the operator has just created. Inside the retry loop,
`reconcileResource` then calls `updateLive`:

```go
result, err := controllerutil.CreateOrUpdate(ctx, r.Client, obj, mutateWithOwner)
if apierrors.IsAlreadyExists(err) {
    result, err = r.updateLive(ctx, mc, obj, mutateWithOwner, resourceKind, err)
}
```

`mutateWithOwner` is described under [Ownership Check](#ownership-check). The
success, Conflict, and other-error branches then run on the result of
`updateLive`.

| Step | Action                                                                                                                        |
|------|-------------------------------------------------------------------------------------------------------------------------------|
| 1    | Log `Resource exists but is not in the cache, reading it from the API server` with `kind` and `name`                          |
| 2    | Read the object through `r.liveReader()` into a new, empty object of the same type and with the same group, version, and kind |
| 3    | If the CR does not control the object, return the error of `refuseAdoption` followed by `: <AlreadyExists error>`             |
| 4    | Copy the live object over `obj`, keep a copy, and call `mutateWithOwner`                                                      |
| 5    | Return `OperationResultNone` when nothing changed; otherwise `Update` and return `OperationResultUpdated`                     |

The live read goes into a new object because `obj` still holds the desired
state of the failed create. `updateLive` copies the group, version, and kind of
`obj` to the new object: an `unstructured.Unstructured`, such as the
cert-manager Certificate, carries its kind only in its fields, so a new empty
one has no kind to read. `TestReconcileResource_AlreadyExists_KeepsTheKindOfAnUnstructuredObject`
covers it. The update restores the managed-by label, so the
object re-enters the cache. `Update` errors are returned unwrapped, so a
Conflict reaches the retry loop; before returning one, `updateLive` clears the
`resourceVersion` it copied into `obj`, so the retry's Create is answered with
AlreadyExists again instead of being rejected for setting a `resourceVersion`.

A failed live read, NotFound included, returns
`reading <Kind> <name> from the API server: <err>`. `deleteOwnedResource` does
not take this path: an object the cache cannot see is NotFound for it.

---

## Idempotent Behavior

The mutate function is called on **every** reconciliation of an object the CR
controls or that does not exist yet, but
`controllerutil.CreateOrUpdate` only issues an API Update when the object
has actually changed. This means:

1. **First reconciliation**: Creates the resource (`OperationResultCreated`)
2. **Subsequent reconciliations with same CR spec**: Mutate runs but produces
   identical state, so no API update occurs (`OperationResultNone`)
3. **After CR spec change**: Mutate produces different state, triggering an
   update (`OperationResultUpdated`)
4. **After external drift** (manual edit): Mutate restores the desired state,
   triggering an update (`OperationResultUpdated`). An edit that removes the
   controller owner reference is the exception: the object is then
   [refused](#ownership-check)

This is **level-triggered** reconciliation: the desired state is computed
purely from the current CR spec, not from a sequence of events. Missed,
duplicate, or out-of-order events all converge to the same correct state.

---

## Event Emission

`reconcileResource` emits Kubernetes events on the Memcached CR for create and
update operations via `emitEventForResult`:

| Operation Result | Event Type | Reason  | Message Format          |
|------------------|------------|---------|-------------------------|
| Created          | Normal     | Created | `Created <Kind> <name>` |
| Updated          | Normal     | Updated | `Updated <Kind> <name>` |
| Unchanged        | —          | —       | No event emitted        |

Events are visible via `kubectl describe memcached <name>` and provide an audit
trail of operator actions. A refused object causes the `Warning` event
`AlreadyExists` instead (see [Ownership Check](#ownership-check)).

---

## Logging

| Operation | Log Level | Message                            | Fields                                  |
|-----------|-----------|------------------------------------|-----------------------------------------|
| Created   | Info      | `Resource reconciled`              | `kind`, `name`, `operation=created`     |
| Updated   | Info      | `Resource reconciled`              | `kind`, `name`, `operation=updated`     |
| Unchanged | Info      | `Resource reconciled`              | `kind`, `name`, `operation=unchanged`   |
| Conflict  | Info      | `Conflict retrying reconciliation` | `kind`, `name`, `attempt`, `maxRetries` |

`kind` is the `resourceKind` argument, for example `StatefulSet`.

---

## Owner References

`reconcileResource` automatically sets a controller owner reference on every
managed resource via `controllerutil.SetControllerReference`. This is called
inside the mutate wrapper, after the caller's mutate function, ensuring it
applies to both creates and updates.

| Field                | Value                       |
|----------------------|-----------------------------|
| `apiVersion`         | `memcached.c5c3.io/v1beta1` |
| `kind`               | `Memcached`                 |
| `name`               | `<cr-name>`                 |
| `uid`                | `<cr-uid>`                  |
| `controller`         | `true`                      |
| `blockOwnerDeletion` | `true`                      |

This enables automatic garbage collection when the Memcached CR is deleted. The
reference also decides which existing objects the operator updates and deletes
(see [Ownership Check](#ownership-check)).

---

## Current Usage

`reconcileStatefulSet`, `reconcileHPA`, `reconcileService`, and the reconcile
methods for the optional resources delegate to `reconcileResource`, keeping them
as thin wrappers that construct the initial `ObjectMeta` and pass a mutate
function:

```go
func (r *MemcachedReconciler) reconcileStatefulSet(ctx context.Context, mc *memcachedv1beta1.Memcached) ([]string, error) {
    found, missing := fetchReferencedSecrets(ctx, r.Client, mc)
    secretHash := computeSecretHash(found...)
    restartTrigger := mc.Annotations[AnnotationRestartTrigger]

    sts := &appsv1.StatefulSet{
        ObjectMeta: metav1.ObjectMeta{
            Name:      statefulSetName(mc.Name),
            Namespace: mc.Namespace,
        },
    }

    if _, err := r.reconcileResource(ctx, mc, sts, func() error {
        constructStatefulSet(mc, sts, secretHash, restartTrigger)
        return nil
    }, "StatefulSet"); err != nil {
        return missing, err
    }
    return missing, r.deleteLegacyDeployment(ctx, mc)
}
```

`deleteLegacyDeployment` does not go through `reconcileResource`: it deletes the
Deployment that earlier releases created and emits its own `Deleted` event (see
[Legacy Deployment Migration](deployment-reconciliation.md#legacy-deployment-migration)).

`reconcileCertificate` passes an `unstructured.Unstructured` with the
`cert-manager.io/v1` `Certificate` kind and the resource kind `Certificate`
(see [TLS Encryption](tls-encryption.md#reconcilecertificate)). The manager's
client does not cache unstructured objects, so `CreateOrUpdate` reads the
Certificate from the API server and finds one without the managed-by label as
well. The check in `mutateWithOwner` thus refuses a foreign Certificate with or
without the label, and `updateLive` handles only a create that loses a race with
another create of the same Certificate.
`deleteOwnedCertificate` does not go through `reconcileResource`.

The builder functions (`constructStatefulSet`, `constructService`) are pure
functions of the CR spec and the object they fill. They take the Memcached CR
and the target object, and set all desired fields in-place. They have no side
effects and no hidden state. `constructStatefulSet` reads one field of the
target before it writes: the stored `spec.replicas`, which it keeps while
autoscaling is enabled, so the mutate function does not undo the HPA's scaling
(see [Replica Count](deployment-reconciliation.md#replica-count)).

---

## Adding a New Resource Type

To add a new managed resource (e.g. PodDisruptionBudget), follow these steps:

### 1. Create the builder function

Add a pure builder function in a new file (e.g. `internal/controller/pdb.go`):

```go
func constructPDB(mc *memcachedv1alpha1.Memcached, pdb *policyv1.PodDisruptionBudget) {
    labels := labelsForMemcached(mc.Name)
    pdb.Labels = labels
    pdb.Spec = policyv1.PodDisruptionBudgetSpec{
        MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
        Selector: &metav1.LabelSelector{
            MatchLabels: labels,
        },
    }
}
```

### 2. Create the reconcile wrapper

Add a thin wrapper in `memcached_controller.go`:

```go
func (r *MemcachedReconciler) reconcilePDB(ctx context.Context, mc *memcachedv1alpha1.Memcached) error {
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
```

### 3. Wire into reconcileResources

Add the call in `reconcileResources`, which `Reconcile` runs before the status
update:

```go
if err = findings.recordConflict(r.reconcilePDB(ctx, mc)); err != nil {
    return findings, err
}
```

`recordConflict` keeps a name conflict for the `Degraded` condition and returns
`nil` for it, so the later steps still run. Any other error ends the pass.

### 4. Register the watch

Add `Owns` in `SetupWithManager`:

```go
Owns(&policyv1.PodDisruptionBudget{}).
```

### 5. Add RBAC markers

Add the kubebuilder RBAC marker above `Reconcile`:

```go
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;update;patch;delete
```

### 6. Write tests

Write unit tests for the builder function (table-driven, testing field mapping)
and integration tests verifying idempotent behavior through `reconcilePDB`.

The new resource automatically inherits the ownership check, conflict retries,
owner references, structured logging, and event emission from
`reconcileResource`.

---

## Error Handling Summary

| Error Scenario                                                | Behavior                                                                                          |
|---------------------------------------------------------------|---------------------------------------------------------------------------------------------------|
| Mutate function returns error                                 | Error wrapped with `"reconciling <Kind>: ..."` and returned                                       |
| API server returns 409 Conflict                               | Retry up to 5 times, then return conflict error                                                   |
| API server returns other error                                | Error wrapped and returned immediately (no retry)                                                 |
| Existing object not controlled by the CR                      | `Warning` event `AlreadyExists`, object left alone, error wrapped as `"reconciling <Kind>: ..."`  |
| All retries exhausted                                         | Conflict error returned to controller-runtime for requeue                                         |
| Create returns AlreadyExists, live read fails                 | Error wrapped as `"reconciling <Kind>: reading <Kind> <name> from the API server: ..."`, no retry |
| Create returns AlreadyExists, object not controlled by the CR | As for any existing object not controlled by the CR, with the AlreadyExists error appended        |

`Reconcile` returns all errors to controller-runtime, which applies its standard
exponential backoff requeue strategy. It returns the error for an object the CR
does not control only after the status write (see
[Name Conflicts](status-conditions-observedgeneration.md#name-conflicts)).
