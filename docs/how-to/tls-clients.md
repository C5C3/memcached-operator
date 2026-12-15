# Connecting Clients over TLS

This guide shows how a client connects to a Memcached instance with
`spec.security.tls.enabled: true`: which port and names to use, which CA to
trust, when the client needs its own certificate, and how to configure
oslo.cache, pymemcache, and dogpile.cache. It ends with a connection check
that uses `openssl s_client`. To turn on TLS for an instance, see section 4,
TLS-Enabled, in [Examples](examples.md).

In the commands below, `<name>` is the name of the Memcached resource and
`<namespace>` its namespace.

## Port and names

Memcached serves TLS on port 11211, the only memcached port of the instance.
With TLS enabled it accepts only TLS connections on that port.

With `spec.security.tls.issuerRef`, the operator requests a certificate for
these DNS names, in this order:

1. `<name>`
2. `<name>.<namespace>`
3. `<name>.<namespace>.svc`
4. `<name>.<namespace>.svc.cluster.local`
5. `*.<name>.<namespace>.svc`
6. `*.<name>.<namespace>.svc.cluster.local`

The first four are the names of the headless Service. The two wildcards match
the name of each pod, such as the entries of
[`status.serverList`](../reference/crd-reference.md#serverlist)
(`<statefulset>-<i>.<name>.<namespace>.svc:11211`). They name no replica
count, so scaling the instance keeps the certificate. The operator always uses
the cluster domain `cluster.local` in these names; in a cluster with another
cluster domain, use the names that end in `.svc`.

Connect by one of these names. The certificate holds no IP address, so a
client that connects to an IP address fails the host name check.

With `certificateSecretRef`, the certificate is the one you put in the Secret.
Give it the names your clients connect to; the list above covers the Service
and every pod.

## Trust the CA

**With `issuerRef`.** cert-manager writes the certificate to the Secret
`<name>-tls` in the namespace of the Memcached. When cert-manager knows the CA
of the issuer, it stores the CA certificate in that Secret under `ca.crt`.
Clients verify the server against it:

```bash
kubectl get secret <name>-tls -n <namespace> -o jsonpath='{.data.ca\.crt}' | base64 -d > ca.crt
```

cert-manager's documentation says that `ca.crt` can be copied to the client's
trust store but should not be mounted into it directly, as "it will be updated
when the certificate is renewed" (see
[Certificate resource](https://cert-manager.io/docs/usage/certificate/)). Give
clients only `ca.crt`, not the Secret itself: it also holds the server's
private key (see [Trusting certificates](https://cert-manager.io/docs/trust/)).

**With `certificateSecretRef`.** Clients trust the CA that signed the
certificate in your Secret.

**Issuers that write no `ca.crt`.** With an ACME issuer, cert-manager does not
know the CA, and the Secret has no `ca.crt`. Clients then verify the server
against their system trust store: leave `tls_cafile` unset in oslo.cache, or
call `ssl.create_default_context()` without `cafile`, which loads the default
CA certificates.

## Client certificates

`spec.security.tls.clientAuth` decides whether memcached asks clients for a
certificate:

| `clientAuth` | Options the operator adds                                       | Client without a certificate | Client whose certificate `ca.crt` does not verify |
|--------------|-----------------------------------------------------------------|------------------------------|---------------------------------------------------|
| `none`       | none                                                            | accepted                     | accepted; no certificate is requested             |
| `optional`   | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=1` | accepted                     | refused                                           |
| `required`   | `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=2` | refused                      | refused                                           |

An unset `clientAuth` means `required` when the deprecated
`enableClientCert: true` is set, and `none` otherwise. To move existing clients
to client certificates, set `optional`, give every client a certificate, then
switch to `required`. Each switch to another mode changes the memcached
arguments, so the StatefulSet replaces the pods one at a time and each new pod
starts with an empty cache.

For `optional` and `required`, memcached reads `ca.crt` from the same Secret as
its own certificate and verifies client certificates against it:

- **With `issuerRef`**, that is the `ca.crt` cert-manager writes to
  `<name>-tls`, so client certificates must come from the same issuer. This
  works with a CA issuer, which signs every certificate with its CA. A
  SelfSigned issuer signs each certificate with that certificate's own key, so
  a client certificate from it does not verify against the server's `ca.crt`.
  With an issuer that writes no `ca.crt`, such as ACME, `optional` and
  `required` do not work with `issuerRef`, because the pods cannot mount the
  missing key. Use `certificateSecretRef` with a Secret that holds `tls.crt`,
  `tls.key`, and the `ca.crt` of the CA that signs the client certificates.
- **With `certificateSecretRef`**, client certificates must be signed by the CA
  in the Secret's `ca.crt`.

The operator's memcached-exporter is a client too. With monitoring enabled and
`required`, it presents the server's own certificate:

- **With `issuerRef`**, there is nothing to do. The operator requests the
  certificate with the usage `client auth`.
- **With `certificateSecretRef`**, `tls.crt` must allow client authentication
  (its extended key usage contains `clientAuth`, or it has none), and the
  Secret's `ca.crt` must verify it. Otherwise memcached refuses the exporter,
  and it reports `memcached_up 0`. The webhook returns a warning that says so,
  also for a suitable certificate, because it does not read the Secret.

With `none` and `optional` the exporter connects without a certificate.

A client certificate from the CA issuer the Memcached names in `issuerRef`:

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: keystone-memcached-client
  namespace: openstack
spec:
  secretName: keystone-memcached-client
  commonName: keystone
  usages:
    - client auth
  issuerRef:
    name: memcached-ca
    kind: Issuer
```

cert-manager writes the client's `tls.crt` and `tls.key` to the Secret
`keystone-memcached-client`. An Issuer issues certificates only in its own
namespace; for clients in other namespaces, name a ClusterIssuer in the
Memcached's `issuerRef` (`kind: ClusterIssuer`) and in the client's
Certificate.

## oslo.cache (Keystone)

OpenStack services such as Keystone configure memcached through the `[cache]`
section of their configuration file, here `keystone.conf`:

```ini
[cache]
enabled = true
backend = dogpile.cache.pymemcache
memcache_servers = <name>.<namespace>.svc:11211
tls_enabled = true
tls_cafile = /etc/keystone/memcached/ca.crt
# Only for clientAuth optional or required:
tls_certfile = /etc/keystone/memcached-client/tls.crt
tls_keyfile = /etc/keystone/memcached-client/tls.key
```

The paths are where you mount the files into the service's pod. The host of
each `memcache_servers` entry must be one of the certificate's names: a name of
the Service or a per-pod name from `status.serverList`.

| Option                | Value                                                                                  |
|-----------------------|----------------------------------------------------------------------------------------|
| `tls_enabled`         | `true`                                                                                 |
| `tls_cafile`          | Path to `ca.crt`. Unset, oslo.cache uses the system trust store.                       |
| `tls_certfile`        | Path to the client certificate, for `clientAuth: optional` or `required`.              |
| `tls_keyfile`         | Path to the client's private key. Unset, oslo.cache takes the key from `tls_certfile`. |
| `tls_allowed_ciphers` | Optional. The allowed ciphers, in the OpenSSL cipher list format.                      |
| `tls_minimum_version` | Optional. The lowest TLS version, `1.2` or `1.3`.                                      |
| `tls_maximum_version` | Optional. The highest TLS version, `1.2` or `1.3`.                                     |

The [oslo.cache configuration reference](https://docs.openstack.org/oslo.cache/latest/configuration/index.html)
lists `dogpile.cache.pymemcache` and `oslo_cache.memcache_pool` among the
memcached backends that support `tls_enabled`. `dogpile.cache.memcached` is not
on the list: oslo.cache 4.4.1 refuses it with `TLS setting via [cache]
tls_enabled is not supported by the dogpile.cache.memcached backend`. The list
also names `dogpile.cache.bmemcache`, which is not a valid `backend` value, and
oslo.cache 4.4.1 refuses the valid `dogpile.cache.bmemcached` with the same
error. Use `dogpile.cache.pymemcache` or `oslo_cache.memcache_pool`.

## pymemcache

pymemcache takes an `ssl.SSLContext` as the `tls_context` argument of its
client:

```python
import ssl
from pymemcache.client.base import Client

context = ssl.create_default_context(cafile="ca.crt")
# Only for clientAuth optional or required:
context.load_cert_chain(certfile="tls.crt", keyfile="tls.key")

client = Client(("<name>.<namespace>.svc", 11211), tls_context=context)
print(client.version())
```

`ssl.create_default_context()` verifies the server certificate and its host
name. pymemcache checks the host of the server address, so use one of the
certificate's names there. `HashClient` takes the same `tls_context` argument,
with a list of servers such as the entries of `status.serverList`.

## dogpile.cache

The `dogpile.cache.pymemcache` backend of dogpile.cache takes a `tls_context`
argument, documented as "optional TLS context, will be used for TLS
connections":

```python
import ssl
from dogpile.cache import make_region

context = ssl.create_default_context(cafile="ca.crt")

region = make_region().configure(
    "dogpile.cache.pymemcache",
    expiration_time=3600,
    arguments={
        "url": ["<name>.<namespace>.svc:11211"],
        "tls_context": context,
    },
)
```

Load a client certificate into the context with `load_cert_chain()`, as in the
pymemcache example, for `clientAuth: optional` or `required`.

## Check the connection with openssl

Take the address of the first pod from the status:

```bash
kubectl get memcached <name> -n <namespace> -o jsonpath='{.status.serverList[0]}'
```

From a pod in the cluster that has the `openssl` command-line tool and
`ca.crt`, send the `version` command over TLS:

```bash
printf 'version\r\nquit\r\n' | openssl s_client \
  -connect <statefulset>-0.<name>.<namespace>.svc:11211 \
  -verify_hostname <statefulset>-0.<name>.<namespace>.svc \
  -CAfile ca.crt -verify_return_error -quiet
```

For `clientAuth: optional` or `required`, add the client certificate and key:

```bash
printf 'version\r\nquit\r\n' | openssl s_client \
  -connect <statefulset>-0.<name>.<namespace>.svc:11211 \
  -verify_hostname <statefulset>-0.<name>.<namespace>.svc \
  -CAfile ca.crt -cert tls.crt -key tls.key -verify_return_error -quiet
```

`-verify_hostname` checks that the certificate holds the name, and
`-verify_return_error` ends the connection when a check fails. Without a pod
that has `openssl`, forward the port with
`kubectl port-forward pod/<statefulset>-0 -n <namespace> 11211:11211` and
connect to `localhost:11211`, keeping `-verify_hostname` with the pod's name.

The output tells the result:

| Output contains                         | Meaning                                                                                                     |
|-----------------------------------------|-------------------------------------------------------------------------------------------------------------|
| `VERSION <version>`                     | The connection works.                                                                                       |
| `verify error:num=62:hostname mismatch` | The certificate does not hold the name in `-verify_hostname`.                                               |
| `certificate verify failed`             | The server certificate failed a check. The `verify error` line before it names the check.                   |
| `tlsv13 alert certificate required`     | `clientAuth` is `required` and the client sent no certificate.                                              |
| `tlsv1 alert unknown ca`                | `clientAuth` is `optional` or `required`, and the server's `ca.crt` does not verify the client certificate. |

Under TLS 1.3 the server rejects a missing or unknown client certificate after
the handshake, so the alert shows on the first read. The `version` command
makes `openssl s_client` read the reply.
