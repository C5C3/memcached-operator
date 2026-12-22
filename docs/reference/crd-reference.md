# CRD Reference

Complete field reference for the `Memcached` Custom Resource Definition.

---

## Resource Info

| Property     | Value                                                |
|--------------|------------------------------------------------------|
| API Group    | `memcached.c5c3.io`                                  |
| API Version  | `v1beta1` (storage version), `v1alpha1` (deprecated) |
| Kind         | `Memcached`                                          |
| List Kind    | `MemcachedList`                                      |
| Scope        | Namespaced                                           |
| Subresources | `status`                                             |

---

## MemcachedSpec

`MemcachedSpec` defines the desired state of a Memcached instance.

| Field              | Type                                                                                                                | Default           | Validation    | Description                                                                         |
|--------------------|---------------------------------------------------------------------------------------------------------------------|-------------------|---------------|-------------------------------------------------------------------------------------|
| `replicas`         | `*int32`                                                                                                            | `1`               | min=0, max=64 | Number of Memcached pods                                                            |
| `image`            | `*string`                                                                                                           | `"memcached:1.6"` | --            | Container image for the Memcached server                                            |
| `resources`        | [`*ResourceRequirements`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/#resources) | --                | --            | CPU/memory requests and limits for the Memcached container                          |
| `memcached`        | [`*MemcachedConfig`](#memcachedconfig)                                                                              | --                | --            | Memcached server configuration parameters                                           |
| `highAvailability` | [`*HighAvailabilitySpec`](#highavailabilityspec)                                                                    | --                | --            | High-availability settings (anti-affinity, PDB, topology spread, graceful shutdown) |
| `monitoring`       | [`*MonitoringSpec`](#monitoringspec)                                                                                | --                | --            | Monitoring and metrics configuration                                                |
| `security`         | [`*SecuritySpec`](#securityspec)                                                                                    | --                | --            | Security settings (security contexts, SASL, TLS, NetworkPolicy)                     |
| `autoscaling`      | [`*AutoscalingSpec`](#autoscalingspec)                                                                              | --                | --            | Horizontal pod autoscaling configuration                                            |
| `service`          | [`*ServiceSpec`](#servicespec)                                                                                      | --                | --            | Configuration for the headless Service                                              |

---

## MemcachedConfig

`MemcachedConfig` defines the Memcached server runtime configuration. Each field maps to a memcached command-line flag.

| Field            | Type       | Default | Validation               | Memcached Flag | Description                                                                |
|------------------|------------|---------|--------------------------|----------------|----------------------------------------------------------------------------|
| `maxMemoryMB`    | `int32`    | `64`    | min=16, max=65536        | `-m`           | Maximum memory for item storage in megabytes                               |
| `maxConnections` | `int32`    | `1024`  | min=1, max=65536         | `-c`           | Maximum number of simultaneous connections                                 |
| `threads`        | `int32`    | `4`     | min=1, max=128           | `-t`           | Number of worker threads                                                   |
| `maxItemSize`    | `string`   | `"1m"`  | pattern=`^[0-9]+(k\|m)$` | `-I`           | Maximum size of an item (e.g., `"1m"`, `"2m"`, `"512k"`)                   |
| `verbosity`      | `int32`    | `0`     | min=0, max=2             | `-v` / `-vv`   | Logging verbosity level (0=none, 1=verbose, 2=very verbose)                |
| `extraArgs`      | `[]string` | `[]`    | --                       | (raw)          | Additional command-line arguments passed directly to the Memcached process |

### Verbosity Mapping

| Value | Memcached Flag | Effect               |
|-------|----------------|----------------------|
| `0`   | (none)         | No verbose logging   |
| `1`   | `-v`           | Verbose logging      |
| `2`   | `-vv`          | Very verbose logging |

---

## HighAvailabilitySpec

`HighAvailabilitySpec` defines high-availability settings for Memcached pods.

| Field                       | Type                                                                                                                      | Default  | Validation           | Description                                                     |
|-----------------------------|---------------------------------------------------------------------------------------------------------------------------|----------|----------------------|-----------------------------------------------------------------|
| `antiAffinityPreset`        | `*AntiAffinityPreset`                                                                                                     | `"soft"` | enum: `soft`, `hard` | Controls pod anti-affinity scheduling preset                    |
| `topologySpreadConstraints` | [`[]TopologySpreadConstraint`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/#scheduling) | --       | --                   | Defines how pods are spread across topology domains             |
| `podDisruptionBudget`       | [`*PDBSpec`](#pdbspec)                                                                                                    | --       | --                   | PodDisruptionBudget configuration                               |
| `gracefulShutdown`          | [`*GracefulShutdownSpec`](#gracefulshutdownspec)                                                                          | --       | --                   | Configures preStop lifecycle hooks and termination grace period |

### AntiAffinityPreset Values

| Value  | Scheduling Rule                                   | Behavior                                                                              |
|--------|---------------------------------------------------|---------------------------------------------------------------------------------------|
| `soft` | `preferredDuringSchedulingIgnoredDuringExecution` | Best-effort spreading; pods prefer different nodes but can be co-located if necessary |
| `hard` | `requiredDuringSchedulingIgnoredDuringExecution`  | Strict spreading; pods must be on different nodes                                     |

---

## GracefulShutdownSpec

`GracefulShutdownSpec` defines the graceful shutdown configuration, allowing in-flight connections to drain before pod termination.

| Field                           | Type    | Default | Validation     | Description                                                                                                                                |
|---------------------------------|---------|---------|----------------|--------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`                       | `bool`  | `false` | --             | Controls whether graceful shutdown is configured                                                                                           |
| `preStopDelaySeconds`           | `int32` | `10`    | min=1, max=300 | Number of seconds the preStop hook sleeps to allow connection draining                                                                     |
| `terminationGracePeriodSeconds` | `int64` | `30`    | min=1, max=600 | Duration in seconds the pod needs to terminate gracefully. Must exceed `preStopDelaySeconds` to allow the hook to complete before SIGKILL. |

---

## PDBSpec

`PDBSpec` defines the PodDisruptionBudget configuration. When enabled, a PDB is created to guarantee a minimum number of pods remain available during voluntary disruptions (node drains, upgrades).

| Field            | Type           | Default | Validation | Description                                                                                                                                                                                                                     |
|------------------|----------------|---------|------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`        | `bool`         | `false` | --         | Controls whether a PodDisruptionBudget is created                                                                                                                                                                               |
| `minAvailable`   | `*IntOrString` | --      | --         | Minimum number of pods that must be available during disruption. Can be an absolute number (e.g., `1`) or a percentage (e.g., `"50%"`). The controller defaults to `1` when neither `minAvailable` nor `maxUnavailable` is set. |
| `maxUnavailable` | `*IntOrString` | --      | --         | Maximum number of pods that can be unavailable during disruption. Can be an absolute number or a percentage.                                                                                                                    |

> **Note:** Only one of `minAvailable` or `maxUnavailable` should be set. If both are specified, the behavior follows the standard Kubernetes PDB semantics.

---

## MonitoringSpec

`MonitoringSpec` defines monitoring and metrics configuration. When enabled, a Prometheus `memcached-exporter` sidecar is injected into the Memcached pods.

| Field               | Type                                                                                                                | Default                             | Validation | Description                                                          |
|---------------------|---------------------------------------------------------------------------------------------------------------------|-------------------------------------|------------|----------------------------------------------------------------------|
| `enabled`           | `bool`                                                                                                              | `false`                             | --         | Controls whether monitoring is active (enables the exporter sidecar) |
| `exporterImage`     | `*string`                                                                                                           | `"prom/memcached-exporter:v0.15.4"` | --         | Container image for the memcached-exporter sidecar                   |
| `exporterResources` | [`*ResourceRequirements`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/#resources) | --                                  | --         | Resource requests/limits for the exporter sidecar container          |
| `serviceMonitor`    | [`*ServiceMonitorSpec`](#servicemonitorspec)                                                                        | --                                  | --         | Prometheus ServiceMonitor resource configuration                     |

With TLS enabled, the exporter connects to memcached over TLS, which needs memcached-exporter v0.11.1 or later. With `clientAuth: required` it presents the server's certificate as its client certificate. Monitoring cannot be combined with [SASL](#saslspec), because memcached-exporter cannot authenticate to memcached. See [Exporter Sidecar Injection](backend/exporter-sidecar-injection.md#tls).

---

## ServiceMonitorSpec

`ServiceMonitorSpec` defines the Prometheus ServiceMonitor configuration. The operator creates the ServiceMonitor only when it found the `monitoring.coreos.com/v1` ServiceMonitor API at startup. Otherwise the instance reports `Degraded` with reason `ServiceMonitorNotAvailable`. After you install the Prometheus Operator CRDs, restart the operator (see [Installation](../how-to/installation.md)).

| Field              | Type                | Default | Validation | Description                                                                     |
|--------------------|---------------------|---------|------------|---------------------------------------------------------------------------------|
| `additionalLabels` | `map[string]string` | --      | --         | Extra labels added to the ServiceMonitor resource (e.g., `release: prometheus`) |
| `interval`         | `string`            | `"30s"` | --         | Prometheus scrape interval                                                      |
| `scrapeTimeout`    | `string`            | `"10s"` | --         | Prometheus scrape timeout                                                       |

---

## SecuritySpec

`SecuritySpec` defines security settings for Memcached, including pod/container security contexts, authentication, encryption, and network policy.

| Field                      | Type                                                                                                                     | Default | Validation | Description                                               |
|----------------------------|--------------------------------------------------------------------------------------------------------------------------|---------|------------|-----------------------------------------------------------|
| `podSecurityContext`       | [`*PodSecurityContext`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/#security-context) | --      | --         | Security context applied at the pod level                 |
| `containerSecurityContext` | [`*SecurityContext`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/pod-v1/#security-context-1)  | --      | --         | Security context applied to the Memcached container       |
| `sasl`                     | [`*SASLSpec`](#saslspec)                                                                                                 | --      | --         | Optional SASL authentication configuration                |
| `tls`                      | [`*TLSSpec`](#tlsspec)                                                                                                   | --      | --         | Optional TLS encryption configuration                     |
| `networkPolicy`            | [`*NetworkPolicySpec`](#networkpolicyspec)                                                                               | --      | --         | Kubernetes NetworkPolicy configuration for Memcached pods |

---

## SASLSpec

`SASLSpec` defines SASL authentication configuration. When enabled, the operator mounts the credentials Secret into the container and adds the `-S` flag to Memcached.

| Field                  | Type                                                                                                                     | Default | Validation | Description                                                                                                                             |
|------------------------|--------------------------------------------------------------------------------------------------------------------------|---------|------------|-----------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`              | `bool`                                                                                                                   | `false` | --         | Controls whether SASL authentication is active                                                                                          |
| `credentialsSecretRef` | [`LocalObjectReference`](https://kubernetes.io/docs/reference/kubernetes-api/common-definitions/local-object-reference/) | --      | --         | Reference to the Secret containing SASL credentials. The Secret must contain a `password-file` key with the SASL password file content. |

---

## TLSSpec

`TLSSpec` defines TLS encryption configuration. When enabled, the operator mounts the certificate Secret and starts memcached with `-Z`, `-o ssl_chain_cert`, and `-o ssl_key`, and for client authentication also `-o ssl_ca_cert` and `-o ssl_verify_mode`.
The certificate comes from a Secret named in `certificateSecretRef`, or from a cert-manager Certificate the operator reconciles for `issuerRef`. See [TLS Encryption](backend/tls-encryption.md).

| Field                  | Type                                                                                                                     | Default | Validation                           | Description                                                                                                                                                                                   |
|------------------------|--------------------------------------------------------------------------------------------------------------------------|---------|--------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`              | `bool`                                                                                                                   | `false` | --                                   | Controls whether TLS encryption is active                                                                                                                                                     |
| `certificateSecretRef` | [`LocalObjectReference`](https://kubernetes.io/docs/reference/kubernetes-api/common-definitions/local-object-reference/) | --      | --                                   | Secret with `tls.crt`, `tls.key`, and, for `clientAuth` `optional` or `required`, `ca.crt`. Mutually exclusive with `issuerRef`.                                                              |
| `issuerRef`            | [`*TLSIssuerRef`](#tlsissuerref)                                                                                         | --      | --                                   | cert-manager issuer for the server certificate. The operator reconciles the Certificate `<name>-tls`; the pods mount its Secret `<name>-tls`. Mutually exclusive with `certificateSecretRef`. |
| `clientAuth`           | `*TLSClientAuth`                                                                                                         | --      | enum: `none`, `optional`, `required` | How Memcached treats client certificates (see [modes](#client-authentication-modes)). Unset means `required` when `enableClientCert` is `true`, and `none` otherwise.                         |
| `enableClientCert`     | `bool`                                                                                                                   | `false` | --                                   | **Deprecated**: use `clientAuth: required`. With `clientAuth` unset, `true` means `required`. Rejected together with `clientAuth` `none` or `optional`.                                       |

`issuerRef` needs cert-manager. The operator looks for the `cert-manager.io/v1` Certificate API when it starts; without it, the CR reports `Degraded` with reason `CertManagerNotAvailable` until cert-manager is installed and the operator restarts.

### Client Authentication Modes

| Value      | Memcached Options                                               | Client Without a Certificate | Client With a Certificate `ca.crt` Does Not Verify |
|------------|-----------------------------------------------------------------|------------------------------|----------------------------------------------------|
| `none`     | (none)                                                          | Accepted                     | Not asked for a certificate                        |
| `optional` | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=1` | Accepted                     | Refused                                            |
| `required` | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=2` | Refused                      | Refused                                            |

---

## TLSIssuerRef

`TLSIssuerRef` names the cert-manager issuer that signs the server certificate. `kind` and `group` are free strings, so an external issuer with its own kind and group works.

| Field   | Type     | Default             | Validation            | Description                                             |
|---------|----------|---------------------|-----------------------|---------------------------------------------------------|
| `name`  | `string` | --                  | required, minLength=1 | Name of the issuer                                      |
| `kind`  | `string` | `"Issuer"`          | --                    | Kind of the issuer, such as `Issuer` or `ClusterIssuer` |
| `group` | `string` | `"cert-manager.io"` | --                    | API group of the issuer                                 |

The Certificate covers the instance's Service names and, through two wildcards, the per-pod names in [`serverList`](#serverlist): `<name>`, `<name>.<namespace>`, `<name>.<namespace>.svc`, `<name>.<namespace>.svc.cluster.local`, `*.<name>.<namespace>.svc`, and `*.<name>.<namespace>.svc.cluster.local`. Its duration, renewal, and key settings are cert-manager's defaults.

---

## NetworkPolicySpec

`NetworkPolicySpec` defines the Kubernetes NetworkPolicy configuration for Memcached. When enabled, a NetworkPolicy is created that restricts ingress traffic to the Memcached port (11211).

> **Note:** In the CRD, `NetworkPolicySpec` is nested under `spec.security.networkPolicy`, not at the top level.

| Field            | Type                                                                                                                               | Default | Validation | Description                                                                                                                                        |
|------------------|------------------------------------------------------------------------------------------------------------------------------------|---------|------------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`        | `bool`                                                                                                                             | `false` | --         | Controls whether a NetworkPolicy is created                                                                                                        |
| `allowedSources` | [`[]NetworkPolicyPeer`](https://kubernetes.io/docs/reference/kubernetes-api/policy-resources/network-policy-v1/#NetworkPolicyPeer) | --      | --         | List of peers allowed to access Memcached. When empty or nil, all sources are allowed. Supports `podSelector`, `namespaceSelector`, and `ipBlock`. |

---

## AutoscalingSpec

`AutoscalingSpec` defines horizontal pod autoscaling configuration. When `enabled` is `true`, the operator creates an HPA targeting the Memcached StatefulSet and `spec.replicas` must not be set (they are mutually exclusive).

| Field         | Type                                                                                                                                       | Default | Validation | Description                                                                                                                         |
|---------------|--------------------------------------------------------------------------------------------------------------------------------------------|---------|------------|-------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`     | `bool`                                                                                                                                     | `false` | --         | Controls whether horizontal pod autoscaling is active                                                                               |
| `minReplicas` | `*int32`                                                                                                                                   | --      | min=1      | Lower limit for the number of replicas. When nil, the HPA default (1) is used                                                       |
| `maxReplicas` | `int32`                                                                                                                                    | --      | min=1      | Upper limit for the number of replicas                                                                                              |
| `metrics`     | [`[]MetricSpec`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/horizontal-pod-autoscaler-v2/#MetricSpec)          | --      | --         | Specifications for calculating desired replica count. Defaulted to 80% CPU utilization when empty and autoscaling is enabled        |
| `behavior`    | [`*HorizontalPodAutoscalerBehavior`](https://kubernetes.io/docs/reference/kubernetes-api/workload-resources/horizontal-pod-autoscaler-v2/) | --      | --         | Scaling behavior for Up and Down directions. Defaulted to a 300s scaleDown stabilization window when nil and autoscaling is enabled |

> **Note:** When `autoscaling.enabled` is `true`, `spec.replicas` must not be set. The validation webhook rejects CRs where both are specified.

---

## ServiceSpec

`ServiceSpec` defines configuration for the headless Service created for each Memcached instance.

| Field         | Type                | Default | Validation | Description                                      |
|---------------|---------------------|---------|------------|--------------------------------------------------|
| `annotations` | `map[string]string` | --      | --         | Custom annotations added to the Service metadata |

---

## MemcachedStatus

`MemcachedStatus` defines the observed state of a Memcached instance. The status is updated by the controller during each reconciliation cycle.

| Field                | Type                 | Description                                                                                                                                                                                                                                                                                                       |
|----------------------|----------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `conditions`         | `[]metav1.Condition` | Standard Kubernetes conditions representing the latest available observations of the Memcached instance's state. Uses merge-patch with `type` as the merge key. See [Status Conditions](#status-conditions) below.                                                                                                |
| `readyReplicas`      | `int32`              | Number of Memcached pods that are ready                                                                                                                                                                                                                                                                           |
| `observedGeneration` | `int64`              | Most recent generation observed by the controller. Clients can compare this to `metadata.generation` to determine if the status is up-to-date with the latest spec changes.                                                                                                                                       |
| `serverList`         | `[]string`           | One `host:port` entry per pod, `<statefulset>-<i>.<name>.<namespace>.svc:11211`, ordered by pod index. Follows the StatefulSet replica count, not pod readiness; `nil` when the instance has zero replicas or `Degraded` names its StatefulSet or Service (`AlreadyExists`). See [serverList](#serverlist) below. |

### Status Conditions

| Condition Type | Status Values    | Description                                                                                                                                                                                                                                                                                                                                       |
|----------------|------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `Available`    | `True` / `False` | `True` when the StatefulSet has at least one ready pod                                                                                                                                                                                                                                                                                            |
| `Progressing`  | `True` / `False` | `True` when a rollout or scale operation is in progress                                                                                                                                                                                                                                                                                           |
| `Degraded`     | `True` / `False` | `True` when fewer replicas than desired are ready, an object the instance needs is not controlled by the Memcached (`AlreadyExists`), a referenced Secret is missing (`SecretNotFound`), or the operator found no cert-manager (`CertManagerNotAvailable`) or no ServiceMonitor API (`ServiceMonitorNotAvailable`) at startup that the spec needs |
| `Ready`        | `True` / `False` | `True` when all desired replicas are ready, `desiredReplicas > 0`, and the Memcached controls the Service and the Certificate it needs. See [Ready Condition](#ready-condition) below                                                                                                                                                             |

#### Ready Condition

The `Ready` condition indicates whether the Memcached instance is fully operational. It follows the replica counts and does not look at the `Available`, `Progressing`, and `Degraded` conditions. A Service or a Certificate that exists but is not controlled by the Memcached keeps it `False`.

| Status  | Reason              | When                                                                                                                                                           |
|---------|---------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `True`  | `MemcachedReady`    | `readyReplicas == desiredReplicas` **and** `desiredReplicas > 0`, without a conflict on the Service or the Certificate                                         |
| `False` | `MemcachedNotReady` | `readyReplicas < desiredReplicas`, or `desiredReplicas == 0`, or StatefulSet not created, or the Service or the Certificate is not controlled by the Memcached |

The condition message provides a human-readable description of the current state (e.g., `"All 3 replicas are ready"`, `"2/3 replicas are ready"`, `"Instance has zero desired replicas"`, `"Service is not controlled by this Memcached"`).

A conflict on another object (HorizontalPodAutoscaler, PodDisruptionBudget, ServiceMonitor, or NetworkPolicy) sets `Degraded` but leaves `Ready` to the replica counts. For the message of `Degraded` and the way out, see section 5, Operator Not Reconciling, in [Troubleshooting](../how-to/troubleshooting.md).

#### serverList

The `serverList` field holds one address per Memcached pod, so a client library can hash keys over the pods directly. The controller computes it on every reconciliation cycle from the StatefulSet that runs the pods. Each entry has the format:

```text
<statefulset>-<i>.<name>.<namespace>.svc:11211
```

| Part            | Meaning                                                                        |
|-----------------|--------------------------------------------------------------------------------|
| `<statefulset>` | Name of the StatefulSet that runs the pods (see the naming rule below)         |
| `<i>`           | Pod index, from `0` to `replicas - 1`                                          |
| `<name>`        | Name of the Memcached resource, which is also the name of its headless Service |
| `<namespace>`   | Namespace of the Memcached resource                                            |
| `11211`         | Memcached port. The entry uses `11211` also when TLS is enabled                |

The headless Service governs the StatefulSet, so every pod gets a DNS name that stays the same when the pod restarts. A pod's name resolves once the pod is ready.

The list follows these rules:

- The entries are ordered by pod index, starting at `0`.
- The number of entries equals the replica count of the StatefulSet (its `spec.replicas`, or `1` when that is unset). When autoscaling is enabled, the list grows and shrinks with the replica count the HPA sets.
- Pod readiness does not change the list. A pod that is starting or restarting keeps its entry, and the `Ready` condition can be `False` while the list is complete.
- The list is empty (`nil`) when the instance has zero replicas, when the StatefulSet does not exist yet, and while the `Degraded` condition names the StatefulSet or the headless Service with reason `AlreadyExists`. Without control of that Service the operator cannot vouch that the per-pod names resolve.

The StatefulSet name equals the Memcached name when the name has at most 52 characters. A longer name is shortened to its first 43 characters, followed by `-` and the first 8 hex characters of the SHA-256 of the full name, which gives 52 characters in total. The `<name>` part of each entry is always the full Memcached name.

The limit exists because Kubernetes labels every StatefulSet pod with `controller-revision-hash: <statefulset>-<hash>`, where the hash has up to 10 characters, and label values are limited to 63 characters. A longer StatefulSet name could not create pods.

For a Memcached named `prod-cache` in the namespace `production` with 3 replicas, the status contains:

```yaml
status:
  serverList:
    - prod-cache-0.prod-cache.production.svc:11211
    - prod-cache-1.prod-cache.production.svc:11211
    - prod-cache-2.prod-cache.production.svc:11211
```

---

## Printer Columns

When using `kubectl get memcached`, the following columns are displayed:

| Column     | Source                        | Type    | Description                         |
|------------|-------------------------------|---------|-------------------------------------|
| `Replicas` | `.spec.replicas`              | integer | Number of desired Memcached pods    |
| `Ready`    | `.status.readyReplicas`       | integer | Number of ready Memcached pods      |
| `Age`      | `.metadata.creationTimestamp` | date    | Time since the resource was created |

---

## Webhook Behavior

The operator registers a **defaulting webhook** (mutating) and a **validation webhook** (validating) for `Memcached` resources. Both webhooks run on `create` and `update` operations.

### Defaulting Rules

The defaulting webhook sets values for omitted fields before the resource is persisted. Fields with CRD-level defaults (via `+kubebuilder:default`) are handled by the API server; the webhook handles pointer fields and conditional defaults.

| Field                                          | Default                             | Condition                                            |
|------------------------------------------------|-------------------------------------|------------------------------------------------------|
| `spec.replicas`                                | `1`                                 | When nil                                             |
| `spec.image`                                   | `"memcached:1.6"`                   | When nil                                             |
| `spec.memcached.maxMemoryMB`                   | `64`                                | When 0 (section initialized if nil)                  |
| `spec.memcached.maxConnections`                | `1024`                              | When 0                                               |
| `spec.memcached.threads`                       | `4`                                 | When 0                                               |
| `spec.memcached.maxItemSize`                   | `"1m"`                              | When empty                                           |
| `spec.monitoring.exporterImage`                | `"prom/memcached-exporter:v0.15.4"` | When nil (only if `monitoring` section exists)       |
| `spec.monitoring.serviceMonitor.interval`      | `"30s"`                             | When empty (only if `serviceMonitor` section exists) |
| `spec.monitoring.serviceMonitor.scrapeTimeout` | `"10s"`                             | When empty (only if `serviceMonitor` section exists) |
| `spec.highAvailability.antiAffinityPreset`     | `"soft"`                            | When nil (only if `highAvailability` section exists) |
| `spec.autoscaling.metrics`                     | CPU utilization at 80%              | When empty (only if `autoscaling` is enabled)        |
| `spec.autoscaling.behavior`                    | scaleDown stabilization 300s        | When nil (only if `autoscaling` is enabled)          |

### Validation Rules

The validation webhook enforces cross-field constraints that cannot be expressed with kubebuilder markers alone.

| Rule                                | Condition                                                       | Error                                                                                                                                |
|-------------------------------------|-----------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------------------|
| Memory limit sufficient             | `resources.limits.memory` is set and `memcached` section exists | `resources.limits.memory` must be at least `maxMemoryMB + 32Mi` (operational overhead for connections, threads, internal structures) |
| PDB mutual exclusivity              | PDB is enabled                                                  | `minAvailable` and `maxUnavailable` cannot both be set                                                                               |
| PDB requires a budget field         | PDB is enabled                                                  | One of `minAvailable` or `maxUnavailable` must be set                                                                                |
| PDB minAvailable < replicas         | PDB is enabled with integer `minAvailable`                      | `minAvailable` must be strictly less than `replicas`                                                                                 |
| Graceful shutdown timing            | Graceful shutdown is enabled                                    | `terminationGracePeriodSeconds` must exceed `preStopDelaySeconds`                                                                    |
| SASL secret required                | `security.sasl.enabled` is `true`                               | `credentialsSecretRef.name` must be non-empty                                                                                        |
| TLS certificate source              | `security.tls.enabled` is `true`                                | One of `certificateSecretRef.name` and `issuerRef` must be set                                                                       |
| TLS certificate source exclusive    | `security.tls.enabled` is `true`                                | `certificateSecretRef.name` and `issuerRef` are mutually exclusive                                                                   |
| clientAuth matches enableClientCert | `security.tls.enableClientCert` is `true`                       | `clientAuth` must be unset or `required`                                                                                             |
| Memcached version for TLS           | `security.tls.enabled` is `true`                                | The image tag must not name a memcached version below 1.5.13                                                                         |
| Monitoring excludes SASL            | `monitoring.enabled` and `security.sasl.enabled` are `true`     | Monitoring cannot be combined with SASL, unless the stored instance already has both (then a warning)                                |
| Replicas/autoscaling mutex          | `autoscaling.enabled` is `true`                                 | `spec.replicas` must not be set                                                                                                      |
| minReplicas <= maxReplicas          | `autoscaling.enabled` is `true` with `minReplicas` set          | `minReplicas` must not exceed `maxReplicas`                                                                                          |
| CPU request for HPA                 | `autoscaling.enabled` with CPU utilization metric               | `resources.requests.cpu` must be set                                                                                                 |

The image check reads `spec.image`, or `memcached:1.6` when it is not set, and judges the tag only when the image's repository name, the last path segment, is `memcached`. A digest reference, a reference without a tag, a tag that does not start with a version, `1.5` without a patch number, and an image with another repository name get no verdict.

### Validation Warnings

The validation webhook admits these CRs and returns a warning, which `kubectl` prints:

| Condition                                                                                                          | Warning                                                                                                                                                                                                                                               |
|--------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Update of an instance that already had `monitoring.enabled` and `security.sasl.enabled` set to `true`              | `spec.monitoring.enabled: memcached-exporter cannot authenticate to memcached, so this instance reports no metrics while spec.security.sasl is enabled; disable one of the two`                                                                       |
| `security.tls.enableClientCert` is `true`                                                                          | `spec.security.tls.enableClientCert is deprecated; use clientAuth: required`                                                                                                                                                                          |
| `security.tls.enabled` is `true` and the image check gives no verdict                                              | `spec.image "<image>": cannot tell from the image reference whether memcached supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls`                                                                                |
| `monitoring.enabled` and `security.tls.enabled` are `true`, with `clientAuth: required` and `certificateSecretRef` | `spec.monitoring.enabled: with clientAuth "required" the exporter presents tls.crt from Secret "<name>" to memcached; unless that certificate allows client authentication and is signed by the Secret's ca.crt, the exporter reports memcached_up 0` |

---

## Examples

### Minimal

The simplest valid `Memcached` resource. All fields use their defaults (1 replica, `memcached:1.6` image, 64MB memory, 1024 max connections, 4 threads).

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: basic-cache
  namespace: default
spec: {}
```

### Full

A comprehensive example of the available fields. SASL is commented out, because it cannot be combined with monitoring.

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: prod-cache
  namespace: production
spec:
  replicas: 3
  image: memcached:1.6
  resources:
    requests:
      cpu: 250m
      memory: 256Mi
    limits:
      cpu: "1"
      memory: 512Mi

  memcached:
    maxMemoryMB: 256
    maxConnections: 2048
    threads: 4
    maxItemSize: "2m"
    verbosity: 0
    extraArgs: []

  highAvailability:
    antiAffinityPreset: soft
    topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: topology.kubernetes.io/zone
        whenUnsatisfiable: ScheduleAnyway
    podDisruptionBudget:
      enabled: true
      minAvailable: 1
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 10
      terminationGracePeriodSeconds: 30

  monitoring:
    enabled: true
    exporterImage: prom/memcached-exporter:v0.15.4
    exporterResources:
      requests:
        cpu: 50m
        memory: 32Mi
      limits:
        cpu: 100m
        memory: 64Mi
    serviceMonitor:
      additionalLabels:
        release: prometheus
      interval: 30s
      scrapeTimeout: 10s

  security:
    podSecurityContext:
      runAsNonRoot: true
      runAsUser: 11211
      runAsGroup: 11211
      fsGroup: 11211
      seccompProfile:
        type: RuntimeDefault
    containerSecurityContext:
      allowPrivilegeEscalation: false
      readOnlyRootFilesystem: true
      capabilities:
        drop:
          - ALL
    # SASL excludes monitoring.enabled: true, because memcached-exporter cannot
    # authenticate to memcached. To use SASL, disable monitoring.
    # sasl:
    #   enabled: true
    #   credentialsSecretRef:
    #     name: memcached-sasl-credentials
    tls:
      enabled: true
      certificateSecretRef:
        name: memcached-tls
      clientAuth: required
    networkPolicy:
      enabled: true
      allowedSources:
        - podSelector:
            matchLabels:
              app: keystone
        - namespaceSelector:
            matchLabels:
              team: platform

  service:
    annotations:
      prometheus.io/scrape: "true"
      prometheus.io/port: "9150"
```

### High-Availability with Monitoring

A production-oriented configuration focusing on availability and observability.

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: ha-cache
  namespace: production
spec:
  replicas: 3
  resources:
    requests:
      cpu: 500m
      memory: 512Mi
    limits:
      cpu: "2"
      memory: 1Gi
  memcached:
    maxMemoryMB: 512
    maxConnections: 2048
    threads: 4
  highAvailability:
    antiAffinityPreset: soft
    topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: topology.kubernetes.io/zone
        whenUnsatisfiable: ScheduleAnyway
    podDisruptionBudget:
      enabled: true
      minAvailable: 2
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 15
      terminationGracePeriodSeconds: 45
  monitoring:
    enabled: true
    serviceMonitor:
      additionalLabels:
        release: kube-prometheus-stack
      interval: 15s
```

### Autoscaling

A configuration using horizontal pod autoscaling instead of static replicas.

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: autoscaled-cache
  namespace: production
spec:
  image: memcached:1.6
  resources:
    requests:
      cpu: 500m
      memory: 256Mi
    limits:
      cpu: "2"
      memory: 512Mi
  memcached:
    maxMemoryMB: 256
    maxConnections: 2048
    threads: 4
  autoscaling:
    enabled: true
    minReplicas: 2
    maxReplicas: 10
```
