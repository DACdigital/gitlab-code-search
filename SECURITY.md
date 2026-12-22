# Security policy

GitLab Code Search holds an index of every repository on your GitLab instance and filters results
by each user's GitLab permissions, so permission bypasses are the most important class of bug.

Please report vulnerabilities privately through GitHub:
https://github.com/DACdigital/gitlab-code-search/security/advisories/new

Do not open a public issue for a vulnerability. We aim to acknowledge reports within five working
days. Only the latest release receives security fixes.

Deployment hardening (network policies, the unauthenticated internal Zoekt and indexer admin
ports, token scopes) is described in [docs/operations.md](docs/operations.md).

## Automated scanning

Results appear under the repository's Security tab (Code scanning, Dependabot alerts).

| Scanner | What it checks | When |
|---|---|---|
| CodeQL (`.github/workflows/codeql.yml`) | Static analysis of the Go services, the web app and landing page (JavaScript/TypeScript) and the GitHub Actions workflows | Pull requests, push to `main`, weekly |
| govulncheck (`.github/workflows/govulncheck.yml`) | Known Go vulnerabilities that the code actually reaches, including the standard library of the Go version the images are built with | Pull requests, push to `main`, weekly |
| Trivy (`.github/workflows/trivy.yml`) | Vulnerable dependencies in `go.sum` and `web/package-lock.json`; misconfigurations in the Dockerfiles, Helm chart and compose file | Pull requests, push to `main`, weekly |
| Trivy images (`.github/workflows/trivy-images.yml`) | Fixable critical and high vulnerabilities in the seven published `:latest` images | Weekly |
| OpenSSF Scorecard (`.github/workflows/scorecard.yml`) | Supply-chain practices of the repository | Push to `main`, weekly |
| Dependabot (`.github/dependabot.yml`) | Version updates for Go modules, npm, GitHub Actions and Docker base images; security updates for vulnerable dependencies | Weekly; security updates as advisories appear |
| Secret scanning with push protection, gitleaks in `make check` | Committed credentials | Every push; every pull request |

The scan jobs themselves do not fail on findings. On a pull request, code scanning adds its own
check that lists the alerts the change introduces.
