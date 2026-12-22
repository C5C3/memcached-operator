# TLS Encryption

Reference documentation for the Memcached operator's optional TLS encryption
feature that configures Memcached to accept encrypted client connections, with
a server certificate from a Kubernetes Secret the user supplies or from a
cert-manager Certificate the operator reconciles.

**Source**: `internal/controller/deployment.go`, `internal/controller/certificate.go`,
`api/v1beta1/memcached_types.go`

## Overview

When `spec.security.tls.enabled` is `true`, the operator configures the
Memcached process with TLS encryption using a certificate from a Kubernetes
Secret. This enables encrypted in-transit communication between Memcached
clients and the server. The Secret comes from one of two sources:

- **`certificateSecretRef`** names a Secret that the user creates and renews.
- **`issuerRef`** names a cert-manager issuer. The operator reconciles a
  cert-manager `Certificate` named `<name>-tls`, and cert-manager writes the
  Secret `<name>-tls` (see [cert-manager Certificate](#cert-manager-certificate)).

The feature configures up to three resources:

1. **StatefulSet** — the TLS certificate Secret is mounted as a volume, and
   Memcached args include `-Z` (enable TLS) and `-o ssl_chain_cert`/`ssl_key`
   options.
2. **Certificate** (`cert-manager.io/v1`) — only with `issuerRef`, and only
   when the operator found the cert-manager Certificate API at startup.
3. **CRD** — the `TLSSpec` struct defines `enabled`, `certificateSecretRef`,
   `issuerRef`, `clientAuth`, and the deprecated `enableClientCert` under
   `spec.security.tls`.

TLS adds no port, and the Service and the NetworkPolicy are the same with and
without TLS.

When TLS is enabled, memcached serves TLS on its one port, 11211. A plaintext
connection to that port is reset, so every client of the instance must speak
TLS: there is no second port and no mixed mode. The liveness and readiness
probes are TCP socket checks on 11211. They complete no TLS handshake and work
with TLS on. The per-pod entries in `status.serverList` name port 11211 with
and without TLS.

`clientAuth` selects how memcached treats client certificates: `none` asks
for none, `optional` verifies a certificate a client presents and accepts a
client without one, and `required` refuses a client without a certificate. For
`optional` and `required` the operator adds `-o ssl_ca_cert` and
`-o ssl_verify_mode`, and memcached verifies client certificates against the
CA certificate (`ca.crt`) from the same Secret (see
[Client Authentication](#client-authentication)). The probes present no
certificate and are not affected: a TCP socket check ends before the
handshake.

The feature is opt-in — no TLS flags, volumes, or mounts are configured unless
`spec.security.tls.enabled` is explicitly set to `true`.

The validation webhook rejects TLS on a memcached image whose tag names a
version below 1.5.13 (see
[Validation Webhook](validation-webhook.md#tls-configuration)).

---

## CRD Field Path

```text
spec.security.tls
```

Defined identically in `api/v1beta1/memcached_types.go` and
`api/v1alpha1/memcached_types.go`:

```go
type TLSSpec struct {
    Enabled              bool                        `json:"enabled,omitempty"`
    CertificateSecretRef corev1.LocalObjectReference `json:"certificateSecretRef,omitempty"`
    EnableClientCert     bool                        `json:"enableClientCert,omitempty"`
    IssuerRef            *TLSIssuerRef               `json:"issuerRef,omitempty,omitzero"`
    ClientAuth           *TLSClientAuth              `json:"clientAuth,omitempty,omitzero"`
}

type TLSIssuerRef struct {
    Name  string `json:"name"`
    Kind  string `json:"kind,omitempty"`
    Group string `json:"group,omitempty"`
}

// +kubebuilder:validation:Enum=none;optional;required
type TLSClientAuth string
```

| Field                  | Type                   | Required | Default | Description                                                                                                                                                      |
|------------------------|------------------------|----------|---------|------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`              | `bool`                 | No       | `false` | Controls whether TLS encryption is active                                                                                                                        |
| `certificateSecretRef` | `LocalObjectReference` | No       | —       | Reference to the Secret containing `tls.crt`, `tls.key`, and optionally `ca.crt`. Mutually exclusive with `issuerRef`                                            |
| `issuerRef`            | `*TLSIssuerRef`        | No       | —       | cert-manager issuer that signs the server certificate. The operator reconciles the Certificate `<name>-tls` with the Secret `<name>-tls`                         |
| `clientAuth`           | `*TLSClientAuth`       | No       | —       | `none`, `optional`, or `required`. Unset means `required` when `enableClientCert` is `true`, and `none` otherwise                                                |
| `enableClientCert`     | `bool`                 | No       | `false` | Deprecated: use `clientAuth: required`. With `clientAuth` unset, `true` means `required`; the webhook rejects it together with `clientAuth` `none` or `optional` |

`TLSIssuerRef`:

| Field   | Type     | Required | Default           | Validation   | Description                                             |
|---------|----------|----------|-------------------|--------------|---------------------------------------------------------|
| `name`  | `string` | Yes      | —                 | minLength: 1 | Name of the issuer                                      |
| `kind`  | `string` | No       | `Issuer`          | —            | Kind of the issuer, such as `Issuer` or `ClusterIssuer` |
| `group` | `string` | No       | `cert-manager.io` | —            | API group of the issuer                                 |

`kind` and `group` are free strings, as in cert-manager's own `issuerRef`, so
an external issuer with its own kind and group works. The CRD schema sets the
defaults; `constructCertificate` falls back to `DefaultIssuerKind` and
`DefaultIssuerGroup` (`api/v1beta1/memcached_webhook.go`) for an empty value.

The Secret that `TLSSecretName` names must contain:

| Key       | Required                                   | Description                                      |
|-----------|--------------------------------------------|--------------------------------------------------|
| `tls.crt` | Yes                                        | TLS certificate chain                            |
| `tls.key` | Yes                                        | TLS private key                                  |
| `ca.crt`  | Only when `ClientAuthMode()` is not `none` | CA certificate for verifying client certificates |

With `issuerRef`, cert-manager writes the Secret. Whether it holds `ca.crt`
depends on the issuer: a CA or self-signed issuer writes it. A missing key the
volume projects fails the pod's volume mount, and the pod's `FailedMount`
event names the key.

---

## Certificate Source

| Source                      | Secret the pods mount | Who creates and renews the Secret                                      |
|-----------------------------|-----------------------|------------------------------------------------------------------------|
| `certificateSecretRef.name` | The named Secret      | The user                                                               |
| `issuerRef`                 | `<name>-tls`          | cert-manager, for the Certificate `<name>-tls` the operator reconciles |

With TLS enabled, the validation webhook requires exactly one of the two. With
`issuerRef` the operator owns both names: a CR cannot point cert-manager at a
Secret the user manages.

### `TLSSecretName`

```go
func (mc *Memcached) TLSSecretName() string
```

Returns the name of the Secret that holds the TLS certificate:

| Spec State                                 | Returns                                    |
|--------------------------------------------|--------------------------------------------|
| `spec.security` or `spec.security.tls` nil | `""`                                       |
| `issuerRef` set                            | `<name>-tls` (`mc.Name + TLSSecretSuffix`) |
| `issuerRef` nil                            | `certificateSecretRef.name`                |

`TLSSecretName` does not look at `enabled`. `issuerRef` wins over
`certificateSecretRef`; with TLS enabled, the webhook admits only one of them.
`buildTLSVolume`, `fetchReferencedSecrets`, `mapSecretToMemcached`, and
`constructCertificate` all take the Secret name from it.

### `IsTLSIssuerEnabled`

```go
func (mc *Memcached) IsTLSIssuerEnabled() bool
```

Returns `true` when `IsTLSEnabled()` is `true` and `spec.security.tls.issuerRef`
is set. `reconcileCertificate` ensures the Certificate when it is `true` and
deletes a Certificate the Memcached controls when it is `false`.

---

## Client Authentication

```go
func (t *TLSSpec) ClientAuthMode() TLSClientAuth
```

`ClientAuthMode` resolves `clientAuth` and the deprecated `enableClientCert`
into one mode:

| `clientAuth`                 | `enableClientCert` | `ClientAuthMode()`    |
|------------------------------|--------------------|-----------------------|
| Set                          | Any                | Value of `clientAuth` |
| Unset                        | `true`             | `required`            |
| Unset                        | `false`            | `none`                |
| (`spec.security.tls` is nil) | —                  | `none`                |

`clientAuth` wins when it is set. The validation webhook rejects
`enableClientCert: true` together with `clientAuth` `none` or `optional`, and
admits it with `clientAuth: required`.

| Mode       | Args after `ssl_key`                                               | `ca.crt` in volume | Client without a certificate                                                          | Client with a certificate `ca.crt` does not verify |
|------------|--------------------------------------------------------------------|--------------------|---------------------------------------------------------------------------------------|----------------------------------------------------|
| `none`     | —                                                                  | No                 | Accepted                                                                              | Not asked for a certificate                        |
| `optional` | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt`, `-o ssl_verify_mode=1` | Yes                | Accepted                                                                              | Refused with the TLS alert `unknown ca`            |
| `required` | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt`, `-o ssl_verify_mode=2` | Yes                | Refused with the TLS alert `certificate required` (`handshake failure` under TLS 1.2) | Refused with the TLS alert `unknown ca`            |

Memcached accepts any certificate that `ca.crt` verifies and does not check the
names in it. `optional` lets clients start presenting certificates while
clients without one still connect, before a switch to `required`.

With `issuerRef`, `ca.crt` is the one cert-manager writes into `<name>-tls`, so
client certificates must come from the CA that signed the server certificate.

`enableClientCert` stays served in both API versions as an alias of
`clientAuth: required`. The validation webhook returns the warning
`spec.security.tls.enableClientCert is deprecated; use clientAuth: required`
for a CR that sets it. A CR that sets only `enableClientCert: true` gets the
same args and volume items as before `clientAuth` existed, so the upgrade does
not change its pod template.

---

## Helper Functions

### `buildTLSVolume`

```go
func buildTLSVolume(mc *Memcached) *corev1.Volume
```

Returns a `Secret` volume named `tls-certificates` that projects the Secret
`TLSSecretName()` names, with `tls.crt` and `tls.key` items. When
`ClientAuthMode()` is `optional` or `required`, `ca.crt` is included as an
additional item.

Returns `nil` when:

- `spec.security` is nil
- `spec.security.tls` is nil
- `spec.security.tls.enabled` is `false`

### `buildTLSVolumeMount`

```go
func buildTLSVolumeMount(mc *Memcached) *corev1.VolumeMount
```

Returns a read-only `VolumeMount` named `tls-certificates` at
`/etc/memcached/tls`.

Returns `nil` when:

- `spec.security` is nil
- `spec.security.tls` is nil
- `spec.security.tls.enabled` is `false`

### `buildTLSArgs`

```go
func buildTLSArgs(tls *TLSSpec) []string
```

Returns the memcached TLS arguments, or `nil` when `tls` is nil or
`tls.Enabled` is `false`. `buildMemcachedArgs` appends them after the SASL
flags:

```go
func buildMemcachedArgs(
    config *MemcachedConfig,
    sasl *SASLSpec,
    tls *TLSSpec,
) []string
```

| Flag | Value                                       | When                                           | Description                                              |
|------|---------------------------------------------|------------------------------------------------|----------------------------------------------------------|
| `-Z` | —                                           | Always                                         | Enables TLS in Memcached                                 |
| `-o` | `ssl_chain_cert=/etc/memcached/tls/tls.crt` | Always                                         | Path to the TLS certificate chain                        |
| `-o` | `ssl_key=/etc/memcached/tls/tls.key`        | Always                                         | Path to the TLS private key                              |
| `-o` | `ssl_ca_cert=/etc/memcached/tls/ca.crt`     | `ClientAuthMode()` is `optional` or `required` | Path to the CA cert                                      |
| `-o` | `ssl_verify_mode=1`                         | `ClientAuthMode()` is `optional`               | Verify a client certificate when the client presents one |
| `-o` | `ssl_verify_mode=2`                         | `ClientAuthMode()` is `required`               | Require a client certificate that `ca.crt` verifies      |

`ssl_ca_cert` alone verifies nothing: memcached's `ssl_verify_mode` defaults to
0 (none). TLS flags are appended after SASL flags (`-Y`) when both are enabled,
ensuring both features coexist. `spec.memcached.extraArgs` follow the TLS
flags. Memcached uses the last value of a repeated option, so an
`-o ssl_verify_mode=<n>` in `extraArgs` replaces the operator's value.

---

## cert-manager Certificate

With `issuerRef`, the operator reconciles a `cert-manager.io/v1` `Certificate`
and cert-manager issues and renews the Secret. The operator handles the
Certificate as `unstructured.Unstructured`; `go.mod` has no cert-manager
module. `internal/controller/certificate.go` holds the code below, and
`certificateGVK` is `cert-manager.io`, `v1`, `Certificate`.

### Detecting cert-manager

cert-manager is optional. `SetupWithManager` calls
`certManagerAvailable(mgr.GetRESTMapper())` once, which asks the RESTMapper for
the mapping of `certificateGVK`:

| RESTMapping Result | `certManagerAvailable` Returns                                | Effect                                                                                                                                                                                |
|--------------------|---------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Mapping found      | `true, nil`                                                   | `CertManagerAvailable` is `true`; the controller owns Certificates as metadata; log `cert-manager Certificate API found; reconciling spec.security.tls.issuerRef`                     |
| No-match error     | `false, nil`                                                  | `CertManagerAvailable` is `false`; no Certificate watch; log `cert-manager Certificate API not found; spec.security.tls.issuerRef will not be reconciled until the operator restarts` |
| Any other error    | `false, checking for the cert-manager Certificate API: <err>` | `SetupWithManager` returns the error, and the operator exits with `unable to create controller`                                                                                       |

The Certificate watch is `Owns` on a `metav1.PartialObjectMetadata` with
`certificateGVK` and `builder.OnlyMetadata`, added only when the API was found
(see [Watch Configuration](reconciler-scaffold-watches.md#watch-configuration)).
A watch on a kind the API server does not serve would keep the manager from
starting. The cost of the startup check: an operator started before
cert-manager was installed reconciles no Certificate until it restarts.

With cert-manager installed, the manager role needs the `certificates` rule
(see [RBAC Least-Privilege Permissions](operator-rbac-least-privilege.md#owned-resources-full-crud)).
Without it the Certificate watch cannot list, the cache does not sync, and the
manager exits, so the role must be applied together with the operator image.

### `reconcileCertificate`

```go
func (r *MemcachedReconciler) reconcileCertificate(ctx context.Context, mc *Memcached) (certManagerMissing bool, err error)
```

`reconcileResources` calls it first, before `reconcileStatefulSet`, and stores
`certManagerMissing` in the findings that `Reconcile` passes to
`reconcileStatus`:

| Condition                         | Action                                                                                            | Returns                     |
|-----------------------------------|---------------------------------------------------------------------------------------------------|-----------------------------|
| `CertManagerAvailable` is `false` | Touches no Certificate and sends no request for the kind                                          | `IsTLSIssuerEnabled(), nil` |
| `IsTLSIssuerEnabled()` is `false` | `deleteOwnedCertificate`                                                                          | `false`, its error          |
| Otherwise                         | `reconcileResource` with an unstructured Certificate `<name>-tls` and resource kind `Certificate` | `false`, its error          |

An error stops the resource steps before the StatefulSet is reconciled, and
controller-runtime retries the pass with backoff. Only a refused Certificate
(below) still leads to a status update. `reconcileResource` sets the
controller owner reference, emits `Created` and `Updated` events, and counts
the result in `memcached_operator_reconcile_resource_total` with
`resource_kind="Certificate"` (see
[Idempotent Create-or-Update](idempotent-create-or-update.md)).

The manager's client does not cache unstructured objects, so the
create-or-update reads the Certificate from the API server: one GET per
reconcile of an instance with `issuerRef`. With cert-manager found, an
instance without `issuerRef` costs one cache read in `deleteOwnedCertificate`
(see
[Manager Cache](manager-cache.md#certificates)).

`reconcileResource` refuses to change or adopt a Certificate the Memcached does
not control, as it does for every kind (see
[Ownership Check](idempotent-create-or-update.md#ownership-check)):

| Output | Text                                                                                                                             |
|--------|----------------------------------------------------------------------------------------------------------------------------------|
| Error  | `Certificate <namespace>/<name>-tls exists but is not controlled by Memcached <name>`                                            |
| Event  | `Warning`, reason `AlreadyExists`, note `Certificate <name>-tls exists and is not controlled by this Memcached; not adopting it` |

No later resource step runs, because the StatefulSet mounts the Secret of the
Certificate. The status is still written: `Degraded` is `True` with reason
`AlreadyExists`, and `Ready` is `False`, because the running pods may have an
older spec (see
[Name Conflicts](status-conditions-observedgeneration.md#name-conflicts)). The
request is retried with backoff until the Certificate is removed or renamed.

### `constructCertificate`

```go
func constructCertificate(mc *Memcached, cert *unstructured.Unstructured) error
```

Sets the desired state on the Certificate:

| Certificate Field      | Value                                                                                                                |
|------------------------|----------------------------------------------------------------------------------------------------------------------|
| `metadata.labels`      | `labelsForMemcached(name)`; replaces the labels the object had                                                       |
| `spec.secretName`      | `TLSSecretName()`, which is `<name>-tls`                                                                             |
| `spec.dnsNames`        | `certificateDNSNames(name, namespace)`                                                                               |
| `spec.issuerRef.name`  | `issuerRef.name`                                                                                                     |
| `spec.issuerRef.kind`  | `issuerRef.kind`, or `Issuer` when empty                                                                             |
| `spec.issuerRef.group` | `issuerRef.group`, or `cert-manager.io` when empty                                                                   |
| `spec.usages`          | `digital signature`, `key encipherment`, `server auth`, and `client auth` with monitoring and `clientAuth: required` |

With monitoring and `clientAuth: required` the exporter sidecar presents this
certificate as its client certificate, and memcached refuses a client
certificate without `client auth`. When the usages change, cert-manager
reissues the certificate, and the new Secret content makes the StatefulSet
replace its pods.

It sets each field with `unstructured.SetNestedField` or
`unstructured.SetNestedStringSlice`, so a field it does not set, such as
`spec.duration` set by someone else, survives a reconcile. The duration, the
renewal time, and the private key settings stay at cert-manager's defaults.
The CR cannot set them or the DNS names; a user who needs them creates the
Certificate and references its Secret with `certificateSecretRef`.

### `certificateDNSNames`

```go
func certificateDNSNames(name, namespace string) []string
```

Returns six names, in this order. For a Memcached `my-cache` in namespace
`prod`:

| DNS Name                            | Covers                                                                           |
|-------------------------------------|----------------------------------------------------------------------------------|
| `my-cache`                          | The Service from the same namespace                                              |
| `my-cache.prod`                     | The Service                                                                      |
| `my-cache.prod.svc`                 | The Service                                                                      |
| `my-cache.prod.svc.cluster.local`   | The Service, with the cluster domain                                             |
| `*.my-cache.prod.svc`               | The per-pod names in `status.serverList`, such as `my-cache-0.my-cache.prod.svc` |
| `*.my-cache.prod.svc.cluster.local` | The per-pod names, with the cluster domain                                       |

The wildcards name no replica count, so scaling does not reissue the
certificate. The cluster domain is fixed to `cluster.local`. Because the
operator computes the names, a CR obtains a certificate only for its own
instance's names, whatever issuer it names.

### `deleteOwnedCertificate`

```go
func (r *MemcachedReconciler) deleteOwnedCertificate(ctx context.Context, mc *Memcached) error
```

Reads the Certificate `<name>-tls` as `metav1.PartialObjectMetadata` through
the cached client, which the metadata watch serves. It follows the ownership
check of `deleteLegacyDeployment` (see
[Legacy Deployment Migration](deployment-reconciliation.md#legacy-deployment-migration)),
because a user may already have a Certificate of that name:

| Case                              | Result                                                                                                       |
|-----------------------------------|--------------------------------------------------------------------------------------------------------------|
| Not found                         | `nil`                                                                                                        |
| Read fails with another error     | `fetching Certificate: <err>`                                                                                |
| The Memcached does not control it | Left alone, `V(1)` log `Skipping Certificate not controlled by this Memcached`, `nil`                        |
| The Memcached controls it         | Deleted; Info log `Deleted Certificate`, `Normal` event `Deleted` with note `Deleted Certificate <name>-tls` |
| Delete returns NotFound           | `nil`                                                                                                        |
| Delete fails with another error   | `deleting Certificate: <err>`                                                                                |

### The Secret `<name>-tls`

cert-manager creates the Secret. The operator never writes it and sets no
owner reference on it. Removing `issuerRef`, disabling TLS, or deleting the
Memcached removes the Certificate, the last through garbage collection, and
cert-manager by default leaves the Secret in place.

Replacing `issuerRef` with `certificateSecretRef: {name: <name>-tls}` keeps the
same Secret mounted: the volume, the args, and the secret hash stay the same,
so the pods are not restarted. Nothing renews the certificate after that.

### Status

| Situation                                                                                      | `Degraded`                                                          |
|------------------------------------------------------------------------------------------------|---------------------------------------------------------------------|
| `issuerRef` set, TLS enabled, `CertManagerAvailable` `false`                                   | `True`, reason `CertManagerNotAvailable`, ahead of `SecretNotFound` |
| Certificate exists, cert-manager has not issued the Secret yet                                 | `True`, reason `SecretNotFound`, message names `<name>-tls`         |
| `issuerRef` set, `CertManagerAvailable` `true`, the Memcached does not control the Certificate | `True`, reason `AlreadyExists`, ahead of `SecretNotFound`           |

The `CertManagerNotAvailable` message is `spec.security.tls.issuerRef is set,
but the cert-manager.io/v1 Certificate API was not found when the operator
started; install cert-manager and restart the operator`. The StatefulSet is
still reconciled with a volume for `<name>-tls`, and its pods wait for that
Secret. While a Secret is pending, the Certificate's own status and events say
why; the operator does not copy them (see
[Status Conditions](status-conditions-observedgeneration.md#degraded)).

---

## Certificate Rotation

A renewed certificate reaches memcached through a rolling restart, the same
way for a Secret cert-manager writes as for one the user updates:

1. The metadata-only Secret watch maps the event for the Secret
   `TLSSecretName()` names to the Memcached (`mapSecretToMemcached`).
2. `reconcileStatefulSet` reads the Secret from the API server
   (`fetchReferencedSecrets`), and `computeSecretHash` gives a new hash.
3. The hash is the `memcached.c5c3.io/secret-hash` pod template annotation, so
   the StatefulSet replaces its pods one at a time.

The operator does not use memcached's `refresh_certs` command. See
[Secret Hash Computation and References](secret-hash-and-references.md).

---

## StatefulSet Mapping

In `constructStatefulSet`, TLS configuration is applied as follows:

| CR Field                                                       | StatefulSet Field                                                                                 |
|----------------------------------------------------------------|---------------------------------------------------------------------------------------------------|
| `spec.security.tls.enabled`                                    | Container args include `-Z`, `-o ssl_chain_cert`, `-o ssl_key`                                    |
| `spec.security.tls.certificateSecretRef`                       | `spec.template.spec.volumes[]` — Secret volume named `tls-certificates` for the named Secret      |
| `spec.security.tls.issuerRef`                                  | `spec.template.spec.volumes[]` — Secret volume named `tls-certificates` for `<name>-tls`          |
| `spec.security.tls.clientAuth: optional`                       | Container args include `-o ssl_ca_cert` and `-o ssl_verify_mode=1`; volume includes `ca.crt` item |
| `spec.security.tls.clientAuth: required` or `enableClientCert` | Container args include `-o ssl_ca_cert` and `-o ssl_verify_mode=2`; volume includes `ca.crt` item |

With monitoring enabled, the `exporter` container also gets arguments for TLS;
see [Exporter Sidecar Injection](exporter-sidecar-injection.md#tls).

Container ports, with and without TLS:

| Port  | Name        | Protocol |
|-------|-------------|----------|
| 11211 | `memcached` | TCP      |

Volume mount on the `memcached` container, and on the `exporter` container with
monitoring and `clientAuth: required`:

| Name               | Mount Path           | Read-Only |
|--------------------|----------------------|-----------|
| `tls-certificates` | `/etc/memcached/tls` | Yes       |

---

## Service Mapping

`constructService` has no TLS branch. The Service has the one `memcached` port
with and without TLS:

| Port  | Name        | Target Port | Protocol |
|-------|-------------|-------------|----------|
| 11211 | `memcached` | `memcached` | TCP      |

Metrics port 9150 is added when `spec.monitoring.enabled` is `true`.

---

## CR Examples

### TLS Enabled

```yaml
apiVersion: memcached.c5c3.io/v1alpha1
kind: Memcached
metadata:
  name: my-cache
  namespace: default
spec:
  replicas: 3
  security:
    tls:
      enabled: true
      certificateSecretRef:
        name: memcached-tls-certs
```

Produces a StatefulSet with:

```yaml
spec:
  template:
    spec:
      containers:
        - name: memcached
          args:
            - "-m"
            - "64"
            - "-c"
            - "1024"
            - "-t"
            - "4"
            - "-I"
            - "1m"
            - "-Z"
            - "-o"
            - "ssl_chain_cert=/etc/memcached/tls/tls.crt"
            - "-o"
            - "ssl_key=/etc/memcached/tls/tls.key"
          ports:
            - name: memcached
              containerPort: 11211
              protocol: TCP
          volumeMounts:
            - name: tls-certificates
              mountPath: /etc/memcached/tls
              readOnly: true
      volumes:
        - name: tls-certificates
          secret:
            secretName: memcached-tls-certs
            items:
              - key: tls.crt
                path: tls.crt
              - key: tls.key
                path: tls.key
```

And a Service with:

```yaml
spec:
  ports:
    - name: memcached
      port: 11211
      targetPort: memcached
      protocol: TCP
```

### TLS from a cert-manager Issuer

```yaml
apiVersion: memcached.c5c3.io/v1beta1
kind: Memcached
metadata:
  name: my-cache
  namespace: default
spec:
  replicas: 3
  security:
    tls:
      enabled: true
      issuerRef:
        name: memcached-ca
```

The API server defaults `kind` to `Issuer` and `group` to `cert-manager.io`.
The operator creates:

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: my-cache-tls
  namespace: default
  labels:
    app.kubernetes.io/name: memcached
    app.kubernetes.io/instance: my-cache
    app.kubernetes.io/managed-by: memcached-operator
  ownerReferences:
    - apiVersion: memcached.c5c3.io/v1beta1
      kind: Memcached
      name: my-cache
      controller: true
      blockOwnerDeletion: true
spec:
  secretName: my-cache-tls
  dnsNames:
    - my-cache
    - my-cache.default
    - my-cache.default.svc
    - my-cache.default.svc.cluster.local
    - "*.my-cache.default.svc"
    - "*.my-cache.default.svc.cluster.local"
  issuerRef:
    name: memcached-ca
    kind: Issuer
    group: cert-manager.io
  usages:
    - digital signature
    - key encipherment
    - server auth
```

The StatefulSet is the same as in [TLS Enabled](#tls-enabled), with
`secretName: my-cache-tls` in the `tls-certificates` volume.

### TLS with CA Certificate (Mutual TLS)

```yaml
spec:
  replicas: 3
  security:
    tls:
      enabled: true
      certificateSecretRef:
        name: memcached-tls-certs
      clientAuth: required
```

Adds `-o ssl_ca_cert=/etc/memcached/tls/ca.crt` and `-o ssl_verify_mode=2` to
container args and includes `ca.crt` in the Secret volume items:

```yaml
volumes:
  - name: tls-certificates
    secret:
      secretName: memcached-tls-certs
      items:
        - key: tls.crt
          path: tls.crt
        - key: tls.key
          path: tls.key
        - key: ca.crt
          path: ca.crt
```

The deprecated `enableClientCert: true` without `clientAuth` produces the same
args and volume, and the webhook returns the deprecation warning.

### Optional Client Certificates

```yaml
spec:
  replicas: 3
  security:
    tls:
      enabled: true
      issuerRef:
        name: memcached-ca
      clientAuth: optional
```

Adds `-o ssl_ca_cert=/etc/memcached/tls/ca.crt` and `-o ssl_verify_mode=1` and
the `ca.crt` item. Memcached accepts a client without a certificate and one
with a certificate from the `memcached-ca` CA, and refuses a client with a
certificate from another CA.

### TLS with SASL Authentication

```yaml
spec:
  replicas: 3
  security:
    sasl:
      enabled: true
      credentialsSecretRef:
        name: memcached-sasl-creds
    tls:
      enabled: true
      certificateSecretRef:
        name: memcached-tls-certs
```

Both SASL and TLS are configured simultaneously:

- Container args include both `-Y /etc/memcached/sasl/password-file` (SASL) and
  `-Z`, `-o ssl_chain_cert`, `-o ssl_key` (TLS)
- Two volumes are mounted: `sasl-credentials` at `/etc/memcached/sasl` and
  `tls-certificates` at `/etc/memcached/tls`
- Container exposes port 11211 (`memcached`) only

### TLS Disabled (Default)

```yaml
apiVersion: memcached.c5c3.io/v1alpha1
kind: Memcached
metadata:
  name: my-cache
spec:
  replicas: 3
```

No TLS flags, volumes, or volume mounts are configured on the StatefulSet. The
Service has only the `memcached` port (11211/TCP).

---

## Runtime Behavior

| Action                                                                     | Result                                                                                                                                            |
|----------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------|
| Enable TLS (`enabled: true`)                                               | `-Z` and `ssl_*` args added; TLS volume and mount added                                                                                           |
| Plaintext client connects to a TLS-enabled pod                             | Connection reset                                                                                                                                  |
| Client without a certificate connects to a pod with `clientAuth: required` | Refused with the TLS alert `certificate required` (`handshake failure` under TLS 1.2)                                                             |
| Client without a certificate connects to a pod with `clientAuth: optional` | Accepted                                                                                                                                          |
| Client with a certificate that `ca.crt` does not verify connects           | Refused with the TLS alert `unknown ca`, with `clientAuth` `optional` or `required`                                                               |
| Set `clientAuth: optional`                                                 | `-o ssl_ca_cert` and `-o ssl_verify_mode=1` args added; `ca.crt` included in volume items                                                         |
| Set `clientAuth: required` or `enableClientCert: true`                     | `-o ssl_ca_cert` and `-o ssl_verify_mode=2` args added; `ca.crt` included in volume items                                                         |
| Change `certificateSecretRef`                                              | StatefulSet updated with new Secret reference                                                                                                     |
| Set `issuerRef`                                                            | Certificate `<name>-tls` created; the volume names the Secret `<name>-tls`                                                                        |
| Set `issuerRef` while cert-manager was not found at startup                | No Certificate; `Degraded=True` with reason `CertManagerNotAvailable`                                                                             |
| Certificate created, Secret not issued yet                                 | `Degraded=True` with reason `SecretNotFound`; pods wait for the Secret volume                                                                     |
| cert-manager renews the certificate                                        | Secret hash changes; the StatefulSet replaces its pods one at a time                                                                              |
| Remove `issuerRef`, or disable TLS while `issuerRef` is set                | Certificate deleted when the Memcached controls it; the Secret stays                                                                              |
| Certificate `<name>-tls` exists that the Memcached does not control        | With `issuerRef`: Certificate left alone, StatefulSet not reconciled, `Degraded=True` with reason `AlreadyExists`, `Ready=False`, `Warning` event |
| Disable TLS (`enabled: false`)                                             | All TLS args, volume, and mount removed from StatefulSet                                                                                          |
| Remove `spec.security.tls`                                                 | Same as disabled — all TLS artifacts removed                                                                                                      |
| Enable TLS with monitoring                                                 | The exporter connects over TLS and does not verify the server certificate                                                                         |
| Set `clientAuth: required` with monitoring                                 | The exporter mounts the TLS volume and presents `tls.crt`; with `issuerRef` the Certificate gets `client auth`                                    |
| Enable TLS + SASL                                                          | Both feature sets coexist: separate volumes, mounts, and args                                                                                     |
| Reconcile twice with same spec                                             | No StatefulSet, Service, or Certificate update (idempotent)                                                                                       |
| External drift (manual removal)                                            | Corrected on next reconciliation cycle                                                                                                            |

Each change to the pod template makes the StatefulSet replace its pods one at a
time with a rolling update.

---

## Implementation

`internal/controller/deployment.go` holds the pod template helpers:

1. `buildTLSVolume` — returns `*corev1.Volume` or nil
2. `buildTLSVolumeMount` — returns `*corev1.VolumeMount` or nil
3. `buildTLSArgs` — returns the TLS args for `ClientAuthMode()`, or nil
4. `buildMemcachedArgs` — appends the result of `buildTLSArgs` after the SASL
   flags

In `constructStatefulSet`:
- `buildTLSVolume` result is appended to the volumes slice when non-nil
- `buildTLSVolumeMount` result is appended to the memcached container's volume
  mounts when non-nil
- TLS flags are included in args via `buildMemcachedArgs`

`internal/controller/certificate.go` holds `certificateGVK`,
`certManagerAvailable`, `certificateDNSNames`, `constructCertificate`,
`reconcileCertificate`, and `deleteOwnedCertificate`. In
`internal/controller/memcached_controller.go`, `SetupWithManager` sets
`CertManagerAvailable` and adds the Certificate watch, `reconcileResources`
calls `reconcileCertificate` before `reconcileStatefulSet`, and the
`+kubebuilder:rbac` marker for `cert-manager.io` `certificates` generates the
role rule. `api/v1beta1/memcached_types.go` holds `TLSSecretName`,
`IsTLSIssuerEnabled`, and `ClientAuthMode`; `v1alpha1` has the same fields
without the helpers, and `convertTLSTo`/`convertTLSFrom` convert them (see
[API Version Conversion](api-version-conversion.md#nested-struct-helpers)).

The TLS implementation follows the same pattern as SASL authentication
(MO-0017): pure builder functions for volume/mount, extended args function, and
integration into the existing `constructStatefulSet` function.
