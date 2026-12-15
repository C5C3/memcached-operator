// Package v1beta1 contains API Schema definitions for the memcached v1beta1 API group.
package v1beta1

import (
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// AntiAffinityPreset defines the type of pod anti-affinity to apply.
// +kubebuilder:validation:Enum=soft;hard
type AntiAffinityPreset string

const (
	// AntiAffinityPresetSoft uses preferredDuringSchedulingIgnoredDuringExecution.
	AntiAffinityPresetSoft AntiAffinityPreset = "soft"
	// AntiAffinityPresetHard uses requiredDuringSchedulingIgnoredDuringExecution.
	AntiAffinityPresetHard AntiAffinityPreset = "hard"
)

// MemcachedConfig defines the Memcached server configuration parameters.
type MemcachedConfig struct {
	// MaxMemoryMB is the maximum memory for item storage in megabytes (-m flag).
	// +kubebuilder:validation:Minimum=16
	// +kubebuilder:validation:Maximum=65536
	// +kubebuilder:default=64
	// +optional
	MaxMemoryMB int32 `json:"maxMemoryMB,omitempty"`

	// MaxConnections is the maximum number of simultaneous connections (-c flag).
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65536
	// +kubebuilder:default=1024
	// +optional
	MaxConnections int32 `json:"maxConnections,omitempty"`

	// Threads is the number of threads to use (-t flag).
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=128
	// +kubebuilder:default=4
	// +optional
	Threads int32 `json:"threads,omitempty"`

	// MaxItemSize is the maximum size of an item (-I flag, e.g. "1m", "2m", "512k").
	// +kubebuilder:validation:Pattern=`^[0-9]+(k|m)$`
	// +kubebuilder:default="1m"
	// +optional
	MaxItemSize string `json:"maxItemSize,omitempty"`

	// Verbosity controls the logging verbosity level (0=none, 1=-v, 2=-vv).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=2
	// +kubebuilder:default=0
	// +optional
	Verbosity int32 `json:"verbosity,omitempty"`

	// ExtraArgs are additional command-line arguments passed to the Memcached process.
	// +optional
	ExtraArgs []string `json:"extraArgs,omitempty"`
}

// HighAvailabilitySpec defines high-availability settings for Memcached pods.
type HighAvailabilitySpec struct {
	// AntiAffinityPreset controls pod anti-affinity scheduling.
	// "soft" uses preferredDuringSchedulingIgnoredDuringExecution,
	// "hard" uses requiredDuringSchedulingIgnoredDuringExecution.
	// +kubebuilder:default="soft"
	// +optional
	AntiAffinityPreset *AntiAffinityPreset `json:"antiAffinityPreset,omitempty,omitzero"`

	// TopologySpreadConstraints defines how pods are spread across topology domains.
	// +optional
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty,omitzero"`

	// PodDisruptionBudget configures the PDB for Memcached pods.
	// +optional
	PodDisruptionBudget *PDBSpec `json:"podDisruptionBudget,omitempty,omitzero"`

	// GracefulShutdown configures preStop lifecycle hooks and terminationGracePeriodSeconds
	// to allow in-flight connections to drain before pod termination.
	// +optional
	GracefulShutdown *GracefulShutdownSpec `json:"gracefulShutdown,omitempty,omitzero"`
}

// GracefulShutdownSpec defines the graceful shutdown configuration for Memcached pods.
type GracefulShutdownSpec struct {
	// Enabled controls whether graceful shutdown is configured.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// PreStopDelaySeconds is the number of seconds the preStop hook sleeps to allow connection draining.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=300
	// +kubebuilder:default=10
	// +optional
	PreStopDelaySeconds int32 `json:"preStopDelaySeconds,omitempty"`

	// TerminationGracePeriodSeconds is the duration in seconds the pod needs to terminate gracefully.
	// Must exceed PreStopDelaySeconds to allow the hook to complete before SIGKILL.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=600
	// +kubebuilder:default=30
	// +optional
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty"`
}

// PDBSpec defines the PodDisruptionBudget configuration.
type PDBSpec struct {
	// Enabled controls whether a PodDisruptionBudget is created.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// MinAvailable is the minimum number of pods that must be available during disruption.
	// Can be an absolute number or a percentage (e.g. "50%").
	// Defaults to 1 when neither minAvailable nor maxUnavailable is set (applied by the controller).
	// +optional
	MinAvailable *intstr.IntOrString `json:"minAvailable,omitempty,omitzero"`

	// MaxUnavailable is the maximum number of pods that can be unavailable during disruption.
	// Can be an absolute number or a percentage (e.g. "25%").
	// +optional
	MaxUnavailable *intstr.IntOrString `json:"maxUnavailable,omitempty,omitzero"`
}

// MonitoringSpec defines monitoring and metrics configuration.
type MonitoringSpec struct {
	// Enabled controls whether monitoring is active (enables exporter sidecar).
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// ExporterImage is the container image for the memcached-exporter sidecar.
	// +kubebuilder:default="prom/memcached-exporter:v0.15.4"
	// +optional
	ExporterImage *string `json:"exporterImage,omitempty,omitzero"`

	// ExporterResources defines resource requests/limits for the exporter sidecar.
	// +optional
	ExporterResources *corev1.ResourceRequirements `json:"exporterResources,omitempty,omitzero"`

	// ServiceMonitor configures the Prometheus ServiceMonitor resource.
	// +optional
	ServiceMonitor *ServiceMonitorSpec `json:"serviceMonitor,omitempty,omitzero"`
}

// ServiceMonitorSpec defines the Prometheus ServiceMonitor configuration.
type ServiceMonitorSpec struct {
	// AdditionalLabels are extra labels added to the ServiceMonitor resource.
	// +optional
	AdditionalLabels map[string]string `json:"additionalLabels,omitempty,omitzero"`

	// Interval is the Prometheus scrape interval (e.g. "30s").
	// +kubebuilder:default="30s"
	// +optional
	Interval string `json:"interval,omitempty"`

	// ScrapeTimeout is the Prometheus scrape timeout (e.g. "10s").
	// +kubebuilder:default="10s"
	// +optional
	ScrapeTimeout string `json:"scrapeTimeout,omitempty"`
}

// SecuritySpec defines security settings for Memcached.
type SecuritySpec struct {
	// PodSecurityContext defines the security context for the Memcached pod.
	// +optional
	PodSecurityContext *corev1.PodSecurityContext `json:"podSecurityContext,omitempty,omitzero"`

	// ContainerSecurityContext defines the security context for the Memcached container.
	// +optional
	ContainerSecurityContext *corev1.SecurityContext `json:"containerSecurityContext,omitempty,omitzero"`

	// SASL configures optional SASL authentication.
	// +optional
	SASL *SASLSpec `json:"sasl,omitempty,omitzero"`

	// TLS configures optional TLS encryption.
	// +optional
	TLS *TLSSpec `json:"tls,omitempty,omitzero"`

	// NetworkPolicy configures the Kubernetes NetworkPolicy for Memcached pods.
	// +optional
	NetworkPolicy *NetworkPolicySpec `json:"networkPolicy,omitempty,omitzero"`
}

// SASLSpec defines SASL authentication configuration.
type SASLSpec struct {
	// Enabled controls whether SASL authentication is active.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// CredentialsSecretRef is a reference to the Secret containing SASL credentials.
	// The Secret must contain a "password-file" key with the SASL password file content.
	// +optional
	CredentialsSecretRef corev1.LocalObjectReference `json:"credentialsSecretRef,omitempty"`
}

// TLSClientAuth selects how Memcached treats client certificates.
// +kubebuilder:validation:Enum=none;optional;required
type TLSClientAuth string

const (
	// TLSClientAuthNone accepts every client and asks for no certificate.
	TLSClientAuthNone TLSClientAuth = "none"
	// TLSClientAuthOptional accepts clients without a certificate and verifies a
	// certificate a client presents against ca.crt.
	TLSClientAuthOptional TLSClientAuth = "optional"
	// TLSClientAuthRequired refuses every client that presents no certificate or
	// one that ca.crt does not verify.
	TLSClientAuthRequired TLSClientAuth = "required"
)

// TLSIssuerRef names the cert-manager issuer that signs the server certificate.
type TLSIssuerRef struct {
	// Name is the name of the issuer.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Kind is the kind of the issuer, such as Issuer or ClusterIssuer.
	// +kubebuilder:default=Issuer
	// +optional
	Kind string `json:"kind,omitempty"`

	// Group is the API group of the issuer.
	// +kubebuilder:default=cert-manager.io
	// +optional
	Group string `json:"group,omitempty"`
}

// TLSSpec defines TLS encryption configuration.
type TLSSpec struct {
	// Enabled controls whether TLS encryption is active.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// CertificateSecretRef is a reference to the Secret containing TLS certificates.
	// The Secret must contain "tls.crt", "tls.key", and optionally "ca.crt" keys.
	// Mutually exclusive with IssuerRef.
	// +optional
	CertificateSecretRef corev1.LocalObjectReference `json:"certificateSecretRef,omitempty"`

	// EnableClientCert controls whether mutual TLS (mTLS) is required.
	// When true, Memcached will require clients to present a valid TLS certificate.
	// The CA certificate in the Secret (ca.crt) will be used to verify client certificates.
	// Deprecated: use clientAuth: required.
	// +optional
	EnableClientCert bool `json:"enableClientCert,omitempty"`

	// IssuerRef names the cert-manager issuer that signs the server certificate.
	// When set, the operator reconciles a cert-manager Certificate named
	// "<memcached name>-tls" whose Secret has the same name.
	// Mutually exclusive with CertificateSecretRef.
	// +optional
	IssuerRef *TLSIssuerRef `json:"issuerRef,omitempty,omitzero"`

	// ClientAuth selects how Memcached treats client certificates: "none",
	// "optional", or "required". Unset means "required" when EnableClientCert is
	// true and "none" otherwise.
	// +optional
	ClientAuth *TLSClientAuth `json:"clientAuth,omitempty,omitzero"`
}

// NetworkPolicySpec defines the NetworkPolicy configuration for Memcached.
type NetworkPolicySpec struct {
	// Enabled controls whether a NetworkPolicy is created.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// AllowedSources defines the list of peers allowed to access Memcached.
	// When empty or nil, all sources are allowed.
	// +optional
	AllowedSources []networkingv1.NetworkPolicyPeer `json:"allowedSources,omitempty,omitzero"`
}

// AutoscalingSpec defines horizontal pod autoscaling configuration for Memcached.
type AutoscalingSpec struct {
	// Enabled controls whether horizontal pod autoscaling is active.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// MinReplicas is the lower limit for the number of replicas to which the autoscaler can scale down.
	// When nil, the HPA default (1) is used.
	// +kubebuilder:validation:Minimum=1
	// +optional
	MinReplicas *int32 `json:"minReplicas,omitempty,omitzero"`

	// MaxReplicas is the upper limit for the number of replicas to which the autoscaler can scale up.
	// +kubebuilder:validation:Minimum=1
	MaxReplicas int32 `json:"maxReplicas,omitempty"`

	// Metrics contains the specifications for which to use to calculate the desired replica count.
	// When empty and autoscaling is enabled, the defaulting webhook injects a CPU utilization metric
	// targeting 80% average utilization.
	// +optional
	Metrics []autoscalingv2.MetricSpec `json:"metrics,omitempty,omitzero"`

	// Behavior configures the scaling behavior of the target in both Up and Down directions.
	// When nil and autoscaling is enabled, the defaulting webhook injects a scaleDown
	// stabilization window of 300 seconds to prevent cache stampedes.
	// +optional
	Behavior *autoscalingv2.HorizontalPodAutoscalerBehavior `json:"behavior,omitempty,omitzero"`
}

// ServiceSpec defines configuration for the headless Service.
type ServiceSpec struct {
	// Annotations are custom annotations added to the Service metadata.
	// +optional
	Annotations map[string]string `json:"annotations,omitempty,omitzero"`
}

// MemcachedSpec defines the desired state of Memcached.
type MemcachedSpec struct {
	// Replicas is the number of Memcached pods.
	// Defaults to 1 (applied by the webhook, not the CRD schema, to avoid
	// conflict with autoscaling.enabled which clears replicas to nil).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=64
	// +optional
	Replicas *int32 `json:"replicas,omitempty,omitzero"`

	// Image is the container image for the Memcached server.
	// +kubebuilder:default="memcached:1.6"
	// +optional
	Image *string `json:"image,omitempty,omitzero"`

	// Resources defines resource requests and limits for the Memcached container.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty,omitzero"`

	// Memcached contains the Memcached server configuration.
	// +optional
	Memcached *MemcachedConfig `json:"memcached,omitempty,omitzero"`

	// HighAvailability contains high-availability settings.
	// +optional
	HighAvailability *HighAvailabilitySpec `json:"highAvailability,omitempty,omitzero"`

	// Monitoring contains monitoring and metrics configuration.
	// +optional
	Monitoring *MonitoringSpec `json:"monitoring,omitempty,omitzero"`

	// Security contains security settings.
	// +optional
	Security *SecuritySpec `json:"security,omitempty,omitzero"`

	// Autoscaling contains horizontal pod autoscaling configuration.
	// +optional
	Autoscaling *AutoscalingSpec `json:"autoscaling,omitempty,omitzero"`

	// Service contains configuration for the headless Service.
	// +optional
	Service *ServiceSpec `json:"service,omitempty,omitzero"`
}

// MemcachedStatus defines the observed state of Memcached.
type MemcachedStatus struct {
	// Conditions represent the latest available observations of the Memcached's state.
	// +optional
	// +patchMergeKey=type
	// +patchStrategy=merge
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty,omitzero" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	// ReadyReplicas is the number of Memcached pods that are ready.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// ObservedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// ServerList holds one "host:port" entry per pod,
	// "<statefulset>-<i>.<service>.<namespace>.svc:11211", ordered by pod index i.
	// It follows the StatefulSet's replica count, not pod readiness, and is empty
	// when the instance has zero replicas.
	// +optional
	// +listType=atomic
	ServerList []string `json:"serverList,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:storageversion
// +kubebuilder:printcolumn:name="Replicas",type="integer",JSONPath=".spec.replicas",description="Number of desired Memcached pods"
// +kubebuilder:printcolumn:name="Ready",type="integer",JSONPath=".status.readyReplicas",description="Number of ready Memcached pods"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// Memcached is the Schema for the memcacheds API.
type Memcached struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MemcachedSpec   `json:"spec,omitempty"`
	Status MemcachedStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MemcachedList contains a list of Memcached.
type MemcachedList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Memcached `json:"items"`
}

// IsTLSEnabled returns true when TLS encryption is explicitly enabled.
func (mc *Memcached) IsTLSEnabled() bool {
	return mc.Spec.Security != nil &&
		mc.Spec.Security.TLS != nil &&
		mc.Spec.Security.TLS.Enabled
}

// IsTLSIssuerEnabled returns true when TLS is enabled and spec.security.tls.issuerRef
// is set, so the operator reconciles a cert-manager Certificate for the instance.
func (mc *Memcached) IsTLSIssuerEnabled() bool {
	return mc.IsTLSEnabled() && mc.Spec.Security.TLS.IssuerRef != nil
}

// TLSSecretName returns the name of the Secret that holds the TLS certificate:
// "<name>-tls" when spec.security.tls.issuerRef is set, and
// spec.security.tls.certificateSecretRef.name otherwise. It returns "" when
// spec.security or spec.security.tls is nil.
func (mc *Memcached) TLSSecretName() string {
	if mc.Spec.Security == nil || mc.Spec.Security.TLS == nil {
		return ""
	}
	if mc.Spec.Security.TLS.IssuerRef != nil {
		return mc.Name + TLSSecretSuffix
	}
	return mc.Spec.Security.TLS.CertificateSecretRef.Name
}

// ClientAuthMode returns how Memcached treats client certificates: clientAuth when
// it is set, "required" when only the deprecated enableClientCert is true, and
// "none" otherwise, including for a nil receiver.
func (t *TLSSpec) ClientAuthMode() TLSClientAuth {
	switch {
	case t == nil:
		return TLSClientAuthNone
	case t.ClientAuth != nil:
		return *t.ClientAuth
	case t.EnableClientCert:
		return TLSClientAuthRequired
	default:
		return TLSClientAuthNone
	}
}

// IsSASLEnabled returns true when SASL authentication is explicitly enabled.
func (mc *Memcached) IsSASLEnabled() bool {
	return mc.Spec.Security != nil &&
		mc.Spec.Security.SASL != nil &&
		mc.Spec.Security.SASL.Enabled
}

// IsMonitoringEnabled returns true when the monitoring exporter sidecar is enabled.
func (mc *Memcached) IsMonitoringEnabled() bool {
	return mc.Spec.Monitoring != nil && mc.Spec.Monitoring.Enabled
}

// ExporterNeedsClientCert returns true when the exporter sidecar must present a client
// certificate to memcached: monitoring and TLS are enabled, and ClientAuthMode is
// "required". With "optional" it returns false, because memcached admits a client that
// presents no certificate and refuses a certificate that does not allow client
// authentication.
func (mc *Memcached) ExporterNeedsClientCert() bool {
	return mc.IsMonitoringEnabled() &&
		mc.IsTLSEnabled() &&
		mc.Spec.Security.TLS.ClientAuthMode() == TLSClientAuthRequired
}

// IsServiceMonitorEnabled returns true when monitoring is enabled and a ServiceMonitor
// sub-section is present in the CR spec.
func (mc *Memcached) IsServiceMonitorEnabled() bool {
	return mc.Spec.Monitoring != nil &&
		mc.Spec.Monitoring.Enabled &&
		mc.Spec.Monitoring.ServiceMonitor != nil
}

// IsAutoscalingEnabled returns true when horizontal pod autoscaling is explicitly enabled.
func (mc *Memcached) IsAutoscalingEnabled() bool {
	return mc.Spec.Autoscaling != nil && mc.Spec.Autoscaling.Enabled
}

// IsPDBEnabled returns true when PodDisruptionBudget creation is explicitly enabled.
func (mc *Memcached) IsPDBEnabled() bool {
	return mc.Spec.HighAvailability != nil &&
		mc.Spec.HighAvailability.PodDisruptionBudget != nil &&
		mc.Spec.HighAvailability.PodDisruptionBudget.Enabled
}

// IsGracefulShutdownEnabled returns true when graceful shutdown is explicitly enabled.
func (mc *Memcached) IsGracefulShutdownEnabled() bool {
	return mc.Spec.HighAvailability != nil &&
		mc.Spec.HighAvailability.GracefulShutdown != nil &&
		mc.Spec.HighAvailability.GracefulShutdown.Enabled
}

// IsNetworkPolicyEnabled returns true when NetworkPolicy creation is explicitly enabled.
func (mc *Memcached) IsNetworkPolicyEnabled() bool {
	return mc.Spec.Security != nil &&
		mc.Spec.Security.NetworkPolicy != nil &&
		mc.Spec.Security.NetworkPolicy.Enabled
}

func init() {
	SchemeBuilder.Register(&Memcached{}, &MemcachedList{})
}
