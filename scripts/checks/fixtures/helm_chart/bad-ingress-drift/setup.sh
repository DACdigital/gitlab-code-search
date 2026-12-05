set -euo pipefail
# Builds the case from the real repo files (run from the repo root by scripts/test-checks.sh).
d="$1"; mkdir -p "$d/deploy/helm"
cp .env.example "$d/"; cp -r deploy/compose "$d/deploy/"; cp -r deploy/helm/gitlab-code-search "$d/deploy/helm/"
C="$d/deploy/helm/gitlab-code-search"
# The proxy-less Ingress sends /mcp to the wrong port.
sed -i "0,/number: 8082/s//number: 8080/" "$C/templates/ingress.yaml"
! grep -q "number: 8082" "$C/templates/ingress.yaml"
