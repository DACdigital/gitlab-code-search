"""GIT-13: checks the running MCP server against the GIT-5 access matrix.

Usage: python3 -I tools/verify_mcp.py <MCP endpoint URL> <fixture users JSON> <stdio command...>
Called by tools/verify-mcp.sh. HTTP calls use each fixture user's own PAT as a bearer token;
the stdio command gets the token in its environment as GITLAB_TOKEN. Tokens are never printed.
Exit 1 on any failure.
"""
import json
import os
import subprocess
import sys
import urllib.error
import urllib.request

MCP, USERS_FILE, STDIO = sys.argv[1], sys.argv[2], sys.argv[3:]
USERS = json.load(open(USERS_FILE))
FIXTURE_NS = ("acme/", "admin-user/")  # ignore other projects (this repo's own tests contain markers)
MARKERS = {
    "acme/public-gamma": "MARKER_PUBLIC_GAMMA",
    "acme/internal-beta": "MARKER_INTERNAL_BETA",
    "acme/private-alpha": "MARKER_PRIVATE_ALPHA",
    "admin-user/private-delta": "MARKER_PRIVATE_DELTA",
}
# test/fixtures/README.md, access matrix. blocked-dave cannot authenticate at all.
CAN_READ = {
    "admin-user": set(MARKERS),
    "dev-alice": {"acme/public-gamma", "acme/internal-beta", "acme/private-alpha"},
    "guest-bob": {"acme/public-gamma", "acme/internal-beta"},
    "outsider-carol": {"acme/public-gamma", "acme/internal-beta"},
}
INIT = {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "verify-mcp", "version": "1"}}
failed = 0


def rpc(token, method, params=None, id_=1):
    """One JSON-RPC request over streamable HTTP. Returns (status, response JSON, headers)."""
    msg = {"jsonrpc": "2.0", "id": id_, "method": method, "params": params or {}}
    headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
               "MCP-Protocol-Version": INIT["protocolVersion"]}
    if token is not None:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(MCP, data=json.dumps(msg).encode(), headers=headers, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.load(r), r.headers
    except urllib.error.HTTPError as e:
        return e.code, {"error": e.read().decode(errors="replace")}, e.headers


def tool(user, name, **args):
    st, body, _ = rpc(USERS[user]["token"], "tools/call", {"name": name, "arguments": args})
    return st, body.get("result", {})


def text(result):
    return "".join(c.get("text", "") for c in result.get("content", [])) + json.dumps(result.get("structuredContent", {}))


def check(desc, ok):
    global failed
    print(("ok   " if ok else "FAIL ") + desc)
    failed += 0 if ok else 1


def fixture_hits(result):
    """Markers found in results of fixture projects, by repo."""
    out = {}
    for r in result.get("structuredContent", {}).get("results", []):
        if not r["repo"].startswith(FIXTURE_NS):
            continue
        blob = json.dumps(r)
        for repo, marker in MARKERS.items():
            if marker in blob:
                out.setdefault(r["repo"], set()).add(marker)
    return out


# Handshake and tool listing.
st, body, _ = rpc(USERS["dev-alice"]["token"], "initialize", INIT)
info = body.get("result", {}).get("serverInfo", {})
check(f"initialize -> {st} server {info.get('name')} {info.get('version')}", st == 200 and info.get("name") == "gitlab-code-search")
st, body, _ = rpc(USERS["dev-alice"]["token"], "tools/list")
tools = {t["name"]: t for t in body.get("result", {}).get("tools", [])}
check(f"tools/list -> {st} {sorted(tools)}", st == 200 and set(tools) == {"search_code", "get_file"})
props = {n: sorted(t["inputSchema"]["properties"]) for n, t in tools.items()}
check(f"input schemas {props}",
      {"query", "regex", "repo", "language", "path", "limit"} <= set(props.get("search_code", []))
      and {"project", "path", "ref"} <= set(props.get("get_file", [])))

# Authentication.
for desc, tok in (("no token", None), ("invalid token", "glpat-invalid-verify-mcp"),
                  ("blocked-dave", USERS["blocked-dave"]["token"])):
    st, body, hdrs = rpc(tok, "tools/list")
    check(f"{desc}: -> {st} WWW-Authenticate {hdrs.get('WWW-Authenticate')!r}", st == 401 and "result" not in body)

# Permission matrix over HTTP.
for user, readable in CAN_READ.items():
    st, res = tool(user, "search_code", query="MARKER_", limit=100)
    hits = fixture_hits(res)
    seen = {m for ms in hits.values() for m in ms}
    want = {MARKERS[r] for r in readable}
    check(f"{user}: search_code MARKER_ -> {st}, markers {sorted(seen)}", st == 200 and not res.get("isError") and seen == want)
    for args in ({"query": "MARKER_PRIVATE_\\w+", "regex": True},
                 {"query": "marker_private", "repo": ["acme/private-alpha", "admin-user/private-delta"]},
                 {"query": "MARKER_PRIVATE_ALPHA_PY", "language": ["python"]}):
        st, res = tool(user, "search_code", limit=100, **args)
        got = set(fixture_hits(res))
        check(f"{user}: {args} -> repos {sorted(got)}", st == 200 and got <= readable)
    for repo in MARKERS:
        st, res = tool(user, "get_file", project=repo, path="README.md")
        if repo in readable:
            check(f"{user}: get_file {repo}/README.md", not res.get("isError") and MARKERS[repo] in text(res))
        else:
            check(f"{user}: get_file {repo}/README.md -> not found, no content",
                  res.get("isError") and "not found" in text(res) and MARKERS[repo] not in text(res))

st, res = tool("dev-alice", "get_file", project="acme/private-alpha", path="README.md", ref="feature/extra")
check("dev-alice: get_file at ref feature/extra", not res.get("isError") and res.get("structuredContent", {}).get("ref") == "feature/extra")
st, res = tool("dev-alice", "search_code", query="a(", regex=True)
check(f"invalid regex -> tool error {text(res)[:60]!r}", res.get("isError") and "invalid regex" in text(res))


def stdio(token, calls):
    """Runs the stdio server with GITLAB_TOKEN=token, sends initialize + calls one at a time
    (stdin stays open until each response arrived, as real clients do) and returns
    (exit code, responses by id, stderr)."""
    env = dict(os.environ, GITLAB_TOKEN=token)
    p = subprocess.Popen(STDIO, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                         text=True, env=env)
    out = {}

    def send(m):
        p.stdin.write(json.dumps(m) + "\n")
        p.stdin.flush()

    def wait(id_):
        for line in p.stdout:
            try:
                m = json.loads(line)
            except ValueError:
                continue
            if "id" in m:
                out[m["id"]] = m
                if m["id"] == id_:
                    return True
        return False  # server exited

    try:
        send({"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": INIT})
        if wait(0):
            send({"jsonrpc": "2.0", "method": "notifications/initialized"})
            for i, c in enumerate(calls, 1):
                send({"jsonrpc": "2.0", "id": i, "method": "tools/call", "params": c})
                if not wait(i):
                    break
        p.stdin.close()
    except BrokenPipeError:
        pass
    rc = p.wait(timeout=60)
    return rc, out, p.stderr.read()


call = {"name": "search_code", "arguments": {"query": "MARKER_PRIVATE_ALPHA", "limit": 100}}
for user, want in (("dev-alice", True), ("outsider-carol", False)):
    rc, out, _ = stdio(USERS[user]["token"], [call])
    res = out.get(1, {}).get("result")
    found = res is not None and "MARKER_PRIVATE_ALPHA" in fixture_hits(res).get("acme/private-alpha", set())
    check(f"stdio {user}: answered={res is not None}, private marker found={found}",
          res is not None and not res.get("isError") and found == want)
rc, out, err = stdio("glpat-invalid-verify-mcp", [call])
check(f"stdio invalid token: exit {rc}, no output", rc == 2 and not out and "rejected" in err)

print()
print("verify-mcp: " + ("OK" if not failed else f"FAILED ({failed})"))
sys.exit(1 if failed else 0)
