// Package controller implements the reconciliation logic for the memcached-operator.
package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	memcachedv1beta1 "github.com/c5c3/memcached-operator/api/v1beta1"
)

// memcachedAppName is the app.kubernetes.io/name label value of every Memcached pod.
const memcachedAppName = "memcached"

// labelKeyManagedBy and labelValueManagedBy form the label that every object the
// operator creates carries. The manager's cache holds only objects with this label
// (see CacheOptions).
const (
	labelKeyManagedBy   = "app.kubernetes.io/managed-by"
	labelValueManagedBy = "memcached-operator"
)

// labelsForMemcached returns the standard Kubernetes recommended labels for a Memcached resource.
// These labels are used for selectors and must not include mutable fields like version.
func labelsForMemcached(name string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     memcachedAppName,
		"app.kubernetes.io/instance": name,
		labelKeyManagedBy:            labelValueManagedBy,
	}
}

// imageVersion extracts the tag portion from a container image reference.
// For example, "memcached:1.6" returns "1.6" and "registry.io/img:v2" returns "v2".
// Returns an empty string if no tag is present.
func imageVersion(image string) string {
	// Handle digests (image@sha256:...) — no meaningful version tag.
	if strings.Contains(image, "@") {
		return ""
	}
	if idx := strings.LastIndex(image, ":"); idx != -1 {
		return image[idx+1:]
	}
	return ""
}

// buildMemcachedArgs constructs the command-line arguments for a memcached process
// based on the provided configuration and optional SASL and TLS specs.
// If config is nil, defaults are used. When SASL is enabled, the -Y flag is
// appended pointing to the mounted password file. When TLS is enabled, the -Z flag
// and ssl_chain_cert/ssl_key options are appended. ClientAuthMode then adds
// ssl_ca_cert with ssl_verify_mode=1 for "optional", which verifies a certificate a
// client presents, and ssl_verify_mode=2 for "required", which makes memcached
// require a client certificate.
func buildMemcachedArgs(config *memcachedv1beta1.MemcachedConfig, sasl *memcachedv1beta1.SASLSpec, tls *memcachedv1beta1.TLSSpec) []string {
	// Apply defaults when config is nil.
	if config == nil {
		config = &memcachedv1beta1.MemcachedConfig{}
	}

	maxMemoryMB := config.MaxMemoryMB
	if maxMemoryMB == 0 {
		maxMemoryMB = memcachedv1beta1.DefaultMaxMemoryMB
	}

	maxConnections := config.MaxConnections
	if maxConnections == 0 {
		maxConnections = memcachedv1beta1.DefaultMaxConnections
	}

	threads := config.Threads
	if threads == 0 {
		threads = memcachedv1beta1.DefaultThreads
	}

	maxItemSize := config.MaxItemSize
	if maxItemSize == "" {
		maxItemSize = memcachedv1beta1.DefaultMaxItemSize
	}

	args := []string{
		"-m", fmt.Sprintf("%d", maxMemoryMB),
		"-c", fmt.Sprintf("%d", maxConnections),
		"-t", fmt.Sprintf("%d", threads),
		"-I", maxItemSize,
	}

	// Verbosity: 1 → "-v", 2 → "-vv".
	switch config.Verbosity {
	case 1:
		args = append(args, "-v")
	case 2:
		args = append(args, "-vv")
	}

	// SASL authentication: -Y <password-file>.
	if sasl != nil && sasl.Enabled {
		args = append(args, "-Y", saslMountPath+"/password-file")
	}

	// TLS encryption: -Z, -o ssl_chain_cert, -o ssl_key, optionally -o ssl_ca_cert and -o ssl_verify_mode.
	args = append(args, buildTLSArgs(tls)...)

	// Append extra args at the end.
	if len(config.ExtraArgs) > 0 {
		args = append(args, config.ExtraArgs...)
	}

	return args
}

// buildTLSArgs returns the memcached arguments for tls, or nil when TLS is not enabled:
// -Z with ssl_chain_cert and ssl_key, and for the ClientAuthMode "optional" and
// "required" also ssl_ca_cert with ssl_verify_mode 1 and 2.
func buildTLSArgs(tls *memcachedv1beta1.TLSSpec) []string {
	if tls == nil || !tls.Enabled {
		return nil
	}
	args := []string{
		"-Z",
		"-o", "ssl_chain_cert=" + tlsMountPath + "/tls.crt",
		"-o", "ssl_key=" + tlsMountPath + "/tls.key",
	}
	// ssl_ca_cert alone verifies nothing: memcached's ssl_verify_mode defaults to
	// 0 (none). 1 (request) refuses a client that presents a certificate ssl_ca_cert
	// does not verify and accepts one that presents none. 2 (require) refuses a
	// client that presents no certificate too.
	switch tls.ClientAuthMode() {
	case memcachedv1beta1.TLSClientAuthOptional:
		args = append(args, "-o", "ssl_ca_cert="+tlsMountPath+"/ca.crt", "-o", "ssl_verify_mode=1")
	case memcachedv1beta1.TLSClientAuthRequired:
		args = append(args, "-o", "ssl_ca_cert="+tlsMountPath+"/ca.crt", "-o", "ssl_verify_mode=2")
	case memcachedv1beta1.TLSClientAuthNone:
	}
	return args
}

// buildAntiAffinity returns a PodAntiAffinity-based Affinity for the given Memcached CR,
// or nil if no anti-affinity is configured.
func buildAntiAffinity(mc *memcachedv1beta1.Memcached) *corev1.Affinity {
	if mc.Spec.HighAvailability == nil || mc.Spec.HighAvailability.AntiAffinityPreset == nil {
		return nil
	}

	labelSelector := &metav1.LabelSelector{
		MatchLabels: map[string]string{
			"app.kubernetes.io/name":     memcachedAppName,
			"app.kubernetes.io/instance": mc.Name,
		},
	}

	switch *mc.Spec.HighAvailability.AntiAffinityPreset {
	case memcachedv1beta1.AntiAffinityPresetSoft:
		return &corev1.Affinity{
			PodAntiAffinity: &corev1.PodAntiAffinity{
				PreferredDuringSchedulingIgnoredDuringExecution: []corev1.WeightedPodAffinityTerm{
					{
						Weight: 100,
						PodAffinityTerm: corev1.PodAffinityTerm{
							TopologyKey:   "kubernetes.io/hostname",
							LabelSelector: labelSelector,
						},
					},
				},
			},
		}
	case memcachedv1beta1.AntiAffinityPresetHard:
		return &corev1.Affinity{
			PodAntiAffinity: &corev1.PodAntiAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: []corev1.PodAffinityTerm{
					{
						TopologyKey:   "kubernetes.io/hostname",
						LabelSelector: labelSelector,
					},
				},
			},
		}
	default:
		return nil
	}
}

// buildTopologySpreadConstraints returns the topology spread constraints from the Memcached CR,
// or nil if none are configured.
func buildTopologySpreadConstraints(mc *memcachedv1beta1.Memcached) []corev1.TopologySpreadConstraint {
	if mc.Spec.HighAvailability == nil || len(mc.Spec.HighAvailability.TopologySpreadConstraints) == 0 {
		return nil
	}
	return mc.Spec.HighAvailability.TopologySpreadConstraints
}

// buildGracefulShutdown returns the Lifecycle hook and terminationGracePeriodSeconds for graceful
// shutdown, or (nil, nil) if graceful shutdown is not enabled.
func buildGracefulShutdown(mc *memcachedv1beta1.Memcached) (*corev1.Lifecycle, *int64) {
	if !mc.IsGracefulShutdownEnabled() {
		return nil, nil
	}

	gs := mc.Spec.HighAvailability.GracefulShutdown

	preStopDelaySeconds := gs.PreStopDelaySeconds
	if preStopDelaySeconds == 0 {
		preStopDelaySeconds = 10
	}

	terminationGracePeriod := gs.TerminationGracePeriodSeconds
	if terminationGracePeriod == 0 {
		terminationGracePeriod = 30
	}

	lifecycle := &corev1.Lifecycle{
		PreStop: &corev1.LifecycleHandler{
			Exec: &corev1.ExecAction{
				Command: []string{"sleep", fmt.Sprintf("%d", preStopDelaySeconds)},
			},
		},
	}

	return lifecycle, &terminationGracePeriod
}

// buildExporterArgs returns the memcached-exporter arguments for the instance's TLS settings,
// or nil when TLS is not enabled. The exporter does not verify the server certificate: it
// connects to localhost, which no server certificate has to name, and the connection stays in
// the pod's network namespace. When ExporterNeedsClientCert is true, it presents the server's
// own certificate and key.
func buildExporterArgs(mc *memcachedv1beta1.Memcached) []string {
	if !mc.IsTLSEnabled() {
		return nil
	}
	args := []string{"--memcached.tls.enable", "--memcached.tls.insecure-skip-verify"}
	if mc.ExporterNeedsClientCert() {
		args = append(args,
			"--memcached.tls.cert-file="+tlsMountPath+"/tls.crt",
			"--memcached.tls.key-file="+tlsMountPath+"/tls.key",
		)
	}
	return args
}

// buildExporterContainer returns a memcached-exporter sidecar container when monitoring is enabled,
// or nil if monitoring is disabled or not configured. It mounts the TLS certificates only when
// ExporterNeedsClientCert is true, so in every other mode the exporter cannot read the private key.
func buildExporterContainer(mc *memcachedv1beta1.Memcached) *corev1.Container {
	if !mc.IsMonitoringEnabled() {
		return nil
	}

	image := memcachedv1beta1.DefaultExporterImage
	if mc.Spec.Monitoring.ExporterImage != nil {
		image = *mc.Spec.Monitoring.ExporterImage
	}

	var resources corev1.ResourceRequirements
	if mc.Spec.Monitoring.ExporterResources != nil {
		resources = *mc.Spec.Monitoring.ExporterResources
	}

	var volumeMounts []corev1.VolumeMount
	if mc.ExporterNeedsClientCert() {
		volumeMounts = []corev1.VolumeMount{*buildTLSVolumeMount(mc)}
	}

	return &corev1.Container{
		Name:         "exporter",
		Image:        image,
		Args:         buildExporterArgs(mc),
		Resources:    resources,
		VolumeMounts: volumeMounts,
		Ports: []corev1.ContainerPort{
			{
				Name:          metricsPortName,
				ContainerPort: PortMetrics,
				Protocol:      corev1.ProtocolTCP,
			},
		},
	}
}

// AnnotationSecretHash is the Pod template annotation key for the computed secret hash.
const AnnotationSecretHash = "memcached.c5c3.io/secret-hash" //nolint:gosec // annotation key, not a credential

// AnnotationRestartTrigger is the Pod template annotation key for the manual restart trigger.
const AnnotationRestartTrigger = "memcached.c5c3.io/restart-trigger"

// saslVolumeName is the name used for the SASL credentials volume.
const saslVolumeName = "sasl-credentials"

// saslMountPath is the path where SASL credentials are mounted in the container.
const saslMountPath = "/etc/memcached/sasl"

// buildSASLVolume returns a Volume that projects the SASL credentials Secret,
// or nil if SASL is not enabled.
func buildSASLVolume(mc *memcachedv1beta1.Memcached) *corev1.Volume {
	if !mc.IsSASLEnabled() {
		return nil
	}
	return &corev1.Volume{
		Name: saslVolumeName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: mc.Spec.Security.SASL.CredentialsSecretRef.Name,
				Items: []corev1.KeyToPath{
					{Key: "password-file", Path: "password-file"},
				},
			},
		},
	}
}

// buildSASLVolumeMount returns a VolumeMount for the SASL credentials,
// or nil if SASL is not enabled.
func buildSASLVolumeMount(mc *memcachedv1beta1.Memcached) *corev1.VolumeMount {
	if !mc.IsSASLEnabled() {
		return nil
	}
	return &corev1.VolumeMount{
		Name:      saslVolumeName,
		MountPath: saslMountPath,
		ReadOnly:  true,
	}
}

// tlsVolumeName is the name used for the TLS certificates volume.
const tlsVolumeName = "tls-certificates"

// tlsMountPath is the path where TLS certificates are mounted in the container.
const tlsMountPath = "/etc/memcached/tls"

// memcachedPortName is the name used for the memcached container and service port.
const memcachedPortName = "memcached"

// metricsPortName is the name used for the exporter container and metrics service port.
const metricsPortName = "metrics"

// memcachedContainerName is the name of the memcached container in the pod.
const memcachedContainerName = "memcached"

// Well-known port numbers used across Deployment, Service, NetworkPolicy, and ServiceMonitor.
const (
	PortMemcached = 11211
	PortMetrics   = 9150
)

// buildTLSVolume returns a Volume that projects the TLS certificate Secret named by
// TLSSecretName, with ca.crt when client certificates are verified, or nil if TLS is
// not enabled.
func buildTLSVolume(mc *memcachedv1beta1.Memcached) *corev1.Volume {
	if !mc.IsTLSEnabled() {
		return nil
	}
	items := []corev1.KeyToPath{
		{Key: "tls.crt", Path: "tls.crt"},
		{Key: "tls.key", Path: "tls.key"},
	}
	if mc.Spec.Security.TLS.ClientAuthMode() != memcachedv1beta1.TLSClientAuthNone {
		items = append(items, corev1.KeyToPath{Key: "ca.crt", Path: "ca.crt"})
	}
	return &corev1.Volume{
		Name: tlsVolumeName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: mc.TLSSecretName(),
				Items:      items,
			},
		},
	}
}

// buildTLSVolumeMount returns a VolumeMount for the TLS certificates,
// or nil if TLS is not enabled.
func buildTLSVolumeMount(mc *memcachedv1beta1.Memcached) *corev1.VolumeMount {
	if !mc.IsTLSEnabled() {
		return nil
	}
	return &corev1.VolumeMount{
		Name:      tlsVolumeName,
		MountPath: tlsMountPath,
		ReadOnly:  true,
	}
}

// buildPodSecurityContext returns the PodSecurityContext from the Memcached CR,
// or nil if no pod security context is configured.
func buildPodSecurityContext(mc *memcachedv1beta1.Memcached) *corev1.PodSecurityContext {
	if mc.Spec.Security == nil || mc.Spec.Security.PodSecurityContext == nil {
		return nil
	}
	return mc.Spec.Security.PodSecurityContext
}

// buildContainerSecurityContext returns the container SecurityContext from the Memcached CR,
// or nil if no container security context is configured.
func buildContainerSecurityContext(mc *memcachedv1beta1.Memcached) *corev1.SecurityContext {
	if mc.Spec.Security == nil || mc.Spec.Security.ContainerSecurityContext == nil {
		return nil
	}
	return mc.Spec.Security.ContainerSecurityContext
}

// maxStatefulSetNameLength is the longest StatefulSet name whose pods can be created.
// The StatefulSet controller labels every pod with controller-revision-hash=<name>-<hash>,
// where the hash has up to 10 characters, and label values are limited to 63 characters.
const maxStatefulSetNameLength = 52

// statefulSetNameHashLength is the number of hex characters appended to a shortened
// StatefulSet name.
const statefulSetNameHashLength = 8

// statefulSetName returns the name of the StatefulSet for a Memcached named name.
// Names of up to maxStatefulSetNameLength characters are used unchanged. Longer names are
// cut to their first 43 characters and suffixed with "-" and the first 8 hex characters of
// the SHA-256 of the full name, which yields exactly maxStatefulSetNameLength characters.
func statefulSetName(name string) string {
	if len(name) <= maxStatefulSetNameLength {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	prefixLength := maxStatefulSetNameLength - 1 - statefulSetNameHashLength
	return name[:prefixLength] + "-" + hex.EncodeToString(sum[:statefulSetNameHashLength/2])
}

// statefulSetReplicas returns the replica count for the Memcached StatefulSet. It never returns nil.
// Without autoscaling it returns spec.replicas, or DefaultReplicas when unset, and ignores current.
// With autoscaling it keeps current, the count the HPA last set on the existing StatefulSet,
// and seeds a new StatefulSet with spec.autoscaling.minReplicas, or DefaultReplicas when unset.
func statefulSetReplicas(mc *memcachedv1beta1.Memcached, current *int32) *int32 {
	replicas := memcachedv1beta1.DefaultReplicas
	switch {
	case !mc.IsAutoscalingEnabled():
		if mc.Spec.Replicas != nil {
			replicas = *mc.Spec.Replicas
		}
	case current != nil:
		replicas = *current
	case mc.Spec.Autoscaling.MinReplicas != nil:
		replicas = *mc.Spec.Autoscaling.MinReplicas
	}
	return &replicas
}

// constructStatefulSet sets the desired state of the StatefulSet based on the Memcached CR spec.
// It mutates sts in-place and is designed to be called from within controllerutil.CreateOrUpdate.
// secretHash and restartTrigger are propagated as Pod template annotations to trigger rolling updates.
// The StatefulSet is governed by the headless Service named like the Memcached CR, which gives every
// pod the stable DNS name <statefulset>-<i>.<service>.<namespace>.svc.
func constructStatefulSet(mc *memcachedv1beta1.Memcached, sts *appsv1.StatefulSet, secretHash, restartTrigger string) {
	labels := labelsForMemcached(mc.Name)

	// Read the stored replica count before the spec is replaced, so the count the HPA set survives.
	replicas := statefulSetReplicas(mc, sts.Spec.Replicas)

	image := memcachedv1beta1.DefaultImage
	if mc.Spec.Image != nil {
		image = *mc.Spec.Image
	}

	// Build versioned labels for metadata and pod template (includes app.kubernetes.io/version).
	// The selector uses the base labels without the version to allow image updates.
	versionedLabels := labelsForMemcached(mc.Name)
	if v := imageVersion(image); v != "" {
		versionedLabels["app.kubernetes.io/version"] = v
	}

	// Resolve SASL and TLS specs for args and volume/mount helpers.
	var saslSpec *memcachedv1beta1.SASLSpec
	var tlsSpec *memcachedv1beta1.TLSSpec
	if mc.Spec.Security != nil {
		saslSpec = mc.Spec.Security.SASL
		tlsSpec = mc.Spec.Security.TLS
	}

	args := buildMemcachedArgs(mc.Spec.Memcached, saslSpec, tlsSpec)

	var resources corev1.ResourceRequirements
	if mc.Spec.Resources != nil {
		resources = *mc.Spec.Resources
	}

	affinity := buildAntiAffinity(mc)
	topologySpreadConstraints := buildTopologySpreadConstraints(mc)
	lifecycle, terminationGracePeriodSeconds := buildGracefulShutdown(mc)
	podSecurityContext := buildPodSecurityContext(mc)
	containerSecurityContext := buildContainerSecurityContext(mc)

	var volumeMounts []corev1.VolumeMount
	if vm := buildSASLVolumeMount(mc); vm != nil {
		volumeMounts = append(volumeMounts, *vm)
	}
	if vm := buildTLSVolumeMount(mc); vm != nil {
		volumeMounts = append(volumeMounts, *vm)
	}

	ports := []corev1.ContainerPort{
		{
			Name:          memcachedPortName,
			ContainerPort: PortMemcached,
			Protocol:      corev1.ProtocolTCP,
		},
	}

	memcachedContainer := corev1.Container{
		Name:            memcachedContainerName,
		Image:           image,
		Args:            args,
		Resources:       resources,
		Lifecycle:       lifecycle,
		SecurityContext: containerSecurityContext,
		VolumeMounts:    volumeMounts,
		Ports:           ports,
		LivenessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{
					Port: intstr.FromString(memcachedPortName),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       10,
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{
					Port: intstr.FromString(memcachedPortName),
				},
			},
			InitialDelaySeconds: 5,
			PeriodSeconds:       5,
		},
	}

	containers := []corev1.Container{memcachedContainer}
	if exporterContainer := buildExporterContainer(mc); exporterContainer != nil {
		exporterContainer.SecurityContext = containerSecurityContext
		containers = append(containers, *exporterContainer)
	}

	var volumes []corev1.Volume
	if v := buildSASLVolume(mc); v != nil {
		volumes = append(volumes, *v)
	}
	if v := buildTLSVolume(mc); v != nil {
		volumes = append(volumes, *v)
	}

	podAnnotations := buildPodAnnotations(secretHash, restartTrigger)

	sts.Labels = versionedLabels
	sts.Spec = appsv1.StatefulSetSpec{
		Replicas: replicas,
		Selector: &metav1.LabelSelector{
			MatchLabels: labels,
		},
		ServiceName:         mc.Name,
		PodManagementPolicy: appsv1.ParallelPodManagement,
		UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
			Type: appsv1.RollingUpdateStatefulSetStrategyType,
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels:      versionedLabels,
				Annotations: podAnnotations,
			},
			Spec: corev1.PodSpec{
				Affinity:                      affinity,
				TopologySpreadConstraints:     topologySpreadConstraints,
				TerminationGracePeriodSeconds: terminationGracePeriodSeconds,
				SecurityContext:               podSecurityContext,
				Containers:                    containers,
				Volumes:                       volumes,
			},
		},
	}
}

// defaultRevisionHistoryLimit is the revisionHistoryLimit the API server stores for a
// StatefulSet that sets none.
const defaultRevisionHistoryLimit int32 = 10

// Probe fields the API server stores for a probe that sets none.
const (
	defaultProbeTimeoutSeconds   int32 = 1
	defaultProbePeriodSeconds    int32 = 10
	defaultProbeSuccessThreshold int32 = 1
	defaultProbeFailureThreshold int32 = 3
)

// setStatefulSetServerDefaults fills the fields of sts that the API server defaults with the
// values it stores, where constructStatefulSet left them empty. A StatefulSet that has been through
// it compares equal to the stored one when nothing changed, so CreateOrUpdate sends no update.
// storedContainers are the containers of the stored StatefulSet: a container keeps the image pull
// policy the API server chose for it while its image is unchanged. With a new image it gets none,
// so the API server chooses again.
func setStatefulSetServerDefaults(sts *appsv1.StatefulSet, storedContainers []corev1.Container) {
	if sts.Spec.RevisionHistoryLimit == nil {
		limit := defaultRevisionHistoryLimit
		sts.Spec.RevisionHistoryLimit = &limit
	}
	if sts.Spec.PersistentVolumeClaimRetentionPolicy == nil {
		sts.Spec.PersistentVolumeClaimRetentionPolicy = &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
			WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
		}
	}

	podSpec := &sts.Spec.Template.Spec
	if podSpec.RestartPolicy == "" {
		podSpec.RestartPolicy = corev1.RestartPolicyAlways
	}
	if podSpec.DNSPolicy == "" {
		podSpec.DNSPolicy = corev1.DNSClusterFirst
	}
	if podSpec.SchedulerName == "" {
		podSpec.SchedulerName = corev1.DefaultSchedulerName
	}
	if podSpec.TerminationGracePeriodSeconds == nil {
		gracePeriod := int64(corev1.DefaultTerminationGracePeriodSeconds)
		podSpec.TerminationGracePeriodSeconds = &gracePeriod
	}
	if podSpec.SecurityContext == nil {
		podSpec.SecurityContext = &corev1.PodSecurityContext{}
	}
	for i := range podSpec.Containers {
		setContainerServerDefaults(&podSpec.Containers[i], storedContainers)
	}
	for i := range podSpec.Volumes {
		if secret := podSpec.Volumes[i].Secret; secret != nil && secret.DefaultMode == nil {
			mode := corev1.SecretVolumeSourceDefaultMode
			secret.DefaultMode = &mode
		}
	}
}

// setContainerServerDefaults fills the fields of container that the API server defaults, as
// setStatefulSetServerDefaults describes.
func setContainerServerDefaults(container *corev1.Container, storedContainers []corev1.Container) {
	if container.TerminationMessagePath == "" {
		container.TerminationMessagePath = corev1.TerminationMessagePathDefault
	}
	if container.TerminationMessagePolicy == "" {
		container.TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	if container.ImagePullPolicy == "" {
		for _, stored := range storedContainers {
			if stored.Name == container.Name && stored.Image == container.Image {
				container.ImagePullPolicy = stored.ImagePullPolicy
				break
			}
		}
	}
	setProbeServerDefaults(container.LivenessProbe)
	setProbeServerDefaults(container.ReadinessProbe)
	setProbeServerDefaults(container.StartupProbe)
}

// setProbeServerDefaults fills the fields of probe that the API server defaults. It leaves a nil
// probe alone.
func setProbeServerDefaults(probe *corev1.Probe) {
	if probe == nil {
		return
	}
	if probe.TimeoutSeconds == 0 {
		probe.TimeoutSeconds = defaultProbeTimeoutSeconds
	}
	if probe.PeriodSeconds == 0 {
		probe.PeriodSeconds = defaultProbePeriodSeconds
	}
	if probe.SuccessThreshold == 0 {
		probe.SuccessThreshold = defaultProbeSuccessThreshold
	}
	if probe.FailureThreshold == 0 {
		probe.FailureThreshold = defaultProbeFailureThreshold
	}
}

// buildPodAnnotations returns Pod template annotations for secret-hash and restart-trigger.
// Returns nil if both values are empty.
func buildPodAnnotations(secretHash, restartTrigger string) map[string]string {
	if secretHash == "" && restartTrigger == "" {
		return nil
	}
	annotations := make(map[string]string)
	if secretHash != "" {
		annotations[AnnotationSecretHash] = secretHash
	}
	if restartTrigger != "" {
		annotations[AnnotationRestartTrigger] = restartTrigger
	}
	return annotations
}
