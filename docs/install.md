# Installation on any GitLab CE

Owner: GIT-19. This guide installs GitLab Code Search next to an existing GitLab CE (or EE)
instance. It needs no GitLab plugin and no change to GitLab itself: only an OAuth application, one
admin token and a system hook. Variable names and defaults: [configuration.md](configuration.md).

Contents:
1. [Requirements](#1-requirements)
2. [Choose the URLs](#2-choose-the-urls)
3. [Prepare GitLab](#3-prepare-gitlab): OAuth application, service token, hook secret, network settings
4. [Install with Docker Compose](#4-install-with-docker-compose)
5. [Install with Helm](#5-install-with-helm)
6. [Register the system hook](#6-register-the-system-hook)
7. [Verify the installation](#7-verify-the-installation)

## 1. Requirements

| | Requirement |
|---|---|
| GitLab | CE or EE, a version with `/api/v4` and OAuth 2 + PKCE (any supported release). Tested on 19.6. You need an **instance administrator** for the OAuth application, the service token and the system hook. |
| Docker Compose install | Docker Engine with the compose plugin (v2), Git, GNU make. Node 24 only for `make e2e`. Go is not needed (it runs in a container). |
| Helm install | Kubernetes 1.27+ with an Ingress controller, Helm 3, a registry the cluster can pull from, and a ReadWriteOnce storage class. |
| Resources | Starting point for up to a few thousand projects: 2 vCPU, 4 GiB RAM. Disk for the index: about 3× the size of the indexed source text (default branches only, no history). |
| Network | Users' browsers reach the product **and** GitLab. The product reaches GitLab's HTTP(S) port (API and `git` over HTTP). GitLab reaches the product's `/hooks/gitlab`. |

## 2. Choose the URLs

Decide these three values first. Every later step uses them.

| Value | Example | Rule |
|---|---|---|
| `PUBLIC_URL` | `https://search.example.com` | The address users type for the product. No trailing slash. |
| `GITLAB_URL` | `https://gitlab.example.com` | **Exactly GitLab's `external_url`** (same scheme and host). With another host (for example the IP), sign-in silently ends on the GitLab dashboard. |
| `GITLAB_INTERNAL_URL` | `http://gitlab.internal:80` | Only if the containers reach GitLab under another address than browsers do (internal DNS, split horizon, no hairpin NAT). Empty = `GITLAB_URL`. |

Derived from them:
- **OAuth redirect URI:** `PUBLIC_URL/app/api/auth/callback`
- **Hook URL:** `PUBLIC_URL/hooks/gitlab`
- **MCP endpoint:** `PUBLIC_URL/mcp`

## 3. Prepare GitLab

You end up with five values: `OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET`, `GITLAB_INDEXER_TOKEN`,
`GITLAB_HOOK_SECRET` and `SESSION_SECRET`. Store them in a secret manager or a mode-`0600` file
outside any git repository (`umask 077; mkdir -p ~/.secrets`). Never commit them.

### 3.1 OAuth application (user sign-in)

Users sign in with their GitLab account (OAuth 2 authorization code flow with PKCE, [auth.md](auth.md)).

**In the UI:** *Admin area → Applications → Add new application*:

| Field | Value |
|---|---|
| Name | `GitLab Code Search` (users see it on the consent screen) |
| Redirect URI | `PUBLIC_URL/app/api/auth/callback`, for example `https://search.example.com/app/api/auth/callback`. One per line if the product has several `PUBLIC_URL`s. It must match exactly. |
| Trusted | Optional. Checked = users skip the consent screen. |
| Confidential | **Checked.** |
| Scopes | `openid`, `profile`, `read_api` (the default `OAUTH_SCOPES`). Every scope in `OAUTH_SCOPES` must be enabled here. |

Save, then copy the **Application ID** (`OAUTH_CLIENT_ID`) and the **Secret**
(`OAUTH_CLIENT_SECRET`). GitLab shows the secret only once; *Renew secret* creates a new one.

**With the API** (same result; needs an admin token with the `api` scope, see 3.4):
```sh
curl -sS --fail-with-body -X POST "$GITLAB_URL/api/v4/applications" \
  -H "PRIVATE-TOKEN: $(cat ~/.secrets/gitlab-admin.token)" \
  --data-urlencode "name=GitLab Code Search" \
  --data-urlencode "redirect_uri=$PUBLIC_URL/app/api/auth/callback" \
  --data-urlencode "scopes=openid profile read_api" \
  --data-urlencode "confidential=true" > ~/.secrets/gcs-oauth-app.json
# the JSON holds application_id (OAUTH_CLIENT_ID) and secret (OAUTH_CLIENT_SECRET)
```

A user-owned or group-owned application (*User settings → Applications*) works too, but an instance
application does not depend on one person's account.

### 3.2 Service token for the indexer (`GITLAB_INDEXER_TOKEN`)

The indexer lists **every** project and clones its default branch, so it needs a token of an
**administrator** with the scopes `read_api` and `read_repository`. Nothing else: no `api`, no
`write_repository`, no `sudo`. It is the only privileged credential of the product, and only the
indexer container receives it.

1. Recommended: create a dedicated user, for example `code-search-bot` (*Admin area → Users → New user*),
   and give it *Access level: Administrator*. Then nobody's personal account carries the token, and
   leaving staff do not break indexing.
2. Sign in as that user (or impersonate it), then *User settings → Access tokens → Add new token*:
   name `gitlab-code-search-indexer`, scopes `read_api` and `read_repository`, and an expiry date
   your policy allows. Put a calendar reminder on the expiry date ([rotation](operations.md#rotate-credentials)).
3. Copy the token into `GITLAB_INDEXER_TOKEN`.

Without admin rights the indexer still runs, but it indexes only the projects that token can read
(`/status` shows `"admin_token": false`). Search results stay correct for every user, because
permissions are always checked per user ([security model](operations.md#security-model)), but
other projects are missing.

### 3.3 Session secret and hook secret

```sh
openssl rand -base64 32   # SESSION_SECRET: encrypts the stored GitLab tokens of signed-in users
openssl rand -base64 32   # GITLAB_HOOK_SECRET: the system hook's secret token
```

### 3.4 Admin token for hook registration (temporary)

`register-hook` (step 6) and the API variant of 3.1 need a token of an administrator with the
`api` scope. Create it with a short expiry (1 day) under *User settings → Access tokens* and revoke
it when the installation is done. It is read from stdin and never stored by the product. If you
create the hook in the UI (6.2), you do not need this token.

### 3.5 Network settings in GitLab

GitLab blocks hooks to private addresses by default. If `PUBLIC_URL` resolves to a private or
local address (the same host, a LAN, a VPN or tailnet), then go to *Admin area → Settings → Network →
Outbound requests*, check **Allow requests to the local network from system hooks** and save. If
you use per-project webhooks (6.3), check **Allow requests to the local network from webhooks and
integrations** too. You can add the product's host to the allowlist instead.

## 4. Install with Docker Compose

Run on a host with Docker. The proxy is the only published port.

```sh
git clone https://github.com/DACdigital/gitlab-code-search.git && cd gitlab-code-search
git checkout v0.3.0                      # a release tag: https://github.com/DACdigital/gitlab-code-search/releases
umask 077; mkdir -p ~/.secrets
cp .env.example ~/.secrets/gcs.env       # keep the real env file outside the repo
```

Edit `~/.secrets/gcs.env`. The minimum:

```sh
PUBLIC_URL=https://search.example.com
GITLAB_URL=https://gitlab.example.com     # GitLab's external_url
GITLAB_INTERNAL_URL=                      # only if containers reach GitLab elsewhere
HTTP_BIND=0.0.0.0                         # the address GitLab's hooks and your TLS proxy reach
HTTP_PORT=8080
OAUTH_CLIENT_ID=...                       # 3.1
OAUTH_CLIENT_SECRET=...                   # 3.1
SESSION_SECRET=...                        # 3.3
GITLAB_INDEXER_TOKEN=...                  # 3.2
GITLAB_HOOK_SECRET=...                    # 3.3
COOKIE_SECURE=true                        # when PUBLIC_URL is https
IMAGE_REGISTRY=ghcr.io/dacdigital/gitlab-code-search   # prebuilt release images
IMAGE_TAG=0.3.0                           # the release you checked out
```

Every other variable has a working default: [configuration.md](configuration.md).

Pull the release images and start the stack:

```sh
docker compose --env-file ~/.secrets/gcs.env -f deploy/compose/docker-compose.yml pull
docker compose --env-file ~/.secrets/gcs.env -f deploy/compose/docker-compose.yml up -d --no-build --wait
```

`--wait` returns when every healthcheck is green. To build the images yourself instead, leave
`IMAGE_REGISTRY` and `IMAGE_TAG` at their `.env.example` values and run
`make images ENV_FILE=~/.secrets/gcs.env` (about 5 min the first time), then
`make up ENV_FILE=~/.secrets/gcs.env` ([deploy.md](deploy.md)).

**TLS.** The stack serves plain HTTP on `HTTP_BIND:HTTP_PORT`. For `https://` put your TLS
terminator (nginx, Traefik, a load balancer) in front of it, pass the `Host` header through, and
set `COOKIE_SECURE=true`. Do not buffer responses on `/mcp` (MCP may stream).

**Running two stacks on one host** (for example a staging copy): give the second one its own
compose project name and port, `docker compose -p gcs-staging --env-file <env> -f deploy/compose/docker-compose.yml up -d --wait`
with another `HTTP_PORT`, and add its redirect URI to the OAuth application.

The first full resync starts immediately. Follow it in `make logs` or step 7.

## 5. Install with Helm

The chart in [deploy/helm/gitlab-code-search](../deploy/helm/gitlab-code-search/README.md) deploys
the same images with the same routing. Each release publishes it as an OCI chart,
`oci://ghcr.io/dacdigital/charts/gitlab-code-search`, whose defaults pull the release images from
`ghcr.io/dacdigital/gitlab-code-search`.

1. (Optional) To run your own builds instead: `IMAGE_REGISTRY=registry.example.com/gcs IMAGE_TAG=1.0.0 make images`,
   then `docker compose --env-file .env.example -f deploy/compose/docker-compose.yml push` with the same two
   variables set, and add `--set image.registry=registry.example.com/gcs --set image.tag=1.0.0` below.
2. Create the Secret (values from step 3):
   ```sh
   kubectl create namespace gcs
   kubectl -n gcs create secret generic gcs-credentials \
     --from-file=OAUTH_CLIENT_ID=oauth-client-id.txt --from-file=OAUTH_CLIENT_SECRET=oauth-client-secret.txt \
     --from-file=SESSION_SECRET=session-secret.txt \
     --from-file=GITLAB_INDEXER_TOKEN=indexer-token.txt --from-file=GITLAB_HOOK_SECRET=hook-secret.txt
   ```
   (`--from-file` keeps the values out of your shell history; write the files with `printf %s`, no newline.)
3. Install:
   ```sh
   helm install gcs oci://ghcr.io/dacdigital/charts/gitlab-code-search --version 0.3.0 -n gcs \
     --set publicUrl=https://search.example.com --set gitlab.url=https://gitlab.example.com \
     --set secrets.existingSecret=gcs-credentials \
     --set ingress.host=search.example.com --set api.cookieSecure=true \
     --set 'ingress.tls[0].secretName=gcs-tls' --set 'ingress.tls[0].hosts[0]=search.example.com'
   kubectl -n gcs get pods -w
   ```
   The post-install notes print the redirect URI and hook URL. All values: [configuration.md](configuration.md#helm-values).
   Set `gitlab.internalUrl` when pods reach GitLab under another address.

## 6. Register the system hook

Hooks keep the index current within seconds (pushes, new, renamed, moved, archived and deleted
projects, visibility changes). Without them changes still appear after the next full resync
(`INDEXER_RESYNC_INTERVAL`, default 1 h).

### 6.1 With `register-hook` (recommended)

From the compose install directory, with the admin token from 3.4:

```sh
docker compose --env-file ~/.secrets/gcs.env -f deploy/compose/docker-compose.yml run --rm -T indexer \
  register-hook < ~/.secrets/gitlab-admin.token
# system hook 3 -> https://search.example.com/hooks/gitlab (push=true tag_push=true repository_update=true ssl_verify=true)
```

It reads `GITLAB_HOOK_SECRET`, `PUBLIC_URL` and the GitLab URL from the env file. Running it again
updates the same hook, which is how you rotate the secret. Flags: `-gitlab URL`, `-url URL`
(default `PUBLIC_URL/hooks/gitlab`), `-project group/name` (per-project webhook, 6.3), `-delete`.
On Kubernetes: `kubectl -n gcs exec -i deploy/gcs-gitlab-code-search-search -c indexer -- service register-hook < ~/.secrets/gitlab-admin.token`.

### 6.2 In the UI

*Admin area → System hooks → Add new webhook*:

| Field | Value |
|---|---|
| URL | `PUBLIC_URL/hooks/gitlab` |
| Secret token | the value of `GITLAB_HOOK_SECRET` |
| Trigger | **Push events**, **Tag push events**, **Repository update events**. Leave *Merge request events* off. Project create, destroy, rename, transfer and update events are always sent to system hooks. |
| Enable SSL verification | on for `https://` with a valid certificate |

Use *Test → Push events*: the hook log must show `202`.

### 6.3 Without instance admin: project webhooks

A Maintainer can add a **push webhook** per project (*Project → Settings → Webhooks*, same URL and
secret, trigger *Push events*), or with `register-hook -project group/name`. Project webhooks see
only pushes, so renames, deletions and visibility changes wait for the full resync.

## 7. Verify the installation

1. **Stack:** `make ps ENV_FILE=~/.secrets/gcs.env`: every service `healthy`.
2. **Indexer:** the first resync has finished and indexed projects:
   ```sh
   docker compose --env-file ~/.secrets/gcs.env -f deploy/compose/docker-compose.yml exec indexer \
     wget -qO- http://127.0.0.1:8081/status
   # {"running":false,"last":{"trigger":"startup",...,"projects":6,"indexed":6,"failed":0,...},
   #  "resync_enabled":true,"admin_token":true,...}
   ```
   `resync_enabled: false` = no `GITLAB_INDEXER_TOKEN`; `admin_token: false` = not an admin token;
   `failed > 0` = see [troubleshooting](operations.md#troubleshooting).
3. **Sign-in:** open `PUBLIC_URL`, click *Sign in with GitLab*, approve the consent screen: you land
   on `/app/` with your avatar. Search for a string you know is in a private project you can read.
4. **Permissions:** sign in as a user without access to that project: it must not appear.
5. **Hook:** push a commit to a default branch; the change is searchable within seconds and
   `/status` counts it under `hook_events` (`push/sync`). The system hook log in GitLab shows `202`.
6. **MCP:** [mcp.md](mcp.md#client-configuration), or the `curl` smoke test there.

On a host with the project's test fixtures (`test/fixtures/README.md`) the whole chain is tested by
`make e2e ENV_FILE=~/.secrets/gcs.env` ([development](../README.md#development-and-testing)).
