# Chainsaw E2E Tests

Reference documentation for the Kyverno Chainsaw end-to-end test suite that
validates the Memcached operator against a real kind cluster, covering
basic resource creation, scaling, configuration changes, monitoring, PDB management,
graceful rolling updates, webhook validation, garbage collection, SASL
authentication, TLS encryption, mutual TLS (mTLS), NetworkPolicy lifecycle,
Service annotation propagation, status degraded detection, scale-to-zero
behavior, owner reference GC chain validation, HPA autoscaling lifecycle,
the per-pod server list, a server certificate the operator requests from
cert-manager (`issuerRef`), optional client authentication, the exporter of
instances with TLS, and an object that has the name of one the operator needs.

The memcached pods run in a StatefulSet. Assertion files keep their earlier
names, such as `01-assert-deployment.yaml`, and step names such as
`assert-deployment-created` stay as well; their content asserts
`kind: StatefulSet`.

**Source**: `test/e2e/`

## Overview

The E2E test suite exercises the operator end-to-end by deploying it to a kind
cluster and applying Memcached custom resources via `kubectl`. Unlike envtest
integration tests that run against an in-process API server, these tests
validate the full operator lifecycle including controller watches, leader
election, webhook TLS, and Kubernetes garbage collection.

The suite uses [Kyverno Chainsaw](https://kyverno.github.io/chainsaw/) v0.2.12,
a declarative Kubernetes E2E testing framework. Each test scenario is defined
in YAML with steps that apply resources, patch them, and assert on the
resulting cluster state using partial object matching.

---

## Test Infrastructure

### Chainsaw Configuration (`.chainsaw.yaml`)

The global configuration at the project root controls timeouts and execution:

```yaml
apiVersion: chainsaw.kyverno.io/v1alpha2
kind: Configuration
metadata:
  name: memcached-operator-e2e
spec:
  timeouts:
    apply: 30s      # Resource creation timeout
    assert: 120s    # Assertion timeout (allows for pod scheduling)
    cleanup: 60s    # Namespace cleanup timeout
    delete: 30s     # Deletion timeout
    error: 30s      # Error assertion timeout
  cleanup:
    skipDelete: false
  execution:
    failFast: true   # Stop on first failure
    parallel: 1      # Sequential execution across test cases
  discovery:
    testDirs:
      - test/e2e
```

Key timeout rationale:
- **assert: 120s** — Pod scheduling and readiness can vary significantly in CI;
  120s accommodates slow schedulers without causing false positives.
- **cleanup: 60s** — Allows Kubernetes garbage collection to cascade through
  owner references before the namespace is force-deleted.
- **parallel: 1** — Tests run sequentially to avoid resource contention on
  small kind clusters.

### Makefile Target

```bash
make test-e2e
```

Downloads Chainsaw v0.2.12 via `go install` (using the same `go-install-tool`
pattern as controller-gen, kustomize, and other project tools) and runs the
test suite:

```makefile
CHAINSAW ?= $(LOCALBIN)/chainsaw
CHAINSAW_VERSION ?= v0.2.12

.PHONY: test-e2e
test-e2e: chainsaw ## Run end-to-end tests against a kind cluster using Chainsaw.
    $(CHAINSAW) test
```

### Prerequisites

Before running `make test-e2e`, the following must be in place:

| Prerequisite           | Purpose                                                                     | Setup Command                                                                                               |
|------------------------|-----------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------|
| kind cluster running   | Target cluster for tests                                                    | `kind create cluster`                                                                                       |
| Operator deployed      | Controller manager running in cluster                                       | `make deploy IMG=<image>`                                                                                   |
| cert-manager installed | Webhook TLS certificates                                                    | `kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/v1.16.1/cert-manager.yaml` |
| ServiceMonitor CRD     | Required for the monitoring-toggle, cr-deletion, and owner-references tests | Install via Prometheus Operator CRDs before you deploy the operator, or restart the operator afterwards     |

### Shared Test Fixtures (`test/e2e/resources/`)

Reusable YAML templates referenced by multiple test scenarios:

| File                           | Purpose                                                                                                                  |
|--------------------------------|--------------------------------------------------------------------------------------------------------------------------|
| `memcached-minimal.yaml`       | Minimal valid Memcached CR (1 replica, memcached:1.6, 64Mi maxMemoryMB)                                                  |
| `assert-deployment.yaml`       | Partial StatefulSet assertion (labels, replicas, serviceName, podManagementPolicy, updateStrategy, container args, port) |
| `assert-service.yaml`          | Partial headless Service assertion (clusterIP: None, port 11211, selectors)                                              |
| `assert-status-available.yaml` | Status assertion (readyReplicas: 1, Available=True)                                                                      |

---

## File Structure

```text
test/e2e/
├── autoscaling-disable/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with autoscaling enabled (test-autoscaling-disable)
│   ├── 01-assert-hpa.yaml          # HPA exists before disabling
│   ├── 02-patch-disable.yaml       # Patch autoscaling.enabled=false, replicas=3
│   ├── 03-error-hpa-gone.yaml      # HPA deleted assertion
│   └── 03-assert-deployment.yaml   # StatefulSet with replicas=3
├── autoscaling-enable/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with autoscaling enabled (test-autoscaling-enable)
│   ├── 01-assert-hpa.yaml          # HPA with scaleTargetRef, metrics, behavior
│   ├── 01-assert-deployment.yaml   # StatefulSet with replicas=2 (minReplicas)
│   └── 02-assert-status.yaml       # Status condition assertions
├── autoscaling-update/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with autoscaling min=2, max=5 (test-autoscaling-update)
│   ├── 01-assert-hpa.yaml          # HPA with initial minReplicas=2, maxReplicas=5
│   ├── 02-patch-update.yaml        # Patch minReplicas=3, maxReplicas=15
│   └── 03-assert-hpa-updated.yaml  # HPA with updated bounds
├── basic-deployment/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # Minimal CR (test-basic)
│   ├── 01-assert-deployment.yaml   # StatefulSet assertions
│   ├── 01-assert-service.yaml      # Service assertions
│   └── 02-assert-status.yaml       # Status condition assertions
├── scaling/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR with replicas=1
│   ├── 01-assert-one-replica.yaml
│   ├── 02-patch-scale-up.yaml      # Patch replicas to 3
│   ├── 03-assert-three-replicas.yaml
│   ├── 03-assert-status-scaled.yaml
│   ├── 04-patch-scale-down.yaml    # Patch replicas to 1
│   └── 05-assert-one-replica.yaml
├── configuration-changes/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR with default config
│   ├── 01-assert-initial-args.yaml
│   ├── 02-patch-config.yaml        # Patch maxMemoryMB, threads, maxItemSize
│   └── 03-assert-updated-args.yaml
├── monitoring-toggle/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR without monitoring
│   ├── 01-assert-no-exporter.yaml
│   ├── 02-patch-enable-monitoring.yaml
│   ├── 03-assert-exporter.yaml     # Exporter sidecar on port 9150
│   ├── 03-assert-service-metrics.yaml
│   ├── 03-assert-servicemonitor.yaml  # ServiceMonitor with labels and endpoints
│   ├── 04-patch-disable-monitoring.yaml
│   ├── 05-assert-no-exporter.yaml  # Exporter sidecar removed
│   └── 05-error-servicemonitor-gone.yaml
├── pdb-creation/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR with PDB enabled (replicas=3)
│   ├── 01-assert-deployment.yaml
│   ├── 01-assert-pdb.yaml          # PDB with minAvailable=1
│   ├── 02-patch-disable-pdb.yaml
│   └── 03-error-pdb-gone.yaml
├── graceful-rolling-update/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR with gracefulShutdown enabled
│   ├── 01-assert-deployment.yaml   # updateStrategy + podManagementPolicy + preStop + terminationGracePeriod
│   ├── 02-patch-update-image.yaml  # Image change to trigger rollout
│   └── 03-assert-rolling-update.yaml
├── webhook-rejection/
│   ├── chainsaw-test.yaml
│   ├── 00-invalid-memory-limit.yaml
│   ├── 01-invalid-pdb-both.yaml
│   ├── 02-invalid-graceful-shutdown.yaml
│   ├── 03-invalid-sasl-no-secret.yaml
│   ├── 04-invalid-tls-no-secret.yaml
│   ├── 05-invalid-pdb-neither.yaml
│   ├── 06-invalid-pdb-min-ge-replicas.yaml
│   ├── 07-invalid-autoscaling-replicas-conflict.yaml
│   ├── 08-invalid-autoscaling-min-gt-max.yaml
│   ├── 09-invalid-autoscaling-cpu-no-request.yaml
│   ├── 10-invalid-tls-issuer-and-secret.yaml   # issuerRef and certificateSecretRef.name
│   ├── 11-invalid-client-auth-contradiction.yaml  # enableClientCert: true, clientAuth: optional
│   ├── 12-invalid-tls-old-image.yaml           # TLS on memcached:1.4.39
│   └── 13-invalid-monitoring-with-sasl.yaml    # monitoring and SASL both enabled
├── cr-deletion/
│   ├── chainsaw-test.yaml
│   ├── 00-memcached.yaml           # CR with monitoring and PDB enabled
│   ├── 01-assert-deployment.yaml
│   ├── 01-assert-service.yaml
│   ├── 01-assert-pdb.yaml
│   ├── 01-assert-servicemonitor.yaml
│   ├── 02-error-deployment-gone.yaml
│   ├── 02-error-service-gone.yaml
│   ├── 02-error-pdb-gone.yaml
│   ├── 02-error-servicemonitor-gone.yaml
│   └── 02-error-cr-gone.yaml
├── sasl-authentication/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-sasl-secret.yaml         # Opaque Secret with password-file key
│   ├── 00-memcached.yaml           # CR with security.sasl.enabled: true
│   ├── 01-assert-deployment.yaml   # SASL volume, mount, and args assertions
│   └── 02-assert-status.yaml       # Status condition assertions
├── tls-encryption/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-cert-manager.yaml        # Self-signed Issuer + Certificate
│   ├── 00-assert-certificate-ready.yaml  # Certificate Ready=True assertion
│   ├── 01-memcached.yaml           # CR with security.tls.enabled: true
│   ├── 02-assert-deployment.yaml   # TLS volume, mount, args, port assertions
│   ├── 02-assert-service.yaml      # Service port assertion
│   ├── 03-assert-status.yaml       # Status condition assertions
│   ├── 04-tls-client.yaml          # Client Pod that connects over TLS
│   └── 04-assert-tls-client.yaml   # Pod phase Succeeded
├── tls-mtls/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-cert-manager.yaml        # Self-signed Issuer, CA, CA Issuer, server and client Certificates
│   ├── 00-assert-certificate-ready.yaml  # Server and client Certificate Ready=True
│   ├── 01-memcached.yaml           # CR with tls.enabled + enableClientCert
│   ├── 02-assert-deployment.yaml   # mTLS volume (ca.crt), args (ssl_ca_cert, ssl_verify_mode)
│   ├── 02-assert-service.yaml      # Service port assertion
│   ├── 03-assert-status.yaml       # Status condition assertions
│   ├── 04-mtls-client.yaml         # Client Pod with and without a certificate
│   └── 04-assert-mtls-client.yaml  # Pod phase Succeeded
├── tls-issuer/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-issuer.yaml              # Self-signed Issuer
│   ├── 01-memcached.yaml           # v1beta1 CR test-issuer with tls.issuerRef
│   ├── 01-assert-certificate.yaml  # Certificate test-issuer-tls owned by the CR, Ready=True
│   ├── 01-assert-status.yaml       # Ready=True, Degraded=False
│   ├── 02-tls-client.yaml          # Client Pod that verifies against ca.crt from test-issuer-tls
│   ├── 02-assert-tls-client.yaml   # Pod phase Succeeded
│   ├── 03-patch-certificate-secret-ref.yaml  # certificateSecretRef test-issuer-tls, issuerRef: null
│   ├── 03-error-certificate-gone.yaml  # Certificate deleted assertion
│   └── 03-assert-secret.yaml       # Secret test-issuer-tls kept
├── tls-client-auth/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-cert-manager.yaml        # Server CA and another CA with their Issuers, one client Certificate from each
│   ├── 00-assert-certificates-ready.yaml  # CA and client Certificates Ready=True
│   ├── 01-memcached.yaml           # CR with issuerRef to the server CA Issuer, clientAuth: optional
│   ├── 01-assert-statefulset.yaml  # ca.crt item, ssl_ca_cert and ssl_verify_mode=1 args
│   ├── 01-assert-status.yaml       # Ready=True
│   ├── 02-client.yaml              # Client Pod: no certificate, server CA certificate, other CA certificate
│   └── 02-assert-client.yaml       # Pod phase Succeeded
├── exporter-tls/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-cert-manager.yaml        # Self-signed Issuer, CA Certificate, CA Issuer
│   ├── 00-assert-ca-ready.yaml     # CA Certificate Ready=True
│   ├── 01-memcached.yaml           # CRs test-exporter-tls and test-exporter-mtls with monitoring and issuerRef
│   ├── 01-assert-statefulsets.yaml # Exporter args and volume mounts of both StatefulSets
│   ├── 01-assert-certificate.yaml  # Certificate test-exporter-mtls-tls with the usage client auth
│   ├── 01-assert-status.yaml       # Both CRs Ready=True
│   ├── 02-scraper.yaml             # Pod that scrapes both exporters
│   └── 02-assert-scraper.yaml      # Pod phase Succeeded
├── network-policy/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with networkPolicy.enabled: true
│   ├── 01-assert-deployment.yaml   # StatefulSet ready assertion
│   ├── 01-assert-networkpolicy.yaml # NetworkPolicy with podSelector, port 11211
│   ├── 02-patch-allowed-sources.yaml # Patch allowedSources with podSelector
│   ├── 03-assert-networkpolicy-allowed-sources.yaml # NetworkPolicy with from peer
│   ├── 04-cert-manager.yaml        # Self-signed Issuer + Certificate
│   ├── 04-assert-certificate-ready.yaml # Certificate Ready=True assertion
│   ├── 05-patch-enable-tls-monitoring.yaml # Enable TLS and monitoring
│   ├── 06-assert-networkpolicy-all-ports.yaml # Ports 11211, 9150
│   ├── 07-patch-disable-networkpolicy.yaml # Disable networkPolicy
│   └── 08-error-networkpolicy-gone.yaml # NetworkPolicy deleted assertion
├── service-annotations/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with service.annotations
│   ├── 01-assert-service.yaml      # Service with custom annotations
│   ├── 02-patch-update-annotations.yaml # Patch with new annotations
│   ├── 03-assert-service-updated.yaml # Service with updated annotations
│   ├── 04-patch-remove-annotations.yaml # Remove annotations (service: null)
│   └── 05-assert-service-no-annotations.yaml # Service without annotations
├── pdb-max-unavailable/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with PDB maxUnavailable=1 (replicas=3)
│   ├── 01-assert-deployment.yaml   # StatefulSet ready assertion
│   ├── 01-assert-pdb.yaml          # PDB with maxUnavailable=1
│   ├── 02-patch-max-unavailable.yaml # Patch maxUnavailable to 2
│   └── 03-assert-pdb-updated.yaml  # PDB with maxUnavailable=2
├── verbosity-extra-args/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with verbosity=1 and extraArgs
│   ├── 01-assert-deployment.yaml   # Args with -v and -o modern
│   ├── 02-patch-config.yaml        # Patch verbosity=2, new extraArgs
│   └── 03-assert-deployment.yaml   # Args with -vv and new extraArgs
├── custom-exporter-image/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with custom exporterImage
│   ├── 01-assert-deployment.yaml   # Exporter with custom image
│   ├── 02-patch-exporter-image.yaml # Patch to default exporter image
│   └── 03-assert-deployment.yaml   # Exporter with updated image
├── security-contexts/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with pod and container security contexts
│   ├── 01-assert-deployment.yaml   # Security contexts on pod and container
│   ├── 02-patch-security-contexts.yaml # Patch with runAsUser=1000
│   └── 03-assert-deployment.yaml   # Updated security contexts
├── hard-anti-affinity/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with antiAffinityPreset=hard
│   └── 01-assert-deployment.yaml   # requiredDuringScheduling anti-affinity
├── status-degraded/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with non-existent image (test-degraded)
│   ├── 01-assert-deployment.yaml   # StatefulSet created with invalid image
│   └── 01-assert-status.yaml       # Degraded=True, Available=False, Progressing=False (ProgressingComplete)
├── scale-to-zero/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with replicas=1 (test-scale-zero)
│   ├── 01-assert-status-available.yaml # Initial Available=True, readyReplicas=1
│   ├── 02-patch-scale-zero.yaml    # Patch replicas to 0
│   ├── 03-assert-deployment.yaml   # StatefulSet.spec.replicas=0
│   └── 03-assert-status.yaml       # Available=False, Progressing=False, Degraded=False
├── owner-references/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with all features enabled (test-owner-refs)
│   ├── 01-assert-deployment.yaml   # StatefulSet ownerReferences assertion
│   ├── 01-assert-service.yaml      # Service ownerReferences assertion
│   ├── 01-assert-pdb.yaml          # PDB ownerReferences assertion
│   ├── 01-assert-networkpolicy.yaml # NetworkPolicy ownerReferences assertion
│   └── 01-assert-servicemonitor.yaml # ServiceMonitor ownerReferences assertion
├── server-list/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-memcached.yaml           # CR with replicas=3 (test-server-list)
│   ├── 01-assert-statefulset.yaml  # StatefulSet with serviceName, Parallel, 3 ready replicas
│   ├── 02-assert-status.yaml       # serverList with 3 entries in pod index order
│   ├── 03-patch-scale-down.yaml    # Patch replicas to 2
│   └── 04-assert-status.yaml       # serverList with 2 entries
├── name-conflict/
│   ├── chainsaw-test.yaml          # Test definition
│   ├── 00-networkpolicy.yaml       # Foreign NetworkPolicy, podSelector app=unrelated
│   ├── 01-memcached.yaml           # CR without spec.security (test-name-conflict)
│   ├── 02-assert-status.yaml       # Ready=True, Degraded=False
│   ├── 02-assert-foreign-networkpolicy.yaml # Foreign NetworkPolicy unchanged, no owner
│   ├── 03-patch-enable-networkpolicy.yaml # Patch networkPolicy.enabled=true
│   ├── 04-assert-status-conflict.yaml # Degraded=True (AlreadyExists), Ready=True
│   └── 05-assert-networkpolicy.yaml # The operator's NetworkPolicy, port 11211
└── resources/
    ├── memcached-minimal.yaml
    ├── assert-deployment.yaml
    ├── assert-service.yaml
    └── assert-status-available.yaml
```

---

## Test Scenarios

### 1. Basic Deployment (REQ-002)

**Directory**: `test/e2e/basic-deployment/`

Verifies that creating a minimal Memcached CR produces the expected StatefulSet,
the headless Service that governs it, and status conditions.

| Step                      | Operation                          | Assertion                                                                                                                                                                        |
|---------------------------|------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-memcached-cr       | `apply` 00-memcached.yaml          | CR created                                                                                                                                                                       |
| assert-deployment-created | `assert` 01-assert-deployment.yaml | StatefulSet with correct labels, `serviceName: test-basic`, `podManagementPolicy: Parallel`, `updateStrategy.type: RollingUpdate`, args (`-m 64 -c 1024 -t 4 -I 1m`), port 11211 |
| assert-service-created    | `assert` 01-assert-service.yaml    | Headless Service (clusterIP: None), port 11211, correct selectors                                                                                                                |
| assert-status-available   | `assert` 02-assert-status.yaml     | readyReplicas: 1, Available=True                                                                                                                                                 |

Owner references on StatefulSet and Service are verified as part of the
StatefulSet and Service assertion files (Chainsaw partial matching includes
`metadata.ownerReferences`).

### 2. Scaling (REQ-003)

**Directory**: `test/e2e/scaling/`

Verifies that updating `spec.replicas` scales the StatefulSet and updates
`status.readyReplicas`.

| Step                      | Operation          | Assertion                   |
|---------------------------|--------------------|-----------------------------|
| create-memcached-cr       | `apply`            | CR with replicas=1          |
| assert-initial-deployment | `assert`           | StatefulSet.spec.replicas=1 |
| scale-up-to-3             | `patch` replicas=3 | —                           |
| assert-scaled-deployment  | `assert`           | StatefulSet.spec.replicas=3 |
| assert-scaled-status      | `assert`           | status.readyReplicas=3      |
| scale-down-to-1           | `patch` replicas=1 | —                           |
| assert-scaled-down        | `assert`           | StatefulSet.spec.replicas=1 |

### 3. Configuration Changes (REQ-004)

**Directory**: `test/e2e/configuration-changes/`

Verifies that changing memcached config fields triggers a rolling update with
correct container args.

| Step                 | Operation                                          | Assertion                                  |
|----------------------|----------------------------------------------------|--------------------------------------------|
| create-memcached-cr  | `apply`                                            | CR with maxMemoryMB=64, threads=4          |
| assert-initial-args  | `assert`                                           | Container args: `-m 64 -c 1024 -t 4 -I 1m` |
| update-configuration | `patch` maxMemoryMB=256, threads=8, maxItemSize=2m | —                                          |
| assert-updated-args  | `assert`                                           | Container args: `-m 256 ... -t 8 -I 2m`    |

### 4. Monitoring Toggle (REQ-005)

**Directory**: `test/e2e/monitoring-toggle/`

Verifies that enabling monitoring injects the exporter sidecar and adds a
metrics port to the Service.

| Step                                | Operation                        | Assertion                                                   |
|-------------------------------------|----------------------------------|-------------------------------------------------------------|
| create-memcached-without-monitoring | `apply`                          | CR without monitoring                                       |
| assert-no-exporter-sidecar          | `assert`                         | StatefulSet has 1 container (memcached only)                |
| enable-monitoring                   | `patch` monitoring.enabled=true  | —                                                           |
| assert-exporter-sidecar-injected    | `assert`                         | 2 containers: memcached (port 11211) + exporter (port 9150) |
| assert-service-metrics-port         | `assert`                         | Service has metrics port                                    |
| assert-servicemonitor-created       | `assert`                         | ServiceMonitor with correct labels, endpoints, and selector |
| disable-monitoring                  | `patch` monitoring.enabled=false | —                                                           |
| assert-exporter-sidecar-removed     | `assert`                         | StatefulSet has 1 container (memcached only)                |
| assert-servicemonitor-deleted       | `error`                          | ServiceMonitor is removed                                   |

**Prerequisite**: The ServiceMonitor CRD must be installed when the operator starts.

### 5. PDB Creation (REQ-006)

**Directory**: `test/e2e/pdb-creation/`

Verifies that enabling PDB creates a PodDisruptionBudget with correct settings.

| Step                      | Operation                 | Assertion                                                  |
|---------------------------|---------------------------|------------------------------------------------------------|
| create-memcached-with-pdb | `apply`                   | CR with replicas=3, PDB enabled, minAvailable=1            |
| assert-deployment-ready   | `assert`                  | StatefulSet with 3 replicas                                |
| assert-pdb-created        | `assert`                  | PDB with minAvailable=1, correct selector, owner reference |
| disable-pdb               | `patch` PDB enabled=false | —                                                          |
| assert-pdb-deleted        | `error`                   | PDB is removed                                             |

### 6. Graceful Rolling Update (REQ-007)

**Directory**: `test/e2e/graceful-rolling-update/`

Verifies that graceful shutdown configures preStop hooks and the StatefulSet's
RollingUpdate update strategy, and that an image change reaches the
StatefulSet's pod template.

| Step                                    | Operation     | Assertion                                                                                                          |
|-----------------------------------------|---------------|--------------------------------------------------------------------------------------------------------------------|
| create-memcached-with-graceful-shutdown | `apply`       | CR with gracefulShutdown enabled, replicas=2                                                                       |
| assert-graceful-shutdown-config         | `assert`      | `updateStrategy.type: RollingUpdate`, `podManagementPolicy: Parallel`, preStop hook, terminationGracePeriodSeconds |
| trigger-rolling-update                  | `patch` image | Patch `spec.image` to `memcached:1.6-alpine`                                                                       |
| assert-rolling-update-strategy          | `assert`      | Pod template image `memcached:1.6-alpine`; update strategy, pod management policy, and preStop hook preserved      |

A StatefulSet has no `maxSurge`. The operator leaves
`updateStrategy.rollingUpdate.maxUnavailable` unset, so it defaults to 1 and the
pods are replaced one at a time, each deleted before its replacement is created
under the same name (see [Graceful Shutdown](graceful-shutdown.md#rolling-updates)).

### 7. Webhook Rejection (REQ-008)

**Directory**: `test/e2e/webhook-rejection/`

Verifies that the validating webhook rejects invalid CRs. Each step uses
Chainsaw's `expect` with `($error != null): true` to assert that the `apply`
operation fails. The three TLS steps added with `issuerRef` and `clientAuth`
and the step for monitoring with SASL also check the error text with
`contains($error, '...')`.

| Step                                                | Invalid CR                                                         | Expected Rejection Reason                                        |
|-----------------------------------------------------|--------------------------------------------------------------------|------------------------------------------------------------------|
| reject-insufficient-memory-limit                    | maxMemoryMB=64, memory limit=32Mi                                  | Memory limit < maxMemoryMB + 32Mi overhead                       |
| reject-pdb-mutual-exclusivity                       | Both minAvailable and maxUnavailable set                           | Mutually exclusive fields                                        |
| reject-graceful-shutdown-invalid-period             | terminationGracePeriodSeconds <= preStopDelaySeconds               | Termination period must exceed pre-stop delay                    |
| reject-sasl-without-secret-ref                      | sasl.enabled=true, no credentialsSecretRef.name                    | Missing required secret reference                                |
| reject-tls-without-secret-ref                       | tls.enabled=true, no certificateSecretRef.name                     | Missing required secret reference                                |
| reject-pdb-neither-set                              | PDB enabled, neither minAvailable nor maxUnavailable               | Exactly one of minAvailable or maxUnavailable required           |
| reject-pdb-min-available-ge-replicas                | PDB minAvailable >= replicas                                       | minAvailable must be less than replicas                          |
| reject-autoscaling-replicas-conflict                | spec.replicas=3 and autoscaling.enabled=true                       | spec.replicas and autoscaling.enabled are mutually exclusive     |
| reject-autoscaling-min-gt-max                       | autoscaling.minReplicas=10, maxReplicas=5                          | minReplicas must not exceed maxReplicas                          |
| reject-autoscaling-cpu-no-request                   | CPU utilization metric without resources.requests.cpu              | CPU utilization metric requires resources.requests.cpu           |
| reject-tls-issuer-and-secret-ref                    | tls.enabled=true with both issuerRef and certificateSecretRef.name | `issuerRef and certificateSecretRef.name are mutually exclusive` |
| reject-client-auth-contradicting-enable-client-cert | enableClientCert=true and clientAuth=optional                      | `contradicts enableClientCert`                                   |
| reject-tls-on-old-memcached-image                   | tls.enabled=true on image `memcached:1.4.39`                       | `TLS needs memcached 1.5.13 or later`                            |
| reject-monitoring-with-sasl                         | monitoring.enabled=true and sasl.enabled=true                      | `memcached-exporter cannot authenticate to memcached`            |

### 8. CR Deletion & Garbage Collection (REQ-009)

**Directory**: `test/e2e/cr-deletion/`

Verifies that deleting a Memcached CR garbage-collects all owned resources.

| Step                                   | Operation                        | Assertion                                                      |
|----------------------------------------|----------------------------------|----------------------------------------------------------------|
| create-memcached-with-all-resources    | `apply`                          | CR with monitoring and PDB enabled                             |
| assert-all-resources-exist             | `assert`                         | StatefulSet, Service, PDB, ServiceMonitor all present          |
| delete-memcached-cr                    | `delete` Memcached/test-deletion | —                                                              |
| assert-all-resources-garbage-collected | `error`                          | StatefulSet, Service, PDB, ServiceMonitor, and CR are all gone |

The `error` operation asserts that the specified resource does **not** exist —
the assertion succeeds when the GET returns `NotFound`.

### 9. SASL Authentication (MO-0032 REQ-001, REQ-006, REQ-008)

**Directory**: `test/e2e/sasl-authentication/`

Verifies that enabling SASL authentication creates the correct Secret volume,
volumeMount, and container args (`-Y <authfile>`) in the StatefulSet pod template.

| Step                    | Operation                     | Assertion                                                                                                                                                                       |
|-------------------------|-------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-sasl-secret      | `apply` 00-sasl-secret.yaml   | Opaque Secret with `password-file` key created                                                                                                                                  |
| create-memcached-cr     | `apply` 00-memcached.yaml     | CR with `security.sasl.enabled: true`, `credentialsSecretRef.name: test-sasl-credentials`                                                                                       |
| assert-deployment-sasl  | `assert` 01-assert-deployment | Volume `sasl-credentials` with item `{key: password-file, path: password-file}`, mount at `/etc/memcached/sasl` (readOnly), args include `-Y /etc/memcached/sasl/password-file` |
| assert-status-available | `assert` 02-assert-status     | readyReplicas: 1, Available=True                                                                                                                                                |

The SASL Secret must be created **before** the Memcached CR because the
validating webhook requires `credentialsSecretRef.name` to reference an existing
Secret.

**CRD fields tested**:
- `spec.security.sasl.enabled` — Enables SASL authentication
- `spec.security.sasl.credentialsSecretRef.name` — References the Secret containing the password file

### 10. TLS Encryption (MO-0032 REQ-002, REQ-003, REQ-004, REQ-007, REQ-008, REQ-009)

**Directory**: `test/e2e/tls-encryption/`

Verifies that enabling TLS with a Secret the test issues through its own
cert-manager Certificate adds the TLS volume, volumeMount, `-Z` and
`ssl_chain_cert`/`ssl_key` container args, and adds no port: the StatefulSet
and the Service keep only port 11211. A client Pod then connects to the
instance over TLS.

| Step                          | Operation                                                 | Assertion                                                                                                                                                                                   |
|-------------------------------|-----------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-cert-manager-resources | `apply` 00-cert-manager.yaml                              | Self-signed Issuer + Certificate (secretName: `test-tls-certs`)                                                                                                                             |
| assert-certificate-ready      | `assert` 00-assert-certificate-ready                      | Certificate status Ready=True                                                                                                                                                               |
| create-memcached-cr           | `apply` 01-memcached.yaml                                 | CR with `security.tls.enabled: true`, `certificateSecretRef.name: test-tls-certs`                                                                                                           |
| assert-deployment-tls         | `assert` 02-assert-deployment                             | Volume `tls-certificates` with items `tls.crt`, `tls.key`; mount at `/etc/memcached/tls` (readOnly); args include `-Z -o ssl_chain_cert=... -o ssl_key=...`; one port, `memcached` on 11211 |
| assert-service-port           | `assert` 02-assert-service                                | Service ports are `memcached` on 11211 alone, targeting `memcached`                                                                                                                         |
| assert-status-available       | `assert` 03-assert-status                                 | readyReplicas: 1, Available=True                                                                                                                                                            |
| connect-tls-client            | `apply` 04-tls-client.yaml, `assert` 04-assert-tls-client | Pod `test-tls-client` reaches phase `Succeeded`                                                                                                                                             |

The Certificate must reach `Ready=True` before applying the Memcached CR to
ensure the TLS Secret exists (avoiding a race condition where the operator
cannot mount the Secret volume).

The `connect-tls-client` step starts the Pod `test-tls-client`, which runs
`python:3.13-alpine` with a `python3 -c` script that uses only the Python
standard library (`socket`, `ssl`, and `time`). The Pod mounts `ca.crt` from
the Secret `test-tls-certs` at `/tls` and connects through the cluster DNS to
the headless Service `test-tls`, the one DNS name in the test certificate. The
script runs three checks in this order: (1) a TLS handshake on port 11211,
verified against `ca.crt` and the name `test-tls`, after which `version` gets a
reply that starts with `VERSION`; (2) a plaintext `version` on port 11211 gets
no reply (an empty read or a reset connection); (3) a connection to port 11212
is refused. The Pod logs one line per check (`TLS on 11211: VERSION ...`,
`plaintext on 11211: no reply`, `11212: connection refused`) and reaches phase
`Succeeded`.

The first check waits 2 seconds between attempts and gives up after 60
seconds. It retries only while the name does not resolve yet, the connection
is refused, or a step of the check times out after 5 seconds: the connection,
the TLS handshake, or the `version` read. A certificate error or any other TLS
error is not retried. A failed check ends the Pod in phase `Failed`, the assert
runs into the test's `assert` timeout of 120s, and the step's `catch` prints the
Pod's log with `podLogs`. The node pulls `python:3.13-alpine` from Docker Hub,
as it pulls `memcached:1.6`, so the test needs no client tool on the machine
that runs Chainsaw.

**CRD fields tested**:
- `spec.security.tls.enabled` — Enables TLS encryption
- `spec.security.tls.certificateSecretRef.name` — References the cert-manager Secret

**cert-manager resources**:
- Self-signed `Issuer` (`test-tls-selfsigned`)
- `Certificate` (`test-tls-cert`) generating Secret `test-tls-certs` with `ca.crt`, `tls.crt`, and `tls.key`

### 11. Mutual TLS / mTLS (MO-0032 REQ-004, REQ-005, REQ-008, REQ-009)

**Directory**: `test/e2e/tls-mtls/`

Verifies that enabling TLS with `enableClientCert: true` adds the `ca.crt` key
projection to the TLS volume and the `ssl_ca_cert` and `ssl_verify_mode=2` args
to the container, in addition to the standard TLS configuration. A client Pod
then connects with and without a client certificate.

| Step                          | Operation                                                   | Assertion                                                                                                                                                                 |
|-------------------------------|-------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-cert-manager-resources | `apply` 00-cert-manager.yaml                                | Self-signed Issuer, CA Certificate `test-mtls-ca`, CA Issuer, server Certificate (Secret `test-mtls-certs`), client Certificate (Secret `test-mtls-client-certs`)         |
| assert-certificate-ready      | `assert` 00-assert-certificate-ready                        | Server and client Certificate status Ready=True                                                                                                                           |
| create-memcached-cr           | `apply` 01-memcached.yaml                                   | CR with `tls.enabled: true`, `enableClientCert: true`, `certificateSecretRef.name: test-mtls-certs`                                                                       |
| assert-deployment-mtls        | `assert` 02-assert-deployment                               | Volume items include `ca.crt` alongside `tls.crt`/`tls.key`; args include `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=2`; one port, `memcached` on 11211 |
| assert-service-port           | `assert` 02-assert-service                                  | Service ports are `memcached` on 11211 alone                                                                                                                              |
| assert-status-available       | `assert` 03-assert-status                                   | readyReplicas: 1, Available=True                                                                                                                                          |
| connect-mtls-client           | `apply` 04-mtls-client.yaml, `assert` 04-assert-mtls-client | Pod `test-mtls-client` reaches phase `Succeeded`                                                                                                                          |

The mTLS test extends TLS by verifying that `enableClientCert: true` causes the
operator to project the `ca.crt` key from the Secret and add the
`ssl_ca_cert=/etc/memcached/tls/ca.crt` and `ssl_verify_mode=2` args, which
make memcached require a client certificate that `ca.crt` verifies.
`enableClientCert` is deprecated in favor of `clientAuth: required`, which
produces the same args; the webhook admits this CR with a deprecation warning.

The `connect-mtls-client` step starts the Pod `test-mtls-client`, which runs
`python:3.13-alpine` with a `python3 -c` script that uses only the Python
standard library (`socket`, `ssl`, and `time`). The Pod mounts the Secret
`test-mtls-client-certs` at `/tls`. It holds the client certificate and key,
and as `ca.crt` the CA that also issued the server certificate. The script
connects through the cluster DNS to the headless Service `test-mtls` and runs
two checks in this order: (1) a TLS handshake on port 11211 with the client
certificate, verified against `ca.crt` and the name `test-mtls`, after which
`version` gets a reply that starts with `VERSION`; (2) a TLS handshake without
a client certificate, after which the first read fails with the TLS alert
`TLSV13_ALERT_CERTIFICATE_REQUIRED`. The Pod logs one line per check
(`with client certificate: VERSION ...` and
`without client certificate: TLSV13_ALERT_CERTIFICATE_REQUIRED`) and reaches
phase `Succeeded`. Acceptance is checked first, because a check that only
expects a refusal also passes when memcached refuses every client.

The second check reads before it sends. Under TLS 1.3 the client's side of the
handshake ends before memcached has looked for the certificate, so the alert
arrives after the handshake returns, and a `version` sent first can be answered
with a connection reset that hides the alert. A read that times out after 5
seconds means memcached served the client, and the script fails with
`memcached accepts a client without a certificate`.

The first check waits 2 seconds between attempts and gives up after 60
seconds. It retries only while the name does not resolve yet, the connection
is refused, or a step of the check times out. A certificate error or any other
TLS error is not retried. A failed check ends the Pod in phase `Failed`, the
assert runs into the test's `assert` timeout of 120s, and the step's `catch`
prints the Pod's log with `podLogs`.

**CRD fields tested**:
- `spec.security.tls.enabled` — Enables TLS encryption
- `spec.security.tls.enableClientCert` — Enables mutual TLS (client cert verification); deprecated, same effect as `clientAuth: required`
- `spec.security.tls.certificateSecretRef.name` — References the cert-manager Secret

**Difference from TLS test**: The TLS volume includes three items (`tls.crt`,
`tls.key`, `ca.crt`) instead of two, and the container args include two more
options, `-o ssl_ca_cert=/etc/memcached/tls/ca.crt` and `-o ssl_verify_mode=2`.
The client Pod presents a certificate from the CA and also checks that a
client without one is refused.

### 12. NetworkPolicy Lifecycle (MO-0033 REQ-E2E-NP-001 through NP-005)

**Directory**: `test/e2e/network-policy/`

Verifies the full NetworkPolicy lifecycle: creation with correct podSelector and
ingress port 11211, allowedSources propagation, the ingress ports with TLS and
monitoring enabled (11211, 9150), and deletion when networkPolicy is disabled.

| Step                                 | Operation                                             | Assertion                                                                                       |
|--------------------------------------|-------------------------------------------------------|-------------------------------------------------------------------------------------------------|
| create-memcached-with-networkpolicy  | `apply` 00-memcached.yaml                             | CR with `security.networkPolicy.enabled: true` (`test-netpol`)                                  |
| assert-deployment-ready              | `assert` 01-assert-deployment.yaml                    | StatefulSet with correct labels                                                                 |
| assert-networkpolicy-created         | `assert` 01-assert-networkpolicy.yaml                 | NetworkPolicy with podSelector matching operator labels, policyTypes: [Ingress], port 11211/TCP |
| patch-allowed-sources                | `patch` 02-patch-allowed-sources.yaml                 | Add `allowedSources` with podSelector `app: allowed-client`                                     |
| assert-networkpolicy-allowed-sources | `assert` 03-assert-networkpolicy-allowed-sources.yaml | NetworkPolicy ingress `from` field contains podSelector with `app: allowed-client`              |
| create-cert-manager-resources        | `apply` 04-cert-manager.yaml                          | Self-signed Issuer + Certificate (secretName: `test-netpol-certs`)                              |
| assert-certificate-ready             | `assert` 04-assert-certificate-ready.yaml             | Certificate status Ready=True                                                                   |
| patch-enable-tls-monitoring          | `patch` 05-patch-enable-tls-monitoring.yaml           | Enable TLS (`certificateSecretRef.name: test-netpol-certs`) and monitoring                      |
| assert-networkpolicy-all-ports       | `assert` 06-assert-networkpolicy-all-ports.yaml       | NetworkPolicy ingress ports: 11211/TCP, 9150/TCP; `from` peer preserved                         |
| disable-networkpolicy                | `patch` 07-patch-disable-networkpolicy.yaml           | Patch `security.networkPolicy.enabled: false`                                                   |
| assert-networkpolicy-deleted         | `error` 08-error-networkpolicy-gone.yaml              | NetworkPolicy resource no longer exists                                                         |

**Prerequisite**: cert-manager must be installed in the cluster (required for the
step that enables TLS).

**CRD fields tested**:
- `spec.security.networkPolicy.enabled` — Enables/disables the NetworkPolicy
- `spec.security.networkPolicy.allowedSources` — Configures ingress `from` peers
- `spec.security.tls.enabled` — Adds no port to the NetworkPolicy
- `spec.monitoring.enabled` — Adds port 9150 to the NetworkPolicy

### 13. Service Annotations (MO-0033 REQ-E2E-SA-001, REQ-E2E-SA-002)

**Directory**: `test/e2e/service-annotations/`

Verifies that custom annotations defined in `spec.service.annotations` are
propagated to the managed headless Service, that updating annotations propagates
the changes, and that removing annotations clears them from the Service.

| Step                               | Operation                                      | Assertion                                                                                                                                         |
|------------------------------------|------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------|
| create-memcached-with-annotations  | `apply` 00-memcached.yaml                      | CR with two annotations: `external-dns.alpha.kubernetes.io/hostname` and `service.beta.kubernetes.io/aws-load-balancer-internal` (`test-svc-ann`) |
| assert-service-has-annotations     | `assert` 01-assert-service.yaml                | Service has both custom annotations, correct labels, headless (clusterIP: None), port 11211                                                       |
| update-annotations                 | `patch` 02-patch-update-annotations.yaml       | Replace annotations with `external-dns.alpha.kubernetes.io/hostname: memcached-updated.example.com` and `prometheus.io/scrape: "true"`            |
| assert-service-annotations-updated | `assert` 03-assert-service-updated.yaml        | Service annotations contain the updated key-value pairs                                                                                           |
| remove-annotations                 | `patch` 04-patch-remove-annotations.yaml       | Patch `spec.service: null` to remove all annotations                                                                                              |
| assert-service-no-annotations      | `assert` 05-assert-service-no-annotations.yaml | Service has correct labels and spec; JMESPath expression asserts annotations are absent or empty                                                  |

**CRD fields tested**:
- `spec.service.annotations` — Custom annotations propagated to the managed Service

### 14. PDB maxUnavailable (MO-0034 REQ-001)

**Directory**: `test/e2e/pdb-max-unavailable/`

Verifies that configuring PDB with `maxUnavailable` (instead of `minAvailable`)
creates a PodDisruptionBudget with the correct `maxUnavailable` setting, and that
updating it propagates to the PDB.

| Step                                      | Operation                      | Assertion                                           |
|-------------------------------------------|--------------------------------|-----------------------------------------------------|
| create-memcached-with-pdb-max-unavailable | `apply` 00-memcached.yaml      | CR with replicas=3, PDB enabled, maxUnavailable=1   |
| assert-deployment-ready                   | `assert` 01-assert-deployment  | StatefulSet with 3 replicas                         |
| assert-pdb-max-unavailable                | `assert` 01-assert-pdb         | PDB with maxUnavailable=1, correct selector, labels |
| update-max-unavailable                    | `patch` maxUnavailable=2       | —                                                   |
| assert-pdb-updated                        | `assert` 03-assert-pdb-updated | PDB with maxUnavailable=2                           |

**CRD fields tested**:
- `spec.highAvailability.podDisruptionBudget.enabled` — Enables the PDB
- `spec.highAvailability.podDisruptionBudget.maxUnavailable` — Sets maxUnavailable on the PDB

### 15. Verbosity and Extra Args (MO-0034 REQ-002, REQ-003)

**Directory**: `test/e2e/verbosity-extra-args/`

Verifies that setting `memcached.verbosity` and `memcached.extraArgs` propagates
to the StatefulSet container args, and that updating them triggers a rolling update
with the correct args.

| Step                                           | Operation                                                     | Assertion                                        |
|------------------------------------------------|---------------------------------------------------------------|--------------------------------------------------|
| create-memcached-with-verbosity-and-extra-args | `apply` 00-memcached.yaml                                     | CR with verbosity=1, extraArgs=["-o", "modern"]  |
| assert-initial-args                            | `assert` 01-assert-deployment                                 | Args include `-v -o modern` after standard flags |
| update-verbosity-and-extra-args                | `patch` verbosity=2, extraArgs=["--max-reqs-per-event", "20"] | —                                                |
| assert-updated-args                            | `assert` 03-assert-deployment                                 | Args include `-vv --max-reqs-per-event 20`       |

**CRD fields tested**:
- `spec.memcached.verbosity` — Controls verbosity flag (0=none, 1=-v, 2=-vv)
- `spec.memcached.extraArgs` — Additional command-line arguments appended after standard flags

### 16. Custom Exporter Image (MO-0034 REQ-004)

**Directory**: `test/e2e/custom-exporter-image/`

Verifies that specifying a custom exporter image in the monitoring config uses
that image for the exporter sidecar instead of the default.

| Step                                  | Operation                     | Assertion                                         |
|---------------------------------------|-------------------------------|---------------------------------------------------|
| create-memcached-with-custom-exporter | `apply` 00-memcached.yaml     | CR with monitoring enabled, exporterImage=v0.14.0 |
| assert-custom-exporter-image          | `assert` 01-assert-deployment | Exporter sidecar uses custom image v0.14.0        |
| update-exporter-image                 | `patch` exporterImage=v0.15.4 | —                                                 |
| assert-updated-exporter-image         | `assert` 03-assert-deployment | Exporter sidecar uses updated image v0.15.4       |

**CRD fields tested**:
- `spec.monitoring.enabled` — Enables the exporter sidecar
- `spec.monitoring.exporterImage` — Custom image for the exporter sidecar

### 17. Security Contexts (MO-0034 REQ-005, REQ-006)

**Directory**: `test/e2e/security-contexts/`

Verifies that custom pod and container security contexts defined in
`spec.security` are propagated to the StatefulSet pod template, and that
updating them triggers a rolling update with the new settings.

| Step                                    | Operation                            | Assertion                                              |
|-----------------------------------------|--------------------------------------|--------------------------------------------------------|
| create-memcached-with-security-contexts | `apply` 00-memcached.yaml            | CR with runAsNonRoot, readOnlyRootFilesystem, drop ALL |
| assert-security-contexts                | `assert` 01-assert-deployment        | Pod and container security contexts match CR spec      |
| update-security-contexts                | `patch` runAsUser=1000, fsGroup=1000 | —                                                      |
| assert-updated-security-contexts        | `assert` 03-assert-deployment        | Updated security contexts with runAsUser=1000          |

**CRD fields tested**:
- `spec.security.podSecurityContext` — Pod-level security context (runAsNonRoot, fsGroup)
- `spec.security.containerSecurityContext` — Container-level security context (readOnlyRootFilesystem, capabilities)

### 18. Hard Anti-Affinity (MO-0034 REQ-007)

**Directory**: `test/e2e/hard-anti-affinity/`

Verifies that setting `antiAffinityPreset` to `"hard"` configures
`requiredDuringSchedulingIgnoredDuringExecution` pod anti-affinity on the
StatefulSet, with the correct topology key and label selector.

| Step                                     | Operation                     | Assertion                                                                           |
|------------------------------------------|-------------------------------|-------------------------------------------------------------------------------------|
| create-memcached-with-hard-anti-affinity | `apply` 00-memcached.yaml     | CR with antiAffinityPreset="hard"                                                   |
| assert-hard-anti-affinity                | `assert` 01-assert-deployment | requiredDuringScheduling anti-affinity with topologyKey and instance label selector |

**CRD fields tested**:
- `spec.highAvailability.antiAffinityPreset` — Controls pod anti-affinity ("soft" or "hard")

### 19. Status Degraded (MO-0035 REQ-E2E-SD-001, REQ-E2E-SD-002)

**Directory**: `test/e2e/status-degraded/`

Verifies that a Memcached CR with a non-existent container image reports
`Degraded=True` and `Available=False` status conditions. The operator creates
the StatefulSet, but pods fail to pull the image (ImagePullBackOff), causing
zero ready replicas and triggering the degraded status path.

| Step                      | Operation                     | Assertion                                                                                                                |
|---------------------------|-------------------------------|--------------------------------------------------------------------------------------------------------------------------|
| create-memcached-cr       | `apply` 00-memcached.yaml     | CR with image `memcached:nonexistent-tag-does-not-exist` (`test-degraded`)                                               |
| assert-deployment-created | `assert` 01-assert-deployment | StatefulSet exists with invalid image, correct labels, owner reference                                                   |
| assert-status-degraded    | `assert` 01-assert-status     | Degraded=True (reason: Degraded), Available=False (reason: Unavailable), Progressing=False (reason: ProgressingComplete) |

**CRD fields tested**:
- `spec.replicas` — Desired replica count (1)
- `spec.image` — Non-existent image triggers degraded status

### 20. Scale to Zero (MO-0035 REQ-E2E-SZ-001, REQ-E2E-SZ-002)

**Directory**: `test/e2e/scale-to-zero/`

Verifies that patching a healthy Memcached CR from `replicas=1` to `replicas=0`
results in `Available=False`, `Progressing=False`, and `Degraded=False`. This is a
two-phase apply-assert-patch-assert test that first confirms a healthy starting
state before scaling down.

| Step                      | Operation                           | Assertion                                                                                            |
|---------------------------|-------------------------------------|------------------------------------------------------------------------------------------------------|
| create-memcached-cr       | `apply` 00-memcached.yaml           | CR with replicas=1 (`test-scale-zero`)                                                               |
| assert-initial-status     | `assert` 01-assert-status-available | Available=True, readyReplicas=1                                                                      |
| scale-to-zero             | `patch` 02-patch-scale-zero.yaml    | Patch `spec.replicas` to 0                                                                           |
| assert-deployment-scaled  | `assert` 03-assert-deployment       | StatefulSet.spec.replicas=0                                                                          |
| assert-status-unavailable | `assert` 03-assert-status           | Available=False (Unavailable), Progressing=False (ProgressingComplete), Degraded=False (NotDegraded) |

**CRD fields tested**:
- `spec.replicas` — Scale-to-zero behavior (patched from 1 to 0)

**Controller change**: The `computeConditions` function in `internal/controller/status.go`
was updated to return `Available=False` when `desiredReplicas=0` (previously
scale-to-zero incorrectly reported `Available=True`).

### 21. Owner References GC Chain (MO-0036 REQ-OR-001 through REQ-OR-006)

**Directory**: `test/e2e/owner-references/`

Verifies that all child resources created by the operator have correct
`ownerReferences` pointing to the parent Memcached CR with `controller=true` and
`blockOwnerDeletion=true`. This validates the mechanism (ownerReferences set on
creation) separately from the cr-deletion test that validates the outcome
(resources cleaned up on deletion).

| Step                                  | Operation                              | Assertion                                                                                                                   |
|---------------------------------------|----------------------------------------|-----------------------------------------------------------------------------------------------------------------------------|
| create-memcached-with-all-features    | `apply` 00-memcached.yaml              | CR with monitoring, PDB, and NetworkPolicy enabled (`test-owner-refs`)                                                      |
| assert-deployment-owner-reference     | `assert` 01-assert-deployment.yaml     | StatefulSet ownerReferences: kind=Memcached, apiVersion=memcached.c5c3.io/v1beta1, controller=true, blockOwnerDeletion=true |
| assert-service-owner-reference        | `assert` 01-assert-service.yaml        | Service ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                           |
| assert-pdb-owner-reference            | `assert` 01-assert-pdb.yaml            | PDB ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                               |
| assert-networkpolicy-owner-reference  | `assert` 01-assert-networkpolicy.yaml  | NetworkPolicy ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                     |
| assert-servicemonitor-owner-reference | `assert` 01-assert-servicemonitor.yaml | ServiceMonitor ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                    |

The test does **not** delete the CR or assert resource cleanup — that is covered by
the cr-deletion test (scenario 8). This separation allows pinpointing whether a GC
failure is due to missing ownerReferences or a different Kubernetes issue.

**CRD fields tested** (indirectly via ownerReferences on child resources):
- `spec.monitoring.enabled` — Creates ServiceMonitor with ownerReference
- `spec.highAvailability.podDisruptionBudget.enabled` — Creates PDB with ownerReference
- `spec.security.networkPolicy.enabled` — Creates NetworkPolicy with ownerReference

### 22. Autoscaling Enable (MO-0042 REQ-001, REQ-006, REQ-007)

**Directory**: `test/e2e/autoscaling-enable/`

Verifies that creating a Memcached CR with `autoscaling.enabled=true` produces
an HPA with the correct `scaleTargetRef`, `minReplicas`, `maxReplicas`, defaulted
CPU utilization metric at 80%, and defaulted `scaleDown` stabilization window of
300 seconds. The StatefulSet must exist and start with `minReplicas` (2)
replicas; after that the HPA controls the replica count, and the operator keeps
the count the HPA sets.

| Step                      | Operation                     | Assertion                                                                                                                     |
|---------------------------|-------------------------------|-------------------------------------------------------------------------------------------------------------------------------|
| create-memcached-cr       | `apply` 00-memcached.yaml     | CR with `autoscaling.enabled: true`, minReplicas=2, maxReplicas=10, `resources.requests.cpu: 50m` (`test-autoscaling-enable`) |
| assert-hpa-created        | `assert` 01-assert-hpa        | HPA with scaleTargetRef=StatefulSet/test-autoscaling-enable, minReplicas=2, maxReplicas=10, CPU metric at 80%, scaleDown 300s |
| assert-deployment-created | `assert` 01-assert-deployment | StatefulSet exists with standard labels and `spec.replicas: 2`, seeded from `minReplicas`                                     |
| assert-status-available   | `assert` 02-assert-status     | Status conditions indicate availability                                                                                       |

**HPA assertion details**:
- `scaleTargetRef`: apiVersion=apps/v1, kind=StatefulSet, name=test-autoscaling-enable
- `metrics[0]`: type=Resource, resource.name=cpu, target.type=Utilization, averageUtilization=80
- `behavior.scaleDown.stabilizationWindowSeconds`: 300
- Labels: `app.kubernetes.io/name=memcached`, `app.kubernetes.io/instance=test-autoscaling-enable`, `app.kubernetes.io/managed-by=memcached-operator`

**CRD fields tested**:
- `spec.autoscaling.enabled` — Enables HPA creation
- `spec.autoscaling.minReplicas` — HPA minimum replicas
- `spec.autoscaling.maxReplicas` — HPA maximum replicas
- `spec.resources.requests.cpu` — Required for CPU utilization metric (validated by webhook)

### 23. Autoscaling Disable (MO-0042 REQ-002, REQ-006, REQ-007)

**Directory**: `test/e2e/autoscaling-disable/`

Verifies that disabling autoscaling on a running Memcached CR deletes the HPA
and that setting `spec.replicas` takes effect on the StatefulSet. This is a
two-phase test: first create with autoscaling enabled (assert HPA exists),
then patch to disable autoscaling with explicit replicas.

| Step                              | Operation                     | Assertion                                                                                       |
|-----------------------------------|-------------------------------|-------------------------------------------------------------------------------------------------|
| create-memcached-with-autoscaling | `apply` 00-memcached.yaml     | CR with `autoscaling.enabled: true`, minReplicas=2, maxReplicas=10 (`test-autoscaling-disable`) |
| assert-hpa-created                | `assert` 01-assert-hpa        | HPA exists with scaleTargetRef=StatefulSet/test-autoscaling-disable                             |
| disable-autoscaling               | `patch` 02-patch-disable.yaml | Set `autoscaling.enabled: false` and `spec.replicas: 3`                                         |
| assert-hpa-deleted                | `error` 03-error-hpa-gone     | HPA no longer exists (autoscaling/v2 HPA for test-autoscaling-disable)                          |
| assert-deployment-replicas        | `assert` 03-assert-deployment | StatefulSet.spec.replicas=3, status.readyReplicas=3                                             |

**CRD fields tested**:
- `spec.autoscaling.enabled` — Set to `false` to trigger HPA deletion
- `spec.replicas` — Set explicitly when disabling autoscaling (must be provided in the same patch)

### 24. Autoscaling Update (MO-0042 REQ-004, REQ-006, REQ-007)

**Directory**: `test/e2e/autoscaling-update/`

Verifies that updating `minReplicas` and `maxReplicas` on a running autoscaled
Memcached CR propagates the changes to the HPA without deleting and recreating it.

| Step                              | Operation                      | Assertion                                                                                     |
|-----------------------------------|--------------------------------|-----------------------------------------------------------------------------------------------|
| create-memcached-with-autoscaling | `apply` 00-memcached.yaml      | CR with `autoscaling.enabled: true`, minReplicas=2, maxReplicas=5 (`test-autoscaling-update`) |
| assert-initial-hpa                | `assert` 01-assert-hpa         | HPA with minReplicas=2, maxReplicas=5, scaleTargetRef=StatefulSet/test-autoscaling-update     |
| update-autoscaling-bounds         | `patch` 02-patch-update.yaml   | Patch `autoscaling.minReplicas: 3`, `autoscaling.maxReplicas: 15`                             |
| assert-hpa-updated                | `assert` 03-assert-hpa-updated | HPA with minReplicas=3, maxReplicas=15; scaleTargetRef unchanged; labels preserved            |

**CRD fields tested**:
- `spec.autoscaling.minReplicas` — Updated from 2 to 3
- `spec.autoscaling.maxReplicas` — Updated from 5 to 15

### 25. Server List

**Directory**: `test/e2e/server-list/`

Verifies that a Memcached CR with three replicas runs its pods in a StatefulSet
governed by the headless Service, that `status.serverList` holds one
`<statefulset>-<i>.<name>.<namespace>.svc:11211` entry per pod in pod index
order, that one pod resolves another pod's DNS name, and that scaling down to
two replicas shrinks the list to the entries for pods 0 and 1.

| Step                           | Operation                           | Assertion                                                                                                                                           |
|--------------------------------|-------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------|
| create-memcached-cr            | `apply` 00-memcached.yaml           | CR `test-server-list` with replicas=3, image `memcached:1.6`                                                                                        |
| assert-statefulset-ready       | `assert` 01-assert-statefulset.yaml | StatefulSet `test-server-list` with `spec.replicas: 3`, `serviceName: test-server-list`, `podManagementPolicy: Parallel`, `status.readyReplicas: 3` |
| assert-server-list             | `assert` 02-assert-status.yaml      | `status.serverList` has 3 entries, `test-server-list-<i>.test-server-list.<namespace>.svc:11211` for `i` = 0, 1, 2 in this order                    |
| resolve-pod-dns-name           | `script`                            | `getent hosts test-server-list-2.test-server-list.$NAMESPACE.svc`, run in pod `test-server-list-0`, exits 0                                         |
| scale-down-to-2                | `patch` 03-patch-scale-down.yaml    | Patch `spec.replicas` to 2                                                                                                                          |
| assert-server-list-scaled-down | `assert` 04-assert-status.yaml      | `status.serverList` has 2 entries, for pods 0 and 1 in this order                                                                                   |

The test namespace is generated by Chainsaw, so the expected entries are built
at assertion time with JMESPath and the `$namespace` binding, which Chainsaw
sets to the test namespace:

```yaml
(length(status.serverList)): 3
(status.serverList[0] == join('', ['test-server-list-0.test-server-list.', $namespace, '.svc:11211'])): true
(status.serverList[1] == join('', ['test-server-list-1.test-server-list.', $namespace, '.svc:11211'])): true
(status.serverList[2] == join('', ['test-server-list-2.test-server-list.', $namespace, '.svc:11211'])): true
```

Each entry is compared at a fixed index, so the assertion also checks the
order. The length check makes sure no extra entry follows.

The `script` step runs a command in the `memcached` container of pod 0:

```bash
kubectl -n "$NAMESPACE" exec test-server-list-0 -c memcached -- getent hosts "test-server-list-2.test-server-list.$NAMESPACE.svc"
```

Chainsaw passes the test namespace to scripts as `$NAMESPACE`. `getent` comes
with the C library of the Debian-based `memcached:1.6` image and exits non-zero
when the name does not resolve, so the step checks that the cluster DNS
publishes the per-pod record through the headless Service. The step uses the
`exec` timeout of 30s from the test's `timeouts`.

The scale-down step shows that the list follows the StatefulSet's
`spec.replicas`: after the patch, the list holds only the entries for pods 0
and 1.

**CRD fields tested**:
- `spec.replicas`, which sets the number of pods and of `status.serverList` entries (3, then 2)

### 26. TLS from a cert-manager Issuer

**Directory**: `test/e2e/tls-issuer/`

Verifies that a `v1beta1` Memcached with `spec.security.tls.issuerRef` gets a
cert-manager Certificate `<name>-tls` that the Memcached controls, that a
client can connect with the certificate cert-manager issues, and that
switching the CR to `certificateSecretRef` removes the Certificate and keeps
the Secret.

| Step                             | Operation                                                 | Assertion                                                                                                                                                                    |
|----------------------------------|-----------------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-issuer                    | `apply` 00-issuer.yaml                                    | Self-signed Issuer `test-issuer-selfsigned`                                                                                                                                  |
| create-memcached-cr              | `apply` 01-memcached.yaml                                 | CR `test-issuer` with `tls.enabled: true` and `issuerRef.name: test-issuer-selfsigned`                                                                                       |
| assert-certificate-ready         | `assert` 01-assert-certificate.yaml                       | Certificate `test-issuer-tls` with the managed-by label, a controller owner reference to `test-issuer`, `secretName: test-issuer-tls`, the defaulted `issuerRef`, Ready=True |
| assert-status-ready              | `assert` 01-assert-status.yaml                            | readyReplicas: 1, Available=True, Degraded=False, Ready=True                                                                                                                 |
| connect-tls-client               | `apply` 02-tls-client.yaml, `assert` 02-assert-tls-client | Pod `test-issuer-client` reaches phase `Succeeded`                                                                                                                           |
| switch-to-certificate-secret-ref | `patch` 03-patch-certificate-secret-ref.yaml              | Merge patch sets `certificateSecretRef: {name: test-issuer-tls}` and `issuerRef: null`                                                                                       |
| assert-certificate-deleted       | `error` 03-error-certificate-gone.yaml                    | Certificate `test-issuer-tls` no longer exists                                                                                                                               |
| assert-secret-kept               | `assert` 03-assert-secret.yaml                            | Secret `test-issuer-tls` still exists                                                                                                                                        |
| assert-status-still-ready        | `assert` 01-assert-status.yaml                            | Ready=True after the switch                                                                                                                                                  |

The test creates only the Issuer; the operator creates the Certificate, and
cert-manager writes the Secret. The `connect-tls-client` step starts a
`python:3.13-alpine` Pod that mounts `ca.crt` from the Secret
`test-issuer-tls`, connects to port 11211 under the name
`test-issuer.<namespace>.svc`, one of the Certificate's DNS names, verifies the
server against `ca.crt`, and gets a reply to `version` that starts with
`VERSION`. On failure, the step's `catch` prints the Pod's log with `podLogs`.

**CRD fields tested**:
- `spec.security.tls.issuerRef.name` — Names the cert-manager Issuer; `kind` and `group` take their defaults
- `spec.security.tls.certificateSecretRef.name` — Replaces `issuerRef` with the same Secret

### 27. Optional Client Authentication

**Directory**: `test/e2e/tls-client-auth/`

Verifies that `clientAuth: optional` with an `issuerRef` to a CA Issuer
projects `ca.crt` and adds `-o ssl_ca_cert=/etc/memcached/tls/ca.crt` and
`-o ssl_verify_mode=1`, and that memcached then accepts a client without a
certificate and a client with a certificate from the server's CA, and refuses
a client with a certificate from another CA.

| Step                           | Operation                                              | Assertion                                                                                                                                                   |
|--------------------------------|--------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-cert-manager-resources  | `apply` 00-cert-manager.yaml                           | Self-signed Issuer; CA Certificates and CA Issuers `test-client-auth-ca` and `test-client-auth-other-ca`; one client Certificate from each CA               |
| assert-certificates-ready      | `assert` 00-assert-certificates-ready.yaml             | The two CA Certificates and the two client Certificates are Ready=True                                                                                      |
| create-memcached-cr            | `apply` 01-memcached.yaml                              | CR `test-client-auth` with `tls.enabled: true`, `clientAuth: optional`, `issuerRef.name: test-client-auth-ca`                                               |
| assert-statefulset-client-auth | `assert` 01-assert-statefulset.yaml                    | Volume for Secret `test-client-auth-tls` with `tls.crt`, `tls.key`, `ca.crt`; args end with `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=1` |
| assert-status-ready            | `assert` 01-assert-status.yaml                         | readyReplicas: 1, Ready=True                                                                                                                                |
| connect-clients                | `apply` 02-client.yaml, `assert` 02-assert-client.yaml | Pod `test-client-auth-client` reaches phase `Succeeded`                                                                                                     |

The client Pod runs `python:3.13-alpine` and verifies the server against
`ca.crt` from `test-client-auth-tls`. It runs three checks in this order: (1)
without a client certificate, `version` gets a `VERSION` reply; (2) with the
certificate from `test-client-auth-ca`, `version` gets a `VERSION` reply; (3)
with the certificate from `test-client-auth-other-ca`, the handshake is
refused with the TLS alert `unknown ca`. Acceptance is checked first, because
a check that only expects a refusal also passes when memcached refuses every
client.

**CRD fields tested**:
- `spec.security.tls.clientAuth` — `optional`, which adds `ssl_verify_mode=1`
- `spec.security.tls.issuerRef.name` — Names the server CA Issuer, whose CA memcached verifies client certificates against

### 28. Exporter over TLS

**Directory**: `test/e2e/exporter-tls/`

Verifies that the exporter sidecar reaches memcached on instances with TLS:
without a client certificate when `clientAuth` is unset, and with the server's
own certificate when it is `required`.

| Step                           | Operation                                                | Assertion                                                                                                                                                                                                                                                                           |
|--------------------------------|----------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| create-cert-manager-resources  | `apply` 00-cert-manager.yaml                             | Self-signed Issuer, CA Certificate and CA Issuer `test-exporter-ca`                                                                                                                                                                                                                 |
| assert-ca-ready                | `assert` 00-assert-ca-ready.yaml                         | Certificate `test-exporter-ca` is Ready=True                                                                                                                                                                                                                                        |
| create-memcached-crs           | `apply` 01-memcached.yaml                                | CRs `test-exporter-tls` (`clientAuth` unset) and `test-exporter-mtls` (`clientAuth: required`), both with `monitoring.enabled: true` and `issuerRef.name: test-exporter-ca`                                                                                                         |
| assert-statefulsets            | `assert` 01-assert-statefulsets.yaml                     | `test-exporter-tls`: exporter args `--memcached.tls.enable`, `--memcached.tls.insecure-skip-verify` and no volume mount. `test-exporter-mtls`: also `--memcached.tls.cert-file` and `--memcached.tls.key-file`, and the mount `tls-certificates` at `/etc/memcached/tls` (readOnly) |
| assert-certificate-client-auth | `assert` 01-assert-certificate.yaml                      | Certificate `test-exporter-mtls-tls` with the usages `digital signature`, `key encipherment`, `server auth`, `client auth`, Ready=True                                                                                                                                              |
| assert-status-ready            | `assert` 01-assert-status.yaml                           | Both CRs: readyReplicas: 1, Ready=True                                                                                                                                                                                                                                              |
| scrape-exporters               | `apply` 02-scraper.yaml, `assert` 02-assert-scraper.yaml | Pod `test-exporter-scraper` reaches phase `Succeeded`                                                                                                                                                                                                                               |

The Pod runs `python:3.13-alpine` and requests
`http://<cr-name>:9150/metrics` from both instances until each page has the
line `memcached_up 1`. It retries while the name does not resolve, the
connection is refused, or the line is missing. After 60 seconds it prints the
last `memcached_up` line and exits non-zero. Ready=True alone does not show
that the exporter works, because the exporter has no probes. On failure, the
step's `catch` prints the Pod's log with `podLogs`.

**CRD fields tested**:
- `spec.monitoring.enabled` — Adds the exporter, which connects over TLS on an instance with TLS
- `spec.security.tls.clientAuth` — `required`, which gives the exporter the server certificate and the Certificate the usage `client auth`

### 29. Name Conflict

**Directory**: `test/e2e/name-conflict/`

Verifies that the operator leaves a NetworkPolicy alone that has the name of the
CR but is not controlled by it, both while `networkPolicy` is disabled and after
it is enabled, that the CR reports the conflict, and that the operator creates its
own NetworkPolicy once the foreign one is deleted.

| Step                                     | Operation                                     | Assertion                                                                                        |
|------------------------------------------|-----------------------------------------------|--------------------------------------------------------------------------------------------------|
| create-foreign-networkpolicy             | `apply` 00-networkpolicy.yaml                 | NetworkPolicy `test-name-conflict` with `podSelector` `app: unrelated`                           |
| create-memcached-cr                      | `apply` 01-memcached.yaml                     | CR `test-name-conflict` without `spec.security`                                                  |
| assert-status-ready                      | `assert` 02-assert-status.yaml                | readyReplicas: 1, Degraded=False, Ready=True                                                     |
| assert-foreign-networkpolicy-kept        | `assert` 02-assert-foreign-networkpolicy.yaml | The NetworkPolicy still selects `app: unrelated` and has no owner reference                      |
| enable-networkpolicy                     | `patch` 03-patch-enable-networkpolicy.yaml    | `spec.security.networkPolicy.enabled: true`                                                      |
| assert-status-conflict                   | `assert` 04-assert-status-conflict.yaml       | Degraded=True with reason `AlreadyExists` and a message that names the NetworkPolicy, Ready=True |
| assert-foreign-networkpolicy-not-adopted | `assert` 02-assert-foreign-networkpolicy.yaml | As before the patch                                                                              |
| delete-foreign-networkpolicy             | `script` with `kubectl delete`                | The foreign NetworkPolicy is gone                                                                |
| assert-networkpolicy-created             | `assert` 05-assert-networkpolicy.yaml         | NetworkPolicy with podSelector matching operator labels, the CR as controller, and port 11211    |
| assert-status-recovered                  | `assert` 02-assert-status.yaml                | Degraded=False, Ready=True                                                                       |

The delete runs `kubectl` instead of a Chainsaw `delete`. `kubectl` waits for the
UID it deleted, while Chainsaw waits until no object of that name exists, and the
operator can create its own before Chainsaw looks. The operator notices the free
name on its next retry, because deleting an object that names no Memcached as
controller triggers no reconcile.

**CRD fields tested**:
- `spec.security.networkPolicy.enabled` — Decides whether a same-named NetworkPolicy is a conflict
- `status.conditions` — `Degraded` with reason `AlreadyExists`

---

## Test Patterns

### Partial Object Matching

Chainsaw asserts on partial objects — only the fields specified in the
assertion YAML must match. This avoids brittleness from defaulted or
controller-managed fields.

```yaml
# Only checks these specific fields, ignores everything else
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: test-basic
  labels:
    app.kubernetes.io/name: memcached
    app.kubernetes.io/instance: test-basic
    app.kubernetes.io/managed-by: memcached-operator
spec:
  replicas: 1
  template:
    spec:
      containers:
        - name: memcached
          args: ["-m", "64", "-c", "1024", "-t", "4", "-I", "1m"]
```

### Apply-Assert-Patch-Assert Flow

Most tests follow a four-phase pattern:

1. **Apply** — Create the initial Memcached CR
2. **Assert** — Verify the initial resource state
3. **Patch** — Modify the CR spec (scaling, config change, feature toggle)
4. **Assert** — Verify the updated resource state

### Error Expectations for Webhook Tests

Webhook rejection tests use Chainsaw's `expect` mechanism on `apply` operations
to assert that resource creation fails:

```yaml
steps:
  - name: reject-insufficient-memory-limit
    try:
      - apply:
          file: 00-invalid-memory-limit.yaml
          expect:
            - check:
                ($error != null): true
```

### Negative Assertions for Deletion Tests

Deletion tests use the `error` operation type, which succeeds when the resource
does **not** exist:

```yaml
steps:
  - name: assert-all-resources-garbage-collected
    try:
      - error:
          file: 02-error-deployment-gone.yaml
```

Where the error file contains a resource reference that should no longer exist:

```yaml
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: test-deletion
```

### Namespace Isolation

Chainsaw automatically creates a unique namespace for each test and cleans it
up afterward. Test resources do not specify a namespace — Chainsaw injects it
at runtime. This provides complete isolation between test cases.

### Prerequisite Resource Ordering (Security Tests)

Security tests require resources to exist before the Memcached CR is applied:

1. **SASL** — The SASL Secret must be created first because the validating
   webhook checks that `credentialsSecretRef.name` references an existing
   Secret. Applying the CR before the Secret causes a webhook rejection.

2. **TLS/mTLS** — cert-manager Issuer and Certificate must be created first,
   and the Certificate must reach `Ready=True` before the CR is applied. This
   ensures the TLS Secret exists so the operator can mount it as a volume.

3. **tls-issuer, tls-client-auth, and exporter-tls** — only the Issuers (and,
   for tls-client-auth, the CAs and client certificates, for exporter-tls the
   CA) are created first. The
   operator creates the server Certificate after the CR is applied; until
   cert-manager has written the Secret, the CR reports `Degraded=True` with
   reason `SecretNotFound` and the pods wait for their volume.

This is implemented as separate Chainsaw steps with `apply` followed by
`assert` (for the Certificate readiness check) before the CR `apply` step.

### Spec-Level Assertions (Security Tests)

The SASL test asserts only on Kubernetes resource specs and does not verify
runtime protocol behavior. The TLS, mTLS, tls-issuer, and tls-client-auth
tests assert on specs and also connect to memcached from a client Pod
(scenarios 10, 11, 26, and 27). The exporter-tls test asserts on specs and
scrapes the exporters from a Pod (scenario 28). This means:

- No step of the SASL test connects to memcached
- Apart from the client and scraper Pods of the TLS tests, all assertions target
  StatefulSet spec (volumes, mounts, args, ports), Service spec (ports),
  cert-manager Certificates and Secrets, or CR status (conditions)
- Tests pass in a kind cluster without any memcached client tools on the host,
  because the clients of the TLS tests run in Pods inside the cluster
- Tests complete deterministically within the 120s assert timeout

---

## Requirement Coverage Matrix

| REQ-ID  | Requirement                                              | Test Scenario           | Key Assertions                                                                                                                |
|---------|----------------------------------------------------------|-------------------------|-------------------------------------------------------------------------------------------------------------------------------|
| REQ-001 | Chainsaw configuration and Makefile target               | All (infrastructure)    | `.chainsaw.yaml` config, `make test-e2e` target                                                                               |
| REQ-002 | Basic deployment: StatefulSet, Service, status           | basic-deployment        | Labels, serviceName, container args, headless Service, Available=True                                                         |
| REQ-003 | Scaling: replicas up and down                            | scaling                 | StatefulSet.spec.replicas, status.readyReplicas                                                                               |
| REQ-004 | Configuration changes: container args updated            | configuration-changes   | Args reflect maxMemoryMB, threads, maxItemSize                                                                                |
| REQ-005 | Monitoring toggle: exporter sidecar, ServiceMonitor      | monitoring-toggle       | Container count, port 9150, Service metrics port, ServiceMonitor labels/endpoints, disable removes sidecar and ServiceMonitor |
| REQ-006 | PDB creation and deletion: minAvailable, selector        | pdb-creation            | PDB spec, selector labels, owner reference, disable removes PDB                                                               |
| REQ-007 | Graceful rolling update: strategy, preStop, image update | graceful-rolling-update | updateStrategy.type=RollingUpdate, podManagementPolicy=Parallel, preStop hook, new image in pod template                      |
| REQ-008 | Webhook rejection: invalid CRs rejected                  | webhook-rejection       | Fourteen invalid CR variants all rejected (memory, PDB, graceful shutdown, SASL, TLS, autoscaling, monitoring with SASL)      |
| REQ-009 | CR deletion: garbage collection                          | cr-deletion             | StatefulSet, Service, PDB, ServiceMonitor, CR all removed                                                                     |
| REQ-010 | Makefile integration                                     | All (infrastructure)    | `make test-e2e` runs `chainsaw test`                                                                                          |

### Security E2E Tests (MO-0032)

| REQ-ID      | Requirement                                                                   | Test Scenario       | Key Assertions                                                                                                                           |
|-------------|-------------------------------------------------------------------------------|---------------------|------------------------------------------------------------------------------------------------------------------------------------------|
| MO-0032-001 | SASL Secret and CR configuration propagation                                  | sasl-authentication | Secret with `password-file` key, CR with `sasl.enabled: true` and `credentialsSecretRef`                                                 |
| MO-0032-002 | SASL StatefulSet volume, mount, and args                                      | sasl-authentication | Volume `sasl-credentials`, mount at `/etc/memcached/sasl`, args `-Y /etc/memcached/sasl/password-file`                                   |
| MO-0032-003 | TLS cert-manager Certificate creation                                         | tls-encryption      | Self-signed Issuer, Certificate with `Ready=True`, Secret with `tls.crt`/`tls.key`                                                       |
| MO-0032-004 | TLS StatefulSet volume, mount, args, and port                                 | tls-encryption      | Volume `tls-certificates`, mount at `/etc/memcached/tls`, args `-Z -o ssl_chain_cert -o ssl_key`, one port 11211                         |
| MO-0032-005 | TLS Service port configuration                                                | tls-encryption      | Service port `memcached` on 11211 alone, targeting `memcached`                                                                           |
| MO-0032-006 | mTLS ca.crt volume projection and ssl_ca_cert and ssl_verify_mode=2 args      | tls-mtls            | Volume items include `ca.crt`, args include `-o ssl_ca_cert=/etc/memcached/tls/ca.crt -o ssl_verify_mode=2`                              |
| MO-0032-007 | mTLS preserves standard TLS configuration                                     | tls-mtls            | All TLS assertions (volume, mount, args, ports) plus `ca.crt` additions                                                                  |
| MO-0032-008 | Security tests follow Chainsaw conventions                                    | All security tests  | Numbered YAML files, apply/assert flow, partial object matching, standard timeouts, `test-{name}` CR naming                              |
| MO-0032-009 | Spec-level assertions, plus client connections in tls-encryption and tls-mtls | All security tests  | Assertions on StatefulSet spec, Service spec, CR status; the client Pods `test-tls-client` and `test-mtls-client` are the runtime checks |

### Network & Service E2E Tests (MO-0033)

| REQ-ID          | Requirement                                                         | Test Scenario       | Key Assertions                                                                                 |
|-----------------|---------------------------------------------------------------------|---------------------|------------------------------------------------------------------------------------------------|
| REQ-E2E-NP-001  | NetworkPolicy creation with podSelector and port 11211              | network-policy      | NetworkPolicy with operator labels, policyTypes: [Ingress], ingress port 11211/TCP             |
| REQ-E2E-NP-002  | allowedSources propagation to NetworkPolicy ingress from field      | network-policy      | Ingress `from` contains podSelector with `app: allowed-client`                                 |
| REQ-E2E-NP-003  | TLS adds no port to the NetworkPolicy                               | network-policy      | Ingress ports are 11211/TCP and 9150/TCP after enabling TLS and monitoring                     |
| REQ-E2E-NP-004  | NetworkPolicy deleted when networkPolicy disabled                   | network-policy      | Error assertion confirms NetworkPolicy no longer exists after disabling                        |
| REQ-E2E-NP-005  | Monitoring port 9150 added to NetworkPolicy when monitoring enabled | network-policy      | Ingress ports include 9150/TCP alongside 11211/TCP                                             |
| REQ-E2E-SA-001  | Service annotations propagated from CR spec                         | service-annotations | Service metadata.annotations contains custom annotations, labels and headless spec preserved   |
| REQ-E2E-SA-002  | Service annotations cleared when removed from CR spec               | service-annotations | Service metadata.annotations empty after patching `spec.service: null`, Service spec unchanged |
| REQ-E2E-DOC-001 | Documentation updated with new test entries                         | (this document)     | network-policy and service-annotations sections, file structure, requirement coverage matrix   |

### Pod Template Config E2E Tests (MO-0034)

| REQ-ID      | Requirement                                                      | Test Scenario         | Key Assertions                                                                              |
|-------------|------------------------------------------------------------------|-----------------------|---------------------------------------------------------------------------------------------|
| MO-0034-001 | PDB with maxUnavailable creates correct PDB and supports updates | pdb-max-unavailable   | PDB with maxUnavailable=1, correct selector/labels; update to maxUnavailable=2 propagates   |
| MO-0034-002 | Verbosity level propagates to container args (-v, -vv)           | verbosity-extra-args  | Args include `-v` for verbosity=1, `-vv` for verbosity=2, placed after standard flags       |
| MO-0034-003 | extraArgs appended to container args after standard flags        | verbosity-extra-args  | Args include `-o modern` after standard flags; update to new extraArgs propagates           |
| MO-0034-004 | Custom exporter image used for monitoring sidecar                | custom-exporter-image | Exporter sidecar uses custom image v0.14.0; update to v0.15.4 propagates                    |
| MO-0034-005 | Pod security context propagated to StatefulSet                   | security-contexts     | Pod securityContext with runAsNonRoot, fsGroup; update to runAsUser=1000 propagates         |
| MO-0034-006 | Container security context propagated to StatefulSet             | security-contexts     | Container securityContext with readOnlyRootFilesystem, drop ALL; update propagates          |
| MO-0034-007 | Hard anti-affinity creates requiredDuringScheduling affinity     | hard-anti-affinity    | requiredDuringSchedulingIgnoredDuringExecution with topologyKey and instance label selector |

### Status & Scale E2E Tests (MO-0035)

| REQ-ID         | Requirement                                                      | Test Scenario   | Key Assertions                                                                                                                  |
|----------------|------------------------------------------------------------------|-----------------|---------------------------------------------------------------------------------------------------------------------------------|
| REQ-E2E-SD-001 | Degraded status when non-existent image specified                | status-degraded | Degraded=True (Degraded), Available=False (Unavailable), Progressing=False (ProgressingComplete)                                |
| REQ-E2E-SD-002 | StatefulSet created despite invalid image                        | status-degraded | StatefulSet exists with correct labels and owner reference, pods in ImagePullBackOff                                            |
| REQ-E2E-SZ-001 | Scale-to-zero transitions Available to False                     | scale-to-zero   | After patching replicas=0: Available=False (Unavailable), Progressing=False (ProgressingComplete), Degraded=False (NotDegraded) |
| REQ-E2E-SZ-002 | Scale-to-zero sets StatefulSet replicas to 0                     | scale-to-zero   | StatefulSet.spec.replicas=0 after patching CR                                                                                   |
| REQ-CTL-SZ-001 | computeConditions returns Available=False when desiredReplicas=0 | (unit test)     | Unit test in status_test.go verifies Available=False for 0 desired, 0 ready replicas                                            |
| REQ-DOC-001    | Documentation updated with new test entries                      | (this document) | status-degraded and scale-to-zero sections, file structure, requirement coverage matrix                                         |

### Owner References GC Chain E2E Tests (MO-0036)

| REQ-ID     | Requirement                                        | Test Scenario    | Key Assertions                                                                                                                        |
|------------|----------------------------------------------------|------------------|---------------------------------------------------------------------------------------------------------------------------------------|
| REQ-OR-001 | Memcached CR with all features enabled             | owner-references | CR with monitoring, PDB, and NetworkPolicy enabled; StatefulSet reaches readyReplicas=2                                               |
| REQ-OR-002 | StatefulSet ownerReferences set correctly          | owner-references | ownerReferences: kind=Memcached, apiVersion=memcached.c5c3.io/v1beta1, name=test-owner-refs, controller=true, blockOwnerDeletion=true |
| REQ-OR-003 | Service ownerReferences set correctly              | owner-references | ownerReferences: kind=Memcached, apiVersion=memcached.c5c3.io/v1beta1, controller=true, blockOwnerDeletion=true                       |
| REQ-OR-004 | PDB ownerReferences set correctly                  | owner-references | ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                                             |
| REQ-OR-005 | NetworkPolicy ownerReferences set correctly        | owner-references | ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                                             |
| REQ-OR-006 | ServiceMonitor ownerReferences set correctly       | owner-references | ownerReferences: kind=Memcached, controller=true, blockOwnerDeletion=true                                                             |
| REQ-OR-007 | Single test with CR creation and 5 assertion steps | owner-references | One chainsaw-test.yaml with create + 5 individual assertion steps; does NOT delete CR                                                 |
| REQ-OR-008 | Documentation updated with owner-references test   | (this document)  | File structure, test scenario section, requirement coverage matrix all include owner-references                                       |

### Autoscaling E2E Tests (MO-0042)

| REQ-ID      | Requirement                                                               | Test Scenario       | Key Assertions                                                                                                                  |
|-------------|---------------------------------------------------------------------------|---------------------|---------------------------------------------------------------------------------------------------------------------------------|
| MO-0042-001 | HPA created with correct scaleTargetRef, metrics, and behavior            | autoscaling-enable  | HPA scaleTargetRef=StatefulSet, CPU metric at 80%, scaleDown stabilization 300s, minReplicas=2, maxReplicas=10, standard labels |
| MO-0042-002 | StatefulSet starts at minReplicas when autoscaling enabled                | autoscaling-enable  | StatefulSet exists with `spec.replicas: 2`; the HPA controls scaling after that                                                 |
| MO-0042-003 | HPA deleted and StatefulSet replicas set when autoscaling disabled        | autoscaling-disable | HPA no longer exists (error assertion); StatefulSet.spec.replicas=3, readyReplicas=3                                            |
| MO-0042-004 | HPA updated when minReplicas and maxReplicas patched                      | autoscaling-update  | HPA minReplicas=3 and maxReplicas=15 after patching; scaleTargetRef unchanged                                                   |
| MO-0042-005 | Webhook rejects CR with spec.replicas and autoscaling.enabled=true        | webhook-rejection   | Apply returns `$error != null` for CR with replicas=3 and autoscaling.enabled=true                                              |
| MO-0042-006 | Webhook rejects CR with autoscaling.minReplicas > maxReplicas             | webhook-rejection   | Apply returns `$error != null` for CR with minReplicas=10 and maxReplicas=5                                                     |
| MO-0042-007 | Webhook rejects CR with CPU metric but no resources.requests.cpu          | webhook-rejection   | Apply returns `$error != null` for CR with CPU utilization metric and no cpu request                                            |
| MO-0042-008 | Documentation updated with autoscaling test scenarios and coverage matrix | (this document)     | File structure, three test scenario sections, webhook rejection table, requirement coverage matrix all include autoscaling      |

### Server List E2E Tests

| Requirement                                                    | Test Scenario | Key Assertions                                                                                     |
|----------------------------------------------------------------|---------------|----------------------------------------------------------------------------------------------------|
| Pods run in a StatefulSet governed by the headless Service     | server-list   | StatefulSet with `serviceName` equal to the CR name, `podManagementPolicy: Parallel`, 3 ready pods |
| `status.serverList` holds one entry per pod in pod index order | server-list   | 3 entries, `test-server-list-<i>.test-server-list.<namespace>.svc:11211`, compared by index        |
| Per-pod DNS names resolve inside the cluster                   | server-list   | `getent hosts` for pod 2's name exits 0 from pod 0                                                 |
| `status.serverList` follows the replica count                  | server-list   | 2 entries, for pods 0 and 1, after patching `spec.replicas` to 2                                   |

### TLS issuerRef and clientAuth E2E Tests

| Requirement                                                                                     | Test Scenario     | Key Assertions                                                                                                             |
|-------------------------------------------------------------------------------------------------|-------------------|----------------------------------------------------------------------------------------------------------------------------|
| `issuerRef` yields a Certificate `<name>-tls` that the Memcached controls, and it becomes Ready | tls-issuer        | Certificate `test-issuer-tls` with the managed-by label, controller owner reference, `secretName`, `issuerRef`, Ready=True |
| A client connects with the issued certificate                                                   | tls-issuer        | Client Pod verifies against `ca.crt` under `test-issuer.<namespace>.svc` and gets `VERSION`                                |
| Replacing `issuerRef` with `certificateSecretRef` deletes the Certificate and keeps the Secret  | tls-issuer        | Certificate gone, Secret `test-issuer-tls` present, Ready=True                                                             |
| `clientAuth: optional` verifies a client certificate when one is presented                      | tls-client-auth   | `ssl_verify_mode=1`; no certificate and a server-CA certificate get `VERSION`; an other-CA certificate is refused          |
| The webhook rejects the new invalid TLS combinations                                            | webhook-rejection | Both references, `enableClientCert` contradicting `clientAuth`, TLS on `memcached:1.4.39`                                  |

### Exporter over TLS E2E Tests

| Requirement                                                                | Test Scenario     | Key Assertions                                                                                             |
|----------------------------------------------------------------------------|-------------------|------------------------------------------------------------------------------------------------------------|
| The exporter reaches memcached over TLS without a client certificate       | exporter-tls      | Two exporter args, no mount, `memcached_up 1` from `test-exporter-tls`                                     |
| With `clientAuth: required` the exporter presents the server's certificate | exporter-tls      | Four exporter args, TLS mount, Certificate usage `client auth`, `memcached_up 1` from `test-exporter-mtls` |
| The webhook rejects monitoring together with SASL                          | webhook-rejection | Error contains `memcached-exporter cannot authenticate to memcached`                                       |

### Name Conflict E2E Tests

| Requirement                                                 | Test Scenario | Key Assertions                                                                                |
|-------------------------------------------------------------|---------------|-----------------------------------------------------------------------------------------------|
| A foreign object next to a disabled feature is not deleted  | name-conflict | NetworkPolicy `test-name-conflict` keeps its `podSelector` with `networkPolicy` disabled      |
| A foreign object is not adopted when the feature is enabled | name-conflict | Same `podSelector`, no owner reference, Degraded=True with reason `AlreadyExists`, Ready=True |
| The operator creates its own object once the name is free   | name-conflict | NetworkPolicy with the CR as controller and port 11211, Degraded=False                        |

---

## Known Limitations

| Limitation                                         | Impact                                                                                                                              | Mitigation                                                                                                                 |
|----------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------------|
| Pod scheduling time varies                         | Assert timeouts may need adjustment in slow CI                                                                                      | Global assert timeout set to 120s                                                                                          |
| cert-manager required                              | Webhook, TLS/mTLS, tls-issuer, tls-client-auth, and exporter-tls tests fail without cert-manager                                    | Documented as prerequisite; tests fail clearly with connection refused                                                     |
| ServiceMonitor CRD required                        | monitoring-toggle, cr-deletion, and owner-references tests fail when the operator started without the CRD                           | Documented as prerequisite; Chainsaw reports clear assertion error                                                         |
| Sequential execution                               | Full suite takes longer than parallel execution                                                                                     | `parallel: 1` avoids resource contention on small clusters                                                                 |
| No runtime protocol testing for SASL               | The SASL test verifies StatefulSet spec, not actual memcached protocol                                                              | The SASL test stays fast and deterministic. The TLS and mTLS tests connect from a client Pod in the cluster                |
| Certificate issuance delay                         | cert-manager may take time to issue certificates in CI                                                                              | Explicit `assert-certificate-ready` step waits for Ready=True within 120s                                                  |
| No absence assertion for `ssl_ca_cert` in TLS test | Chainsaw asserts presence but not absence; TLS test cannot verify `ssl_ca_cert` absent when `enableClientCert` is false             | mTLS test asserts `ssl_ca_cert` present only when `enableClientCert: true`; combined, both tests confirm correct behavior  |
| Annotation removal uses JMESPath absence check     | service-annotations test uses JMESPath to assert annotations are absent or empty after removal                                      | Assertion actively fails if annotations remain on the Service; upgrades confidence over simple field omission              |
| Hard anti-affinity with single-node kind           | hard-anti-affinity test uses replicas=1 to avoid scheduling failures on single-node kind; verifies StatefulSet spec, not scheduling | Spec assertion confirms operator translates `antiAffinityPreset: hard` to `requiredDuringSchedulingIgnoredDuringExecution` |
| Degraded test depends on image pull timing         | status-degraded test relies on kubelet reporting ImagePullBackOff within 120s for operator to set Degraded=True                     | The 120s timeout is generous; image pull failures are typically reported within seconds by the kubelet                     |
| Scale-to-zero Available=False behavior change      | `computeConditions` changed to return Available=False when desiredReplicas=0; previously returned Available=True                    | Intentional: zero replicas cannot serve traffic, so Available=False is correct; existing tests updated accordingly         |

---

## Troubleshooting

### cert-manager not ready

If webhook tests fail with `connection refused` or TLS handshake errors,
cert-manager may not be fully ready:

```bash
# Check cert-manager pods are Running
kubectl get pods -n cert-manager

# Wait for webhook to be ready
kubectl wait --for=condition=Available deployment/cert-manager-webhook \
  -n cert-manager --timeout=120s

# Verify certificates are issued
kubectl get certificates -A
```

### TLS/mTLS Certificate not ready

If TLS or mTLS tests fail at the `assert-certificate-ready` step, the
cert-manager Certificate may not have been issued:

```bash
# Check Certificate status in the test namespace
kubectl get certificates -A
kubectl describe certificate test-tls-cert -n <chainsaw-namespace>

# Check cert-manager logs for issuance errors
kubectl logs -n cert-manager deployment/cert-manager -c cert-manager --tail=20

# Verify the Issuer is ready
kubectl get issuers -A
```

Common causes:
- cert-manager pods not yet running (check `kubectl get pods -n cert-manager`)
- cert-manager webhook not ready (self-signed Issuer needs the webhook to validate)
- Namespace mismatch (Chainsaw auto-injects namespaces; the Issuer and Certificate
  must be in the same namespace)

### ServiceMonitor CRD missing

The monitoring-toggle, cr-deletion, and owner-references tests require the
ServiceMonitor CRD, and the operator must find it at startup. If assertions fail
with `no matches for kind "ServiceMonitor"`, the CRD is missing. If the
ServiceMonitor is never created and the CR reports `Degraded` with reason
`ServiceMonitorNotAvailable`, the CRD was installed after the operator started:

```bash
# Install Prometheus Operator CRDs
kubectl apply -f https://raw.githubusercontent.com/prometheus-operator/prometheus-operator/main/example/prometheus-operator-crd/monitoring.coreos.com_servicemonitors.yaml

# Verify the CRD is installed
kubectl get crd servicemonitors.monitoring.coreos.com

# Restart the operator so that it finds the CRD
kubectl rollout restart deployment -n memcached-operator-system --selector=control-plane=controller-manager
```

### Pod scheduling timeout

If assertions timeout waiting for pods to become ready:

```bash
# Check pending pods and events
kubectl get pods -A --field-selector=status.phase!=Running
kubectl get events --sort-by='.lastTimestamp' -A | tail -20

# Check node resources
kubectl describe nodes | grep -A 5 "Allocated resources"

# Increase assert timeout if needed (in .chainsaw.yaml)
# spec.timeouts.assert: 180s
```

### Debugging test failures with kubectl logs

```bash
# Check operator logs for reconciliation errors
kubectl logs -n memcached-operator-system deployment/memcached-operator-controller-manager \
  -c manager --tail=50

# Check specific test namespace (Chainsaw creates unique namespaces)
kubectl get ns | grep chainsaw
kubectl get all -n <chainsaw-namespace>

# Run a single test with verbose output
$(LOCALBIN)/chainsaw test --test-dir test/e2e/monitoring-toggle/ -v 3
```

---

## Adding a New E2E Test

### 1. Create the test directory

```bash
mkdir test/e2e/my-new-test/
```

### 2. Create the test definition

```yaml
# test/e2e/my-new-test/chainsaw-test.yaml
apiVersion: chainsaw.kyverno.io/v1alpha1
kind: Test
metadata:
  name: my-new-test
spec:
  description: >
    Verify that <feature> works end-to-end (REQ-XXX).
  steps:
    - name: create-memcached-cr
      try:
        - apply:
            file: 00-memcached.yaml
    - name: assert-expected-state
      try:
        - assert:
            file: 01-assert-result.yaml
```

### 3. Create resource and assertion files

Use the naming convention:
- `00-*.yaml` — Initial resource to apply
- `01-assert-*.yaml` — Assertions on initial state
- `02-patch-*.yaml` — Patches to modify state
- `03-assert-*.yaml` — Assertions on modified state
- `0N-error-*-gone.yaml` — Negative assertions (resource should not exist)

### 4. Follow conventions

- Use partial objects in assertions — only specify fields you care about
- Use the standard label set: `app.kubernetes.io/name`, `app.kubernetes.io/instance`, `app.kubernetes.io/managed-by`
- Reference shared fixtures from `test/e2e/resources/` when the minimal CR template applies
- For webhook rejection tests, use `expect` with `($error != null): true` on `apply`
- For deletion tests, use `error` operations with resource references

### 5. Run the test

```bash
# Run all E2E tests
make test-e2e

# Run a specific test directory
$(LOCALBIN)/chainsaw test --test-dir test/e2e/my-new-test/
```
