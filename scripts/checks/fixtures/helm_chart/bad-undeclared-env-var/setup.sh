set -euo pipefail
# Builds the case from the real repo files (run from the repo root by scripts/test-checks.sh).
d="$1"; mkdir -p "$d/deploy/helm"
cp .env.example "$d/"; cp -r deploy/compose "$d/deploy/"; cp -r deploy/helm/gitlab-code-search "$d/deploy/helm/"
C="$d/deploy/helm/gitlab-code-search"
# A misspelt variable name (not in .env.example).
sed -i 's/"SEARCH_MAX_MATCHES") | nindent 12/"SEARCH_MAX_RESULTS") | nindent 12/' "$C/templates/mcp.yaml"
grep -q SEARCH_MAX_RESULTS "$C/templates/mcp.yaml"
