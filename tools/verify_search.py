"""GIT-12: checks the running search API against the GIT-5 access matrix.

Usage: python3 -I tools/verify_search.py <api base URL> <fixture users JSON> <GITLAB_URL>
Called by tools/verify-search.sh. Every request uses the fixture user's own PAT as a bearer
token; tokens are never printed. Exit 1 on any failure.
"""
import json
import sys
import urllib.error
import urllib.parse
import urllib.request

API, USERS_FILE, GITLAB_URL = sys.argv[1], sys.argv[2], sys.argv[3].rstrip("/")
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
failed = 0


def call(user, endpoint, **params):
    q = urllib.parse.urlencode(params, doseq=True)
    req = urllib.request.Request(f"{API}{endpoint}?{q}", headers={"Authorization": "Bearer " + USERS[user]["token"]})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.load(r)
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


def check(desc, ok):
    global failed
    print(("ok   " if ok else "FAIL ") + desc)
    failed += 0 if ok else 1


def fixture_hits(body):
    """Markers found in results of fixture projects, by repo."""
    out = {}
    for r in body.get("results", []):
        if not r["repo"].startswith(FIXTURE_NS):
            continue
        text = json.dumps(r)
        for repo, marker in MARKERS.items():
            if marker in text:
                out.setdefault(r["repo"], set()).add(marker)
    return out


for user, readable in CAN_READ.items():
    st, body = call(user, "/app/api/search", q="MARKER_", per_page=100)
    hits = fixture_hits(body)
    seen = {m for ms in hits.values() for m in ms}
    want = {MARKERS[r] for r in readable}
    check(f"{user}: q=MARKER_ -> {st}, markers {sorted(seen)}", st == 200 and seen == want)
    leaked = {repo for repo in hits if repo not in readable}
    check(f"{user}: no results from unreadable fixture repos", not leaked)

    for params in (
        {"q": "MARKER_PRIVATE_\\w+", "regex": "true"},
        {"q": "marker_private", "repo": ["acme/private-alpha", "admin-user/private-delta"]},
        {"q": "MARKER_PRIVATE_ALPHA_PY", "lang": "python"},
    ):
        st, body = call(user, "/app/api/search", per_page=100, **params)
        got = {r["repo"] for r in body.get("results", []) if r["repo"].startswith(FIXTURE_NS)}
        exp = {r for r in got if r in readable}
        check(f"{user}: {params} -> {st}, repos {sorted(got)}", st == 200 and got == exp)

    for repo in MARKERS:
        st, body = call(user, "/app/api/file", project=repo, path="README.md")
        if repo in readable:
            check(f"{user}: file {repo}/README.md -> {st}", st == 200 and MARKERS[repo] in body.get("content", ""))
        else:
            check(f"{user}: file {repo}/README.md -> {st} (want 404, no content)",
                  st == 404 and MARKERS[repo] not in json.dumps(body))

# Result shape, links and filters (dev-alice).
st, body = call("dev-alice", "/app/api/search", q="MARKER_PRIVATE_ALPHA_GO", repo="acme/private-alpha")
r = (body.get("results") or [{}])[0]
m = (r.get("matches") or [{}])[0]
check(f"result fields: {r.get('repo')} {r.get('path')} {r.get('branch')} {str(r.get('commit'))[:8]} line {m.get('line')}",
      st == 200 and r.get("branch") == "master" and str(r.get("commit")).startswith("50539cab")
      and r.get("url", "").startswith(f"{GITLAB_URL}/acme/private-alpha/-/blob/50539cab")
      and m.get("url") == f"{r.get('url')}#L{m.get('line')}"
      and m["snippet"][m["ranges"][0]["start"]:m["ranges"][0]["end"]] == "MARKER_PRIVATE_ALPHA_GO")
st, body = call("dev-alice", "/app/api/search", q="MARKER_PRIVATE_ALPHA_BRANCH")
check("feature-branch-only marker not searchable (default branch only)", st == 200 and not fixture_hits(body))
st, body = call("dev-alice", "/app/api/search", q="MARKER_PRIVATE_ALPHA_BINARY")
check("binary-only marker not searchable", st == 200 and not fixture_hits(body))
st, body = call("dev-alice", "/app/api/search", q="MARKER_PRIVATE_ALPHA", repo="acme/private-alpha", path="docs/")
check(f"path filter -> {sorted({x['path'] for x in body.get('results', [])})}",
      st == 200 and body["results"] and all(x["path"].startswith("docs/") for x in body["results"]))
st, body = call("dev-alice", "/app/api/search", q="a(", regex="true")
check(f"invalid regex -> {st} {body.get('error')!r}", st == 400 and "invalid regex" in body.get("error", ""))
st, body = call("dev-alice", "/app/api/file", project="acme/private-alpha", path="README.md", ref="feature/extra")
check(f"file at ref feature/extra -> {st}", st == 200 and body.get("ref") == "feature/extra")
st, body = call("dev-alice", "/app/api/file", project="acme/private-alpha", path="assets/logo.bin")
check(f"binary file -> {st} binary={body.get('binary')}", st == 200 and body.get("binary") is True and body.get("content") == "")
st, body = call("guest-bob", "/app/api/file", project="acme/private-alpha", path="README.md", ref="feature/extra")
check(f"guest-bob: private file at another ref -> {st}", st == 404)
st, body = call("blocked-dave", "/app/api/search", q="MARKER_")
check(f"blocked-dave: -> {st} (unauthenticated)", st == 401)

print()
print("verify-search: " + ("OK" if not failed else f"FAILED ({failed})"))
sys.exit(1 if failed else 0)
