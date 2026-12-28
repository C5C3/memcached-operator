# Namespace-Scoped Mode

Reference documentation for restricting the operator to specific namespaces
instead of the entire cluster. The `--watch-namespaces` CLI flag limits what the
operator watches. The chart value `watchNamespaces` and the
`config/namespace-scoped/` Kustomize overlay set the flag and limit the operator's
permissions to the same namespaces.

**Source**: `cmd/main.go`, `charts/memcached-operator/values.yaml` (`watchNamespaces`),
`config/namespace-scoped/kustomization.yaml`

## Overview

By default the operator watches all namespaces (cluster-scoped). Passing the
`--watch-namespaces` flag restricts the controller-runtime cache to only the
listed namespaces. This follows the principle of least privilege: the operator
creates informers only for the namespaces it manages.

When `--watch-namespaces` is set, the operator builds a
`map[string]cache.Config` entry for each namespace and passes the map to
`controller.CacheOptions`, which sets it as `ctrl.Options.Cache.DefaultNamespaces`
together with the managed-by label selector (see
[Manager Cache](manager-cache.md)). When the flag is omitted or empty, the map
is `nil`, `DefaultNamespaces` remains `nil`, and controller-runtime falls back
to cluster-wide watches.

CRDs are cluster-scoped resources and must still be installed cluster-wide
regardless of namespace restriction.

---

## CLI Flag

```text
--watch-namespaces=<ns1>,<ns2>,...
```

| Property    | Value                                                             |
|-------------|-------------------------------------------------------------------|
| Flag name   | `--watch-namespaces`                                              |
| Type        | `string`                                                          |
| Default     | `""` (empty — watch all namespaces)                               |
| Delimiter   | Comma-separated                                                   |
| Whitespace  | Leading/trailing whitespace around each namespace name is trimmed |
| Empty items | Leading commas, trailing commas, and empty segments are ignored   |

### Examples

Watch two namespaces:

```bash
manager --watch-namespaces=staging,production
```

Watch a single namespace:

```bash
manager --watch-namespaces=production
```

Watch all namespaces (default behavior):

```bash
manager
```

Whitespace is trimmed automatically:

```bash
manager --watch-namespaces=" ns1 , ns2 "
# Equivalent to --watch-namespaces=ns1,ns2
```

### Startup Logging

When namespaces are specified, the operator logs them in sorted order:

```json
{"level":"info","ts":"2026-11-22T14:47:04Z","logger":"setup","msg":"watching namespaces","namespaces":["production","staging"]}
```

When no namespaces are specified:

```json
{"level":"info","ts":"2026-11-22T14:47:04Z","logger":"setup","msg":"watching all namespaces"}
```

With `--zap-devel`, which `make run` passes, the same lines are tab-separated
console lines (see [Operator Logging](operator-logging.md)).

---

## Parse Logic

The `parseWatchNamespaces` function in `cmd/main.go` converts the flag value
into the map consumed by controller-runtime:

```go
func parseWatchNamespaces(namespaces string) map[string]cache.Config
```

| Input           | Output                                                                   |
|-----------------|--------------------------------------------------------------------------|
| `""`            | `nil` (cluster-scoped)                                                   |
| `"   "`         | `nil` (whitespace-only treated as empty)                                 |
| `"production"`  | `map[string]cache.Config{"production": {}}`                              |
| `" ns1 , ns2 "` | `map[string]cache.Config{"ns1": {}, "ns2": {}}`                          |
| `",ns1,ns2"`    | `map[string]cache.Config{"ns1": {}, "ns2": {}}` (leading comma ignored)  |
| `"ns1,ns2,"`    | `map[string]cache.Config{"ns1": {}, "ns2": {}}` (trailing comma ignored) |

Kustomize can only append to the flag, so the value that `config/namespace-scoped`
builds starts with a comma: `--watch-namespaces=,team-a,team-b`.

Each map value is an empty `cache.Config{}`. `cmd/main.go` passes the resulting
map to `controller.CacheOptions`, which sets it as
`ctrl.Options.Cache.DefaultNamespaces` and so scopes the informer cache to the
listed namespaces. controller-runtime applies the default label selector in
each listed namespace and copies the namespaces into the `ByObject` entries
for Memcached and Secret, so no extra code is needed for namespace-scoped mode.

---

## Namespace-Scoped RBAC

Helm and kustomize both give the operator one Role and one RoleBinding in each
watched namespace in place of the manager ClusterRole. The flag and the RBAC come
from the same input, so the operator has access exactly where it watches. The
Roles need a release after v0.11.0.

### Helm

List the namespaces in the chart value `watchNamespaces`:

```bash
helm upgrade --install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --namespace memcached-operator-system --create-namespace \
  --set 'watchNamespaces={team-a,team-b}'
```

The chart creates the Role `<fullname>-manager-role` and the RoleBinding
`<fullname>-manager-rolebinding` in each listed namespace and no manager
ClusterRole.

- Every listed namespace must exist first. Otherwise the install or the upgrade
  fails with `namespaces "<name>" not found`.
- An empty entry fails the render with
  `watchNamespaces must not contain an empty entry, use [] to watch all namespaces`.
- With `rbac.create=false` the chart creates none of these objects. Create the Role
  and the RoleBinding in each watched namespace yourself.

### Kustomize

`config/namespace-scoped` is a full install that watches the example namespaces
`team-a` and `team-b`. For your own namespaces, write an overlay with one directory
per watched namespace:

```yaml
# kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/c5c3/memcached-operator//config/default?ref=<version>
components:
  - https://github.com/c5c3/memcached-operator//config/namespace-scoped/scope?ref=<version>
  - team-x
images:
  - name: controller
    newName: ghcr.io/c5c3/memcached-operator
    newTag: <version without the leading v>
```

```yaml
# team-x/kustomization.yaml, one directory per watched namespace
apiVersion: kustomize.config.k8s.io/v1alpha1
kind: Component
configMapGenerator:
  - name: watched-namespace
    behavior: replace
    literals:
      - name=team-x
components:
  - https://github.com/c5c3/memcached-operator//config/namespace-scoped/watch?ref=<version>
```

Create the watched namespaces, then apply the overlay with `kubectl apply -k`.

The component `scope` removes the ClusterRole and its binding and adds an empty
`--watch-namespaces=` to the manager. Each namespace component adds a Role, a
RoleBinding, and its namespace to that flag. The rules are a copy of
`config/rbac/role.yaml`.

Three rules apply to an overlay of your own:

- List `scope` before the namespaces.
- Put a `namespace` or a `namePrefix` of your own into an inner overlay around
  `config/default`. In the outer overlay, `namespace` moves every Role into that
  namespace. Patches that add a container belong in the outer overlay, because `scope`
  adds the flag to the first container of the inner one.
- Upgrade with `kubectl apply -k` and the same overlay. `make deploy` and
  `install.yaml` bring the ClusterRole back and drop the flag.

### Clean up

`kubectl apply` deletes nothing. After a switch from `config/default`, the operator
keeps its cluster-wide access until you delete the old objects:

```bash
kubectl delete clusterrolebinding/memcached-operator-manager-rolebinding \
  clusterrole/memcached-operator-manager-role
```

After a namespace leaves the overlay, delete its Role and RoleBinding:

```bash
kubectl delete -n <namespace> rolebinding/memcached-operator-manager-rolebinding \
  role/memcached-operator-manager-role
```

`make undeploy` leaves these Roles and RoleBindings in the watched namespaces as
well.

`helm upgrade` deletes the ClusterRole and its binding itself. Argo CD without
pruning, or `kubectl apply` on the output of `helm template`, leaves them in place.
Delete `clusterrolebinding/<fullname>-manager-rolebinding` and
`clusterrole/<fullname>-manager-role` by hand in that case.

### What Stays Cluster-Scoped

These objects are the same in both modes:

- The Memcached CRD.
- The webhook configurations. The webhooks still check Memcached resources in every
  namespace.
- The metrics ClusterRoles and their binding. They grant access to `tokenreviews`,
  `subjectaccessreviews`, and the URL `/metrics`, which only a ClusterRole can grant.

### Check the Access

```bash
kubectl auth can-i list secrets --all-namespaces \
  --as=system:serviceaccount:memcached-operator-system:<name>
kubectl auth can-i list secrets -n team-a \
  --as=system:serviceaccount:memcached-operator-system:<name>
```

The first command prints `no`, the second one `yes`. `<name>` is
`memcached-operator` for a Helm release of that name and
`memcached-operator-controller-manager` for kustomize.

### Missing and Deleted Namespaces

Deleting a namespace deletes its Role. The running operator keeps reconciling the
other namespaces. After its next restart it logs `forbidden`, exits about 2 minutes
after each start with `timed out waiting for cache to be synced`, and reconciles no
namespace. The memcached pods keep running.

Remove the namespace from the list and run `helm upgrade` or `kubectl apply -k`. A
recreated namespace has no Role until the same command runs again.

---

## Deployment Considerations

### CRDs Are Cluster-Scoped

Custom Resource Definitions (CRDs) are always cluster-scoped in Kubernetes.
Even when deploying the operator in namespace-scoped mode, the Memcached CRD
must be installed cluster-wide:

```bash
kubectl apply -f config/crd/bases/
```

### Multi-Tenant Deployments

To run separate operator instances per namespace (or set of namespaces),
deploy each instance with its own `--watch-namespaces` value and
namespace-scoped RBAC. Each instance manages only its assigned namespaces.

### Backward Compatibility

Omitting `--watch-namespaces` preserves the default cluster-wide behavior. Helm
releases that set `watchNamespaces` and overlays that use `config/namespace-scoped`
change with the first release after v0.11.0 (see
[Upgrading to namespaced Roles](../../how-to/upgrade.md#upgrading-to-namespaced-roles)).
