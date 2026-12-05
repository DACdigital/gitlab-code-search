set -euo pipefail
# Builds the case from the real repo files (run from the repo root by scripts/test-checks.sh).
d="$1"; mkdir -p "$d/deploy/helm"
cp .env.example "$d/"; cp -r deploy/compose "$d/deploy/"; cp -r deploy/helm/gitlab-code-search "$d/deploy/helm/"
C="$d/deploy/helm/gitlab-code-search"
# compose gains a route the chart proxy does not have.
sed -i "s|^\thandle /hooks/gitlab {|\thandle /metrics {\n\t\treverse_proxy indexer:8081\n\t}\n\thandle /hooks/gitlab {|" "$d/deploy/compose/Caddyfile"
grep -q /metrics "$d/deploy/compose/Caddyfile"
