# Troubleshooting

This guide covers common failure scenarios when running the Memcached Operator and provides step-by-step diagnosis and resolution procedures.

---

## 1. Memcached CR Stuck in Progressing State

### Symptom

The Memcached custom resource shows `Progressing=True` and `Available=False` for an extended period. The `readyReplicas` count does not reach the desired `replicas`.

```bash
kubectl get memcached <name> -n <namespace>
# Ready column remains lower than Replicas column
```

### Diagnosis

**Check the CR status conditions:**

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.conditions}' | jq .
```

Look for the `Progressing` condition message, which reports the rollout state (e.g., `Rollout in progress: 0/3 replicas updated`).

**Check the owned StatefulSet:**

```bash
kubectl get statefulset <name> -n <namespace>
kubectl describe statefulset <name> -n <namespace>
```

The StatefulSet has the same name as the Memcached CR. For a CR name longer than 52 characters, the StatefulSet name is shortened (see [serverList](../reference/crd-reference.md#serverlist)); find it by label with `kubectl get statefulset -n <namespace> -l app.kubernetes.io/instance=<name>`.

**Check Pod status:**

```bash
kubectl get pods -n <namespace> -l app.kubernetes.io/name=memcached,app.kubernetes.io/instance=<name>
```

**Check events on the CR and StatefulSet:**

```bash
kubectl describe memcached <name> -n <namespace>
kubectl get events -n <namespace> --field-selector involvedObject.name=<name> --sort-by='.lastTimestamp'
```

**Check operator logs:**

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager
```

### Common Causes and Fixes

**Insufficient cluster resources**

Pods stay in `Pending` state because CPU or memory requests cannot be satisfied.

```bash
kubectl describe pod <pod-name> -n <namespace>
# Look for "Insufficient cpu" or "Insufficient memory" in Events
```

Fix: Reduce resource requests in the CR, add cluster capacity, or scale down other workloads.

```yaml
spec:
  resources:
    requests:
      cpu: 100m      # Lower CPU request
      memory: 128Mi  # Lower memory request
```

**Image pull errors**

Pods show `ImagePullBackOff` or `ErrImagePull`.

```bash
kubectl describe pod <pod-name> -n <namespace>
# Look for "Failed to pull image" in Events
```

Fix: Verify the image name and tag, ensure the image registry is accessible, and check pull secrets if using a private registry.

**Node selector or toleration mismatch**

No nodes match the scheduling constraints.

Fix: Verify that nodes have the required labels and taints. Adjust the pod template or node configuration accordingly.

**Hard anti-affinity with too few nodes**

When `antiAffinityPreset: hard` is set and the cluster has fewer nodes than the requested `replicas`, some pods cannot be scheduled because `requiredDuringSchedulingIgnoredDuringExecution` prevents two Memcached pods from running on the same node.

```bash
kubectl get pods -n <namespace> -l app.kubernetes.io/instance=<name> -o wide
# Pending pods indicate scheduling failure
```

Fix: Either switch to `soft` anti-affinity or add more nodes to the cluster.

```yaml
spec:
  highAvailability:
    antiAffinityPreset: soft
```

---

## 2. Pods CrashLooping

### Symptom

Pods are in `CrashLoopBackOff` status.

```bash
kubectl get pods -n <namespace> -l app.kubernetes.io/instance=<name>
# STATUS shows CrashLoopBackOff
```

### Diagnosis

**Check logs for the memcached container:**

```bash
kubectl logs <pod-name> -n <namespace> -c memcached --previous
```

**Check logs for the exporter sidecar (if monitoring is enabled):**

```bash
kubectl logs <pod-name> -n <namespace> -c exporter --previous
```

**Check if the pod was OOMKilled:**

```bash
kubectl get pod <pod-name> -n <namespace> -o jsonpath='{.status.containerStatuses[*].lastState.terminated.reason}'
```

### Common Causes and Fixes

**maxMemoryMB exceeds container memory limit (OOMKilled)**

Memcached allocates the amount of memory specified by `maxMemoryMB` for item storage. If the container memory limit does not leave enough room for this plus operational overhead (connections, threads, internal structures), the kernel OOM-kills the process.

The validating webhook rejects configurations where `resources.limits.memory < maxMemoryMB + 32Mi`, but if the webhook is bypassed or the limit is only slightly above the threshold, runtime OOM is still possible.

Fix: Ensure the container memory limit is sufficiently above `maxMemoryMB`. A safe guideline is to set the limit to at least `maxMemoryMB + 64Mi`.

```yaml
spec:
  memcached:
    maxMemoryMB: 512
  resources:
    limits:
      memory: 640Mi  # 512Mi + 128Mi headroom
```

**Invalid extraArgs**

The `extraArgs` field passes arguments directly to the memcached process. Unrecognized or conflicting flags cause the process to exit immediately.

```bash
kubectl logs <pod-name> -n <namespace> -c memcached --previous
# Look for "unknown option" or "illegal argument" messages
```

Fix: Remove or correct the invalid arguments in `spec.memcached.extraArgs`. Refer to the [memcached documentation](https://docs.memcached.org/serverguide/configuring/) for valid flags.

**Missing SASL Secret**

When SASL is enabled (`security.sasl.enabled: true`), the operator mounts the Secret referenced by `credentialsSecretRef` at `/etc/memcached/sasl/`. If the Secret does not exist or lacks the `password-file` key, the pod fails to start because the volume mount fails.

```bash
kubectl get secret <secret-name> -n <namespace>
kubectl describe pod <pod-name> -n <namespace>
# Look for "MountVolume.SetUp failed" events
```

Fix: Create the required Secret before applying the CR.

```bash
kubectl create secret generic <secret-name> -n <namespace> \
  --from-file=password-file=/path/to/password-file
```

**Missing TLS Secret**

When TLS is enabled (`security.tls.enabled: true`), the operator mounts the Secret referenced by `certificateSecretRef`, or with `issuerRef` the Secret `<name>-tls` that cert-manager writes, at `/etc/memcached/tls/`. If the Secret does not exist or is missing the required keys (`tls.crt`, `tls.key`), the pod fails to start.

For a Secret that cert-manager has not written yet, see section 9, TLS Certificate from issuerRef Not Issued.

```bash
kubectl get secret <secret-name> -n <namespace>
kubectl describe pod <pod-name> -n <namespace>
# Look for "MountVolume.SetUp failed" events
```

Fix: Create the TLS Secret with the required keys.

```bash
kubectl create secret tls <secret-name> -n <namespace> \
  --cert=/path/to/tls.crt \
  --key=/path/to/tls.key
```

If `clientAuth` is `optional` or `required`, or the deprecated `enableClientCert: true` is set, the Secret must also contain a `ca.crt` key:

```bash
kubectl create secret generic <secret-name> -n <namespace> \
  --from-file=tls.crt=/path/to/tls.crt \
  --from-file=tls.key=/path/to/tls.key \
  --from-file=ca.crt=/path/to/ca.crt
```

---

## 3. ServiceMonitor Not Created

### Symptom

`monitoring.enabled` is set to `true` and `monitoring.serviceMonitor` is configured, but no ServiceMonitor resource exists in the namespace.

```bash
kubectl get servicemonitor -n <namespace>
# No ServiceMonitor for the Memcached instance
```

### Diagnosis

**Verify the CR spec includes the serviceMonitor section:**

The operator only creates a ServiceMonitor when `monitoring.enabled: true` AND `monitoring.serviceMonitor` is present (not nil) in the spec.

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.spec.monitoring}' | jq .
```

**Check the `Degraded` condition and the events of the instance:**

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.conditions[?(@.type=="Degraded")]}' | jq .
kubectl get events -n <namespace> --field-selector reason=ServiceMonitorNotAvailable
```

The reason `ServiceMonitorNotAvailable` and a `Warning` event with the same reason mean that the operator did not find the ServiceMonitor API when it started:

```text
spec.monitoring.serviceMonitor is set, but the monitoring.coreos.com/v1 ServiceMonitor API was not found when the operator started; install the Prometheus Operator CRDs and restart the operator
```

A more serious problem hides this reason: the condition shows `AlreadyExists`, `CertManagerNotAvailable`, `SecretNotFound`, or too few ready replicas first. The event is recorded either way, unless a Certificate or StatefulSet conflict (`AlreadyExists`) stops the pass before the ServiceMonitor.

**Check whether the ServiceMonitor CRD is installed:**

```bash
kubectl get crd servicemonitors.monitoring.coreos.com
```

**Check whether the operator found the ServiceMonitor API at startup:**

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep -i servicemonitor
```

Without the API it logs `ServiceMonitor API not found; spec.monitoring.serviceMonitor will not be reconciled until the operator restarts`.

### Cause

The Prometheus Operator CRDs were not installed when the operator started. The operator looks up the ServiceMonitor API once at startup. When it finds none, it creates no ServiceMonitor and reconciles the other resources of the instance as usual. It does not notice CRDs installed after it started.

### Fix

Install the Prometheus Operator CRDs, then restart the operator. If you use the `kube-prometheus-stack` Helm chart, the CRDs are included automatically. Otherwise, install them manually:

```bash
kubectl apply -f https://raw.githubusercontent.com/prometheus-operator/prometheus-operator/main/example/prometheus-operator-crd/monitoring.coreos.com_servicemonitors.yaml
```

```bash
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

After the restart, the operator creates the ServiceMonitor, and the instance reports `Degraded=False` once nothing else degrades it.

---

## 4. Webhook Admission Errors

### Symptom

Creating or updating a Memcached CR is rejected with a validation error.

```text
Error from server (Invalid): error when creating "memcached.yaml":
admission webhook "vmemcached-v1beta1.kb.io" denied the request: ...
```

### Diagnosis

Read the error message returned by `kubectl`. The validating webhook provides specific field-level error messages that identify the exact issue.

```bash
kubectl apply -f memcached.yaml
# The error message identifies which field failed validation and why
```

### Common Causes and Fixes

**maxMemoryMB exceeds container memory limit**

The webhook validates that `resources.limits.memory >= maxMemoryMB (in bytes) + 32Mi` (operational overhead).

```text
spec.resources.limits.memory: Invalid value: "128Mi": memory limit must be at least 96Mi (maxMemoryMB=64Mi + 32Mi overhead)
```

Fix: Increase `resources.limits.memory` or decrease `maxMemoryMB`.

**minAvailable >= replicas**

The webhook validates that PDB `minAvailable` (when set as an integer) must be strictly less than `replicas`.

```text
spec.highAvailability.podDisruptionBudget.minAvailable: Invalid value: 3: minAvailable (3) must be less than replicas (3)
```

Fix: Set `minAvailable` to a value less than `replicas`.

```yaml
spec:
  replicas: 3
  highAvailability:
    podDisruptionBudget:
      enabled: true
      minAvailable: 2  # Must be < replicas (3)
```

**minAvailable and maxUnavailable both set**

The webhook enforces that `minAvailable` and `maxUnavailable` are mutually exclusive.

Fix: Specify only one of `minAvailable` or `maxUnavailable`.

**Missing Secret references when security features are enabled**

When SASL is enabled, `credentialsSecretRef.name` must be set. When TLS is enabled, `certificateSecretRef.name` or `issuerRef` must be set.

```text
spec.security.sasl.credentialsSecretRef.name: Required value: credentialsSecretRef.name is required when SASL is enabled
spec.security.tls.certificateSecretRef.name: Required value: certificateSecretRef.name or issuerRef is required when TLS is enabled
```

Fix: Provide the required Secret reference name, or for TLS an `issuerRef` that names a cert-manager issuer.

**issuerRef and certificateSecretRef.name both set**

With `issuerRef`, the operator names the TLS Secret `<name>-tls` itself, so the webhook rejects a CR that also sets `certificateSecretRef.name`.

```text
spec.security.tls.issuerRef: Invalid value: "memcached-ca": issuerRef and certificateSecretRef.name are mutually exclusive
```

Fix: Remove one of the two.

**clientAuth contradicts enableClientCert**

`enableClientCert: true` is the deprecated form of `clientAuth: required`, so the webhook rejects it together with `clientAuth: none` or `optional`.

```text
spec.security.tls.clientAuth: Invalid value: "optional": clientAuth "optional" contradicts enableClientCert: true; remove enableClientCert
```

Fix: Remove `enableClientCert`.

**TLS on a memcached version without TLS support**

When TLS is enabled, the webhook rejects an image whose tag names a memcached version below 1.5.13. It reads the tag only when the repository name, the last path segment of the image, is `memcached`.

```text
spec.image: Invalid value: "memcached:1.4.39": TLS needs memcached 1.5.13 or later; the image tag names 1.4.39
```

Fix: Use memcached 1.5.13 or later, such as the default `memcached:1.6`, or disable TLS.

**Warnings about TLS settings**

Some settings are admitted with a warning, which `kubectl` prints as a `Warning:` line:

```text
Warning: spec.image "registry.example/cache:2.0": cannot tell from the image reference whether memcached supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls
Warning: spec.security.tls.enableClientCert is deprecated; use clientAuth: required
```

The first appears when TLS is enabled and the image reference does not tell the memcached version: a digest, no tag, `latest`, `1.5` without a patch number, or a repository name other than `memcached`. Make sure the image runs memcached 1.5.13 or later built with TLS support. For the second, replace `enableClientCert: true` with `clientAuth: required`; the pods are not restarted.

**terminationGracePeriodSeconds <= preStopDelaySeconds**

When graceful shutdown is enabled, `terminationGracePeriodSeconds` must exceed `preStopDelaySeconds` to ensure the preStop hook completes before the kubelet sends SIGKILL.

```text
spec.highAvailability.gracefulShutdown.terminationGracePeriodSeconds: Invalid value: 10: terminationGracePeriodSeconds (10) must exceed preStopDelaySeconds (10)
```

Fix: Increase `terminationGracePeriodSeconds` or decrease `preStopDelaySeconds`.

```yaml
spec:
  highAvailability:
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 10
      terminationGracePeriodSeconds: 30  # Must be > preStopDelaySeconds
```

**Replicas out of range**

The CRD schema enforces `replicas` to be between 0 and 64 (inclusive).

Fix: Set `replicas` to a value within the allowed range.

---

## 5. Operator Not Reconciling

### Symptom

Changes to a Memcached CR (e.g., scaling replicas) are not reflected in the managed StatefulSet, Service, or other resources.

### Diagnosis

**Check the operator pod status:**

```bash
kubectl get pods -n memcached-operator-system
```

**Check operator logs:**

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager --tail=100
```

**Check the operator health endpoints:**

```bash
kubectl port-forward -n memcached-operator-system deployment/memcached-operator-controller-manager 8081:8081
curl http://localhost:8081/healthz
curl http://localhost:8081/readyz
```

**Check RBAC permissions:**

```bash
kubectl auth can-i get statefulsets --as=system:serviceaccount:memcached-operator-system:memcached-operator-controller-manager -n <namespace>
```

### Common Causes and Fixes

**Operator pod not running**

The operator Deployment has zero ready replicas.

```bash
kubectl get deployment memcached-operator-controller-manager -n memcached-operator-system
kubectl describe deployment memcached-operator-controller-manager -n memcached-operator-system
```

Fix: Investigate why the operator pod is not running (image pull issues, resource constraints, crash loop). Check pod events and logs for the specific error.

**RBAC permissions missing**

The operator's ServiceAccount lacks the required ClusterRole/Role bindings to manage the target resources (StatefulSets, Services, PodDisruptionBudgets, NetworkPolicies, ServiceMonitors, Secrets).

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep -i forbidden
```

Fix: Verify that the ClusterRole and ClusterRoleBinding for the operator are correctly applied. Re-apply the operator manifests if necessary. Use this command only for an install that watches all namespaces, because it brings the ClusterRole back:

```bash
kubectl apply -k config/default
```

An operator that watches only listed namespaces needs the Role `<fullname>-manager-role` and the RoleBinding `<fullname>-manager-rolebinding` in each of them. With kustomize, `<fullname>` is `memcached-operator`. When a listed namespace is missing or has no Role, the operator logs `forbidden` after its next start, exits with `timed out waiting for cache to be synced`, and reconciles no namespace.

```bash
kubectl get role,rolebinding --all-namespaces | grep manager-role
```

Fix: Create the missing namespace or remove it from the list. Then run `helm upgrade`, or `kubectl apply -k` with your overlay (see [Missing and Deleted Namespaces](../reference/backend/namespace-scoped-mode.md#missing-and-deleted-namespaces)).

**Operator pod OOMKilled**

The operator container exceeds its memory limit and is restarted. The last termination reason is `OOMKilled`:

```bash
kubectl get pods -n memcached-operator-system -l control-plane=controller-manager \
  -o jsonpath='{.items[*].status.containerStatuses[*].lastState.terminated.reason}'
```

Fix: Raise the memory limit to fit the objects the operator caches. The cache grows with the number of Memcached instances and of Secrets in the watched namespaces; see [Manager Cache](../reference/backend/manager-cache.md#sizing-the-memory-limit) for the bytes per object and where the limit is set.

**Reconcile fails with `exists but is not controlled by Memcached`**

An object of a kind the operator creates (StatefulSet, Service, HorizontalPodAutoscaler, PodDisruptionBudget, NetworkPolicy, ServiceMonitor, or Certificate) already exists with the name the operator would give it, and the Memcached is not its controller.
The operator neither changes nor adopts it, whatever labels it carries. The object is either someone else's or an orphan of an earlier Memcached, for example after `kubectl delete memcached <name> --cascade=orphan`.

The instance reports `Degraded=True` with reason `AlreadyExists`, and the message names each object:

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.conditions[?(@.type=="Degraded")].message}'
```

```text
Objects this Memcached needs exist but are not controlled by it: PodDisruptionBudget my-cache, NetworkPolicy my-cache; delete or rename them
```

A conflict on the Certificate or the StatefulSet stops the pass there: the operator creates, updates, and deletes none of the later resources until it is resolved, and the message does not name their conflicts yet.
After any other conflict the remaining resources are reconciled as usual. A StatefulSet in conflict counts as missing, so the instance reports no ready replicas although the pods of that StatefulSet may run. `Ready` is `False` while the Certificate or the Service is in conflict, also when all replicas are ready.

The reconcile also fails with `<Kind> <namespace>/<name> exists but is not controlled by Memcached <name>`, and a `Warning` event with reason `AlreadyExists` is recorded on the Memcached:

```bash
kubectl get events -n <namespace> --field-selector reason=AlreadyExists
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep "exists but is not controlled by Memcached"
```

Fix: Delete the conflicting object, or create it under another name. An orphan the operator created can instead be [handed over to the Memcached](upgrade.md#an-orphaned-object-can-be-handed-over). For a Certificate, see also section 9, TLS Certificate from issuerRef Not Issued.

Deleting an object that names no Memcached as controller triggers no reconcile; the operator finds the name free on its next retry. The retries back off to about 17 minutes apart. Any change to the Memcached triggers one at once:

```bash
kubectl annotate memcached <name> -n <namespace> retried-at="$(date +%s)" --overwrite
```

If the object is gone and the reason stays after a retry, another error ends the pass before the status is written. Check the operator log.

**Leader election issues**

In multi-replica operator deployments, only the leader instance performs reconciliation. If leader election is stuck (e.g., a stale lease), no reconciliation occurs.

```bash
kubectl get lease -n memcached-operator-system
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep -i "leader"
```

Fix: Delete the stale Lease object to allow a new leader election.

```bash
kubectl delete lease <lease-name> -n memcached-operator-system
```

**CRDs not installed**

The Memcached CRD is not installed in the cluster.

```bash
kubectl get crd memcacheds.memcached.c5c3.io
```

Fix: Install the CRD.

```bash
kubectl apply -k config/crd
```

---

## 6. Metrics Not Available

### Symptom

Prometheus cannot scrape memcached metrics. The exporter target is down or missing from Prometheus targets, or the target is up and reports `memcached_up 0` (see [Exporter Cannot Reach Memcached](#exporter-cannot-reach-memcached)).

### Diagnosis

**Check if the exporter sidecar is running:**

```bash
kubectl get pod <pod-name> -n <namespace> -o jsonpath='{.spec.containers[*].name}'
# Should include "exporter" if monitoring is enabled
```

**Test the metrics endpoint directly:**

```bash
kubectl port-forward <pod-name> -n <namespace> 9150:9150
curl http://localhost:9150/metrics
```

**Check the ServiceMonitor exists and has correct labels:**

```bash
kubectl get servicemonitor <name> -n <namespace> -o yaml
```

**Check Prometheus targets:**

In the Prometheus UI (Status > Targets), look for the memcached target. If it is missing, check that the ServiceMonitor labels match the Prometheus `serviceMonitorSelector`.

**Check the Service exposes the metrics port:**

```bash
kubectl get svc <name> -n <namespace> -o jsonpath='{.spec.ports}' | jq .
# Should include port 9150 named "metrics"
```

### Common Causes and Fixes

**Monitoring not enabled**

The CR does not have `monitoring.enabled: true`.

Fix: Enable monitoring in the CR.

```yaml
spec:
  monitoring:
    enabled: true
    serviceMonitor:
      additionalLabels:
        release: prometheus  # Must match Prometheus serviceMonitorSelector
```

**ServiceMonitor label mismatch**

Prometheus selects ServiceMonitors by label. If the ServiceMonitor's labels do not match the Prometheus `serviceMonitorSelector`, the target is ignored.

```bash
# Check what labels Prometheus expects
kubectl get prometheus -A -o jsonpath='{.items[*].spec.serviceMonitorSelector}' | jq .
```

Fix: Add the required labels via `monitoring.serviceMonitor.additionalLabels`.

```yaml
spec:
  monitoring:
    enabled: true
    serviceMonitor:
      additionalLabels:
        release: prometheus  # Common label for kube-prometheus-stack
```

**NetworkPolicy blocking Prometheus scrapes**

If a NetworkPolicy is enabled, the ingress rules must allow traffic to port 9150 from Prometheus pods.

```bash
kubectl get networkpolicy <name> -n <namespace> -o yaml
```

The operator automatically includes port 9150 in the NetworkPolicy when monitoring is enabled. However, if `allowedSources` is configured, ensure that the Prometheus pods match the allowed peer selectors.

Fix: Add Prometheus pods to the `allowedSources` list.

```yaml
spec:
  security:
    networkPolicy:
      enabled: true
      allowedSources:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: prometheus
```

**Exporter sidecar crashing**

The exporter container may be crashing independently.

```bash
kubectl logs <pod-name> -n <namespace> -c exporter
```

Fix: Check the exporter image is valid and resource limits are sufficient. Increase exporter resources if the container is OOMKilled.

```yaml
spec:
  monitoring:
    enabled: true
    exporterResources:
      requests:
        cpu: 50m
        memory: 32Mi
      limits:
        cpu: 100m
        memory: 64Mi
```

### Exporter Cannot Reach Memcached

Prometheus scrapes the target, but the metrics page shows `memcached_up 0`
instead of the memcached statistics. The exporter has no probes, so the pod
stays ready and the CR stays `Ready=True`. The exporter logs the reason on each
scrape:

```bash
kubectl logs <pod-name> -n <namespace> -c exporter --tail=20
```

| Log message                                        | Cause                                                                                                                  | Fix                                                                                                                                  |
|----------------------------------------------------|------------------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------|
| `client error: unauthenticated`                    | SASL is enabled, and memcached-exporter cannot authenticate to memcached                                               | Disable `spec.monitoring` or `spec.security.sasl`                                                                                    |
| `remote error: tls: unsupported certificate`       | `clientAuth: required`, and the certificate the exporter presents does not allow client authentication                 | With `certificateSecretRef`, issue `tls.crt` with the extended key usages `serverAuth` and `clientAuth`. With `issuerRef`, see below |
| `remote error: tls: unknown certificate authority` | `clientAuth: required`, and the Secret's `ca.crt` does not verify `tls.crt`                                            | Add the CA that signed `tls.crt` to `ca.crt`, which can hold several CA certificates                                                 |
| `unknown long flag '--memcached.tls.enable'`       | TLS is enabled, and `spec.monitoring.exporterImage` is older than v0.11.1. This exporter exits, so the pod crash-loops | Raise `exporterImage` to v0.11.1 or later, or remove it to use the default                                                           |

With `issuerRef`, the operator requests the usage `client auth` when you enable
monitoring or switch to `clientAuth: required`, and cert-manager reissues the
certificate. Until the pods have restarted with it, the exporter presents the
old certificate and logs `unsupported certificate`. Check that the Certificate
has the usage and is ready:

```bash
kubectl get certificate <name>-tls -n <namespace> \
  -o jsonpath='{.spec.usages}{" ready="}{.status.conditions[?(@.type=="Ready")].status}{"\n"}'
```

The webhook rejects a CR that enables monitoring and SASL together:

```text
spec.monitoring.enabled: Invalid value: true: monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate to memcached, so it would report no metrics; disable one of the two
```

An instance that had both before the operator was upgraded keeps running, and
each update of it returns a warning instead.

---

## 7. PDB Blocking Node Drain

### Symptom

`kubectl drain <node>` hangs indefinitely. The drain operation cannot evict Memcached pods because the PodDisruptionBudget prevents it.

```bash
kubectl drain <node> --ignore-daemonsets --delete-emptydir-data
# Hangs with: "Cannot evict pod as it would violate the pod's disruption budget"
```

### Diagnosis

**Check the PDB status:**

```bash
kubectl get pdb <name> -n <namespace>
kubectl describe pdb <name> -n <namespace>
```

Key fields to examine:

- `ALLOWED DISRUPTIONS`: If this is 0, no pods can be evicted.
- `MIN AVAILABLE`: The minimum number of pods that must remain running.
- `CURRENT`: The current number of healthy pods.

```bash
kubectl get pdb <name> -n <namespace> -o jsonpath='{.status}' | jq .
```

### Cause

`minAvailable` is set too high relative to the current `replicas` count. For example, with `replicas: 3` and `minAvailable: 2`, only 1 pod can be disrupted at a time. If two nodes need to be drained simultaneously, the second drain will block.

The validating webhook prevents `minAvailable >= replicas`, but even valid configurations (e.g., `minAvailable: 2` with `replicas: 3`) can cause drain issues when multiple nodes are involved.

### Fix

**Option A: Lower minAvailable**

```yaml
spec:
  highAvailability:
    podDisruptionBudget:
      enabled: true
      minAvailable: 1
```

**Option B: Switch to maxUnavailable**

Using `maxUnavailable` is often more practical for drain operations because it directly controls how many pods can be down simultaneously. Note that `minAvailable` and `maxUnavailable` are mutually exclusive.

```yaml
spec:
  highAvailability:
    podDisruptionBudget:
      enabled: true
      maxUnavailable: 1
```

**Option C: Temporarily disable PDB for maintenance**

Set `podDisruptionBudget.enabled: false` during maintenance windows, then re-enable it after drains are complete.

---

## 8. NetworkPolicy Blocking Client Traffic

### Symptom

Application pods cannot connect to Memcached. Connections to port 11211 time out or are refused.

```bash
# From a client pod:
nc -zv <memcached-service>.<namespace>.svc.cluster.local 11211
# Connection timed out
```

### Diagnosis

**Check if a NetworkPolicy exists:**

```bash
kubectl get networkpolicy <name> -n <namespace>
kubectl describe networkpolicy <name> -n <namespace>
```

**Examine the ingress rules:**

```bash
kubectl get networkpolicy <name> -n <namespace> -o yaml
```

Look at the `spec.ingress[].from` field. If `allowedSources` is configured, only pods matching those selectors can reach the Memcached pods.

**Verify client pod labels:**

```bash
kubectl get pod <client-pod> -n <client-namespace> --show-labels
```

Compare the client pod labels against the `allowedSources` peer selectors in the NetworkPolicy.

### Cause

The `allowedSources` list in `spec.security.networkPolicy` does not include the client application pods. When `allowedSources` is non-empty, the operator creates ingress rules that restrict traffic to only the listed peers.

### Fix

Update the `allowedSources` to include the client pods. The operator supports both `podSelector` (for same-namespace peers) and `namespaceSelector` (for cross-namespace access).

**Allow specific pods by label:**

```yaml
spec:
  security:
    networkPolicy:
      enabled: true
      allowedSources:
        - podSelector:
            matchLabels:
              app: my-application
```

**Allow all pods in a specific namespace:**

```yaml
spec:
  security:
    networkPolicy:
      enabled: true
      allowedSources:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: my-app-namespace
```

**Allow all traffic (remove restrictions):**

Set `allowedSources` to an empty list or omit it entirely. When `allowedSources` is empty, the NetworkPolicy allows ingress from all sources on the Memcached ports.

```yaml
spec:
  security:
    networkPolicy:
      enabled: true
      # allowedSources omitted = all sources allowed on Memcached ports
```

---

## 9. TLS Certificate from issuerRef Not Issued

### Symptom

A Memcached with `spec.security.tls.issuerRef` reports `Degraded=True`, and its pods do not start because the Secret `<name>-tls` does not exist.

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.conditions[?(@.type=="Degraded")]}' | jq .
```

### Diagnosis

**Check the Certificate and its Secret:**

Both are named `<name>-tls`. The operator creates the Certificate, and cert-manager writes the Secret.

```bash
kubectl get certificate <name>-tls -n <namespace>
kubectl get secret <name>-tls -n <namespace>
```

**Check whether the operator found cert-manager at startup:**

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep "cert-manager Certificate API"
```

### Common Causes and Fixes

**Degraded with reason `CertManagerNotAvailable`**

The operator looks up the cert-manager Certificate API once at startup. When it finds none, it logs `cert-manager Certificate API not found; spec.security.tls.issuerRef will not be reconciled until the operator restarts`, creates no Certificate, and reports `Degraded=True` with reason `CertManagerNotAvailable` for every Memcached with `issuerRef`, ahead of `SecretNotFound`.
Only `AlreadyExists` ranks higher. The message reads:

```text
spec.security.tls.issuerRef is set, but the cert-manager.io/v1 Certificate API was not found when the operator started; install cert-manager and restart the operator
```

Fix: Install cert-manager (see [Installation](installation.md)), then restart the operator. It does not notice cert-manager installed after it started.

```bash
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

**Degraded with reason `SecretNotFound` for `<name>-tls`**

The Certificate exists, but cert-manager has not issued it yet, so the Secret is missing. The condition message reads `Referenced Secrets not found: <name>-tls`. The operator does not copy the Certificate's status; read it from the Certificate:

```bash
kubectl describe certificate <name>-tls -n <namespace>
```

Its `Ready` condition and events say why issuance is pending. Also check that the issuer named in `issuerRef` exists and is ready:

```bash
kubectl get issuer <issuer> -n <namespace>   # kind: Issuer
kubectl get clusterissuer <issuer>           # kind: ClusterIssuer
```

Fix: Correct the issuer or `issuerRef`. Once cert-manager writes the Secret, the operator reconciles the Memcached and the pods start.

**Certificate `<name>-tls` exists but is not controlled by the Memcached**

A Certificate named `<name>-tls` already exists and the Memcached is not its controller, for example one created by hand. The operator never adopts or changes it.
The reconcile stops before the StatefulSet with `Certificate <namespace>/<name>-tls exists but is not controlled by Memcached <name>`. The instance reports `Degraded=True` with reason `AlreadyExists` and `Ready=False`, and a `Warning` event with reason `AlreadyExists` is recorded on the Memcached:

```bash
kubectl get events -n <namespace> --field-selector reason=AlreadyExists
kubectl get certificate <name>-tls -n <namespace> -o jsonpath='{.metadata.ownerReferences}'
```

Fix: Delete the conflicting Certificate. cert-manager keeps its Secret by default. The operator creates its own Certificate on its next retry, which any change to the Memcached triggers at once (see section 5, Operator Not Reconciling). A Memcached without `issuerRef` leaves such a Certificate alone.

---

## General Debugging Tips

### Checking Operator Logs

The operator logs contain detailed information about reconciliation activity.
Each line is a JSON object with `level`, `ts`, `logger`, and `msg` fields:

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager -f
```

Filter for a specific Memcached instance:

```bash
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager -c manager | grep '"name":"<instance-name>"'
```

The operator logs at info level. To see debug-level lines, raise the level. With
Helm:

```bash
helm upgrade memcached-operator oci://ghcr.io/c5c3/charts/memcached-operator \
  --version <version> \
  --set logLevel=debug
```

With Kustomize, add `--zap-log-level=debug` to the manager's arguments with the
JSON patch shown in [Operator Logging](../reference/backend/operator-logging.md#kustomize), which lists every
logging flag.

### Inspecting Managed Resources

All resources created by the operator carry standard labels. Use them to find all resources for a given instance:

```bash
kubectl get all,pdb,networkpolicy -n <namespace> \
  -l app.kubernetes.io/name=memcached,app.kubernetes.io/instance=<name>

# Only where the ServiceMonitor CRD is installed
kubectl get servicemonitor -n <namespace> \
  -l app.kubernetes.io/name=memcached,app.kubernetes.io/instance=<name>
```

### Checking Owner References

Every managed resource has an `ownerReference` pointing to the parent Memcached CR. This ensures garbage collection when the CR is deleted, and the operator changes or deletes only objects that name the CR as their controller:

```bash
kubectl get statefulset <name> -n <namespace> -o jsonpath='{.metadata.ownerReferences}' | jq .
```

### Verifying Webhook Configuration

If webhook admission fails unexpectedly, verify the webhook configuration:

```bash
kubectl get validatingwebhookconfigurations
kubectl get mutatingwebhookconfigurations
```

Check that the webhook CA bundle is valid and that the cert-manager Certificate is in a `Ready` state:

```bash
kubectl get certificate -n memcached-operator-system
```
