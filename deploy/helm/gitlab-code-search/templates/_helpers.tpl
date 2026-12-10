{{/* Names */}}
{{- define "gcs.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Resource name prefix; component names append "-<component>", so keep room (63 - 16). */}}
{{- define "gcs.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 47 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 47 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 47 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "gcs.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "gcs.labels" -}}
helm.sh/chart: {{ include "gcs.chart" . }}
app.kubernetes.io/name: {{ include "gcs.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: gitlab-code-search
{{- end -}}

{{/* Selector labels of one component: include "gcs.selectorLabels" (list $ "api") */}}
{{- define "gcs.selectorLabels" -}}
{{- $ := index . 0 -}}
app.kubernetes.io/name: {{ include "gcs.name" $ }}
app.kubernetes.io/instance: {{ $.Release.Name }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end -}}

{{/* Full labels of one component. */}}
{{- define "gcs.componentLabels" -}}
{{ include "gcs.labels" (index . 0) }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end -}}

{{- define "gcs.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "gcs.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/* Image of one component: include "gcs.image" (list $ .Values.api) */}}
{{- define "gcs.image" -}}
{{- $ := index . 0 -}}
{{- $c := index . 1 -}}
{{- printf "%s/%s:%s" $.Values.image.registry $c.repository ($.Values.image.tag | default $.Chart.AppVersion) -}}
{{- end -}}

{{- define "gcs.configName" -}}{{ include "gcs.fullname" . }}-config{{- end -}}

{{- define "gcs.secretName" -}}
{{- .Values.secrets.existingSecret | default (printf "%s-secrets" (include "gcs.fullname" .)) -}}
{{- end -}}

{{/* Required values, checked once by every rendered manifest that needs them. */}}
{{- define "gcs.validate" -}}
{{- $_ := required "publicUrl is required (external base URL, e.g. https://search.example.com)" .Values.publicUrl -}}
{{- $_ := required "gitlab.url is required (GitLab's external_url)" .Values.gitlab.url -}}
{{- if not .Values.secrets.existingSecret -}}
{{- $_ := required "secrets.oauthClientId is required (or set secrets.existingSecret)" .Values.secrets.oauthClientId -}}
{{- $_ := required "secrets.oauthClientSecret is required (or set secrets.existingSecret)" .Values.secrets.oauthClientSecret -}}
{{- $_ := required "secrets.sessionSecret is required (or set secrets.existingSecret)" .Values.secrets.sessionSecret -}}
{{- end -}}
{{- if not (has .Values.mcp.transport (list "http")) -}}
{{- fail "mcp.transport must be http in a cluster (stdio needs a per-user token and a terminal)" -}}
{{- end -}}
{{- end -}}

{{/* env entries read from the ConfigMap: include "gcs.configEnv" (list $ "LOG_LEVEL" "PUBLIC_URL") */}}
{{- define "gcs.configEnv" -}}
{{- $ := index . 0 -}}
{{- range rest . }}
- name: {{ . }}
  valueFrom:
    configMapKeyRef:
      name: {{ include "gcs.configName" $ }}
      key: {{ . }}
{{- end }}
{{- end -}}

{{/* One env entry from the Secret: include "gcs.secretEnv" (list $ "OAUTH_CLIENT_ID" "oauthClientId" false) */}}
{{- define "gcs.secretEnv" -}}
{{- $ := index . 0 -}}
- name: {{ index . 1 }}
  valueFrom:
    secretKeyRef:
      name: {{ include "gcs.secretName" $ }}
      key: {{ index $.Values.secrets.keys (index . 2) }}
      {{- if index . 3 }}
      optional: true
      {{- end }}
{{- end -}}

{{/* Pod-level fields shared by every Deployment: include "gcs.podSpecCommon" (list $ .Values.api) */}}
{{- define "gcs.podSpecCommon" -}}
{{- $ := index . 0 -}}
{{- $c := index . 1 -}}
serviceAccountName: {{ include "gcs.serviceAccountName" $ }}
automountServiceAccountToken: false
enableServiceLinks: false
securityContext:
  {{- toYaml $.Values.podSecurityContext | nindent 2 }}
{{- with $.Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $c.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $c.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $c.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* Pod metadata labels/annotations: include "gcs.podMeta" (list $ "api") */}}
{{- define "gcs.podMeta" -}}
{{- $ := index . 0 -}}
labels:
  {{- include "gcs.selectorLabels" . | nindent 2 }}
  {{- with $.Values.podLabels }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
annotations:
  {{- /* Without the chart and app version labels: a chart release alone must not restart pods. */}}
  {{- $versionLabels := "(?m)^\\s*(helm\\.sh/chart|app\\.kubernetes\\.io/version):.*$" }}
  checksum/config: {{ regexReplaceAll $versionLabels (include (print $.Template.BasePath "/configmap.yaml") $) "" | sha256sum }}
  checksum/secret: {{ regexReplaceAll $versionLabels (include (print $.Template.BasePath "/secret.yaml") $) "" | sha256sum }}
  {{- with $.Values.podAnnotations }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
{{- end -}}

{{/* Container fields shared by every container: include "gcs.containerCommon" (list $ .Values.api) */}}
{{- define "gcs.containerCommon" -}}
{{- $ := index . 0 -}}
{{- $c := index . 1 -}}
image: {{ include "gcs.image" . | quote }}
imagePullPolicy: {{ $.Values.image.pullPolicy }}
securityContext:
  {{- toYaml $.Values.containerSecurityContext | nindent 2 }}
resources:
  {{- toYaml $c.resources | nindent 2 }}
{{- end -}}

{{/* readiness, liveness and startup probes on one HTTP path: include "gcs.probes" (list $ "/healthz" "http") */}}
{{- define "gcs.probes" -}}
{{- $ := index . 0 -}}
{{- $get := dict "path" (index . 1) "port" (index . 2) -}}
readinessProbe:
  httpGet: {{ toJson $get }}
  {{- toYaml $.Values.probes.readiness | nindent 2 }}
livenessProbe:
  httpGet: {{ toJson $get }}
  {{- toYaml $.Values.probes.liveness | nindent 2 }}
startupProbe:
  httpGet: {{ toJson $get }}
  {{- toYaml $.Values.probes.startup | nindent 2 }}
{{- end -}}

{{/* The in-memory /tmp volume every container mounts (read-only root filesystem). */}}
{{- define "gcs.tmpVolume" -}}
- name: tmp
  emptyDir:
    medium: Memory
    sizeLimit: {{ .Values.tmpSizeLimit }}
{{- end -}}
