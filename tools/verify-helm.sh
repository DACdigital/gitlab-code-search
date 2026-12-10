#!/usr/bin/env bash
# Validate the Helm chart without a cluster (GIT-17; no Kubernetes here: knowledge/environment/scope.md).
#   tools/verify-helm.sh            (or `make helm-check`)
# For every deploy/helm/gitlab-code-search/ci/*-values.yaml: `helm lint --strict`, `helm template`,
# `kubeconform -strict` against the Kubernetes $KUBE_VERSION schemas, and `caddy validate` of the
# rendered proxy Caddyfile. Then it proves the required values fail without them.
# Uses local helm/kubeconform/caddy if installed, otherwise the pinned images below (Docker).
# kubeconform downloads the JSON schemas from GitHub on first use (cached in .cache/kubeconform).
# Without the binary and without Docker a step prints SKIP (CI runs kubeconform in its own job on
# the rendered manifests, see .gitlab-ci.yml).
set -euo pipefail
cd "$(dirname "$0")/.."

CHART=deploy/helm/gitlab-code-search
KUBE_VERSION="${KUBE_VERSION:-1.31.0}"
HELM_IMAGE=alpine/helm:3.19.0@sha256:aef9b56f64e866207d9591d0abd8f6d767b36aadd12edf68f8a719716d9d29c9
KUBECONFORM_IMAGE=ghcr.io/yannh/kubeconform:v0.7.0-alpine@sha256:8f0eeaaa96ba27ba1500b0e4b1c215acc358d159c62a7ecae58d7a03403287b0
CADDY_IMAGE=caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
# Schemas of CRDs (the Traefik Middleware) for kubeconform; keep in sync with the kubeconform job.
CRD_SCHEMAS='https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'
OUT="${OUT:-.cache/helm}"
mkdir -p "$OUT" .cache/kubeconform

have() { type -P "$1" >/dev/null || type -P docker >/dev/null; }
drun() { docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD:/src" -w /src "$@"; }
helm()        { if type -P helm >/dev/null; then command helm "$@"; else drun "$HELM_IMAGE" "$@"; fi; }
kubeconform() { if type -P kubeconform >/dev/null; then command kubeconform "$@"; else drun --entrypoint /kubeconform "$KUBECONFORM_IMAGE" "$@"; fi; }
caddy_validate() { # file
  if type -P caddy >/dev/null; then caddy validate --config "$1" --adapter caddyfile
  else docker run --rm -v "$PWD/$1:/etc/caddy/Caddyfile:ro" "$CADDY_IMAGE" caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile; fi
}

echo "helm: $(helm version --short)"
fail=0
for values in "$CHART"/ci/*-values.yaml; do
  name="$(basename "$values" -values.yaml)"
  echo "════ $name ($values)"
  helm lint --strict "$CHART" -f "$values"
  helm template gcs "$CHART" -f "$values" --namespace gcs --kube-version "$KUBE_VERSION" > "$OUT/$name.yaml"
  echo "rendered $(grep -c '^kind:' "$OUT/$name.yaml") objects: $(grep '^kind:' "$OUT/$name.yaml" | sort | uniq -c | awk '{printf "%s %s, ", $1, $3}' | sed 's/, $//')"
  if have kubeconform; then
    kubeconform -strict -summary -kubernetes-version "$KUBE_VERSION" -cache .cache/kubeconform \
      -schema-location default -schema-location "$CRD_SCHEMAS" "$OUT/$name.yaml"
  else echo "SKIP kubeconform: neither kubeconform nor docker installed"; fi
  # The proxy Caddyfile, if this configuration renders one.
  if ! have caddy; then echo "SKIP caddy validate: neither caddy nor docker installed"
  elif grep -q '^  Caddyfile: |' "$OUT/$name.yaml"; then
    awk '/^  Caddyfile: \|/{f=1; next} f && /^---/{f=0} f' "$OUT/$name.yaml" | sed 's/^    //' > "$OUT/$name.Caddyfile"
    if caddy_validate "$OUT/$name.Caddyfile" >/dev/null 2>&1; then echo "caddy validate (rendered proxy Caddyfile): ok"
    else echo "caddy validate (rendered proxy Caddyfile): FAILED"; caddy_validate "$OUT/$name.Caddyfile" || true; fail=1; fi
  fi
done

echo "════ required values must be enforced"
expect_fail() { # description, expected message, helm args...
  local desc="$1" want="$2"; shift 2
  local out
  if out="$(helm template gcs "$CHART" "$@" 2>&1)"; then echo "FAIL: $desc rendered without error"; fail=1
  elif grep -qF -- "$want" <<<"$out"; then echo "ok: $desc -> $want"
  else echo "FAIL: $desc failed for another reason:"; echo "$out"; fail=1; fi
}
D="$CHART/ci/default-values.yaml"
expect_fail "no values"                "publicUrl is required"
expect_fail "no gitlab.url"            "gitlab.url is required"            -f "$D" --set gitlab.url=
expect_fail "no OAuth client secret"   "secrets.oauthClientSecret is required" -f "$D" --set secrets.oauthClientSecret=
expect_fail "no session secret"        "secrets.sessionSecret is required" -f "$D" --set secrets.sessionSecret=
expect_fail "stdio MCP transport"      "mcp.transport must be http"        -f "$D" --set mcp.transport=stdio

if [ $fail -ne 0 ]; then echo "verify-helm: FAILED"; exit 1; fi
echo "verify-helm: OK (rendered manifests in $OUT/)"
