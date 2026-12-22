# Contributing

Thanks for helping. Bug reports, fixes and documentation improvements are welcome.

## Issues

Open an issue at https://github.com/DACdigital/gitlab-code-search/issues with the GitLab version,
how you run the stack (Docker Compose or Helm), what you did and what you expected. Never paste
tokens, secrets or private code. Security problems go through [SECURITY.md](SECURITY.md) instead.

## Pull requests

1. Fork the repository and branch from `main`.
2. Run `make hooks` once, then keep `make check` and `make test` green. Toolchains you do not have
   locally run in pinned containers, so Docker and Node are enough.
3. Keep changes focused; update the docs in `docs/` and `.env.example` when behaviour or
   configuration changes, and bump `version` in `deploy/helm/gitlab-code-search/Chart.yaml` when
   the chart changes.
4. Open a pull request against `main`. CI runs the same checks.
5. The pull request also runs the security scans listed in [SECURITY.md](SECURITY.md#automated-scanning)
   (CodeQL, govulncheck, Trivy). Fix or explain any new code scanning alert they report on
   your change.

The architecture and the decisions behind it are in [docs/architecture.md](docs/architecture.md).

## Releases

Maintainers tag `vX.Y.Z` on `main`. The release workflow publishes the seven images to
`ghcr.io/dacdigital/gitlab-code-search/<service>:X.Y.Z` and the Helm chart to
`oci://ghcr.io/dacdigital/charts/gitlab-code-search` with version `X.Y.Z`.

By contributing you agree that your contributions are licensed under the [MIT License](LICENSE).
