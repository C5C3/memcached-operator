# Installation

This guide covers installing the Memcached Operator on a Kubernetes cluster, verifying the deployment, and creating your first Memcached instance.

## Prerequisites

### Cluster Requirements

- **Kubernetes** v1.28 or later
- **kubectl** configured to communicate with your cluster
- **cert-manager** installed (required for webhook TLS certificate provisioning,
  and for a Memcached that sets `spec.security.tls.issuerRef`)
- **Prometheus Operator CRDs** installed (optional, required only if you plan to
  use `ServiceMonitor` resources for monitoring)

#### Install cert-manager

If cert-manager is not yet installed on your cluster, install it before
deploying the operator:

```bash
kubectl apply -f https://github.com/cert-manager/cert-manager/releases/latest/download/cert-manager.yaml
kubectl wait --for=condition=Available deployment --all -n cert-manager --timeout=120s
```

A Memcached that sets `spec.security.tls.issuerRef` needs cert-manager to issue
its server certificate, whether or not the operator's webhooks are enabled (see
[Examples](examples.md)). The operator looks up the cert-manager
Certificate API once at startup and logs one of these lines:

```text
cert-manager Certificate API found; reconciling spec.security.tls.issuerRef
cert-manager Certificate API not found; spec.security.tls.issuerRef will not be reconciled until the operator restarts
```

If you install cert-manager after the operator, restart the operator so that
it finds the API:

```bash
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

Until then, a Memcached with `issuerRef` gets no Certificate and reports
`Degraded` with reason `CertManagerNotAvailable`.

#### Install Prometheus Operator CRDs (optional)

If you plan to use `ServiceMonitor` resources for Prometheus-based monitoring,
install the Prometheus Operator CRDs:

```bash
kubectl apply -f https://github.com/prometheus-operator/prometheus-operator/releases/latest/download/stripped-down-crds.yaml
```

Without them, the operator runs and reconciles everything else. It looks up the
ServiceMonitor API once at startup and logs one of these lines:

```text
ServiceMonitor API found; reconciling spec.monitoring.serviceMonitor
ServiceMonitor API not found; spec.monitoring.serviceMonitor will not be reconciled until the operator restarts
```

If you install the CRDs after the operator, restart the operator so that it
finds the API:

```bash
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

Until then, a Memcached with `spec.monitoring.serviceMonitor` gets no
ServiceMonitor and reports `Degraded` with reason `ServiceMonitorNotAvailable`.

If one GitOps sync installs the operator and the Prometheus Operator together,
the operator can start before the CRDs exist. Sync the CRDs first, or restart
the operator after the sync.

#### Verify prerequisites

```bash
# Check Kubernetes version
kubectl version

# Verify cert-manager is running
kubectl get pods -n cert-manager

# Check if Prometheus Operator CRDs are available (optional)
kubectl get crd servicemonitors.monitoring.coreos.com
```

### Local Development Requirements

If you plan to build the operator from source or run it locally, you also need:

- **Go** 1.27.5 or later
- **Docker** or **Podman** (for building container images)
- **kind** or **minikube** (for local Kubernetes clusters)
- **Operator SDK** v1.42 or later (optional, for scaffolding changes)

## Install CRDs

Before deploying the operator, install the `Memcached` Custom Resource Definition
into your cluster. Choose one of the following methods:

### Option A: From a GitHub Release (recommended)

Apply the CRD manifest directly from a GitHub Release:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/v0.12.0/memcached.c5c3.io_memcacheds.yaml
```

Replace `v0.12.0` with the desired version. Available releases are listed at
[github.com/c5c3/memcached-operator/releases](https://github.com/c5c3/memcached-operator/releases).

### Option B: From source

If you have the repository cloned, use the Makefile target:

```bash
make install
```

### Verify CRD installation

```bash
kubectl get crd memcacheds.memcached.c5c3.io
```

Expected output:

```text
NAME                            CREATED AT
memcacheds.memcached.c5c3.io    2025-01-15T10:00:00Z
```

## Deploy the Operator

### Option A: Helm Chart from OCI Registry (recommended)

Install the operator using Helm from the GHCR OCI registry:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version 0.12.0 \
  --namespace memcached-operator-system \
  --create-namespace
```

Replace `0.12.0` with the desired chart version. Override default values with
`--set` or a values file:

```bash
helm install memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version 0.12.0 \
  --namespace memcached-operator-system \
  --create-namespace \
  --set serviceMonitor.enabled=true
```

What `serviceMonitor.enabled=true` needs from the release and from your
Prometheus is described in [Scrape operator metrics](#scrape-operator-metrics).

See the [chart README](https://github.com/c5c3/memcached-operator/blob/main/charts/memcached-operator/README.md)
for the full list of configurable values.

### Option B: From a GitHub Release

Each release includes a ready-to-use `install.yaml` that contains all resources
(CRDs, RBAC, Deployment, Services, webhooks, cert-manager resources) in a single
file:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/v0.12.0/install.yaml
```

Replace `v0.12.0` with the desired version. Available releases are listed at
[github.com/c5c3/memcached-operator/releases](https://github.com/c5c3/memcached-operator/releases).

### Option C: From source

If you have the repository cloned, you can deploy using the Makefile:

```bash
make deploy IMG=ghcr.io/c5c3/memcached-operator:0.12.0
```

Replace `0.12.0` with the desired image tag, the release version without the
leading `v`. This builds the full manifest from `config/default/` using
Kustomize and applies it to the cluster.

---

All options install the following resources under the
`memcached-operator-system` namespace with the `memcached-operator-` name
prefix:

- CRD definitions
- RBAC resources: ClusterRole, ClusterRoleBinding, ServiceAccount
- Operator Deployment with the controller manager
- Services for the webhooks and for the operator metrics
- Webhook configurations (MutatingWebhookConfiguration,
  ValidatingWebhookConfiguration)
- cert-manager Certificate and Issuer for webhook TLS

When the operator watches only listed namespaces, a Role and a RoleBinding in each of
them replace the manager ClusterRole and its binding (see
[Namespace-Scoped RBAC](../reference/backend/namespace-scoped-mode.md#namespace-scoped-rbac)).

## Verify the Installation

After deploying, verify that all components are running correctly.

### Check the operator pod

```bash
kubectl get pods -n memcached-operator-system
```

Expected output:

```text
NAME                                                     READY   STATUS    RESTARTS   AGE
memcached-operator-controller-manager-5b8f4c7d9f-x2k4l   1/1     Running   0          30s
```

Wait until the pod status shows `Running` and `READY` is `1/1`.

### Check the CRD

```bash
kubectl get crd memcacheds.memcached.c5c3.io
```

### Check webhook configurations

```bash
kubectl get mutatingwebhookconfigurations,validatingwebhookconfigurations | grep memcached
```

Expected output:

```text
mutatingwebhookconfiguration.admissionregistration.k8s.io/memcached-operator-mutating-webhook-configuration      1          30s
validatingwebhookconfiguration.admissionregistration.k8s.io/memcached-operator-validating-webhook-configuration   1          30s
```

### Check operator logs

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager
```

Look for successful startup messages and confirm there are no error-level log
entries. The operator exposes health probes on port 8081 (`/healthz` and
`/readyz`) and serves metrics on port 8443 (`/metrics`).

### Scrape operator metrics

The operator serves metrics about its own work over HTTPS on port 8443 (see
[Operator Metrics Server](../reference/backend/operator-metrics-server.md)).
v0.11.0 installs a Service in front of that port. A ServiceMonitor
makes a Prometheus Operator scrape it. The ServiceMonitor is off by default, and
with v0.8.0 or older it finds no Service.

#### Turn on the ServiceMonitor

The ServiceMonitor needs the
[Prometheus Operator CRDs](#install-prometheus-operator-crds-optional).

With Helm, add this value to the `helm install` or `helm upgrade` command:

```bash
--set serviceMonitor.enabled=true
```

After an install from `install.yaml` or with `make deploy`, apply the
ServiceMonitor separately. Replace `<version>` with the tag of the installed
release, including the leading `v`. The command fails for v0.8.0 and older:

```bash
kubectl apply -k "https://github.com/c5c3/memcached-operator//config/prometheus?ref=<version>"
```

The command needs `git` on your machine. From a checkout of the repository, run
`kubectl apply -k config/prometheus` instead.

#### Match the Prometheus selector

A Prometheus uses only the ServiceMonitors that its `serviceMonitorSelector`
matches. By default, kube-prometheus-stack selects those with the label
`release: <release>`, where `<release>` is the name of its own Helm release. With
Helm, set the label in the same command that turns the ServiceMonitor on:

```bash
--set serviceMonitor.enabled=true \
--set serviceMonitor.additionalLabels.release=<release>
```

With `install.yaml` or `make deploy`, label the ServiceMonitor:

```bash
kubectl label servicemonitor -n memcached-operator-system \
  memcached-operator-controller-manager-metrics-monitor release=<release>
```

#### Allow the scrape

Prometheus sends the token of its ServiceAccount with each scrape. The endpoint
answers 401 to a request without a token, 500 when it cannot verify the token,
and 403 when the ServiceAccount may not `get` the non-resource URL `/metrics`.
kube-prometheus-stack grants that permission itself. For any other Prometheus,
bind the role that comes with the operator to its ServiceAccount:

```bash
kubectl create clusterrolebinding memcached-operator-metrics-reader \
  --clusterrole=memcached-operator-metrics-reader \
  --serviceaccount=<namespace>:<name>
```

The role has this name in `install.yaml`, with `make deploy`, and in a Helm
release named `memcached-operator`. In any other Helm release it is
`<fullname>-metrics-reader`, where `<fullname>` is the name of the operator
Deployment. After a denied request, a new binding can take up to 30 seconds to
apply, because the metrics server caches the denial.

With `rbac.create=false` the chart creates neither this role nor
`<fullname>-metrics-auth-role`, which lets the operator verify tokens. Create and
bind both yourself. Without the second one, every scrape fails with 500.

#### Check the endpoint

```bash
kubectl get endpointslices -n memcached-operator-system -l kubernetes.io/service-name=<service>
```

The output lists port 8443 and the IP address of each operator pod. The Service is
`memcached-operator-metrics` for a Helm release named `memcached-operator`, and
`memcached-operator-controller-manager-metrics-service` for `install.yaml` and
`make deploy`.

## Create Your First Memcached Instance

Once the operator is running, create a Memcached instance by applying a custom
resource.

### Minimal example

Create a file named `memcached.yaml`:

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
  namespace: default
spec:
  replicas: 3
  image: "memcached:1.6"
  memcached:
    maxMemoryMB: 64
```

Apply it:

```bash
kubectl apply -f memcached.yaml
```

### Verify the instance

Check the Memcached custom resource:

```bash
kubectl get memcached my-cache
```

Check the managed StatefulSet and pods:

```bash
kubectl get statefulset my-cache
kubectl get pods -l app.kubernetes.io/instance=my-cache
```

Check the headless Service:

```bash
kubectl get service my-cache
```

Inspect the full status, including conditions and metrics:

```bash
kubectl get memcached my-cache -o yaml
```

A healthy instance shows `Available: True` and `Degraded: False` in its status
conditions.

### Test the connection

Run a temporary pod to verify the Memcached instance is reachable:

```bash
kubectl run memcached-test --image=busybox:1.36 --rm -it --restart=Never -- \
  sh -c 'echo "stats" | nc my-cache 11211'
```

You should see Memcached statistics output including `STAT pid`, `STAT uptime`,
etc. This confirms the cache is running and accepting connections.

To set and retrieve a value:

```bash
kubectl run memcached-test --image=busybox:1.36 --rm -it --restart=Never -- \
  sh -c 'printf "set hello 0 60 5\r\nworld\r\nget hello\r\nquit\r\n" | nc my-cache 11211'
```

Expected output:

```text
STORED
VALUE hello 0 5
world
END
```

### Delete the instance

To remove the Memcached instance and all its managed resources (StatefulSet,
Service, PDB, etc.):

```bash
kubectl delete memcached my-cache
```

The operator automatically cleans up all owned resources via Kubernetes
owner references.

### More examples

For advanced configurations including high availability, monitoring, TLS,
SASL authentication, and NetworkPolicies, see the
[Examples](examples.md) guide.

## Local Development Setup

For developing and testing the operator locally without deploying it to a
cluster:

### 1. Install CRDs

```bash
make install
```

### 2. Run the operator locally

The operator runs on your machine and connects to the cluster configured in your
current kubeconfig context:

```bash
make run
```

This compiles and runs the operator binary directly. Webhooks are not active in
this mode because they require TLS certificates provisioned by cert-manager
inside the cluster.

`make run` passes `--zap-devel`, so the operator logs tab-separated console
lines at debug level instead of the JSON lines a deployed operator writes (see
[Operator Logging](../reference/backend/operator-logging.md)).

### 3. Apply a sample CR

In a separate terminal:

```bash
kubectl apply -f config/samples/memcached_v1beta1_full.yaml
```

### 4. Observe reconciliation

Watch the operator logs in the first terminal and verify that managed resources
are created:

```bash
kubectl get statefulset,service,pdb -l app.kubernetes.io/managed-by=memcached-operator
```

## Uninstallation

### Remove all operator resources

If you installed via Helm, uninstall the release. If it runs chart 0.8.0 or older
with `crds.managedByHelm=true`, upgrade it first. Otherwise the command deletes
the CRD and every Memcached (see
[Upgrading to the kept Helm-managed CRD](upgrade.md#upgrading-to-the-kept-helm-managed-crd)).

```bash
helm uninstall memcached-operator --namespace memcached-operator-system
```

Helm keeps the CRD and all Memcached resources. To remove them as well, delete
the CRD:

```bash
kubectl delete crd memcacheds.memcached.c5c3.io
```

If you installed via the release manifest:

```bash
kubectl delete -f https://github.com/c5c3/memcached-operator/releases/download/v0.12.0/install.yaml
```

If you installed from source:

```bash
make undeploy
```

All commands remove operator resources including the
`memcached-operator-system` namespace.

**Warning:** Removing the CRDs also deletes all `Memcached` custom resources and
their managed workloads (StatefulSets, Services, PDBs, etc.) across all
namespaces. Back up your Memcached CRs before proceeding if you need to preserve
their definitions.

### Remove only CRDs

To remove just the CRDs without removing the operator:

```bash
make uninstall
```
