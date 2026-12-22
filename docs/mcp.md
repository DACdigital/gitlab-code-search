# MCP server (GIT-13)

Owner: GIT-13. The MCP server (`mcp/`) lets AI assistants search code with the user's own GitLab
permissions. It is part of every release: the proxy routes `/mcp` to the `mcp` service
(ADR-4 in [architecture.md](architecture.md)). Permission model: ADR-5. The tools call the same
`internal/authz` and `internal/search` code as `/app/api/search` and `/app/api/file`, so MCP has
no permission logic of its own.

- **Endpoint:** `${PUBLIC_URL}/mcp`, MCP streamable HTTP transport (POST, JSON responses,
  stateless: no `Mcp-Session-Id`, `GET`/`DELETE` answer `405`).
- **Authentication:** every request carries `Authorization: Bearer <GitLab token>`. A personal
  access token or an OAuth access token works. Scope `read_api` is enough. There is no anonymous
  access.
  - No token, an invalid, expired or revoked token, or a blocked user → `401` with
    `WWW-Authenticate: Bearer error="invalid_token"` (no token: plain `Bearer`).
  - GitLab unreachable → `503`. The server fails closed.
- **stdio mode:** `MCP_TRANSPORT=stdio` with the user's token in `GITLAB_TOKEN`. The binary must
  reach GitLab and Zoekt (`GITLAB_INTERNAL_URL`, `ZOEKT_URL`), so this mode is for running next
  to the stack. Remote users take HTTP. A token GitLab rejects stops the process at startup
  (exit 2). In HTTP mode `GITLAB_TOKEN` must not be set: the server refuses to start rather than
  act as one user for every caller.

## Tools

Both tools are read-only (`readOnlyHint: true`). They return text content for the model plus
`structuredContent` with an output schema. Errors are tool results with `isError: true` and a
message. One token may run at most 4 `search_code` calls at a time (more: `too many concurrent
searches`); a reply too large to read (over 32 MiB) asks to narrow the query. Request bodies are
limited to 1 MiB (`413`).

### `search_code`

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `query` | string, **required** | — | Literal text, or an RE2 regex when `regex` is true. Max 1000 bytes. |
| `regex` | boolean | `false` | `query` and `path` are RE2 regexes |
| `case_sensitive` | boolean | `false` | Match case exactly |
| `repo` | string[] | all readable | Project paths (`group/project`), exact, case-insensitive, OR-combined, max 20 |
| `language` | string[] | all | Language names or aliases (`Go`, `python`), OR-combined, max 20 |
| `path` | string[] | all | Path substring (regex with `regex`), OR-combined, max 20 |
| `limit` | integer | 20 | Files per page, 1–100 |
| `page` | integer | 1 | Page; `page * limit` ≤ `SEARCH_MAX_MATCHES` |

The structured result is the `SearchResponse` of [openapi.yaml](openapi.yaml): `page`,
`per_page`, `has_more`, `stats` and `results[]` (repo, project_id, path, branch, commit, url,
match_count, and up to 20 `matches` with line, snippet and url). Limits and validation messages
are the API's (`invalid request: …`).

### `get_file`

| Argument | Type | Default | Meaning |
|---|---|---|---|
| `project` | string, **required** | — | Numeric project ID or `group/project` |
| `path` | string, **required** | — | File path relative to the repository root |
| `ref` | string | default branch | Branch, tag or commit SHA |

The structured result is the `File` of [openapi.yaml](openapi.yaml). Content is limited to 1 MiB
(`truncated`). Binary files have `binary: true` and no content. A missing project, ref or file
and a project the user may not read give the same error: `not found: …`.

## Client configuration

Replace `https://search.example.com` with your `PUBLIC_URL`. On this VM's dev stack that is
`http://<HTTP_BIND>:<HTTP_PORT>`, for example `http://192.0.2.10:8080`. Create the token
in GitLab under **User settings → Access tokens** with scope `read_api`. Keep it in an
environment variable or the client's secret prompt, never in a committed file.

**Claude Code**
```sh
claude mcp add --transport http gitlab-code-search https://search.example.com/mcp \
  --header "Authorization: Bearer $GITLAB_TOKEN"
```

**VS Code** (`.vscode/mcp.json`; VS Code prompts for the token once and stores it securely)
```json
{
  "inputs": [
    {"type": "promptString", "id": "gitlab-token", "description": "GitLab token (read_api)", "password": true}
  ],
  "servers": {
    "gitlab-code-search": {
      "type": "http",
      "url": "https://search.example.com/mcp",
      "headers": {"Authorization": "Bearer ${input:gitlab-token}"}
    }
  }
}
```

**Cursor** (`~/.cursor/mcp.json`)
```json
{
  "mcpServers": {
    "gitlab-code-search": {
      "url": "https://search.example.com/mcp",
      "headers": {"Authorization": "Bearer ${env:GITLAB_TOKEN}"}
    }
  }
}
```

**OpenAI Codex CLI** (`~/.codex/config.toml`)
```toml
[mcp_servers.gitlab-code-search]
url = "https://search.example.com/mcp"
bearer_token_env_var = "GITLAB_TOKEN"
```

**Claude Desktop and other stdio-only clients** bridge to HTTP with `mcp-remote`
(`claude_desktop_config.json`):
```json
{
  "mcpServers": {
    "gitlab-code-search": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://search.example.com/mcp",
               "--header", "Authorization:Bearer ${GITLAB_TOKEN}"],
      "env": {"GITLAB_TOKEN": "<your token>"}
    }
  }
}
```

**stdio next to the stack** (for example a local agent on the server host)
```sh
docker compose -f deploy/compose/docker-compose.yml run --rm -T \
  -e MCP_TRANSPORT=stdio -e GITLAB_TOKEN mcp
```

**Plain HTTP** (smoke test)
```sh
curl -s https://search.example.com/mcp -H "Authorization: Bearer $GITLAB_TOKEN" \
  -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_code","arguments":{"query":"TODO","limit":5}}}'
```

## Checks

- `go test ./mcp`: tool listing and schemas, the fixture access matrix (dev-alice finds
  `MARKER_PRIVATE_ALPHA`, outsider-carol and guest-bob never do), `get_file` not-found
  equivalence, `401` for missing, invalid and blocked-user tokens, `503` when GitLab is down,
  and stdio mode. These run against the fake GitLab (`internal/gitlab/gitlabtest`) and a real
  Zoekt index (`internal/search/searchtest`).
- `tools/verify-mcp.sh`: the same matrix end to end against the local GitLab. It covers
  indexer → Zoekt → `mcp` over HTTP and stdio, with each fixture user's own PAT.
