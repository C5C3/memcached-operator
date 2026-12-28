{{/*
Expand the name of the chart.
*/}}
{{- define "memcached-operator.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "memcached-operator.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create the name of the webhook service.
*/}}
{{- define "memcached-operator.webhookServiceName" -}}
{{- printf "%s-webhook" (include "memcached-operator.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create the name of the metrics service.
Shortens the fullname, not the suffix. The webhook service name loses its suffix
when the fullname has 62 or 63 characters, and both services would get the same
name if this one lost its suffix too.
*/}}
{{- define "memcached-operator.metricsServiceName" -}}
{{- printf "%s-metrics" (include "memcached-operator.fullname" . | trunc 55 | trimSuffix "-") }}
{{- end }}

{{/*
Create the name of the webhook certificate.
*/}}
{{- define "memcached-operator.webhookCertName" -}}
{{- printf "%s-webhook-cert" (include "memcached-operator.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create the name of the webhook certificate secret.
*/}}
{{- define "memcached-operator.webhookCertSecretName" -}}
{{- printf "%s-webhook-cert-secret" (include "memcached-operator.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "memcached-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "memcached-operator.labels" -}}
helm.sh/chart: {{ include "memcached-operator.chart" . }}
{{ include "memcached-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "memcached-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "memcached-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Selector labels formatted as kubectl -l flag value (comma-separated key=value pairs)
*/}}
{{- define "memcached-operator.selectorLabelsKubectl" -}}
app.kubernetes.io/name={{ include "memcached-operator.name" . }},app.kubernetes.io/instance={{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "memcached-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "memcached-operator.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Watched namespaces, separated by commas. Empty when the operator watches all
namespaces. The --watch-namespaces flag and the manager RBAC both read this
list, so the operator has access exactly where it watches. An empty entry is an
error, because the operator ignores it and would watch all namespaces when no
other entry is left.
*/}}
{{- define "memcached-operator.watchNamespaces" -}}
{{- if .Values.watchNamespaces }}
{{- $namespaces := list }}
{{- range splitList "," (join "," .Values.watchNamespaces) }}
{{- if not (trim .) }}
{{- fail "watchNamespaces must not contain an empty entry, use [] to watch all namespaces" }}
{{- end }}
{{- $namespaces = append $namespaces (trim .) }}
{{- end }}
{{- join "," (uniq $namespaces) }}
{{- end }}
{{- end }}
