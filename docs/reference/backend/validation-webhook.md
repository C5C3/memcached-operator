# Validation Webhook

Reference documentation for the validating admission webhook that rejects
Memcached custom resources with invalid field combinations.

**Source**: `api/v1beta1/memcached_validation_webhook.go`

## Overview

The Memcached operator includes a validating admission webhook that intercepts
`CREATE` and `UPDATE` requests for Memcached resources and rejects those with
invalid field values. The webhook collects all validation errors into a single
response so that operators can fix every issue in one pass rather than
discovering errors one at a time.

The webhook uses the controller-runtime `Validator` interface
(`admission.Validator[*Memcached]`). It is registered alongside the defaulting
webhook in `SetupMemcachedWebhookWithManager` and runs **after** the mutating
webhook in the admission chain, so validation sees the fully-defaulted CR.

### Webhook Path

```text
/validate-memcached-c5c3-io-v1beta1-memcached
```

Admission type: **Validating** (`mutating=false`)
Failure policy: **Fail** — rejects the request if the webhook is unavailable.
Side effects: **None**
Operations: `create`, `update`

---

## Validation Rules

The webhook enforces eight categories of validation rules. All rules are
evaluated on every request, and errors are aggregated into a single
`StatusError` response. Some admitted CRs also get warnings (see
[Warnings](#warnings)).

### Memory Limit Sufficiency (REQ-001)

Ensures the container memory limit can accommodate the configured Memcached
cache size plus 32Mi of operational overhead for connections, threads, and
internal data structures.

| Field                          | Constraint                                                |
|--------------------------------|-----------------------------------------------------------|
| `spec.resources.limits.memory` | Must be >= `spec.memcached.maxMemoryMB` (in bytes) + 32Mi |

**Skip condition**: Validation is skipped when `spec.resources` is nil or
`spec.resources.limits.memory` is not set.

**Error example**:
```text
spec.resources.limits.memory: Invalid value: "64Mi":
  memory limit must be at least 96Mi (maxMemoryMB=64Mi + 32Mi overhead)
```

### PDB Constraints (REQ-002, REQ-003)

Validates PodDisruptionBudget configuration to prevent impossible disruption
constraints.

| Field                                                    | Constraint                                                                         |
|----------------------------------------------------------|------------------------------------------------------------------------------------|
| `spec.highAvailability.podDisruptionBudget`              | `minAvailable` and `maxUnavailable` are mutually exclusive                         |
| `spec.highAvailability.podDisruptionBudget`              | At least one of `minAvailable` or `maxUnavailable` must be set when PDB is enabled |
| `spec.highAvailability.podDisruptionBudget.minAvailable` | Integer value must be strictly less than `spec.replicas`                           |

**Skip condition**: Validation is skipped when `spec.highAvailability` is nil,
`spec.highAvailability.podDisruptionBudget` is nil, or PDB is not enabled.
Percentage values for `minAvailable` are not validated against replicas because
they cannot be compared statically.

**Error examples**:
```text
spec.highAvailability.podDisruptionBudget: Invalid value: "":
  minAvailable and maxUnavailable are mutually exclusive, specify only one

spec.highAvailability.podDisruptionBudget: Required value:
  one of minAvailable or maxUnavailable must be set when PDB is enabled

spec.highAvailability.podDisruptionBudget.minAvailable: Invalid value: 3:
  minAvailable (3) must be less than replicas (3)
```

### Security Secret References (REQ-004, REQ-005)

Validates that the SASL secret reference is provided when SASL is enabled,
preventing runtime failures from a missing secret. `validateSecuritySecretRefs`
covers SASL only; the TLS certificate source is checked by `validateTLS` (see
[TLS Configuration](#tls-configuration)).

| Field                                          | Constraint                                           |
|------------------------------------------------|------------------------------------------------------|
| `spec.security.sasl.credentialsSecretRef.name` | Required when `spec.security.sasl.enabled` is `true` |

**Skip condition**: Validation is skipped when `spec.security` is nil, or when
`spec.security.sasl` is nil or not enabled.

**Error example**:
```text
spec.security.sasl.credentialsSecretRef.name: Required value:
  credentialsSecretRef.name is required when SASL is enabled
```

### TLS Configuration

`validateTLS` checks `spec.security.tls`: the certificate source, the client
authentication settings, and whether the memcached image supports TLS.

| Field                                         | Constraint                                                                                       |
|-----------------------------------------------|--------------------------------------------------------------------------------------------------|
| `spec.security.tls.certificateSecretRef.name` | With TLS enabled, required when `issuerRef` is nil                                               |
| `spec.security.tls.issuerRef`                 | With TLS enabled, must not be set together with `certificateSecretRef.name` (mutually exclusive) |
| `spec.security.tls.clientAuth`                | When `enableClientCert` is `true`, must be unset or `required`; checked also with TLS disabled   |
| `spec.image`                                  | With TLS enabled, the tag must not name a memcached version below 1.5.13                         |

**Skip condition**: Validation is skipped when `spec.security` or
`spec.security.tls` is nil. Apart from the `clientAuth` rule, every rule is
skipped when `spec.security.tls.enabled` is `false`.

The CRD schema adds its own checks before the webhook runs: `clientAuth` must
be `none`, `optional`, or `required`, and `issuerRef.name` must be non-empty.

**Image check**: the image is `spec.image`, or `DefaultImage` (`memcached:1.6`)
when it is nil. `tlsImageSupport` returns one of three verdicts:

1. A reference with a digest (`@`) is unknown.
2. The reference is split at its last `/`, so that a registry port such as
   `registry:5000/memcached` is not taken for a tag. The last segment is split
   at `:` into repository name and tag. A segment without a tag, or with a
   repository name other than `memcached`, is unknown: a custom image versions
   itself, not memcached.
3. A tag that does not match `^v?(\d+)\.(\d+)(\.(\d+))?($|[-_+])` is unknown.
4. Below `1.5` is unsupported, `1.5.x` with `x < 13` is unsupported, `1.5`
   without a patch number is unknown, and everything else is supported.

| Image Reference                                                                                                                                | Verdict     | With TLS Enabled                     |
|------------------------------------------------------------------------------------------------------------------------------------------------|-------------|--------------------------------------|
| `memcached:1.4.39`, `memcached:1.5.12`, `docker.io/library/memcached:1.5.12-alpine`                                                            | Unsupported | Rejected at `spec.image`             |
| `memcached:1.5.13`, `memcached:1.6`, `memcached:1.6.45-alpine`, `registry:5000/mirror/memcached:v1.6.39`                                       | Supported   | Admitted                             |
| `memcached`, `memcached:latest`, `memcached:1.5`, `registry:5000/memcached`, `memcached@sha256:<digest>`, `registry.example/cache-build:0.3.1` | Unknown     | Admitted with a [warning](#warnings) |

The check reads the tag only. Whether memcached was built with
`--enable-tls` is not checked.

**Error examples**:
```text
spec.security.tls.certificateSecretRef.name: Required value:
  certificateSecretRef.name or issuerRef is required when TLS is enabled

spec.security.tls.issuerRef: Invalid value: "my-issuer":
  issuerRef and certificateSecretRef.name are mutually exclusive

spec.security.tls.clientAuth: Invalid value: "optional":
  clientAuth "optional" contradicts enableClientCert: true; remove enableClientCert

spec.image: Invalid value: "memcached:1.4.39":
  TLS needs memcached 1.5.13 or later; the image tag names 1.4.39
```

### Graceful Shutdown Timing (REQ-006)

Validates that the termination grace period exceeds the pre-stop delay to
ensure the pre-stop hook completes before the pod receives SIGKILL.

| Field                                                                  | Constraint                                                                                 |
|------------------------------------------------------------------------|--------------------------------------------------------------------------------------------|
| `spec.highAvailability.gracefulShutdown.terminationGracePeriodSeconds` | Must be strictly greater than `spec.highAvailability.gracefulShutdown.preStopDelaySeconds` |

**Skip condition**: Validation is skipped when `spec.highAvailability` is nil,
`spec.highAvailability.gracefulShutdown` is nil, or graceful shutdown is not
enabled.

**Error example**:
```text
spec.highAvailability.gracefulShutdown.terminationGracePeriodSeconds: Invalid value: 10:
  terminationGracePeriodSeconds (10) must exceed preStopDelaySeconds (10)
```

### Autoscaling Constraints (REQ-005, REQ-006, REQ-007)

Validates autoscaling configuration to prevent conflicting settings and
ensure the HPA can function correctly.

| Field                          | Constraint                                                                     |
|--------------------------------|--------------------------------------------------------------------------------|
| `spec.replicas`                | Must not be set when `spec.autoscaling.enabled` is `true` (mutually exclusive) |
| `spec.autoscaling.minReplicas` | Must not exceed `spec.autoscaling.maxReplicas`                                 |
| `spec.resources.requests.cpu`  | Required when autoscaling uses CPU utilization metrics                         |

**Skip condition**: Validation is skipped when `spec.autoscaling` is nil or
`spec.autoscaling.enabled` is `false`.

**Error examples**:
```text
spec.replicas: Invalid value: 3:
  spec.replicas and spec.autoscaling.enabled are mutually exclusive

spec.autoscaling.minReplicas: Invalid value: 10:
  minReplicas (10) must not exceed maxReplicas (5)

spec.resources.requests.cpu: Required value:
  resources.requests.cpu is required when using CPU utilization metrics
```

### Monitoring with SASL

Rejects monitoring together with SASL, because memcached-exporter cannot
authenticate to memcached and would report no metrics.

| Field                     | Constraint                                                     |
|---------------------------|----------------------------------------------------------------|
| `spec.monitoring.enabled` | Must not be `true` when `spec.security.sasl.enabled` is `true` |

This is the only rule that looks at the stored object. On an update it admits
the new object when the stored one already had both, and returns a
[warning](#warnings) instead. memcached itself works on such an instance, and a
rejection would block each later update of it, including the one that removes
the finalizer of a foreground deletion. After one of the two has been disabled,
enabling it again is rejected.

**Skip condition**: Validation is skipped when monitoring or SASL is not
enabled, or when the stored object already had both.

**Error example**:
```text
spec.monitoring.enabled: Invalid value: true:
  monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate to memcached, so it would report no metrics; disable one of the two
```

### Delete Operations (REQ-010)

`DELETE` operations are always allowed. `ValidateDelete` returns nil without
performing any checks.

### Warnings

`ValidateCreate` and `ValidateUpdate` return the warnings from
`validationWarnings` together with the validation result. The API server
passes them to the client, and `kubectl` prints each as `Warning: <text>`.

| Condition                                                                                   | Warning                                                                                                                                                                                                                                               |
|---------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Update, and the stored and the new object both enable monitoring and SASL                   | `spec.monitoring.enabled: memcached-exporter cannot authenticate to memcached, so this instance reports no metrics while spec.security.sasl is enabled; disable one of the two`                                                                       |
| `spec.security.tls.enableClientCert` is `true`                                              | `spec.security.tls.enableClientCert is deprecated; use clientAuth: required`                                                                                                                                                                          |
| TLS enabled and the image check is unknown                                                  | `spec.image "<image>": cannot tell from the image reference whether memcached supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls`                                                                                |
| Monitoring and TLS enabled, `clientAuth: required`, certificate from `certificateSecretRef` | `spec.monitoring.enabled: with clientAuth "required" the exporter presents tls.crt from Secret "<name>" to memcached; unless that certificate allows client authentication and is signed by the Secret's ca.crt, the exporter reports memcached_up 0` |

When several conditions apply, the warnings come in the order of the table.
The last three need `spec.security.tls`. The webhook does not read the Secret,
so the last warning also appears for a suitable certificate. A rejected request
that introduces monitoring with SASL carries the error, not the first warning.

---

## CR Examples

### Rejected: Insufficient Memory Limit

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  memcached:
    maxMemoryMB: 64
  resources:
    limits:
      memory: "64Mi"   # Too low: needs at least 96Mi (64Mi + 32Mi overhead)
```

**Error**: `spec.resources.limits.memory: Invalid value: "64Mi": memory limit must be at least 96Mi (maxMemoryMB=64Mi + 32Mi overhead)`

### Rejected: PDB minAvailable >= Replicas

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
  highAvailability:
    podDisruptionBudget:
      enabled: true
      minAvailable: 3   # Must be < replicas (3)
```

**Error**: `spec.highAvailability.podDisruptionBudget.minAvailable: Invalid value: 3: minAvailable (3) must be less than replicas (3)`

### Rejected: SASL Enabled Without Secret

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  security:
    sasl:
      enabled: true
      # Missing credentialsSecretRef.name
```

**Error**: `spec.security.sasl.credentialsSecretRef.name: Required value: credentialsSecretRef.name is required when SASL is enabled`

### Rejected: TLS Enabled Without Secret

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  security:
    tls:
      enabled: true
      # Missing certificateSecretRef.name
```

**Error**: `spec.security.tls.certificateSecretRef.name: Required value: certificateSecretRef.name or issuerRef is required when TLS is enabled`

### Rejected: Monitoring with SASL

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  monitoring:
    enabled: true         # memcached-exporter cannot authenticate
  security:
    sasl:
      enabled: true
      credentialsSecretRef:
        name: my-cache-sasl
```

**Error**: `spec.monitoring.enabled: Invalid value: true: monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate to memcached, so it would report no metrics; disable one of the two`

### Rejected: Both issuerRef and certificateSecretRef

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  security:
    tls:
      enabled: true
      certificateSecretRef:
        name: my-cache-certs
      issuerRef:          # Mutually exclusive with certificateSecretRef.name
        name: my-issuer
```

**Error**: `spec.security.tls.issuerRef: Invalid value: "my-issuer": issuerRef and certificateSecretRef.name are mutually exclusive`

### Rejected: clientAuth Contradicts enableClientCert

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  security:
    tls:
      enabled: true
      certificateSecretRef:
        name: my-cache-certs
      enableClientCert: true
      clientAuth: optional   # enableClientCert: true means required
```

**Error**: `spec.security.tls.clientAuth: Invalid value: "optional": clientAuth "optional" contradicts enableClientCert: true; remove enableClientCert`

### Rejected: TLS on a Memcached Image Without TLS Support

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  image: memcached:1.4.39   # TLS needs 1.5.13 or later
  security:
    tls:
      enabled: true
      certificateSecretRef:
        name: my-cache-certs
```

**Error**: `spec.image: Invalid value: "memcached:1.4.39": TLS needs memcached 1.5.13 or later; the image tag names 1.4.39`

### Accepted With a Warning: Image Without a Version Tag

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  image: memcached:latest   # The tag names no version
  security:
    tls:
      enabled: true
      issuerRef:
        name: my-issuer
```

**Warning**: `spec.image "memcached:latest": cannot tell from the image reference whether memcached supports TLS; spec.security.tls needs memcached 1.5.13 or later built with --enable-tls`

### Rejected: Graceful Shutdown Timing

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  highAvailability:
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 10
      terminationGracePeriodSeconds: 10   # Must be > preStopDelaySeconds
```

**Error**: `spec.highAvailability.gracefulShutdown.terminationGracePeriodSeconds: Invalid value: 10: terminationGracePeriodSeconds (10) must exceed preStopDelaySeconds (10)`

### Rejected: Autoscaling With Replicas

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
  autoscaling:
    enabled: true
    minReplicas: 2
    maxReplicas: 10
```

**Error**: `spec.replicas: Invalid value: 3: spec.replicas and spec.autoscaling.enabled are mutually exclusive`

### Rejected: minReplicas Exceeds maxReplicas

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  autoscaling:
    enabled: true
    minReplicas: 10
    maxReplicas: 5
```

**Error**: `spec.autoscaling.minReplicas: Invalid value: 10: minReplicas (10) must not exceed maxReplicas (5)`

### Rejected: CPU Utilization Without CPU Request

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  autoscaling:
    enabled: true
    minReplicas: 2
    maxReplicas: 10
    # No resources.requests.cpu — defaulted metrics target CPU utilization
```

**Error**: `spec.resources.requests.cpu: Required value: resources.requests.cpu is required when using CPU utilization metrics`

### Rejected: Multiple Violations

A CR with multiple invalid fields returns all errors at once:

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
  memcached:
    maxMemoryMB: 64
  resources:
    limits:
      memory: "64Mi"
  highAvailability:
    podDisruptionBudget:
      enabled: true
      minAvailable: 3
  security:
    sasl:
      enabled: true
```

**Errors** (all returned in a single response):
- `spec.resources.limits.memory: Invalid value: "64Mi": ...`
- `spec.highAvailability.podDisruptionBudget.minAvailable: Invalid value: 3: ...`
- `spec.security.sasl.credentialsSecretRef.name: Required value: ...`

### Accepted: Valid CR With All Features

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
  image: "memcached:1.6.28"
  memcached:
    maxMemoryMB: 256
  resources:
    limits:
      memory: "320Mi"           # 256Mi + 32Mi overhead = 288Mi, 320Mi is sufficient
  highAvailability:
    podDisruptionBudget:
      enabled: true
      minAvailable: 2           # Less than replicas (3)
    gracefulShutdown:
      enabled: true
      preStopDelaySeconds: 10
      terminationGracePeriodSeconds: 30   # Greater than preStopDelaySeconds
  security:
    sasl:
      enabled: true
      credentialsSecretRef:
        name: "sasl-secret"     # Provided
    tls:
      enabled: true
      certificateSecretRef:
        name: "tls-secret"      # Provided
```

### Accepted: Minimal CR (After Defaulting)

A minimal CR with an empty spec passes validation because the defaulting
webhook fills required fields before validation runs:

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
spec: {}
```

After defaulting: `replicas=1`, `maxMemoryMB=64`, no resources/PDB/security
sections — all nil-guarded validations are skipped.

---

## Runtime Behavior

| Action                                                                                                              | Result                                                                 |
|---------------------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------|
| Create CR with invalid fields                                                                                       | Rejected with 403/422 and all field errors listed                      |
| Create valid CR                                                                                                     | Accepted without modification                                          |
| Create or update CR that sets `enableClientCert`, or enables TLS on an image whose memcached version cannot be read | Accepted; the response carries the warnings                            |
| Update CR to invalid config                                                                                         | Rejected with field errors                                             |
| Update CR to valid config                                                                                           | Accepted                                                               |
| Update a stored CR that a newer rule rejects, such as TLS on `memcached:1.4.39`                                     | Rejected: the update is validated in full, not only the changed fields |
| Update a stored CR that already enables monitoring and SASL                                                         | Accepted with a warning; the only rule that looks at the stored object |
| Delete CR                                                                                                           | Always accepted (no validation on delete)                              |
| Webhook unavailable                                                                                                 | Request rejected (failurePolicy=Fail)                                  |
| Minimal CR (empty spec)                                                                                             | Accepted — defaulting webhook fills fields before validation runs      |

---

## Implementation

The `MemcachedCustomValidator` struct in
`api/v1beta1/memcached_validation_webhook.go` implements
`admission.Validator[*Memcached]`:

```go
type MemcachedCustomValidator struct{}

func (v *MemcachedCustomValidator) ValidateCreate(ctx context.Context, obj *Memcached) (admission.Warnings, error)
func (v *MemcachedCustomValidator) ValidateUpdate(ctx context.Context, oldObj *Memcached, newObj *Memcached) (admission.Warnings, error)
func (v *MemcachedCustomValidator) ValidateDelete(ctx context.Context, obj *Memcached) (admission.Warnings, error)
```

Both `ValidateCreate` and `ValidateUpdate` return the warnings from
`validationWarnings` and delegate the errors to `validateMemcached`, which
aggregates errors from seven internal functions. `ValidateUpdate` passes the
stored object as `oldObj`, `ValidateCreate` passes nil. Only the rule and the
warning for monitoring with SASL read `oldObj`.

```go
func validateMemcached(oldObj, mc *Memcached) error {
    allErrs := slices.Concat(
        validateMemoryLimit(mc),
        validatePDB(mc),
        validateGracefulShutdown(mc),
        validateSecuritySecretRefs(mc),
        validateTLS(mc),
        validateAutoscaling(mc),
        validateMonitoringWithSASL(oldObj, mc),
    )
    // ...
}
```

`validateTLS` calls `tlsImageSupport` for the image verdict, and
`validationWarnings` calls it for the unknown verdict.

Errors are wrapped with `apierrors.NewInvalid()` to produce a properly
formatted Kubernetes `StatusError` with structured field paths.

### Registration

The validator is registered on the same webhook builder as the defaulter:

```go
func SetupMemcachedWebhookWithManager(mgr ctrl.Manager) error {
    return ctrl.NewWebhookManagedBy(mgr, &Memcached{}).
        WithDefaulter(&MemcachedCustomDefaulter{}).
        WithValidator(&MemcachedCustomValidator{}).
        Complete()
}
```

This ensures the mutating webhook (defaulting) runs before the validating
webhook in the Kubernetes admission chain.

### Webhook Configuration

The kubebuilder marker on `MemcachedCustomValidator` generates the webhook
manifest in `config/webhook/manifests.yaml`:

- Path: `/validate-memcached-c5c3-io-v1beta1-memcached`
- Mutating: `false`
- Failure policy: `Fail`
- Side effects: `None`
- Verbs: `create`, `update`
- API group: `memcached.c5c3.io`
- API version: `v1beta1`
