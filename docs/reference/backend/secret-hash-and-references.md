# Secret Hash Computation and References

Reference documentation for the secret hash computation, secret fetching, and
secret-to-Memcached mapping functions used by the reconciler to detect Secret
content changes and trigger re-reconciliation.

**Source**: `internal/controller/secret.go`

## Overview

The operator needs to detect when referenced Secrets (SASL credentials or TLS
certificates) change so it can update the Memcached StatefulSet accordingly. Three
helper functions in `internal/controller/secret.go` support this:

1. **`computeSecretHash`** — produces a deterministic SHA-256 hex digest over
   Secret `.data` fields, enabling the reconciler to detect content changes by
   comparing hash values across reconciliation cycles.
2. **`fetchReferencedSecrets`** — resolves `SASLSpec.CredentialsSecretRef` and
   the TLS certificate Secret that `TLSSecretName` names from a Memcached CR
   into actual Secret objects, reporting which Secrets are present and which
   are missing.
3. **`mapSecretToMemcached`** — returns a `handler.MapFunc` that maps Secret
   change events to `reconcile.Request`s for Memcached CRs referencing that
   Secret, enabling watch-based re-reconciliation on Secret updates.

These functions are pure helpers — they do not modify the `MemcachedReconciler`
struct or the reconciliation loop directly.

---

## `computeSecretHash`

```go
func computeSecretHash(secrets ...*corev1.Secret) string
```

Returns a deterministic SHA-256 hex digest over the `.data` fields of the
provided Secrets. The hash is stable regardless of argument order or Go map
iteration order.

### Algorithm

1. **Filter**: If no Secrets are provided, or all Secrets have nil/empty `.data`,
   return `""`.
2. **Sort Secrets**: Copy the input slice and sort by `Secret.Name`
   (lexicographic). This ensures `computeSecretHash(A, B)` and
   `computeSecretHash(B, A)` produce the same result.
3. **Initialize hasher**: Create a `sha256.New()` hasher.
4. **Write data**: For each Secret (in sorted order), sort its `.data` keys
   lexicographically, then for each key write:
   ```text
   secretName \x00 key \x00 value
   ```
   The null byte (`\x00`) separator prevents ambiguity between key/value
   boundaries (e.g., key `"ab"` + value `"cd"` vs key `"a"` + value `"bcd"`).
5. **Return hex**: `hex.EncodeToString(h.Sum(nil))` — a 64-character lowercase
   hex string.

### Behavior

| Input                                     | Output                             |
|-------------------------------------------|------------------------------------|
| No Secrets (zero arguments)               | `""`                               |
| All Secrets have nil `.data`              | `""`                               |
| All Secrets have empty `.data`            | `""`                               |
| One or more Secrets with non-empty data   | 64-char lowercase hex SHA-256 hash |
| Same Secrets in different argument order  | Same hash (order-independent)      |
| Same Secret data with different key order | Same hash (key-order-independent)  |
| Any `.data` value changed                 | Different hash                     |
| Duplicate Secret (same object twice)      | Deterministic (sorted by name)     |

### Determinism Guarantees

- **Secret order**: Secrets are sorted by `.Name` before hashing.
- **Key order**: `.data` keys within each Secret are sorted lexicographically.
- **Binary safety**: Values are written as raw bytes; non-UTF-8 data is handled
  correctly.

---

## `fetchReferencedSecrets`

```go
func fetchReferencedSecrets(
    ctx context.Context,
    c client.Reader,
    mc *memcachedv1beta1.Memcached,
) ([]*corev1.Secret, []string, error)
```

Resolves the Secret references from the Memcached CR's `spec.security` into
actual Secret objects. Returns two slices and an error:

- `found`: Secrets that were read.
- `missing`: names of Secrets the API server reports as not found.
- `error`: the first read error other than NotFound, wrapped as
  `fetching Secret <namespace>/<name>: <err>`. `found` and `missing` are `nil`
  then.

`reconcileStatefulSet` passes `r.liveReader()`, the reconciler's `APIReader`,
so each read goes to the API server: the cache holds Secrets as metadata only
(see [Manager Cache](manager-cache.md#secrets)).

### Resolution Logic

1. **Collect unique names**: Inspect `spec.security.sasl.credentialsSecretRef.name`
   (when SASL is enabled) and `mc.TLSSecretName()` (when `mc.IsTLSEnabled()`).
   An empty name is skipped. Uses a `map[string]struct{}` to deduplicate — if
   both refs point to the same Secret name, it is fetched only once.
2. **Nil-safe checks**: Each level of the spec is nil-checked:
   - `spec.security` nil → no refs collected
   - `spec.security.sasl` nil → SASL ref skipped
   - `spec.security.tls` nil → TLS ref skipped
3. **Fetch each Secret**: For each unique name, performs `Get` with the
   Memcached CR's namespace. On success, the Secret is appended to `found`; on
   NotFound, the name is appended to `missing`. Any other error (a timeout, a
   5xx, a Forbidden, a cancelled context) is returned at once, so a transient
   failure is never reported as a missing Secret.
4. **Empty case**: If no refs are collected (neither SASL nor TLS enabled, or
   both specs are nil), returns `nil, nil, nil`.

### Behavior

| Spec State                                          | `found`         | `missing`        | `error`                              |
|-----------------------------------------------------|-----------------|------------------|--------------------------------------|
| Neither SASL nor TLS enabled                        | `nil`           | `nil`            | `nil`                                |
| `spec.security` is nil                              | `nil`           | `nil`            | `nil`                                |
| SASL enabled, Secret exists                         | `[saslSecret]`  | `[]`             | `nil`                                |
| SASL enabled, Secret missing                        | `[]`            | `["sasl-ref"]`   | `nil`                                |
| TLS enabled, Secret exists                          | `[tlsSecret]`   | `[]`             | `nil`                                |
| TLS enabled, Secret missing                         | `[]`            | `["tls-ref"]`    | `nil`                                |
| TLS enabled with `issuerRef`, Secret not issued yet | `[]`            | `["<name>-tls"]` | `nil`                                |
| Both enabled, both exist                            | `[sasl, tls]`   | `[]`             | `nil`                                |
| Both enabled, same Secret name                      | `[secret]` (1x) | `[]`             | `nil`                                |
| Both enabled, SASL missing                          | `[tlsSecret]`   | `["sasl-ref"]`   | `nil`                                |
| A read fails with another error                     | `nil`           | `nil`            | `fetching Secret <ns>/<name>: <err>` |

### Relationship to CRD Types

The function reads from these CRD field paths (defined in
`api/v1alpha1/memcached_types.go`):

```text
spec.security.sasl.credentialsSecretRef.name  → SASLSpec.CredentialsSecretRef
spec.security.tls.certificateSecretRef.name   → TLSSpec.CertificateSecretRef
spec.security.tls.issuerRef                   → TLSSpec.IssuerRef
```

The SASL and TLS references use `corev1.LocalObjectReference`, which contains
a single `Name` field. The Secret is fetched from the same namespace as the
Memcached CR.

The TLS Secret name comes from `TLSSecretName`:

| Spec State                                 | `TLSSecretName()`           |
|--------------------------------------------|-----------------------------|
| `spec.security` or `spec.security.tls` nil | `""`                        |
| `issuerRef` set                            | `<name>-tls`                |
| `issuerRef` nil                            | `certificateSecretRef.name` |

With `issuerRef`, cert-manager writes the Secret `<name>-tls` for the
Certificate the operator reconciles (see
[TLS Encryption](tls-encryption.md#cert-manager-certificate)). Until it does,
the Secret is reported as missing, without an error.

---

## `mapSecretToMemcached`

```go
func mapSecretToMemcached(c client.Client) handler.MapFunc
```

Returns a `handler.MapFunc` closure that maps a Secret event to
`[]reconcile.Request` for Memcached CRs that reference the changed Secret. This
enables the controller to watch Secrets and re-reconcile affected Memcached CRs
when a Secret is updated (e.g., certificate rotation, credential change).

### Mapping Logic

1. **Extract Secret identity**: Read `Name` and `Namespace` from the event
   object.
2. **List Memcached CRs**: List all `MemcachedList` items in the Secret's
   namespace using `client.InNamespace`. The list reads the manager's cache. If
   it fails, the function returns `nil` and logs this message at error level,
   with the Secret's name and namespace under the keys `secret` and `namespace`:
   `Failed to list Memcached resources for a Secret event, dropping the event`
3. **Filter by reference**: For each Memcached CR, check if:
   - `spec.security.sasl.credentialsSecretRef.name` matches the Secret name, OR
   - `mc.TLSSecretName()` matches the Secret name: the `certificateSecretRef`
     name, or `<name>-tls` when `issuerRef` is set.
4. **Build requests**: For each matching CR, append a `reconcile.Request` with
   the CR's `NamespacedName`.
5. **Return**: The list of requests (may be empty if no CRs reference the
   Secret).

### Behavior

| Scenario                                   | Result                                  |
|--------------------------------------------|-----------------------------------------|
| CR's SASL ref matches Secret name          | `reconcile.Request` for that CR         |
| CR's TLS ref matches Secret name           | `reconcile.Request` for that CR         |
| CR has `issuerRef`, Secret is `<name>-tls` | `reconcile.Request` for that CR         |
| No CR references the Secret                | Empty list                              |
| Multiple CRs reference the same Secret     | One `reconcile.Request` per matching CR |
| CR in different namespace than Secret      | Not matched (namespace-scoped listing)  |
| CR has nil `spec.security`                 | Safely skipped, no panic                |
| Listing the Memcached CRs fails            | Logs the error and returns `nil`        |

### Namespace Scoping

The function only lists Memcached CRs in the same namespace as the changed
Secret (`client.InNamespace(secretNamespace)`). CRs in other namespaces are
never evaluated, ensuring correct multi-tenant behavior.

### Safety

- CRs with nil `spec.security` are skipped without panic.
- CRs with nil `spec.security.sasl` or `spec.security.tls` are handled — the
  SASL ref check is guarded by a nil check, and `TLSSecretName` returns `""`
  for a nil `spec.security.tls`.

---

## Integration into Reconciliation Loop

These three functions are integrated into the reconciliation loop as follows:

- **`mapSecretToMemcached`** is registered as a `Watches` handler in
  `SetupWithManager` with `builder.OnlyMetadata`, so Secret changes trigger
  reconciliation of referencing Memcached CRs while the cache holds only Secret
  metadata. The handler uses only the name and namespace of the event object.
- **`fetchReferencedSecrets`** is called at the start of `reconcileStatefulSet`
  with the live reader to resolve Secret refs and identify missing Secrets. A
  read error other than NotFound ends `reconcileStatefulSet` before it touches
  the StatefulSet, so the stored secret hash stays as it is and the request is
  retried with backoff.
- **`computeSecretHash`** computes a SHA-256 hash over the fetched Secrets,
  which is passed to `constructStatefulSet` along with the restart-trigger
  annotation value from the CR.

The flow within `reconcileStatefulSet`:

```text
Secret updated
      │
      ▼
mapSecretToMemcached          ← watch handler triggers reconcile
      │
      ▼
reconcileStatefulSet
  ├─ fetchReferencedSecrets   ← resolves Secret refs → found + missing
  ├─ computeSecretHash        ← hash over found Secrets
  ├─ read restart-trigger     ← from CR annotations
  └─ constructStatefulSet     ← writes hash + trigger as pod annotations
      │
      ▼
Pod template annotations changed → StatefulSet replaces pods one at a time
      │
      ▼
missing Secrets returned → reconcileStatus sets SecretNotFound condition
```

The hash is stored as the `memcached.c5c3.io/secret-hash` pod template
annotation on the StatefulSet, and the restart trigger as
`memcached.c5c3.io/restart-trigger`. Changes to either value start a rolling
update of the StatefulSet, which replaces the pods one at a time. A
certificate that cert-manager issues or renews for `issuerRef` reaches the
pods the same way as a Secret the user rotates: the Secret event requeues the
Memcached, the hash changes, and the StatefulSet rolls. Missing
Secret names are returned by `reconcileStatefulSet` and
forwarded to `reconcileStatus`, which sets a `Degraded` condition with reason
`SecretNotFound`.
