# memcached-operator

A Helm chart for the Memcached Kubernetes Operator (`memcached.c5c3.io`).

## Prerequisites

- Kubernetes 1.26+
- Helm 3.8+
- [cert-manager](https://cert-manager.io/) (required when `webhook.enabled=true` and `certmanager.enabled=true`, which is the default, and for a Memcached that sets `spec.security.tls.issuerRef`)
- Prometheus Operator CRDs (required when `serviceMonitor.enabled=true`)

## Install

Install the chart from the GHCR OCI registry:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator --version 0.12.0
```

To install into a specific namespace:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version 0.12.0 \
  --namespace memcached-system \
  --create-namespace
```

### Download chart locally

```bash
helm pull oci://ghcr.io/c5c3/charts/memcached-operator --version 0.12.0
```

This downloads `memcached-operator-0.12.0.tgz` to your current directory. Extract and inspect with:

```bash
tar xzf memcached-operator-0.12.0.tgz
```

## Configuration

Override values with `--set` or provide a values file with `-f`:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version 0.12.0 \
  --set image.tag=0.12.0 \
  --set replicaCount=2 \
  --set webhook.enabled=false
```

### Common values

| Key                      | Default           | Description                                                                   |
|--------------------------|-------------------|-------------------------------------------------------------------------------|
| `replicaCount`           | `1`               | Number of operator replicas                                                   |
| `image.repository`       | `controller`      | Container image repository                                                    |
| `image.tag`              | `""` (appVersion) | Container image tag                                                           |
| `webhook.enabled`        | `true`            | Enable admission webhooks                                                     |
| `certmanager.enabled`    | `true`            | Enable cert-manager for webhook TLS                                           |
| `serviceMonitor.enabled` | `false`           | Enable Prometheus ServiceMonitor                                              |
| `networkPolicy.enabled`  | `true`            | Enable NetworkPolicy                                                          |
| `rbac.create`            | `true`            | Create RBAC resources                                                         |
| `leaderElection.enabled` | `true`            | Enable leader election for HA                                                 |
| `watchNamespaces`        | `[]`              | Namespaces to watch (empty = all)                                             |
| `logLevel`               | `info`            | Operator log level (`debug`, `info`, `error`, `panic`, or an integer above 0) |
| `crds.managedByHelm`     | `false`           | Manage CRD lifecycle via Helm templates                                       |

See [values.yaml](values.yaml) for the full list of configurable values.

`watchNamespaces` also limits what the operator can access: a Role and a RoleBinding in each listed namespace replace the manager ClusterRole and its binding. Every listed namespace must exist, or the install or upgrade fails. See [Namespace-Scoped Mode](https://github.com/c5c3/memcached-operator/blob/main/docs/reference/backend/namespace-scoped-mode.md).

The chart always creates a Service for the operator's own metrics on port 8443. `serviceMonitor.enabled=true` adds the ServiceMonitor that selects it. [Scrape operator metrics](https://github.com/c5c3/memcached-operator/blob/main/docs/how-to/installation.md#scrape-operator-metrics) describes the label and the permission that Prometheus needs.

## Upgrading

### Back up Memcached custom resources

Before upgrading, back up your Memcached custom resources:

```bash
kubectl get memcacheds -A -o yaml > memcacheds-backup.yaml
```

### Upgrade the chart

```bash
helm upgrade memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator --version <new-version>
```

### CRD upgrades

Helm does not upgrade CRDs that are placed in the `crds/` directory. This chart supports two CRD management strategies.

#### Default strategy: `crds/` directory (install-only)

By default (`crds.managedByHelm=false`), the Memcached CRD is installed from the `crds/` directory on the first `helm install`. Subsequent `helm upgrade` commands will **not** update the CRD.

To manually upgrade the CRD:

```bash
kubectl apply -f https://raw.githubusercontent.com/c5c3/memcached-operator/main/config/crd/bases/memcached.c5c3.io_memcacheds.yaml
```

#### Helm-managed strategy: `crds.managedByHelm=true`

When `crds.managedByHelm=true`, the CRD is rendered as a Helm template and will be upgraded automatically on `helm upgrade`. The template sets `helm.sh/resource-policy: keep`, so `helm uninstall` and `helm rollback` leave the CRD and all Memcached resources in place.

On a fresh cluster, install with `--skip-crds`:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version <version> \
  --skip-crds \
  --set crds.managedByHelm=true
```

Without `--skip-crds`, Helm first creates the CRD from `crds/`. That copy belongs to no release, and the install fails with `invalid ownership metadata`.

##### Adopt an existing CRD

A CRD without an owner comes from an install with the default strategy, from `kubectl apply`, or from a managed install that failed without `--skip-crds`. Add `--take-ownership` (Helm 3.17 or later) to the install command above or to the upgrade of an existing release:

```bash
helm upgrade memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version <new-version> \
  --set crds.managedByHelm=true \
  --take-ownership
```

`--take-ownership` also adopts any other existing resource that the chart renders under the same name. With an older Helm version, or to adopt only the CRD, label and annotate it first and leave out `--take-ownership`:

```bash
kubectl label --overwrite crd memcacheds.memcached.c5c3.io app.kubernetes.io/managed-by=Helm
kubectl annotate --overwrite crd memcacheds.memcached.c5c3.io \
  meta.helm.sh/release-name=<release-name> \
  meta.helm.sh/release-namespace=<release-namespace>
```

With Helm 4, both ways also need `--force-conflicts` if the CRD was last changed with `kubectl apply`. Leave that flag out when you upgrade a release that Helm 3 installed, because Helm 4 rejects it there.

A CRD that an uninstalled release with `crds.managedByHelm=true` left behind still names that release as its owner. To reinstall under the same release name and namespace, use the command for a fresh cluster. Under another name or namespace, add `--take-ownership` to it.

##### Roll back across the switch

With Helm 3, and with Helm 4 for a release that Helm 3 installed, `helm rollback` from a revision without the Helm-managed CRD to one with it fails, because the kept CRD already exists. The CRD and all Memcached resources stay, but the rollback is incomplete and the release is marked `failed`.

Instead of the rollback, run `helm upgrade` with the chart version and values of that revision and `--set crds.managedByHelm=true`. After a failed rollback the same command repairs the release, but it leaves behind resources that only the newer revision had.

##### GitOps tools

Argo CD and Flux install `crds/` themselves. Turn that off together with `crds.managedByHelm=true`: set `spec.source.helm.skipCrds: true` in an Argo CD Application, or `spec.install.crds: Skip` and `spec.upgrade.crds: Skip` in a Flux HelmRelease.

> **Warning:** Argo CD ignores `helm.sh/resource-policy: keep` when it prunes. With `skipCrds: true`, setting `crds.managedByHelm` back to `false` removes the CRD from the rendered manifests, and a sync with pruning deletes it and every Memcached. Change both settings in the same commit.

## Uninstall

```bash
helm uninstall memcached-operator
```

> **Note:** Uninstalling the chart does not remove the CRD or Memcached custom resources, whether `crds.managedByHelm` is `false` or `true`. The exception is a release with `crds.managedByHelm=true` that was last deployed with, or rolled back to, chart version 0.8.0 or older: uninstalling it deletes the CRD and every Memcached. Upgrade such a release first, with `crds.managedByHelm=true`.
>
> To remove the CRD and all Memcached resources:
>
> ```bash
> kubectl delete crd memcacheds.memcached.c5c3.io
> ```
