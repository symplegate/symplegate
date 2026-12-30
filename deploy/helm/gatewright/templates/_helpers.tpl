{{/*
A value as YAML. toYaml gives no text and no error for a string with a control
character such as U+0091, and the resource would then lack the whole value.
Takes a list with the name of the value and the value.
*/}}
{{- define "gatewright.yaml" -}}
{{- index . 1 | toYaml | required (printf "%s cannot be written as YAML: remove the control character from it" (index . 0)) }}
{{- end }}

{{/*
The labels of gwr with those that an option of the platform adds. The labels of
gwr select the pods, so an option cannot replace one. Takes the root context,
the name of the option and its value.
*/}}
{{- define "gatewright.withLabels" -}}
{{- $labels := deepCopy .root.Values.gatewright.labels }}
{{- range $name, $value := .value }}
{{- if hasKey $labels $name }}
{{- fail (printf "%s sets %s, which gwr sets and which selects the pods: remove it" $.option $name) }}
{{- end }}
{{- $_ := set $labels $name $value }}
{{- end }}
{{- include "gatewright.yaml" (list .option $labels) }}
{{- end }}

{{/*
The labels of every resource.
*/}}
{{- define "gatewright.labels" -}}
{{- include "gatewright.withLabels" (dict "root" . "option" "labels" "value" .Values.labels) }}
{{- end }}
