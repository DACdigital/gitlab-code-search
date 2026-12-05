set -euo pipefail
# Builds the case from the real repo files (run from the repo root by scripts/test-checks.sh).
d="$1"; mkdir -p "$d/deploy/helm"
cp .env.example "$d/"; cp -r deploy/compose "$d/deploy/"; cp -r deploy/helm/gitlab-code-search "$d/deploy/helm/"
C="$d/deploy/helm/gitlab-code-search"
# The chart forgets the zoekt-webserver image.
sed -i "/repository: zoekt-webserver/d" "$C/values.yaml"
