# Configuration reference
Back to the [README](../README.md).

## Environment variables

| Variable | Helm value | Default | | Used by | What to set |
|---|---|---|---|---|---|
| `PUBLIC_URL` | `publicUrl` | `http://localhost:8080` | R | api | Base URL. |
| `GITLAB_URL` | `gitlab.host` | — | R | api | GitLab. |
| `APP_SECRET` | `secrets.appSecret` | — | S | api | Secret. |
| `INDEX_DIR` | — | `/data/index` | *internal* | indexer | Index dir. |

## Helm values

| Value | Default | Meaning |
|---|---|---|
| `nameOverride` | `""` | Name. |
| `secrets.keys.*` | names | Keys. |
| `<component>.replicas` | `1` | Replicas. |
| `<component>.resources` | — | Resources. |
