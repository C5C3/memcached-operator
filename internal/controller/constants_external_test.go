package controller_test

// Test constants shared by the test files of this package. Each name states
// the value's meaning, so one value can have several constants.
const (
	testConditionMessageAvailable = "Available"
	testConditionTypeAvailable    = "Available"
	testContainerNameMemcached    = "memcached"
	testExtraArgModern            = "modern"
	testIssuerName                = "ca"
	testKindClusterRole           = "ClusterRole"
	testLabelKeyAppInstance       = "app.kubernetes.io/instance"
	testLabelKeyAppManagedBy      = "app.kubernetes.io/managed-by"
	testLabelKeyAppName           = "app.kubernetes.io/name"
	testLabelKeyEnv               = "env"
	testLabelKeyPrometheus        = "prometheus"
	testLabelKeyRelease           = "release"
	testLabelValueAppManagedBy    = "memcached-operator"
	testLabelValueAppName         = "memcached"
	testLabelValueEnvProd         = "prod"
	testLabelValueEnvProduction   = "production"
	testLabelValuePrometheus      = "default"
	testLabelValueRelease         = "prometheus"
	testLegacyTLSPortName         = "memcached-tls"
	testMetricLabelName           = "name"
	testMetricLabelNamespace      = "namespace"
	testMetricLabelResourceKind   = "resource_kind"
	testMetricLabelResult         = "result"
	testMetricResultCreated       = "created"
	testMetricResultUnchanged     = "unchanged"
	testMetricResultUpdated       = "updated"
	testNamespaceDefault          = "default"
	testPreStopCommandSleep       = "sleep"
	testResourceKindStatefulSet   = "StatefulSet"
	testResourceStatefulSets      = "statefulsets"
	testRestartTriggerTimestamp   = "2024-01-15T10:00:00Z"
	testSASLSecretName            = "sasl-secret"
	testScrapeInterval15s         = "15s"
	testScrapeInterval30s         = "30s"
	testScrapeInterval60s         = "60s"
	testTLSCertSecretName         = "tls-cert"
	testTLSSecretName             = "tls-secret"
	testVerbGet                   = "get"
	testVerbList                  = "list"
	testVerbPatch                 = "patch"
	testVerbUpdate                = "update"
	testVerbWatch                 = "watch"
)

// testLegacyTLSPort is the port number that releases up to v0.8.0 declared
// for TLS, next to testLegacyTLSPortName. Memcached never listened on it.
const testLegacyTLSPort int32 = 11212
