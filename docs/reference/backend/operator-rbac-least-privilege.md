# RBAC Least-Privilege Permissions

Reference documentation for the operator's RBAC (Role-Based Access Control)
configuration, describing every ClusterRole rule, the ClusterRoleBinding, and
the ServiceAccount.

**Source**: `config/rbac/role.yaml`, `config/rbac/role_binding.yaml`, `config/rbac/service_account.yaml`

## Overview

The memcached-operator follows the principle of least privilege: it requests only
the minimum Kubernetes API permissions required for reconciliation. All RBAC
rules are generated from `+kubebuilder:rbac` markers on the `MemcachedReconciler`
in `internal/controller/memcached_controller.go`. No hand-edited rules exist in
`config/rbac/role.yaml`.

The operator uses a single ClusterRole (`manager-role`) bound to a single
ServiceAccount (`controller-manager`) via a ClusterRoleBinding
(`manager-rolebinding`). The ClusterRole contains exactly **13 policy rules**.

The Helm chart ships a hand-written ClusterRole
(`charts/memcached-operator/templates/rbac/clusterrole.yaml`) with the same
13 rules.

In namespace-scoped mode, a Role in each watched namespace grants the same 13 rules in
place of the ClusterRole, and a RoleBinding binds it to the ServiceAccount (see
[Namespace-Scoped RBAC](namespace-scoped-mode.md#namespace-scoped-rbac)).

---

## ClusterRole Rules

The `manager-role` ClusterRole contains the following rules, grouped by purpose.

### Memcached Custom Resource

| API Group           | Resource                | Verbs                                           | Purpose                                                      |
|---------------------|-------------------------|-------------------------------------------------|--------------------------------------------------------------|
| `memcached.c5c3.io` | `memcacheds`            | create, delete, get, list, patch, update, watch | Full CRUD on the primary custom resource                     |
| `memcached.c5c3.io` | `memcacheds/status`     | get, patch, update                              | Update status subresource with conditions and observed state |
| `memcached.c5c3.io` | `memcacheds/finalizers` | update                                          | Set `blockOwnerDeletion` on owned objects                    |

**Rationale**: The reconciler must read, create, update, and delete Memcached CRs.
Status updates require separate subresource permissions.

The operator sets no finalizer. It needs `update` on `memcacheds/finalizers`
because `controllerutil.SetControllerReference` sets `blockOwnerDeletion: true` on
every owned object. On a cluster that enables the admission plugin
[OwnerReferencesPermissionEnforcement](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#ownerreferencespermissionenforcement),
the API server accepts that only from a client that may update the `finalizers`
subresource of the owner. Without the rule, the operator cannot create the
StatefulSet of any Memcached there. The rule adds no reach: `update` on
`memcacheds` already lets the operator change `metadata.finalizers`.

### Owned Resources (Full CRUD)

These are Kubernetes resources the reconciler creates and manages as owned
objects of each Memcached CR. Each requires full CRUD verbs so the reconciler can
create, update, and clean up owned resources without permission errors.

| API Group               | Resource                   | Verbs                                           | Reconciler Method                                                                              |
|-------------------------|----------------------------|-------------------------------------------------|------------------------------------------------------------------------------------------------|
| `apps`                  | `statefulsets`             | create, delete, get, list, patch, update, watch | `reconcileStatefulSet`: manages the Memcached StatefulSet                                      |
| `autoscaling`           | `horizontalpodautoscalers` | create, delete, get, list, patch, update, watch | `reconcileHPA`: manages the HorizontalPodAutoscaler                                            |
| _(core)_                | `services`                 | create, delete, get, list, patch, update, watch | `reconcileService`: manages the headless Service for pod discovery                             |
| `policy`                | `poddisruptionbudgets`     | create, delete, get, list, patch, update, watch | `reconcilePDB`: manages the PodDisruptionBudget for availability                               |
| `networking.k8s.io`     | `networkpolicies`          | create, delete, get, list, patch, update, watch | `reconcileNetworkPolicy`: manages ingress NetworkPolicy                                        |
| `monitoring.coreos.com` | `servicemonitors`          | create, delete, get, list, patch, update, watch | `reconcileServiceMonitor`: manages Prometheus ServiceMonitor                                   |
| `cert-manager.io`       | `certificates`             | create, delete, get, list, patch, update, watch | `reconcileCertificate`: manages the cert-manager Certificate for `spec.security.tls.issuerRef` |

**Rationale**: Each owned resource goes through `controllerutil.CreateOrUpdate`,
which requires get (to check existence), create (for initial creation), and
update/patch (for subsequent reconciliation). Delete is needed for garbage
collection when the owner reference cascade does not apply. List and watch
support the controller's informer-based watch mechanism.

The `certificates` rule is granted whether or not cert-manager is installed.
The operator uses it only when it found the `cert-manager.io/v1` Certificate
API at startup (see
[TLS Encryption](tls-encryption.md#detecting-cert-manager)). Then the
metadata-only Certificate watch needs `list` and `watch`, the create-or-update
of an unstructured Certificate reads it live with `get`, and
`deleteOwnedCertificate` deletes a Certificate the Memcached controls when
`issuerRef` is removed. On a cluster with cert-manager, an operator without
this rule cannot sync its cache and exits, so the role must be applied
together with the operator image.

### Legacy Deployment Cleanup

| API Group | Resource      | Verbs                    | Reconciler Method                                                             |
|-----------|---------------|--------------------------|-------------------------------------------------------------------------------|
| `apps`    | `deployments` | delete, get, list, watch | `deleteLegacyDeployment`: removes the Deployment earlier releases ran pods in |

**Rationale**: Operator releases before the StatefulSet ran the memcached pods in
a Deployment named like the Memcached CR. Once the StatefulSet is reconciled,
the reconciler deletes that Deployment when the CR controls it (see
[Legacy Deployment Migration](deployment-reconciliation.md#legacy-deployment-migration)).
`get` reads the Deployment to check its controller owner reference, and
`delete` removes it. The `Get` goes through the manager's cached client, which
starts a Deployment informer on first use that is restricted to labeled Deployments
(see [Manager Cache](manager-cache.md)); the label-filtered informer still
needs `list` and `watch`. The operator never creates, updates, or patches a
Deployment, so those verbs are not granted.

### Read-Only Resources

| API Group | Resource  | Verbs            | Purpose                                                         |
|-----------|-----------|------------------|-----------------------------------------------------------------|
| _(core)_  | `secrets` | get, list, watch | Mount SASL credentials and TLS certificates into Memcached pods |

**Rationale**: The operator reads Secrets to reference them in volume mounts for
SASL authentication (`spec.security.sasl.secretRef`) and TLS
encryption (`spec.security.tls.certificateSecretRef`, or the Secret
`<name>-tls` that cert-manager writes for `spec.security.tls.issuerRef`).
`list` and `watch` serve the Secret
watch, which is metadata-only, so the cache holds no Secret payload. `get`
serves the live read of each referenced Secret, whose data feeds the secret
hash (see [Manager Cache](manager-cache.md#secrets)). It never creates, updates, or
deletes Secrets — credential management is the cluster administrator's
responsibility. This read-only constraint minimizes the blast radius if the
operator pod is compromised.

### Event Recording

| API Group                 | Resource | Verbs         | Purpose                                        |
|---------------------------|----------|---------------|------------------------------------------------|
| _(core)_, `events.k8s.io` | `events` | create, patch | Record Kubernetes events during reconciliation |

**Rationale**: The reconciler uses the Kubernetes event recorder to emit events
(e.g., resource created, updated, or errored). Event recording requires only
create (for new events) and patch (for updating event counts on repeated
occurrences). No read or delete access is needed.

---

## Least-Privilege Constraints

The ClusterRole enforces the following constraints:

| Constraint                   | Enforcement                                                                              |
|------------------------------|------------------------------------------------------------------------------------------|
| No wildcard verbs (`*`)      | Every rule lists explicit verbs                                                          |
| No wildcard resources (`*`)  | Every rule names specific resources                                                      |
| No wildcard API groups (`*`) | Every rule names specific API groups (or empty string for core)                          |
| Exactly 13 rules             | Prevents unintended permission creep; any new rule requires updating the rule-count test |
| Secrets are read-only        | Only get, list, watch — no create, update, patch, or delete                              |
| No Deployment writes         | Only get, list, watch, delete; no create, update, or patch                               |
| Events are write-only        | Only create, patch — no get, list, watch, or delete                                      |

These constraints are enforced by automated tests in
`internal/controller/memcached_rbac_test.go`.

---

## ClusterRoleBinding

The `manager-rolebinding` ClusterRoleBinding binds the ClusterRole to the
operator's ServiceAccount:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: manager-rolebinding
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: manager-role
subjects:
- kind: ServiceAccount
  name: controller-manager
  namespace: system
```

| Field                   | Value                | Description                                                                         |
|-------------------------|----------------------|-------------------------------------------------------------------------------------|
| `roleRef.kind`          | `ClusterRole`        | References the cluster-scoped role                                                  |
| `roleRef.name`          | `manager-role`       | The ClusterRole containing all operator permissions                                 |
| `subjects[0].kind`      | `ServiceAccount`     | The operator runs as a Kubernetes ServiceAccount                                    |
| `subjects[0].name`      | `controller-manager` | ServiceAccount name used by the operator pod                                        |
| `subjects[0].namespace` | `system`             | Namespace where the operator is deployed (kustomize replaces with actual namespace) |

---

## ServiceAccount

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: controller-manager
  namespace: system
```

The `controller-manager` ServiceAccount is created in the operator's namespace.
The operator Deployment references this ServiceAccount in
`spec.template.spec.serviceAccountName`, and Kubernetes automatically mounts
a projected token that carries the ClusterRole permissions.

---

## Kubebuilder RBAC Markers

All 13 RBAC rules are generated from markers on the `MemcachedReconciler` in
`internal/controller/memcached_controller.go`:

```go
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
```

These markers are the single source of truth. `controller-gen` reads them and
generates `config/rbac/role.yaml`. It merges the two `events` markers, which
grant the same verbs, into one rule with both API groups, so the 14 markers
produce 13 rules.

---

## Regenerating Manifests

To regenerate the ClusterRole from RBAC markers:

```bash
make manifests
```

This runs `controller-gen rbac:roleName=manager-role` which reads the
`+kubebuilder:rbac` markers and writes `config/rbac/role.yaml`.

To verify that committed manifests match the generated output:

```bash
make verify-manifests
```

This regenerates manifests and checks for any diff. If the committed files
are out of date, the command fails with an error.

---

## Automated Test Coverage

The RBAC configuration is verified by tests in
`internal/controller/memcached_rbac_test.go`:

| Test                                                                                     | What It Verifies                                   |
|------------------------------------------------------------------------------------------|----------------------------------------------------|
| ClusterRole metadata / should have exactly 13 rules                                      | Rule count prevents unintended permission creep    |
| Memcached CR permissions / should grant full CRUD on memcacheds                          | All 7 CRUD verbs on the primary CR                 |
| Memcached CR permissions / should grant get, update, patch on memcacheds/status          | Status subresource verbs                           |
| Memcached CR permissions / should grant only update on memcacheds/finalizers             | Finalizers subresource limited to update           |
| owned resource permissions / StatefulSets                                                | Full CRUD on apps/statefulsets                     |
| owned resource permissions / HorizontalPodAutoscalers                                    | Full CRUD on autoscaling/horizontalpodautoscalers  |
| owned resource permissions / Services                                                    | Full CRUD on core/services                         |
| owned resource permissions / PodDisruptionBudgets                                        | Full CRUD on policy/poddisruptionbudgets           |
| owned resource permissions / NetworkPolicies                                             | Full CRUD on networking.k8s.io/networkpolicies     |
| owned resource permissions / ServiceMonitors                                             | Full CRUD on monitoring.coreos.com/servicemonitors |
| owned resource permissions / Certificates                                                | Full CRUD on cert-manager.io/certificates          |
| Secrets permission / should grant read-only access                                       | Secrets limited to get, list, watch                |
| legacy Deployment permission / should grant only delete, get, list, watch on deployments | Deployments limited to delete, get, list, watch    |
| events permission / should grant create and patch                                        | Events limited to create, patch                    |
| least-privilege constraints / should not contain wildcard verbs                          | No `*` in any verb list                            |
| least-privilege constraints / should not contain wildcard resources                      | No `*` in any resource list                        |
| least-privilege constraints / should not contain wildcard API groups                     | No `*` in any API group list                       |
| ClusterRoleBinding / should reference the manager-role ClusterRole                       | Binding references correct ClusterRole             |
| ClusterRoleBinding / should bind to controller-manager ServiceAccount                    | Binding targets correct SA in system namespace     |
