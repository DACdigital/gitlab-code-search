# Security policy

GitLab Code Search holds an index of every repository on your GitLab instance and filters results
by each user's GitLab permissions, so permission bypasses are the most important class of bug.

Please report vulnerabilities privately through GitHub:
https://github.com/DACdigital/gitlab-code-search/security/advisories/new

Do not open a public issue for a vulnerability. We aim to acknowledge reports within five working
days. Only the latest release receives security fixes.

Deployment hardening (network policies, the unauthenticated internal Zoekt and indexer admin
ports, token scopes) is described in [docs/operations.md](docs/operations.md).
