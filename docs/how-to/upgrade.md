# Upgrade

This guide covers upgrading the Memcached Operator to a new version, including
CRD updates, operator rollout, verification, and rollback procedures.

## Pre-Upgrade Checklist

Before starting an upgrade, complete the following steps:

### 1. Back up existing Memcached custom resources

Export all Memcached CRs across all namespaces:

```bash
kubectl get memcached -A -o yaml > memcached-backup.yaml
```

This backup allows you to restore your Memcached definitions if the upgrade
introduces breaking CRD schema changes.

### 2. Check the current operator version

```bash
kubectl get deployment -n memcached-operator-system memcached-operator-controller-manager \
  -o jsonpath='{.spec.template.spec.containers[0].image}'
```

### 3. Review release notes

Check the release notes for the target version at
`https://github.com/c5c3/memcached-operator/releases`. Pay attention to:

- Breaking changes in the CRD schema (field removals, renames, type changes)
- New required fields or changed default values
- Changes to RBAC permissions
- Changes to webhook behavior
- Minimum Kubernetes version requirements

### 4. Check CRD schema changes

Compare the CRD between your current version and the target version:

```bash
# View the currently installed CRD schema
kubectl get crd memcacheds.memcached.c5c3.io -o yaml > crd-current.yaml

# Compare with the new version (from the release or repository)
diff crd-current.yaml <(kustomize build config/crd)
```

### 5. Verify cluster health

Confirm that the cluster and existing Memcached instances are healthy before
proceeding:

```bash
# Check all Memcached CRs
kubectl get memcached -A

# Check operator pod
kubectl get pods -n memcached-operator-system

# Verify no pending issues in operator logs
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager --tail=50
```

All Memcached CRs should show `Available: True` in their status conditions
before upgrading.

## Upgrading to per-pod server lists

Operator releases up to v0.4.0 run the pods of each Memcached instance in a
Deployment. v0.4.0 publishes a single `status.serverList` entry, the name of the
headless Service, and earlier releases publish no `serverList`. Starting with
v0.5.0, the operator runs the pods in a StatefulSet that the headless Service
governs, and publishes one entry per pod. Read this section before you upgrade
across that change.

### The workload is replaced automatically

On its first reconcile of each Memcached instance, the new operator creates the
StatefulSet and then deletes the Deployment that the previous release created
for the same instance. No manual step is needed. The operator deletes the
Deployment only when the Memcached CR controls it, so a Deployment with the
same name that you created yourself is left alone. Each deletion is recorded as
a `Normal` event with reason `Deleted` and the message
`Deleted legacy Deployment <name>` on the Memcached CR:

```bash
kubectl describe memcached <name> -n <namespace>
```

The new pods start with an empty cache, so every instance loses its cached
entries during the move. For a few seconds the Service name has no ready pod,
until the new pods pass their readiness probe. Plan the upgrade for a time when
cache misses and a short gap in service are acceptable.

### The serverList format changes

`status.serverList` now holds one entry per pod instead of the Service name.
Each entry has the format:

```text
<statefulset>-<i>.<name>.<namespace>.svc:11211
```

For a Memcached named `my-cache` in the namespace `production` with 3
replicas, the list changes from `my-cache.production:11211` to:

```text
my-cache-0.my-cache.production.svc:11211
my-cache-1.my-cache.production.svc:11211
my-cache-2.my-cache.production.svc:11211
```

The entries are ordered by pod index, starting at `0`. The list follows the
replica count of the StatefulSet, including changes the HPA makes, and no
longer waits for the `Ready` condition. It is empty when the instance has zero
replicas. `<statefulset>` equals the Memcached name unless the name is
longer than 52 characters. A longer name is shortened to its first 43
characters, followed by `-` and the first 8 hex characters of the SHA-256 of
the name. Clients that read `serverList` must accept more than one entry. See
[serverList](../reference/crd-reference.md#serverlist) for the full rules.

Check the list after the upgrade:

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.serverList}'
```

### Rolling updates replace one pod at a time

The Deployment started a new pod before it stopped an old one (`maxSurge: 1`,
`maxUnavailable: 0`). A StatefulSet has no surge: it replaces one pod at a time,
deleting each pod before it recreates it under the same name. A pod's address
is unreachable until the new pod is ready, and a single-replica instance has no
ready pod while its pod is replaced. Run at least two replicas if the
Service must keep a ready pod during updates.

### Helm installs need the new CRD

The CRD in the chart now carries `status.serverList`. `helm upgrade` never
updates the files in the chart's `crds/` directory, so with the default
`crds.managedByHelm=false` the old CRD stays in place and the API server drops
`serverList` from every status update. Apply the CRD by hand before you upgrade
the chart:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<new-version>/memcached.c5c3.io_memcacheds.yaml
```

Or let Helm manage the CRD:

```bash
helm upgrade memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version <new-version> \
  --set crds.managedByHelm=true \
  --take-ownership
```

`--take-ownership` adopts the existing CRD into the release and needs Helm 3.17
or later. For older versions, the
[chart README](https://github.com/c5c3/memcached-operator/blob/main/charts/memcached-operator/README.md#adopt-an-existing-crd)
shows how to adopt the CRD by hand. It also names the flag that Helm 4 can need
after a `kubectl apply` of the CRD.

### The operator needs StatefulSet permissions

The operator now needs `create`, `delete`, `get`, `list`, `patch`, `update`,
and `watch` on `statefulsets` in the `apps` API group. It keeps `delete`,
`get`, `list`, and `watch` on `deployments` to remove the old workload.
`config/rbac/role.yaml` and the chart ClusterRole ship these rules, and
`make deploy`, the single-file `install.yaml`, and `helm upgrade` apply them. If
you only change the operator image, the operator cannot create the StatefulSet
and logs `Forbidden` errors (see
[RBAC permission changes](#rbac-permission-changes)).

### Metrics and events name the StatefulSet

The `resource_kind` label of `memcached_operator_reconcile_resource_total` and
the `Created` and `Updated` events on the Memcached CR now name `StatefulSet`
instead of `Deployment`. Update dashboards, alerts, and event filters that
match on `Deployment`.

### Rolling back

Roll back with the previous release's manifests, not only its image. This
release grants the operator only `delete`, `get`, `list`, and `watch` on
Deployments, and the previous operator needs `create`, `update`, and `patch` to
recreate them. `helm rollback`, the previous release's `install.yaml`, or
`make deploy` from a checkout of the previous version restore those permissions
(see [Redeploy the previous version](#redeploy-the-previous-version)).

The previous operator then recreates the Deployment but leaves the StatefulSet
running behind the same Service. Once the Deployment is ready, delete the
StatefulSet:

```bash
kubectl rollout status deployment/<name> -n <namespace>
kubectl delete statefulset <statefulset-name> -n <namespace>
```

See [Delete the StatefulSet after a downgrade](#delete-the-statefulset-after-a-downgrade)
for how to list the StatefulSets.

## Upgrading to the label-scoped cache

v0.8.0 restricts the manager's cache to the objects the operator
manages. Every kind is cached only for objects labeled
`app.kubernetes.io/managed-by: memcached-operator`, except Memcached
resources, and Secrets are cached as metadata only, with their payload read
from the API server. The operator's memory then grows with the number of
Memcached instances and Secrets in the watched namespaces, not with every
Deployment and Secret in the cluster (see
[Manager Cache](../reference/backend/manager-cache.md)). Three behaviors change.

### Same-named objects are no longer adopted

An object named like a Memcached instance, of a kind the operator creates, that
lacks the label and that the Memcached does not control is no longer overwritten
and adopted. v0.8.0 still adopts one that carries the label but has no
controller; later releases refuse it too (see
[Upgrading to the ownership check](#upgrading-to-the-ownership-check)). The
reconcile fails with
`<Kind> <namespace>/<name> exists but is not controlled by Memcached <name>`,
and a `Warning` event with reason `AlreadyExists` is recorded on the
Memcached. Delete or rename the object; the operator retries with backoff and
creates its own. Objects the operator created keep working: they carry the
label and a controller reference to their Memcached.

### A failed Secret read fails the reconcile

A read of a referenced SASL or TLS Secret that fails with anything other than
NotFound, a timeout or a 5xx for example, now fails the reconcile, which is
retried with backoff. The StatefulSet is left as it is, so the pods are not
restarted, and the failure is no longer reported as a `Degraded` condition
with reason `SecretNotFound`. A Secret that does not exist is still reported as
`SecretNotFound`.

### A legacy Deployment without the label is not removed

The operator removes the Deployment that releases up to v0.4.0 ran the pods in
(see [Upgrading to per-pod server lists](#upgrading-to-per-pod-server-lists)).
It now finds that Deployment only when it carries the managed-by label, which
every Deployment those releases created does. A legacy Deployment whose label
was removed is left in place; delete it by hand:

```bash
kubectl delete deployment <name> -n <namespace>
```

### RBAC is unchanged

The ClusterRole, the namespace-scoped Role, and the Helm chart's RBAC keep the
same rules. The metadata-only Secret watch and the label-filtered Deployment
informer still need `list` and `watch`.

## Upgrading to production logging

v0.8.0 starts the manager's logger in production mode. Neither
the Helm chart nor the Kustomize manifests passed a logging flag before, so
every deployment ran in development mode up to v0.7.0 (see
[Operator Logging](../reference/backend/operator-logging.md)). Three behaviors change.

### Lines are JSON objects

Each line is one JSON object instead of a tab-separated console line:

```json
{"level":"info","ts":"2026-11-22T14:47:04Z","logger":"setup","msg":"watching all namespaces"}
```

A log parser or alert that reads the console format must switch to JSON.

### Debug-level lines are no longer written

The manager logs at info level and above. Lines the operator and
controller-runtime log at debug level are dropped.

### Stack traces appear on errors only

Error-level lines still carry a stack trace in the `stacktrace` field. Warnings
no longer do.

### Getting the previous output back

A Kustomize deployment gets the console output at debug level back by adding
`--zap-devel` to the manager's arguments, with the JSON patch shown in
[Operator Logging](../reference/backend/operator-logging.md#kustomize).

A Helm deployment can restore debug verbosity with `logLevel: debug`. The
chart has no value for the console format, so the lines stay JSON.

## Upgrading to TLS on a single port

v0.11.0 no longer declares port 11212 (`memcached-tls`) for an
instance with TLS enabled. Earlier releases declared it on the container, the
headless Service, and the NetworkPolicy, but Memcached never listened on it.
Memcached has always served TLS on port 11211 (see
[TLS Encryption](../reference/backend/tls-encryption.md)). Two behaviors change.

### TLS-enabled instances restart once

The new operator removes port 11212 from the container of every Memcached with
`spec.security.tls.enabled: true`. This changes the pod template, so the
StatefulSet replaces the pods one at a time (see
[Rolling updates replace one pod at a time](#rolling-updates-replace-one-pod-at-a-time)),
and each replaced pod starts with an empty cache. Instances without TLS are not
restarted.

### The Service and the NetworkPolicy drop port 11212

Port 11212 disappears from the headless Service and from the ingress rule of
the NetworkPolicy. A client configured for 11212 never connected. It must
connect to port 11211 with TLS. If you added a listener on 11212 through
`spec.memcached.extraArgs`, the NetworkPolicy no longer admits traffic to it.

### CRD and RBAC are unchanged

The CRD schema stays the same. The ClusterRole, the namespace-scoped Role, and
the Helm chart's RBAC keep the same rules.

### Rolling back restarts the TLS-enabled instances again

After a rollback to the previous release, the operator declares port 11212 on
the container, the Service, and the NetworkPolicy again. The pod template
changes once more, so the same TLS-enabled instances restart a second time,
one pod at a time, and each replaced pod starts with an empty cache.

## Upgrading to enforced client certificates

v0.11.0 adds `-o ssl_verify_mode=2` for every Memcached with
`spec.security.tls.enabled: true` and `enableClientCert: true`. Earlier
releases passed only `ssl_ca_cert`, memcached's verify mode stayed at its
default of none, and such an instance served every TLS client, with or without
a certificate (see [TLS Encryption](../reference/backend/tls-encryption.md)).

### Clients without a certificate are refused

Before the upgrade, give every client of such an instance a certificate and key
that `ca.crt` in the instance's Secret verifies. A client without one fails
with the TLS alert `certificate required`. Under TLS 1.3 the alert, or a
connection reset, shows on the first read or write after the handshake. A
client with a certificate from another CA fails with `unknown ca`.

List the instances with `enableClientCert: true`:

```bash
kubectl get memcacheds.memcached.c5c3.io -A \
  -o jsonpath='{range .items[?(@.spec.security.tls.enableClientCert==true)]}{.metadata.namespace}{"/"}{.metadata.name}{"\n"}{end}'
```

An instance in this list with `spec.security.tls.enabled: false` is not
affected: without TLS the operator passes no TLS option to memcached.

### Instances with client certificates restart once

The new operator adds the option to the container of these instances. This
changes the pod template, so the StatefulSet replaces the pods one at a time
(see
[Rolling updates replace one pod at a time](#rolling-updates-replace-one-pod-at-a-time)),
and each replaced pod starts with an empty cache. An upgrade that also brings
the single-port change rolls such an instance once, not twice. Instances
without `enableClientCert` are not restarted by this change. The probes are TCP
socket checks and keep passing.

After the rollout, confirm the option. The output lists `ssl_verify_mode=2`:

```bash
kubectl get statefulset <name> -n <namespace> \
  -o jsonpath='{.spec.template.spec.containers[0].args}'
```

### A verify mode in extraArgs still wins

`spec.memcached.extraArgs` follow the operator's options, and memcached uses
the last value of a repeated option. An `-o ssl_verify_mode=<n>` set there, for
example as a workaround for the missing enforcement, keeps deciding. Remove it
to get the operator's value.

### No CRD or RBAC change for client certificates

The CRD schema and all RBAC rules stay the same.

### Rolling back stops the enforcement

After a rollback to the previous release, the operator drops the option. The
pod template changes once more, so the same instances restart a second time,
one pod at a time, each replaced pod starts with an empty cache, and the
instances serve every TLS client again.

## Upgrading to issuerRef and clientAuth

v0.11.0 adds two fields to `spec.security.tls`: `issuerRef`, for
which the operator reconciles a cert-manager Certificate, and `clientAuth`,
which selects `none`, `optional`, or `required` client certificates (see
[Connecting Clients over TLS](tls-clients.md)). The validating webhook also
checks the memcached version an image tag names. The pod template of existing
instances stays the same, so this change restarts no Memcached pods.

### The operator needs Certificate permissions

The operator now needs `create`, `delete`, `get`, `list`, `patch`, `update`,
and `watch` on `certificates` in the `cert-manager.io` API group. It looks up
the cert-manager Certificate API once at startup and, when it finds it,
watches Certificates. With cert-manager installed and the rule missing, the
operator cannot list Certificates, its cache never syncs, and the manager
exits. Apply the role together with the image: `config/rbac/role.yaml` and the
chart ClusterRole ship the rule, and `make deploy`, the single-file
`install.yaml`, and `helm upgrade` apply it. If you only change the operator
image, apply the RBAC changes as well (see
[RBAC permission changes](#rbac-permission-changes)).

### Helm installs must apply the new CRD

The CRD in the chart now carries `issuerRef` and `clientAuth`. `helm upgrade`
never updates the files in the chart's `crds/` directory, so with the default
`crds.managedByHelm=false` the old CRD stays in place. With the old CRD,
`kubectl apply` rejects `issuerRef` and `clientAuth` in a Memcached as unknown
fields, and a client that does not ask for strict field validation has them
dropped. Apply the CRD by hand before you upgrade the chart:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<new-version>/memcached.c5c3.io_memcacheds.yaml
```

Or let Helm manage the CRD with `crds.managedByHelm=true`, as described in
[Helm installs need the new CRD](#helm-installs-need-the-new-crd).

### enableClientCert is deprecated

`clientAuth: required` replaces `enableClientCert: true`. `enableClientCert`
still works and produces the same memcached options as before. The webhook
returns the warning
`spec.security.tls.enableClientCert is deprecated; use clientAuth: required`
for every create and update of a CR that sets it, which `kubectl` prints as a
`Warning:` line. Replace `enableClientCert: true` with `clientAuth: required`;
the pod template stays the same, so the pods are not restarted. The command in
[Clients without a certificate are refused](#clients-without-a-certificate-are-refused)
lists the instances that set it.

The webhook rejects `enableClientCert: true` together with `clientAuth: none`
or `optional`, with `clientAuth "<value>" contradicts enableClientCert: true;
remove enableClientCert`.

### TLS on memcached below 1.5.13 is rejected

The webhook now rejects TLS on an image whose tag names a memcached version
below 1.5.13:

```text
spec.image: Invalid value: "memcached:1.4.39": TLS needs memcached 1.5.13 or later; the image tag names 1.4.39
```

A CR that is already stored is not checked again until its next update, and
that update is rejected until you raise the image or disable TLS. List the
instances with TLS enabled and their images:

```bash
kubectl get memcacheds.memcached.c5c3.io -A \
  -o jsonpath='{range .items[?(@.spec.security.tls.enabled==true)]}{.metadata.namespace}{"/"}{.metadata.name}{" "}{.spec.image}{"\n"}{end}'
```

The webhook reads the tag only when the repository name, the last path segment
of the image, is `memcached`. When the reference does not tell the version (a
digest, no tag, `latest`, `1.5` without a patch number, or another repository
name), it admits the CR with the warning
`spec.image "<image>": cannot tell from the image reference whether memcached supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls`.

### Rolling back requires certificateSecretRef and enableClientCert

The previous release knows neither `issuerRef` nor `clientAuth`. Before you
roll back, change every Memcached that sets them while the new operator still
runs:

- Replace `issuerRef` with `certificateSecretRef: {name: <name>-tls}`. The
  operator deletes the Certificate, cert-manager keeps the Secret, and the pods
  keep the certificate last issued, which is no longer renewed.
- Replace `clientAuth: required` with `enableClientCert: true`. The previous
  release has no `optional` mode.

## Upgrading to the exporter over TLS

Up to v0.8.0 the memcached-exporter sidecar connected to memcached in
plaintext and without credentials. On an instance with TLS or SASL it reported
`memcached_up 0`, while the CR was `Ready=True`. The exporter now uses TLS on
instances with TLS, and the webhook rejects monitoring together with SASL. The
CRD schema and all RBAC rules stay the same for this change.

### Instances with TLS and monitoring restart

The exporter container of these instances gets arguments for TLS, so the
StatefulSet replaces their pods one at a time, and each replaced pod starts
with an empty cache. Instances without TLS or without monitoring do not
restart.

An instance with `issuerRef` and `clientAuth: required` can restart a second
time. Its Certificate gets the usage `client auth`, cert-manager reissues the
certificate, and the new Secret content changes the pod template again. Until
the pods run with the new certificate, the exporter reports `memcached_up 0`.

With `certificateSecretRef` and `clientAuth: required`, check that your
certificate allows client authentication (see
[Client certificates](tls-clients.md#client-certificates)).

### TLS needs memcached-exporter v0.11.1

An `exporterImage` older than v0.11.1 does not know the TLS flags. On an
instance with TLS that exporter exits with
`unknown long flag '--memcached.tls.enable'`, and its pod crash-loops. Each
restart of the exporter makes the pod ready for a moment, so the StatefulSet
can go on to the next pod until no pod of the instance stays ready. List the
exporter images of the instances with TLS and monitoring, and raise the old
ones before the upgrade:

```bash
kubectl get memcacheds.memcached.c5c3.io -A -o json | jq -r '.items[]
  | select(.spec.monitoring.enabled and .spec.security.tls.enabled)
  | "\(.metadata.namespace)/\(.metadata.name) \(.spec.monitoring.exporterImage)"'
```

The default image, `prom/memcached-exporter:v0.15.4`, supports the flags.

### Monitoring together with SASL is rejected

memcached-exporter cannot authenticate to memcached. The webhook now rejects a
new CR that enables both, and an update that introduces the combination:

```text
spec.monitoring.enabled: Invalid value: true: monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate to memcached, so it would report no metrics; disable one of the two
```

An instance that already has both keeps running and can still be updated. Each
update returns a warning, which `kubectl` prints as a `Warning:` line.
Recreating a deleted CR, also from a backup, is a create and is rejected. List
the affected instances and disable one of the two:

```bash
kubectl get memcacheds.memcached.c5c3.io -A -o json | jq -r '.items[]
  | select(.spec.monitoring.enabled and .spec.security.sasl.enabled)
  | "\(.metadata.namespace)/\(.metadata.name)"'
```

### Rolling back stops the metrics again

After a rollback to the previous release, the exporter loses the arguments for
TLS. The instances with TLS and monitoring restart again, one pod at a time
with an empty cache, and report `memcached_up 0` as before. No stored data
changes.

## Upgrading to the optional ServiceMonitor CRD

Up to v0.8.0 the operator needed the ServiceMonitor CRD of the Prometheus
Operator, although the installation guide called it optional. Without the CRD
it exited every two minutes and reconciled nothing. It now runs without the
CRD.

Where the CRD is installed, this change needs no action.

Without the CRD, the operator reconciles every instance after the upgrade,
including those it never reached before. An instance that sets
`spec.monitoring.serviceMonitor` gets its other resources and reports
`Degraded=True` with reason `ServiceMonitorNotAvailable`. Install the CRD and
restart the operator, or remove `serviceMonitor` from the instance.

### CRDs installed later need an operator restart

The operator looks up the ServiceMonitor API once at startup. The exits used to
hide that: the next start found a CRD that had been installed in the meantime.
Now the operator keeps running and does not notice the CRD until you restart it:

```bash
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

This also applies when one GitOps sync installs the operator and the Prometheus
Operator together, because the operator can start before the CRDs exist. Sync
the CRDs first, or restart the operator after the sync.

### Rolling back needs the CRD again

After a rollback to v0.8.0 on a cluster without the CRD, the operator exits
every two minutes again. Install the CRD before you roll back.

## Upgrading to the kept Helm-managed CRD

This section applies only to Helm releases with `crds.managedByHelm=true`. Up to
chart 0.8.0, `helm uninstall` of such a release deleted the CRD and with it every
Memcached in the cluster. A `helm rollback` to a revision without the value did
the same. The chart now sets `helm.sh/resource-policy: keep` on the CRD, and both
commands leave the CRD and all Memcached resources in place.

### Upgrade with the value set before anything else

Upgrade the release to the new chart with the value still `true`, before you
uninstall the release or turn the value off:

```bash
helm upgrade memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --namespace memcached-operator-system \
  --version <new-version> \
  --set crds.managedByHelm=true
```

Add the other values that the release uses. With `--set` or `-f`, and without
`--reuse-values`, Helm resets every value that the command does not name. An
upgrade that only sets another value therefore turns `crds.managedByHelm` off.

Both other orders delete the CRD and every Memcached:

- Uninstalling the release while chart 0.8.0 or older is deployed. Helm reads the
  policy from the manifest stored in the release, so annotating the CRD in the
  cluster does not help.
- Upgrading from chart 0.8.0 with `true` straight to the new chart with `false`.
  Helm reads the policy from the CRD in the cluster, which does not have it yet.
  Turn the value off in a second upgrade.

### Rolling back a release with the kept CRD

A rollback to a revision of chart 0.8.0 or older with the value set keeps the CRD
but removes the annotation. A later `helm uninstall`, or an upgrade without the
value, then deletes the CRD. Upgrade to the new chart with the value set again
before you do either.

With Helm 3, and with Helm 4 for a release that Helm 3 installed, a rollback from
a revision without the Helm-managed CRD to one with it fails, because the kept
CRD already exists. The CRD and all Memcached resources stay, but the rollback is
incomplete and the release is marked `failed`. Instead of the rollback, run
`helm upgrade` with the chart version and values of that revision and
`--set crds.managedByHelm=true`. After a failed rollback the same command repairs
the release, but it leaves behind resources that only the newer revision had.

### Removing the CRD takes an explicit command

To remove the CRD and every Memcached in the cluster, delete the CRD after
`helm uninstall`:

```bash
kubectl delete crd memcacheds.memcached.c5c3.io
```

## Upgrading to the ownership check

Up to v0.8.0 the operator found the objects of an instance by name. It deleted a
HorizontalPodAutoscaler, PodDisruptionBudget, ServiceMonitor, or NetworkPolicy
named like a Memcached with that feature disabled, whoever had created it. It
also took over a same-named object that carried the operator's labels but had no
controller. v0.11.0 changes or deletes an object only when the
Memcached is its controller.

Objects the operator created carry that reference and need no action. An object
that an earlier release adopted carries it too and stays managed.

### Orphaned objects are refused

`kubectl delete memcached <name> --cascade=orphan` leaves the objects of the
instance behind, with the operator's labels but without a controller. When a
Memcached of that name is created again, the operator no longer takes them over.
The instance reports `Degraded=True` with reason `AlreadyExists`, and the message
names the objects. List the affected instances after the upgrade:

```bash
kubectl get memcacheds.memcached.c5c3.io -A -o json | jq -r '.items[]
  | .metadata as $m | .status.conditions[]?
  | select(.type == "Degraded" and .reason == "AlreadyExists")
  | "\($m.namespace)/\($m.name) \(.message)"'
```

The `READY` column of `kubectl get memcached` does not name the problem. It counts
ready replicas, and it is empty while the StatefulSet itself is refused, although
its pods keep running.

Delete each object the message names, so that the operator creates its own, or
[hand it over](#an-orphaned-object-can-be-handed-over). Deleting the StatefulSet
restarts all pods of the instance with an empty cache.

A conflict on the Certificate or the StatefulSet stops the later steps and hides
their conflicts, so read the condition again after each fix. This command lists
every object of an instance without a controller at once, including those of
disabled features:

```bash
kubectl get statefulset,service,hpa,pdb,networkpolicy,servicemonitor,certificate -n <namespace> \
  -l app.kubernetes.io/managed-by=memcached-operator,app.kubernetes.io/instance=<name> -o json |
  jq -r '.items[] | select(any(.metadata.ownerReferences[]?; .controller) | not)
  | "\(.kind) \(.metadata.name)"'
```

Leave out `servicemonitor` or `certificate` where the ServiceMonitor CRD or
cert-manager is not installed.

The operator retries a refused object with backoff, at most about 17 minutes
apart. To retry at once, change the Memcached, for example with an annotation:

```bash
kubectl annotate memcached <name> -n <namespace> retried-at="$(date +%s)" --overwrite
```

The reason `AlreadyExists` can also appear for a moment after a Memcached is
deleted and created again without `--cascade=orphan`. It clears once garbage
collection has removed the objects of the old one.

### An orphaned object can be handed over

To keep an orphaned object, for example a StatefulSet whose pods hold a warm
cache, make the Memcached its controller. The operator then manages it again
without creating it anew:

```bash
uid=$(kubectl get memcached <name> -n <namespace> -o jsonpath='{.metadata.uid}')
kubectl patch statefulset <statefulset-name> -n <namespace> --type merge -p '{"metadata":{"ownerReferences":[{"apiVersion":"memcached.c5c3.io/v1beta1","kind":"Memcached","name":"<name>","uid":"'"$uid"'","controller":true,"blockOwnerDeletion":true}]}}'
```

Repeat the `kubectl patch` for each object the message names, with its kind and
name. Use it only for objects the operator created: the patch replaces all owner
references of the object, and the operator then overwrites its spec.

### Foreign objects next to a disabled feature are left alone

A HorizontalPodAutoscaler, PodDisruptionBudget, ServiceMonitor, or NetworkPolicy
named like a Memcached stays when that feature is disabled and the Memcached does
not control the object. This is not an error, so no condition and no event reports
it. Only an object with the label `app.kubernetes.io/managed-by: memcached-operator`
gets a log line, at debug level; the operator does not see one without it.

Check for an orphaned HorizontalPodAutoscaler next to disabled autoscaling and
delete it. It keeps scaling the StatefulSet, and the operator keeps setting the
replica count back to `spec.replicas`. Earlier releases deleted it.

### Rolling back brings the deletes back

After a rollback, the previous release deletes the same-named objects of disabled
features on its first pass, whoever created them. It also takes over same-named
objects that carry the operator's labels but have no controller. Rename the
objects you want to keep before you roll back.

## Upgrading to the operator metrics Service

Up to v0.8.0 the ServiceMonitor for the operator's own metrics found nothing to
scrape, because no Service led to the metrics port. v0.11.0 adds one
ClusterIP Service, with Helm as well as with `install.yaml` and `make deploy`.
Memcached pods do not restart for this change, and the CRD and all RBAC rules stay
the same.

[Scrape operator metrics](installation.md#scrape-operator-metrics) describes how
to turn the ServiceMonitor on.

### Helm releases with the ServiceMonitor get their first target

A release that already sets `serviceMonitor.enabled=true` gets its first target
with this upgrade, provided that Prometheus selects the ServiceMonitor. Prometheus
shows the target as down with `403 Forbidden` until its ServiceAccount may read
`/metrics` (see [Allow the scrape](installation.md#allow-the-scrape)).

### Your own Service or ServiceMonitor

The Service of the chart is named `<fullname>-metrics`, where `<fullname>` is the
name of the operator Deployment. If you created a Service with that name by hand,
`helm upgrade` stops with `invalid ownership metadata`.
Delete that Service and run the upgrade again. To let Helm take the Service over
instead, add `--take-ownership` (Helm 3.17 or later). For a release that Helm 4
installed, add `--force-conflicts` as well.

A Service or a ServiceMonitor that you created under another name can stay as long
as Prometheus scrapes each operator pod only once. The new Service can add a second
target, for example when your ServiceMonitor selects the label
`control-plane: controller-manager`, which the new Service also has. To switch to
the ServiceMonitor of the operator, turn it on first, then delete your own Service
and ServiceMonitor.

### Overlays that include config/prometheus

`config/prometheus` now sets the namespace `memcached-operator-system` and the
name prefix `memcached-operator-`. In your own overlay, the name of the
ServiceMonitor gets that prefix, and a `namePrefix` of the overlay is added in
front of it. A `namespace` in the overlay still wins. `kubectl apply` does not
remove the ServiceMonitor with the previous name, so delete it.

### Rolling back with kubectl leaves the Service in place

`helm rollback` removes the Service. Applying the previous `install.yaml`, or
running `make deploy` from the previous version, does not. Delete it by hand:

```bash
kubectl delete service -n memcached-operator-system memcached-operator-controller-manager-metrics-service
```

## Upgrading to the finalizers permission

The ClusterRole that `make deploy` and the `install.yaml` of v0.3.0 to v0.8.0
apply lacks `update` on `memcacheds/finalizers`. The rule matters only on a
cluster that enables the admission plugin
[OwnerReferencesPermissionEnforcement](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#ownerreferencespermissionenforcement).
There the operator cannot create any object of a Memcached, and its log shows an
error such as this one:

```text
statefulsets.apps "<name>" is forbidden: cannot set blockOwnerDeletion if an ownerReference refers to a resource you can't set finalizers on
```

v0.11.0 ships the rule. The chart ClusterRole already had it, so Helm
installs are not affected. No Memcached pod restarts for this change, and the CRD
stays the same.

### Apply the role with the finalizers rule

`make deploy` and the `install.yaml` of the release apply the role. An upgrade that
changes only the operator image does not: run `make deploy` from the target version
or apply its `install.yaml` as well (see
[RBAC permission changes](#rbac-permission-changes)).

## Upgrading to namespaced Roles

Up to v0.11.0, `watchNamespaces` limited what the operator watched, but not its
ClusterRole, so it could read every Secret in the cluster. v0.12.0 gives the operator
a Role and a RoleBinding in each watched namespace instead (see
[Namespace-Scoped RBAC](../reference/backend/namespace-scoped-mode.md#namespace-scoped-rbac)).

Only Helm releases that set `watchNamespaces` and overlays that use
`config/namespace-scoped` are affected. No Memcached pod restarts for this change, and
the CRD stays the same.

### Every watched namespace must exist

Before the upgrade, compare the list of the release with the namespaces of the
cluster:

```bash
helm get values <release> -n <release-namespace>
kubectl get namespace
```

Create a missing namespace or remove it from the list. If the upgrade failed with
`namespaces "<name>" not found`, the operator still runs with its old access. Fix the
list and run `helm upgrade` again.

From then on, remove a namespace from the list before you delete it.
[Missing and Deleted Namespaces](../reference/backend/namespace-scoped-mode.md#missing-and-deleted-namespaces)
describes what happens otherwise.

### Empty entries in watchNamespaces fail

`--set 'watchNamespaces={}'` and lists with an empty entry now fail with
`watchNamespaces must not contain an empty entry, use [] to watch all namespaces`. Use
`[]` for all namespaces.

### Overlays that use config/namespace-scoped

`config/namespace-scoped` now holds a full install instead of the RBAC alone. An
overlay that lists it next to `config/default` or `config/crd` fails to build with
`may not add resource with an already registered id`. An overlay that lists it alone
now installs the whole operator.

Replace either with the overlay from
[Kustomize](../reference/backend/namespace-scoped-mode.md#kustomize), then delete the
ClusterRole and its binding with the command under
[Clean up](../reference/backend/namespace-scoped-mode.md#clean-up). An overlay that
used `config/namespace-scoped` in place of `config/rbac` has no such ClusterRole. It
leaves its old `manager-role` and `manager-rolebinding` behind in the operator
namespace, with the name prefix of the overlay. Delete those two instead.

### Rolling back brings the ClusterRole back

`helm rollback` restores the ClusterRole and removes the Roles. With kustomize,
applying the previous manifests restores the ClusterRole and leaves the Roles in
place. Delete them with the command for a removed namespace under
[Clean up](../reference/backend/namespace-scoped-mode.md#clean-up).

## CRD Update

Update the CRD before upgrading the operator. The new operator version may
depend on CRD schema changes (new fields, updated validation rules, or changed
defaults).

### Apply the updated CRD

From the repository at the target version:

```bash
make install
```

Or apply a specific release artifact:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<new-version>/memcached.c5c3.io_memcacheds.yaml
```

### CRD compatibility notes

- The operator now serves `v1beta1` as the storage version and `v1alpha1` as a
  deprecated spoke version. Both have identical schemas — automatic conversion
  is handled by the API server. See the
  [migration guide](migration-v1beta1.md) for details.
- CRD updates within a given API version are generally backwards-compatible. New
  optional fields are added with defaults, and existing fields retain their
  behavior.
- **Field removals or renames** between versions require careful handling. If a
  field is removed, existing CRs that specify that field will continue to work
  (the field is ignored), but you should update your CRs to remove deprecated
  fields.
- **New validation rules** may reject existing CRs on the next update. If an
  existing CR violates a new validation constraint, you must update the CR to
  conform before applying changes to it.

### Verify CRD update

```bash
kubectl get crd memcacheds.memcached.c5c3.io -o jsonpath='{.metadata.resourceVersion}'
```

Confirm the resource version has changed, indicating the CRD was updated.

## Operator Update

After updating the CRD, deploy the new operator version:

```bash
make deploy IMG=ghcr.io/c5c3/memcached-operator:<new-version>
```

Replace `<new-version>` with the target version tag (e.g., `v0.2.0`).

This command:

1. Updates the image reference in the Kustomize overlay.
2. Rebuilds and applies all manifests from `config/default/`, including any
   updated RBAC rules, webhook configurations, and cert-manager resources.
3. Triggers a rolling update of the controller manager Deployment.

If you install with an overlay that watches listed namespaces, set the new version in
the overlay and run `kubectl apply -k <overlay>` instead. `make deploy` and
`install.yaml` bring the ClusterRole back and drop `--watch-namespaces`.

### Monitor the rollout

```bash
kubectl rollout status deployment/memcached-operator-controller-manager \
  -n memcached-operator-system
```

Wait until the rollout completes:

```text
deployment "memcached-operator-controller-manager" successfully rolled out
```

### Single-file upgrade

If you use the single-file installation method, apply the manifest directly from
the GitHub Release:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<new-version>/install.yaml
```

Or generate it locally:

```bash
make build-installer IMG=ghcr.io/c5c3/memcached-operator:<new-version>
kubectl apply -f dist/install.yaml
```

## Post-Upgrade Verification

After the new operator version is running, verify that everything is working
correctly.

### Check the operator pod

```bash
kubectl get pods -n memcached-operator-system
```

Confirm the pod is `Running` with `READY 1/1` and has `RESTARTS 0`.

### Verify the operator version

```bash
kubectl get deployment -n memcached-operator-system memcached-operator-controller-manager \
  -o jsonpath='{.spec.template.spec.containers[0].image}'
```

Confirm it shows the new image tag.

### Check operator logs

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager --tail=100
```

Look for:

- Successful startup messages
- No error-level log entries
- Reconciliation activity resuming for existing Memcached CRs

### Verify all Memcached instances are reconciled

```bash
kubectl get memcached -A
```

All instances should show the expected `READY` count. Inspect individual
instances for healthy status conditions:

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.conditions}' | jq .
```

Confirm:

- `Available` is `True`
- `Degraded` is `False`; for the reason `AlreadyExists`, see
  [Upgrading to the ownership check](#upgrading-to-the-ownership-check)
- `Progressing` is `False`

### Verify managed resources

Check that all managed resources are present and healthy:

```bash
# StatefulSets
kubectl get statefulsets -l app.kubernetes.io/managed-by=memcached-operator -A

# Services
kubectl get services -l app.kubernetes.io/managed-by=memcached-operator -A

# PodDisruptionBudgets (if HA is enabled)
kubectl get pdb -l app.kubernetes.io/managed-by=memcached-operator -A

# ServiceMonitors (if monitoring is enabled)
kubectl get servicemonitor -l app.kubernetes.io/managed-by=memcached-operator -A
```

### Check webhooks

```bash
kubectl get mutatingwebhookconfigurations,validatingwebhookconfigurations | grep memcached
```

Verify the webhook configurations are present and that creating or updating a
Memcached CR succeeds without admission errors.

## Rollback

If the upgrade causes issues, roll back to the previous operator version.

### Redeploy the previous version

Run `make deploy` from a checkout of the previous version, so that its RBAC and
other manifests are applied along with its image:

```bash
git checkout <previous-version>
make deploy IMG=ghcr.io/c5c3/memcached-operator:<previous-version>
```

Or apply the previous release's single-file manifest:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<previous-version>/install.yaml
```

Replace `<previous-version>` with the version you were running before the
upgrade. Running `make deploy` from a newer checkout applies the newer RBAC,
which may lack permissions the previous operator needs.

### Restore CRDs if needed

If the CRD was updated and the rollback requires the old schema:

```bash
# From the previous version's branch or release:
git checkout <previous-version>
make install
```

Or apply the CRD from the previous release:

```bash
kubectl apply -f https://github.com/c5c3/memcached-operator/releases/download/<previous-version>/memcached.c5c3.io_memcacheds.yaml
```

### Restore Memcached CRs if needed

If CRs were modified or deleted during the upgrade, restore them from backup:

```bash
kubectl apply -f memcached-backup.yaml
```

### Delete the StatefulSet after a downgrade

When you roll back from a release that runs the Memcached pods in a StatefulSet
to one that runs them in a Deployment, the previous operator recreates the
Deployment for each instance but does not manage the StatefulSet. It can
recreate the Deployment only with its own RBAC, which allows `create` on
Deployments (see [Redeploy the previous version](#redeploy-the-previous-version)).
The StatefulSet keeps running behind the same headless Service, so clients reach
pods of both workloads. List the StatefulSets the newer operator created:

```bash
kubectl get statefulsets -A -l app.kubernetes.io/managed-by=memcached-operator
```

Wait until the recreated Deployment of an instance is ready, then delete its
StatefulSet:

```bash
kubectl rollout status deployment/<name> -n <namespace>
kubectl delete statefulset <statefulset-name> -n <namespace>
```

`<statefulset-name>` equals the Memcached name, or the shortened name for a
Memcached name longer than 52 characters.

### Verify the rollback

Follow the same post-upgrade verification steps to confirm the previous version
is running correctly and all Memcached instances are healthy.

## Version Compatibility Matrix

| Operator Version | Kubernetes Version | CRD API Versions                         | cert-manager Version | Notes                                                                                                                               |
|------------------|--------------------|------------------------------------------|----------------------|-------------------------------------------------------------------------------------------------------------------------------------|
| v0.1.0           | v1.28 -- v1.32     | v1alpha1                                 | v1.12+               | Initial release                                                                                                                     |
| v0.2.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | v1beta1 storage version; see [migration guide](migration-v1beta1.md)                                                                |
| v0.3.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | `--enable-webhooks` flag                                                                                                            |
| v0.4.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | `Ready` condition, `status.serverList`                                                                                              |
| v0.5.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | StatefulSet workload; see [per-pod server lists](#upgrading-to-per-pod-server-lists)                                                |
| v0.6.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | Status update conflicts requeue without an error                                                                                    |
| v0.7.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | `v1alpha1` requests return a deprecation warning                                                                                    |
| v0.8.0           | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | [Label-scoped cache](#upgrading-to-the-label-scoped-cache); [production logging](#upgrading-to-production-logging)                  |
| v0.11.0          | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | [TLS on a single port](#upgrading-to-tls-on-a-single-port) through [finalizers permission](#upgrading-to-the-finalizers-permission) |
| v0.12.0          | v1.28 -- v1.32     | v1beta1 (storage), v1alpha1 (deprecated) | v1.12+               | [Namespaced Roles](#upgrading-to-namespaced-roles) for `watchNamespaces` and `config/namespace-scoped`                              |

There is no v0.9.0 or v0.10.0 release: v0.11.0 follows v0.8.0.

Check the release notes for each version to confirm compatibility with your
Kubernetes cluster version. The operator is tested against the Kubernetes
versions listed in this matrix.

## Common Upgrade Issues

### Webhook certificate renewal

**Symptom:** After upgrading, creating or updating Memcached CRs fails with TLS
errors such as `x509: certificate signed by unknown authority` or webhook
connection refused.

**Cause:** cert-manager may need to reissue the webhook serving certificate after
the upgrade. This typically resolves itself within a few minutes as cert-manager
detects the new webhook Service and renews the certificate.

**Resolution:**

```bash
# Check the certificate status
kubectl get certificate -n memcached-operator-system

# Check cert-manager logs if the certificate is not ready
kubectl logs -n cert-manager deployment/cert-manager --tail=50

# Force certificate renewal if needed
kubectl delete secret -n memcached-operator-system memcached-operator-webhook-server-cert
```

Deleting the Secret triggers cert-manager to re-create it with a fresh
certificate.

### CRD validation changes rejecting existing CRs

**Symptom:** Existing Memcached CRs cannot be updated. `kubectl apply` returns
validation errors for fields that were previously accepted.

**Cause:** The new CRD version introduced stricter validation rules (tighter
ranges, new required fields, changed patterns).

**Resolution:**

1. Identify the validation error from the `kubectl apply` output.
2. Update the affected CRs to conform to the new validation rules.
3. If the change is unintentional, file an issue and roll back to the previous
   CRD version.

Note: Existing CRs that are already stored in etcd are not re-validated until
they are next updated. They continue to function, but you cannot modify them
until they conform to the new schema.

### RBAC permission changes

**Symptom:** The operator logs show `Forbidden` errors after upgrading, and
reconciliation stops for some or all resources.

**Cause:** The new operator version requires additional RBAC permissions that
were not present in the previous version.

**Resolution:**

Ensure you ran `make deploy` (not just updated the Deployment image), as
`make deploy` applies the full Kustomize overlay including updated RBAC
manifests. If you upgraded only the container image, apply the RBAC changes
separately:

```bash
kustomize build config/rbac | kubectl apply -f -
```

With an overlay that watches listed namespaces, run `kubectl apply -k <overlay>`
instead of both commands.

### Operator pod crash-looping after upgrade

**Symptom:** The new operator pod enters `CrashLoopBackOff` immediately after
deployment.

**Cause:** Common causes include missing CRDs, missing RBAC permissions, or
incompatible Kubernetes API versions.

**Resolution:**

```bash
# Check the pod logs for the specific error
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager

# Ensure CRDs are installed for the new version
make install

# Ensure RBAC is up to date
kustomize build config/default | kubectl apply -f -
```

With an overlay that watches listed namespaces, run `kubectl apply -k <overlay>`
instead of the last command.

### Reconciliation lag after upgrade

**Symptom:** After upgrading, existing Memcached instances take several minutes
to reconcile.

**Cause:** This is expected behavior. The new controller manager starts with
empty caches and must re-list and re-watch all relevant resources. The
reconciliation queue processes all existing Memcached CRs, which takes time
proportional to the number of instances.

**Resolution:** No action needed. Monitor the operator logs and wait for all
instances to be reconciled. The operator requeues reconciliation after 10 seconds
for instances that are not yet ready, and after 60 seconds for healthy instances.
