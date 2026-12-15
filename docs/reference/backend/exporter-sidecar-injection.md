# Exporter Sidecar Injection

Reference documentation for the Memcached exporter sidecar injection feature
that automatically adds a `prom/memcached-exporter` container to the StatefulSet
and a metrics port to the headless Service when monitoring is enabled.

**Source**: `internal/controller/deployment.go`, `internal/controller/service.go`, `api/v1alpha1/memcached_types.go`, `api/v1beta1/memcached_types.go`

## Overview

When `spec.monitoring.enabled` is `true`, the reconciler injects a
[memcached-exporter](https://github.com/prometheus/memcached_exporter) sidecar
container into the StatefulSet pod template. The exporter connects to the
co-located memcached process on `localhost:11211` and exposes Prometheus metrics
on port 9150.

The feature configures two resources:

1. **StatefulSet** — a second container named `exporter` is appended to the pod
   template alongside the `memcached` container.
2. **Service** — a `metrics` port (9150/TCP) is added to the headless Service,
   enabling Prometheus ServiceMonitor discovery.

The feature is opt-in — no sidecar or metrics port is added unless
`spec.monitoring.enabled` is explicitly set to `true`.

---

## CRD Field Path

```text
spec.monitoring
```

Defined in `api/v1alpha1/memcached_types.go` on the `MonitoringSpec` struct:

```go
type MonitoringSpec struct {
    Enabled           bool                         `json:"enabled,omitempty"`
    ExporterImage     *string                      `json:"exporterImage,omitempty,omitzero"`
    ExporterResources *corev1.ResourceRequirements `json:"exporterResources,omitempty,omitzero"`
    ServiceMonitor    *ServiceMonitorSpec           `json:"serviceMonitor,omitempty,omitzero"`
}
```

| Field               | Type                    | Required | Default                           | Description                                                |
|---------------------|-------------------------|----------|-----------------------------------|------------------------------------------------------------|
| `enabled`           | `bool`                  | No       | `false`                           | Controls whether the exporter sidecar is injected          |
| `exporterImage`     | `*string`               | No       | `prom/memcached-exporter:v0.15.4` | Container image for the exporter sidecar                   |
| `exporterResources` | `*ResourceRequirements` | No       | empty (no limits)                 | Resource requests and limits for the exporter container    |
| `serviceMonitor`    | `*ServiceMonitorSpec`   | No       | nil                               | Prometheus ServiceMonitor configuration (separate feature) |

---

## Exporter Container Construction

`buildExporterContainer(mc *Memcached)` returns a fully configured exporter
container, or `nil` if monitoring is not enabled.

### Skip Logic

`buildExporterContainer` returns `nil` when:

- `spec.monitoring` is nil
- `spec.monitoring.enabled` is `false`

### Container Specification

When enabled, the exporter container has the following configuration:

| Property          | Value                                                                |
|-------------------|----------------------------------------------------------------------|
| Name              | `exporter`                                                           |
| Image             | `spec.monitoring.exporterImage` or `prom/memcached-exporter:v0.15.4` |
| Port              | `9150/TCP` named `metrics`                                           |
| Resources         | `spec.monitoring.exporterResources` or empty                         |
| Memcached address | `localhost:11211` (exporter default)                                 |
| Args              | None without TLS; with TLS see [TLS](#tls)                           |
| Volume mounts     | None, except with `clientAuth: required`; see [TLS](#tls)            |
| Lifecycle hooks   | None                                                                 |
| Probes            | None                                                                 |

The exporter connects to memcached via `localhost:11211` using the exporter's
built-in default for the `--memcached.address` flag. Both containers share the
pod's network namespace, so the operator does not set the address.

No liveness or readiness probes are configured on the exporter container. The
memcached container's probes cover the primary process, and the exporter is a
lightweight HTTP server that starts immediately. An exporter that cannot reach
memcached therefore does not make the pod unready: it reports `memcached_up 0`
and logs the reason (see
[Troubleshooting](../../how-to/troubleshooting.md#exporter-cannot-reach-memcached)).

---

## TLS

With `spec.security.tls.enabled: true` memcached accepts only TLS connections
on port 11211, and `buildExporterArgs` makes the exporter use TLS. What the
exporter gets depends on the client authentication mode (`ClientAuthMode()`):

| `clientAuth`                                                 | Exporter args                                                                                                                | Exporter volume mount                                 |
|--------------------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------|
| TLS not enabled                                              | None                                                                                                                         | None                                                  |
| unset or `none`                                              | `--memcached.tls.enable`, `--memcached.tls.insecure-skip-verify`                                                             | None                                                  |
| `optional`                                                   | `--memcached.tls.enable`, `--memcached.tls.insecure-skip-verify`                                                             | None                                                  |
| `required`, or `enableClientCert: true` without `clientAuth` | the two above, `--memcached.tls.cert-file=/etc/memcached/tls/tls.crt`, `--memcached.tls.key-file=/etc/memcached/tls/tls.key` | `tls-certificates` at `/etc/memcached/tls`, read-only |

With `optional` the exporter presents no certificate, because memcached admits
a client without one and refuses one that does not allow client
authentication.

### Server Certificate Verification

The exporter does not verify the server certificate
(`--memcached.tls.insecure-skip-verify`). It connects to `localhost`, which a
server certificate does not have to name, and a Secret does not have to hold
the `ca.crt` that a check needs. The connection stays inside the pod's network
namespace.

### Client Certificate

With `clientAuth: required` memcached refuses a client without a certificate.
The exporter then presents the server's own certificate and key from the TLS
Secret. In every other mode it has no mount and cannot read the private key.

- With `issuerRef` the operator requests the certificate with the usage
  `client auth` while monitoring is enabled (see
  [TLS Encryption](tls-encryption.md)).
- With `certificateSecretRef` you supply the certificate. `tls.crt` must allow
  client authentication, which means that its extended key usage contains
  `clientAuth` or that it has no extended key usage, and the Secret's `ca.crt`
  must verify it. The webhook cannot check this and returns a
  [warning](validation-webhook.md#warnings). With an unsuitable certificate the
  exporter reports `memcached_up 0`.

### Minimum Exporter Version

The `--memcached.tls.*` flags need memcached-exporter v0.11.1 or later. An
older `exporterImage` exits with
`unknown long flag '--memcached.tls.enable'` on an instance with TLS. The
default image supports the flags.

---

## SASL

memcached-exporter has no option for credentials. With
`spec.security.sasl.enabled: true` memcached answers it `unauthenticated`, and
it reports `memcached_up 0`. The webhook therefore
[rejects](validation-webhook.md#monitoring-with-sasl) a CR that enables both
monitoring and SASL. An instance that already has both keeps its sidecar, and
the webhook returns a warning on each update.

---

## Service Port

When monitoring is enabled, `constructService` appends a second port to the
headless Service:

```yaml
- name: metrics
  port: 9150
  targetPort: metrics
  protocol: TCP
```

The `targetPort` references the container port by name (`metrics`), ensuring
correct routing regardless of port number changes.

When monitoring is disabled or nil, the Service has only the `memcached` port
(11211/TCP).

---

## CR Examples

### Enabled with Defaults

```yaml
apiVersion: memcached.c5c3.io/v1alpha1
kind: Memcached
metadata:
  name: my-cache
  namespace: default
spec:
  replicas: 3
  monitoring:
    enabled: true
```

Produces a StatefulSet with two containers:

```yaml
spec:
  template:
    spec:
      containers:
        - name: memcached
          image: memcached:1.6
          ports:
            - name: memcached
              containerPort: 11211
              protocol: TCP
        - name: exporter
          image: prom/memcached-exporter:v0.15.4
          ports:
            - name: metrics
              containerPort: 9150
              protocol: TCP
```

And a Service with two ports:

```yaml
spec:
  ports:
    - name: memcached
      port: 11211
      targetPort: memcached
      protocol: TCP
    - name: metrics
      port: 9150
      targetPort: metrics
      protocol: TCP
```

### Custom Exporter Image

```yaml
spec:
  replicas: 3
  monitoring:
    enabled: true
    exporterImage: my-registry.example.com/memcached-exporter:v0.16.0
```

The exporter container uses the specified image instead of the default. With
TLS enabled it must be v0.11.1 or later (see
[Minimum Exporter Version](#minimum-exporter-version)).

### With Resource Limits

```yaml
spec:
  replicas: 3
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

Produces an exporter container with the specified resource constraints.

### Disabled (Default)

```yaml
apiVersion: memcached.c5c3.io/v1alpha1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
```

No exporter sidecar is injected. The StatefulSet has a single `memcached`
container. The Service has only the `memcached` port (11211/TCP).

### Combined with Other Features

```yaml
spec:
  replicas: 3
  monitoring:
    enabled: true
    exporterResources:
      requests:
        cpu: 50m
        memory: 32Mi
  highAvailability:
    antiAffinityPreset: soft
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 10
      terminationGracePeriodSeconds: 30
    podDisruptionBudget:
      enabled: true
      minAvailable: 1
```

These features are applied independently and coexist without conflicts. SASL
is the one feature that excludes monitoring (see [SASL](#sasl)). The exporter
sidecar does not have lifecycle hooks — only the memcached container receives
the preStop hook from graceful shutdown.

---

## Runtime Behavior

| Action                                    | Result                                                                         |
|-------------------------------------------|--------------------------------------------------------------------------------|
| Enable monitoring (`enabled: true`)       | Exporter sidecar added to StatefulSet; metrics port added to Service           |
| Set `exporterImage`                       | Exporter container uses the specified image                                    |
| Change `exporterImage`                    | StatefulSet updated with new exporter image                                    |
| Set `exporterResources`                   | Exporter container uses the specified resource requests/limits                 |
| Change `exporterResources`                | StatefulSet updated with new resource configuration                            |
| Enable or disable TLS with monitoring     | Exporter args added or removed                                                 |
| Set `clientAuth: required`, or unset it   | Client certificate args and TLS volume mount added or removed                  |
| Enable monitoring and SASL together       | Rejected by the webhook, unless the instance already had both                  |
| Disable monitoring (`enabled: false`)     | Exporter container removed from StatefulSet; metrics port removed from Service |
| Remove `monitoring` section               | Same as disabled — sidecar and metrics port removed                            |
| Reconcile twice with same spec            | No StatefulSet or Service update (idempotent)                                  |
| External drift (manual container removal) | Corrected on next reconciliation cycle                                         |

Adding, changing, or removing the sidecar updates the pod template, so the
StatefulSet replaces its pods one at a time with a rolling update. Each
replaced pod starts with an empty cache.

---

## Implementation

The `buildExporterContainer` function in `internal/controller/deployment.go` is
a pure function that returns a container definition:

```go
func buildExporterContainer(mc *Memcached) *corev1.Container
```

- Returns `nil` when monitoring is not enabled or `spec.monitoring` is nil
- Returns a `*corev1.Container` with name `exporter`, the resolved image, port
  9150/TCP, optional resource requirements, and the args from
  `buildExporterArgs`
- Adds the mount from `buildTLSVolumeMount` when `ExporterNeedsClientCert()` is
  true
- Called from `constructStatefulSet`, which appends the container to the
  containers slice when non-nil

The function follows the same pattern as `buildAntiAffinity` and
`buildGracefulShutdown`: a pure builder function with no side effects, tested
independently via unit tests.

`buildExporterArgs` returns the exporter's arguments, or `nil` when TLS is not
enabled, so the pod template of an instance without TLS has no `args` for the
exporter:

```go
func buildExporterArgs(mc *Memcached) []string
```

`ExporterNeedsClientCert` in `api/v1beta1/memcached_types.go` is true when
monitoring and TLS are enabled and `ClientAuthMode()` is `required`. The
StatefulSet, the Certificate, and the webhook's warning all use it:

```go
func (mc *Memcached) ExporterNeedsClientCert() bool
```

The Service metrics port is added inline in `constructService` using the same
nil-guard check (`mc.Spec.Monitoring != nil && mc.Spec.Monitoring.Enabled`).
