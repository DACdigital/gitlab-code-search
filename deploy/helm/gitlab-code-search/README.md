# Helm chart `gitlab-code-search` (owner: GIT-17)

Deploys the same seven components with the same routing as the compose stack:
[docs/deploy.md](../../../docs/deploy.md) (images, GIT-16), ADR-4 (routing) and ADR-7 (variable names)
in [docs/architecture.md](../../../docs/architecture.md). Every option is documented in
[values.yaml](values.yaml).

> No Kubernetes cluster exists in this environment ([scope](../../../knowledge/environment/scope.md)).
> The chart is validated by `helm lint`, `helm template`, `kubeconform` and a Docker runtime smoke test
> (see [Validation](#validation)), but it has never been installed on a cluster.

## Components

| Component | Kind | Image (`<image.registry>/…:<tag>`) | Port | Routed path |
|---|---|---|---|---|
| proxy | Deployment + Service | `proxy` | 8080 | Ingress backend (everything) |
| landing | Deployment + Service | `landing` | 8080 | `/` |
| web | Deployment + Service | `web` | 8080 | `/app`, `/app/*` |
| api | Deployment (1 replica, Recreate) + Service, PVC `sessions` | `api` | 8080 | `/app/api/*` |
| mcp | Deployment + Service | `mcp` | 8082 | `/mcp` |
| search pod: indexer + zoekt-webserver | Deployment (1 replica, Recreate), PVC `index`, Services `-indexer` and `-zoekt` | `indexer`, `zoekt-webserver` | 8081, 6070 | `/hooks/gitlab` (indexer); zoekt is internal |

Design decisions:
- **The proxy stays.** The Ingress sends everything to the Caddy proxy. Its Caddyfile is the compose
  route table ([deploy/compose/Caddyfile](../../compose/Caddyfile)) with the release's Service names,
  rendered into a ConfigMap. That keeps the routing, the security headers, gzip and unbuffered MCP
  streaming identical on every Ingress controller. With `proxy.enabled=false`, the Ingress routes the
  five paths to the Services itself. Add controller-specific headers and buffering settings through
  `ingress.annotations` then.
- **indexer and zoekt-webserver share one pod.** The indexer writes the shards and zoekt-webserver reads
  them (mounted read-only), so a ReadWriteOnce PVC is enough and no RWX storage class is needed. One
  replica with the Recreate strategy, because two indexers on one index would corrupt it.
- **api runs one replica.** Sessions are a bbolt file on the `sessions` PVC, and bbolt allows a single
  writer. mcp, web and landing are stateless and scale with `replicas`.
- **PVCs survive `helm uninstall`** (`helm.sh/resource-policy: keep`). Delete them by hand to wipe the
  index (costs one full resync) or the sessions (signs everybody out).
- **Hardening as in compose:** uid/gid 10001, `runAsNonRoot`, read-only root filesystem, all
  capabilities dropped, no privilege escalation, seccomp `RuntimeDefault`, in-memory `/tmp`, and no
  service-account token mounted. Optional NetworkPolicies (`networkPolicy.enabled`) let only the
  proxy, or the ingress controller when there is no proxy, reach the routed ports, and only api and
  mcp reach zoekt-webserver.
- **Probes:** every Go service `GET /healthz` on its port, landing `GET /`, web `GET /app/`.
  The proxy is ready when `/` answers and alive when it accepts TCP, so an upstream outage does not
  restart it. Each probe has startup, readiness and liveness timings from `probes.*`.

## Configuration and secrets

- Non-secret settings go into the `<fullname>-config` ConfigMap under their ADR-7 names. Every
  container reads only the keys it needs, as in compose.
- Secrets come only from values or from an existing Secret. The GitLab URL is set only in values.
  - `secrets.existingSecret: <name>`: the chart creates no Secret. `secrets.keys.*` names the keys,
    which default to the ADR-7 variable names `OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET`,
    `SESSION_SECRET`, `GITLAB_INDEXER_TOKEN` and `GITLAB_HOOK_SECRET`. The last two are optional.
  - Otherwise set `secrets.oauthClientId`, `secrets.oauthClientSecret` and `secrets.sessionSecret`,
    plus optionally `gitlabIndexerToken` and `gitlabHookSecret`. Pass them from a file outside git
    (`-f ~/.secrets/gcs-values.yaml`). Never commit them.
  - The indexer token and hook secret reach only the indexer container, and the OAuth and session
    secrets reach only api.
- Required: `publicUrl`, `gitlab.url`, and the three required secrets. `helm template` fails with a
  clear message if one is missing.

Minimal install, with the secrets in an existing Secret:

```sh
kubectl create secret generic gcs-credentials \
  --from-literal=OAUTH_CLIENT_ID=... --from-literal=OAUTH_CLIENT_SECRET=... \
  --from-literal=SESSION_SECRET="$(openssl rand -base64 32)" \
  --from-literal=GITLAB_INDEXER_TOKEN=... --from-literal=GITLAB_HOOK_SECRET=...
helm install gcs deploy/helm/gitlab-code-search \
  --set publicUrl=https://search.example.com --set gitlab.url=https://gitlab.example.com \
  --set secrets.existingSecret=gcs-credentials \
  --set image.registry=registry.example.com/gcs --set image.tag=1.0.0 \
  --set ingress.host=search.example.com
```

Then, in GitLab, set the OAuth application's redirect URI to `<publicUrl>/app/api/auth/callback`
and the system hook URL to `<publicUrl>/hooks/gitlab` (the post-install notes print both).
`gitlab.url` must be GitLab's `external_url`
([pitfall](../../../knowledge/pitfalls/oauth-gitlab-host.md)). Set `gitlab.internalUrl` if pods
reach GitLab under another address.

## Validation

```sh
make helm-check            # tools/verify-helm.sh
make images && tools/verify-helm-runtime.sh   # optional: proxy routing with the real images in Docker
```

- `tools/verify-helm.sh` checks each `ci/*-values.yaml` (`default`, `full`, `ephemeral`). For each it
  runs `helm lint --strict`, `helm template`, `kubeconform -strict` against the Kubernetes 1.31
  schemas, and `caddy validate` on the rendered proxy Caddyfile. It then proves that missing required
  values fail. It uses pinned helm/kubeconform/caddy images when the tools are not installed. CI runs
  the same steps in the `helm` and `kubeconform` jobs.
- `tools/verify-helm-runtime.sh` runs the built images under the chart's Service names: the indexer
  and zoekt share a network namespace, and the proxy uses the rendered Caddyfile. It then checks every
  ADR-4 route and the security headers.
- `scripts/checks/helm_chart.py` (`make check`) keeps the chart in line with compose: ADR-7 variable
  names, the proxy and Ingress route tables against `deploy/compose/Caddyfile`, and the image list.
