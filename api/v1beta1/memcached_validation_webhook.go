// Package v1beta1 contains the validation webhook for Memcached resources.
package v1beta1

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// memoryOverhead is the operational overhead (32Mi) added to maxMemoryMB when
// validating the container memory limit. This accounts for connections, threads,
// and internal data structures.
var memoryOverhead = resource.MustParse("32Mi")

// MemcachedCustomValidator validates Memcached resources.
type MemcachedCustomValidator struct{}

// Compile-time interface check.
var _ admission.Validator[*Memcached] = &MemcachedCustomValidator{}

// +kubebuilder:webhook:path=/validate-memcached-c5c3-io-v1beta1-memcached,mutating=false,failurePolicy=fail,sideEffects=None,groups=memcached.c5c3.io,resources=memcacheds,verbs=create;update,versions=v1beta1,name=vmemcached-v1beta1.kb.io,admissionReviewVersions=v1

// ValidateCreate validates a Memcached resource on creation.
func (v *MemcachedCustomValidator) ValidateCreate(_ context.Context, obj *Memcached) (admission.Warnings, error) {
	memcachedlog.Info("validating create", "name", obj.GetName())
	return validationWarnings(nil, obj), validateMemcached(nil, obj)
}

// ValidateUpdate validates a Memcached resource on update. Only the rule and the warning
// for monitoring with SASL look at oldObj.
func (v *MemcachedCustomValidator) ValidateUpdate(_ context.Context, oldObj *Memcached, newObj *Memcached) (admission.Warnings, error) {
	memcachedlog.Info("validating update", "name", newObj.GetName())
	return validationWarnings(oldObj, newObj), validateMemcached(oldObj, newObj)
}

// ValidateDelete validates a Memcached resource on deletion (no-op).
func (v *MemcachedCustomValidator) ValidateDelete(_ context.Context, _ *Memcached) (admission.Warnings, error) {
	return nil, nil
}

// validateMemcached runs all validation rules on mc and aggregates field errors. oldObj is
// the stored object on an update, and nil on a create.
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

	if len(allErrs) == 0 {
		return nil
	}
	return apierrors.NewInvalid(
		mc.GroupVersionKind().GroupKind(),
		mc.GetName(),
		allErrs,
	)
}

// validatePDB validates PodDisruptionBudget rules:
// - minAvailable and maxUnavailable are mutually exclusive.
// - At least one of minAvailable or maxUnavailable must be set when PDB is enabled.
func validatePDB(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.HighAvailability == nil || mc.Spec.HighAvailability.PodDisruptionBudget == nil {
		return errs
	}

	pdb := mc.Spec.HighAvailability.PodDisruptionBudget
	pdbPath := field.NewPath("spec", "highAvailability", "podDisruptionBudget")

	if !pdb.Enabled {
		return errs
	}

	hasMin := pdb.MinAvailable != nil
	hasMax := pdb.MaxUnavailable != nil

	if hasMin && hasMax {
		errs = append(errs, field.Invalid(
			pdbPath,
			"",
			"minAvailable and maxUnavailable are mutually exclusive, specify only one",
		))
	}

	if !hasMin && !hasMax {
		errs = append(errs, field.Required(
			pdbPath,
			"one of minAvailable or maxUnavailable must be set when PDB is enabled",
		))
	}

	// REQ-002: minAvailable (integer) must be strictly less than replicas.
	if hasMin && !hasMax && pdb.MinAvailable.Type == intstr.Int && mc.Spec.Replicas != nil {
		if pdb.MinAvailable.IntVal >= *mc.Spec.Replicas {
			errs = append(errs, field.Invalid(
				pdbPath.Child("minAvailable"),
				pdb.MinAvailable.IntVal,
				fmt.Sprintf("minAvailable (%d) must be less than replicas (%d)", pdb.MinAvailable.IntVal, *mc.Spec.Replicas),
			))
		}
	}

	return errs
}

// validateSecuritySecretRefs validates that the SASL secret reference is provided
// when SASL is enabled. validateTLS covers the TLS secret reference.
func validateSecuritySecretRefs(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.Security == nil {
		return errs
	}

	sec := mc.Spec.Security
	secPath := field.NewPath("spec", "security")

	if sec.SASL != nil && sec.SASL.Enabled && sec.SASL.CredentialsSecretRef.Name == "" {
		errs = append(errs, field.Required(
			secPath.Child("sasl", "credentialsSecretRef", "name"),
			"credentialsSecretRef.name is required when SASL is enabled",
		))
	}

	return errs
}

// tlsMinimumMemcachedVersion is the first memcached release that supports TLS.
const tlsMinimumMemcachedVersion = "1.5.13"

// validateTLS validates spec.security.tls:
// - TLS enabled requires exactly one of certificateSecretRef.name and issuerRef.
// - enableClientCert: true contradicts clientAuth none or optional, TLS enabled or not.
// - TLS enabled rejects an image whose tag names memcached below 1.5.13.
func validateTLS(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.Security == nil || mc.Spec.Security.TLS == nil {
		return errs
	}

	tls := mc.Spec.Security.TLS
	tlsPath := field.NewPath("spec", "security", "tls")
	hasSecretRef := tls.CertificateSecretRef.Name != ""

	if tls.Enabled && !hasSecretRef && tls.IssuerRef == nil {
		errs = append(errs, field.Required(
			tlsPath.Child("certificateSecretRef", "name"),
			"certificateSecretRef.name or issuerRef is required when TLS is enabled",
		))
	}

	if tls.Enabled && hasSecretRef && tls.IssuerRef != nil {
		errs = append(errs, field.Invalid(
			tlsPath.Child("issuerRef"),
			tls.IssuerRef.Name,
			"issuerRef and certificateSecretRef.name are mutually exclusive",
		))
	}

	if tls.EnableClientCert && tls.ClientAuth != nil && *tls.ClientAuth != TLSClientAuthRequired {
		errs = append(errs, field.Invalid(
			tlsPath.Child("clientAuth"),
			string(*tls.ClientAuth),
			fmt.Sprintf("clientAuth %q contradicts enableClientCert: true; remove enableClientCert", *tls.ClientAuth),
		))
	}

	if tls.Enabled {
		image := memcachedImage(mc)
		if verdict, version := tlsImageSupport(image); verdict == tlsImageUnsupported {
			errs = append(errs, field.Invalid(
				field.NewPath("spec", "image"),
				image,
				fmt.Sprintf("TLS needs memcached %s or later; the image tag names %s", tlsMinimumMemcachedVersion, version),
			))
		}
	}

	return errs
}

// hasMonitoringWithSASL returns true when mc enables both monitoring and SASL. It returns
// false for nil.
func hasMonitoringWithSASL(mc *Memcached) bool {
	return mc != nil && mc.IsMonitoringEnabled() && mc.IsSASLEnabled()
}

// validateMonitoringWithSASL rejects monitoring together with SASL, because
// memcached-exporter cannot authenticate to memcached. It admits mc when oldObj already had
// both: memcached itself works on such an instance, and a rejection would block every later
// update of it, including the finalizer update of a foreground deletion. oldObj is nil on a
// create.
func validateMonitoringWithSASL(oldObj, mc *Memcached) field.ErrorList {
	if !hasMonitoringWithSASL(mc) || hasMonitoringWithSASL(oldObj) {
		return nil
	}
	return field.ErrorList{field.Invalid(
		field.NewPath("spec", "monitoring", "enabled"),
		true,
		"monitoring cannot be combined with spec.security.sasl: memcached-exporter cannot authenticate to memcached, "+
			"so it would report no metrics; disable one of the two",
	)}
}

// validationWarnings returns the admission warnings for mc, in this order: monitoring with
// SASL on an instance that already had both in oldObj, the deprecation of enableClientCert,
// an image whose memcached version the reference does not tell when TLS is enabled, and a
// server certificate from certificateSecretRef that the exporter presents as its client
// certificate. oldObj is nil on a create.
func validationWarnings(oldObj, mc *Memcached) admission.Warnings {
	var warnings admission.Warnings

	if hasMonitoringWithSASL(oldObj) && hasMonitoringWithSASL(mc) {
		warnings = append(warnings, "spec.monitoring.enabled: memcached-exporter cannot authenticate to memcached, "+
			"so this instance reports no metrics while spec.security.sasl is enabled; disable one of the two")
	}

	if mc.Spec.Security == nil || mc.Spec.Security.TLS == nil {
		return warnings
	}
	tls := mc.Spec.Security.TLS

	if tls.EnableClientCert {
		warnings = append(warnings, "spec.security.tls.enableClientCert is deprecated; use clientAuth: required")
	}

	if tls.Enabled {
		image := memcachedImage(mc)
		if verdict, _ := tlsImageSupport(image); verdict == tlsImageUnknown {
			warnings = append(warnings, fmt.Sprintf(
				"spec.image %q: cannot tell from the image reference whether memcached supports TLS; "+
					"spec.security.tls needs memcached %s or later built with --enable-tls",
				image, tlsMinimumMemcachedVersion,
			))
		}
	}

	if secretName := tls.CertificateSecretRef.Name; mc.ExporterNeedsClientCert() && tls.IssuerRef == nil && secretName != "" {
		warnings = append(warnings, fmt.Sprintf(
			"spec.monitoring.enabled: with clientAuth \"required\" the exporter presents tls.crt from Secret %q to memcached; "+
				"unless that certificate allows client authentication and is signed by the Secret's ca.crt, "+
				"the exporter reports memcached_up 0",
			secretName,
		))
	}

	return warnings
}

// memcachedImage returns spec.image, or DefaultImage when it is nil.
func memcachedImage(mc *Memcached) string {
	if mc.Spec.Image == nil {
		return DefaultImage
	}
	return *mc.Spec.Image
}

// tlsImageVerdict says whether an image reference names a memcached version that
// supports TLS.
type tlsImageVerdict int

const (
	// tlsImageUnknown means the reference does not tell the memcached version.
	tlsImageUnknown tlsImageVerdict = iota
	// tlsImageSupported means the tag names memcached 1.5.13 or later.
	tlsImageSupported
	// tlsImageUnsupported means the tag names a memcached version below 1.5.13.
	tlsImageUnsupported
)

// memcachedTagVersion matches a tag that starts with a memcached version, such as
// "1.6", "1.6.45-alpine", or "v1.6.39".
var memcachedTagVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)(\.(\d+))?($|[-_+])`)

// tlsImageSupport judges from image whether its memcached version supports TLS, and
// returns the version its tag names when it can tell. The tag is judged only when the
// repository name (the last path segment) is "memcached": a custom image versions
// itself. The verdict is unknown for a digest reference, a reference without a tag,
// a tag that does not start with a version, and "1.5" without a patch number.
func tlsImageSupport(image string) (tlsImageVerdict, string) {
	if strings.Contains(image, "@") {
		return tlsImageUnknown, ""
	}

	// Split on the last "/" first, so a registry port is not taken for a tag.
	lastSegment := image[strings.LastIndex(image, "/")+1:]
	repository, tag, hasTag := strings.Cut(lastSegment, ":")
	if !hasTag || repository != "memcached" {
		return tlsImageUnknown, ""
	}

	match := memcachedTagVersion.FindStringSubmatch(tag)
	if match == nil {
		return tlsImageUnknown, ""
	}
	version := match[1] + "." + match[2] + match[3]

	major, majorErr := strconv.Atoi(match[1])
	minor, minorErr := strconv.Atoi(match[2])
	if majorErr != nil || minorErr != nil {
		return tlsImageUnknown, ""
	}

	switch {
	case major != 1:
		return verdictFor(major > 1), version
	case minor != 5:
		return verdictFor(minor > 5), version
	case match[4] == "":
		return tlsImageUnknown, version
	}

	patch, err := strconv.Atoi(match[4])
	if err != nil {
		return tlsImageUnknown, ""
	}
	return verdictFor(patch >= 13), version
}

// verdictFor returns tlsImageSupported when supported is true and
// tlsImageUnsupported otherwise.
func verdictFor(supported bool) tlsImageVerdict {
	if supported {
		return tlsImageSupported
	}
	return tlsImageUnsupported
}

// validateMemoryLimit validates that spec.resources.limits.memory is sufficient
// to accommodate spec.memcached.maxMemoryMB plus operational overhead (32Mi).
func validateMemoryLimit(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.Resources == nil || mc.Spec.Memcached == nil {
		return errs
	}

	memLimit, hasMemLimit := mc.Spec.Resources.Limits[corev1.ResourceMemory]
	if !hasMemLimit {
		return errs
	}

	// Required minimum: maxMemoryMB (converted to bytes) + 32Mi overhead.
	maxMemBytes := resource.NewQuantity(int64(mc.Spec.Memcached.MaxMemoryMB)*1024*1024, resource.BinarySI)
	maxMemBytes.Add(memoryOverhead)

	if memLimit.Cmp(*maxMemBytes) < 0 {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "resources", "limits", "memory"),
			memLimit.String(),
			fmt.Sprintf("memory limit must be at least %s (maxMemoryMB=%dMi + 32Mi overhead)", maxMemBytes.String(), mc.Spec.Memcached.MaxMemoryMB),
		))
	}

	return errs
}

// validateGracefulShutdown validates that terminationGracePeriodSeconds exceeds
// preStopDelaySeconds when graceful shutdown is enabled.
func validateGracefulShutdown(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.HighAvailability == nil || mc.Spec.HighAvailability.GracefulShutdown == nil {
		return errs
	}

	gs := mc.Spec.HighAvailability.GracefulShutdown
	if !gs.Enabled {
		return errs
	}

	if gs.TerminationGracePeriodSeconds <= int64(gs.PreStopDelaySeconds) {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "highAvailability", "gracefulShutdown", "terminationGracePeriodSeconds"),
			gs.TerminationGracePeriodSeconds,
			fmt.Sprintf("terminationGracePeriodSeconds (%d) must exceed preStopDelaySeconds (%d)", gs.TerminationGracePeriodSeconds, gs.PreStopDelaySeconds),
		))
	}

	return errs
}

// validateAutoscaling validates autoscaling configuration:
// - spec.replicas and autoscaling.enabled are mutually exclusive.
// - minReplicas must not exceed maxReplicas.
// - CPU utilization metrics require resources.requests.cpu.
func validateAutoscaling(mc *Memcached) field.ErrorList {
	var errs field.ErrorList

	if mc.Spec.Autoscaling == nil || !mc.Spec.Autoscaling.Enabled {
		return errs
	}

	as := mc.Spec.Autoscaling
	asPath := field.NewPath("spec", "autoscaling")

	// REQ-005: Mutual exclusivity — spec.replicas and autoscaling.enabled cannot coexist.
	if mc.Spec.Replicas != nil {
		errs = append(errs, field.Invalid(
			field.NewPath("spec", "replicas"),
			*mc.Spec.Replicas,
			"spec.replicas and spec.autoscaling.enabled are mutually exclusive",
		))
	}

	// REQ-006: minReplicas must not exceed maxReplicas.
	if as.MinReplicas != nil && *as.MinReplicas > as.MaxReplicas {
		errs = append(errs, field.Invalid(
			asPath.Child("minReplicas"),
			*as.MinReplicas,
			fmt.Sprintf("minReplicas (%d) must not exceed maxReplicas (%d)", *as.MinReplicas, as.MaxReplicas),
		))
	}

	// REQ-007: CPU utilization metrics require resources.requests.cpu.
	if hasCPUUtilizationMetric(as.Metrics) {
		hasCPURequest := mc.Spec.Resources != nil && mc.Spec.Resources.Requests != nil
		if hasCPURequest {
			_, hasCPURequest = mc.Spec.Resources.Requests[corev1.ResourceCPU]
		}
		if !hasCPURequest {
			errs = append(errs, field.Required(
				field.NewPath("spec", "resources", "requests", "cpu"),
				"resources.requests.cpu is required when using CPU utilization metrics",
			))
		}
	}

	return errs
}

// hasCPUUtilizationMetric returns true if any metric in the slice is a CPU Resource
// metric with a Utilization target type.
func hasCPUUtilizationMetric(metrics []autoscalingv2.MetricSpec) bool {
	for i := range metrics {
		m := &metrics[i]
		if m.Type == autoscalingv2.ResourceMetricSourceType &&
			m.Resource != nil &&
			m.Resource.Name == corev1.ResourceCPU &&
			m.Resource.Target.Type == autoscalingv2.UtilizationMetricType {
			return true
		}
	}
	return false
}

// Ensure the runtime.Object interface constraint is satisfied (used by apierrors.NewInvalid).
var _ runtime.Object = &Memcached{}
