#!/usr/bin/env python3
"""Deterministic, re-runnable GitLab fixture seeding for GitLab Code Search (GIT-5).

Needs an admin PAT in $GCS_SECRETS_DIR/gitlab-GIT-5.token (see mint-admin-token.sh).
Test-user passwords and PATs are written to $GCS_SECRETS_DIR/gcs-fixture-users.json (0600), never printed.
Fixture git history uses fixed authors/dates, so SHAs are identical on every run.
"""
import json, os, secrets, subprocess, sys, tempfile, time, urllib.parse
import requests

GITLAB = os.environ.get("GITLAB_URL", "http://gitlab.example.com")
SDIR = os.environ.get("GCS_SECRETS_DIR", os.path.expanduser("~/.secrets"))
TOKEN = open(os.path.join(SDIR, "gitlab-GIT-5.token")).read().strip()
S = requests.Session(); S.headers["PRIVATE-TOKEN"] = TOKEN
DEV, GUEST = 30, 10

USERS = [  # username, admin?, blocked?
    ("admin-user", True, False), ("dev-alice", False, False), ("guest-bob", False, False),
    ("outsider-carol", False, False), ("blocked-dave", False, True)]
GROUPS = [("factory", "public"), ("acme", "public")]
# path, namespace, visibility, marker, members {user: level}
REPOS = [
    ("public-gamma", "acme", "public", "MARKER_PUBLIC_GAMMA", {}),
    ("internal-beta", "acme", "internal", "MARKER_INTERNAL_BETA", {}),
    ("private-alpha", "acme", "private", "MARKER_PRIVATE_ALPHA",
     {"dev-alice": DEV, "guest-bob": GUEST, "blocked-dave": DEV}),
    ("private-delta", "admin-user", "private", "MARKER_PRIVATE_DELTA", {}),
]

def api(method, path, ok=(200, 201, 204), **kw):
    r = S.request(method, f"{GITLAB}/api/v4{path}", **kw)
    if r.status_code not in ok:
        sys.exit(f"{method} {path} -> {r.status_code} {r.text[:300]}")
    return r.json() if r.content else None

def get(path):
    r = S.get(f"{GITLAB}/api/v4{path}")
    return r.json() if r.status_code == 200 else None

def enc(p): return urllib.parse.quote(p, safe="")

def load_creds():
    p = os.path.join(SDIR, "gcs-fixture-users.json")
    return json.load(open(p)) if os.path.exists(p) else {}

def save_creds(c):
    p = os.path.join(SDIR, "gcs-fixture-users.json")
    fd = os.open(p, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f: json.dump(c, f, indent=2)
    os.chmod(p, 0o600)

def ensure_users(creds):
    ids = {}
    for name, admin, blocked in USERS:
        c = creds.setdefault(name, {})
        u = next(iter(api("GET", f"/users?username={name}")), None)
        if not u:
            c["password"] = "Fx-" + secrets.token_urlsafe(18)
            u = api("POST", "/users", json={"username": name, "name": name, "email": f"{name}@fixtures.invalid",
                    "password": c["password"], "skip_confirmation": True, "admin": admin})
        else:
            api("PUT", f"/users/{u['id']}", json={"admin": admin})
        ids[name] = u["id"]
        # Every user (incl. the blocked one) gets a PAT minted while active, so tests can prove that
        # GitLab rejects a blocked user's *own* token, not just anonymous access.
        if token_needs_mint(c, blocked):
            if u["state"] == "blocked": api("POST", f"/users/{u['id']}/unblock")
            exp = time.strftime("%Y-%m-%d", time.gmtime(time.time() + TOKEN_DAYS * 86400))
            t = api("POST", f"/users/{u['id']}/personal_access_tokens", json={
                "name": "gcs-fixture", "scopes": ["read_api", "read_repository"], "expires_at": exp})
            if c.get("token_id"):  # revoke the token being replaced; ignore if already gone
                S.delete(f"{GITLAB}/api/v4/personal_access_tokens/{c['token_id']}")
            c.update(token=t["token"], token_id=t["id"], expires_at=t.get("expires_at") or exp)
            u["state"] = "active"
        if blocked and u["state"] != "blocked": api("POST", f"/users/{u['id']}/block")
        if not blocked and u["state"] == "blocked": api("POST", f"/users/{u['id']}/unblock")
    return ids

TOKEN_DAYS = 6       # <= 7 days (credentials decision)
REMINT_BELOW_DAYS = 2

def days_left(expires_at):
    return (time.mktime(time.strptime(expires_at, "%Y-%m-%d")) - time.time()) / 86400

def token_needs_mint(c, blocked):
    """Re-mint when missing, expiry unknown, < REMINT_BELOW_DAYS left, or (active users) rejected by GitLab.
    Blocked users' tokens can't be probed (GitLab rejects them by design), so expiry is all we check."""
    if not c.get("token") or not c.get("expires_at") or days_left(c["expires_at"]) < REMINT_BELOW_DAYS:
        return True
    return not blocked and not token_valid(c["token"])

def token_valid(tok):
    return requests.get(f"{GITLAB}/api/v4/personal_access_tokens/self", headers={"PRIVATE-TOKEN": tok}).status_code == 200

def ensure_groups():
    for path, vis in GROUPS:
        g = get(f"/groups/{path}")
        if not g: api("POST", "/groups", json={"name": path, "path": path, "visibility": vis})
        elif g["visibility"] != vis: api("PUT", f"/groups/{path}", json={"visibility": vis})

def namespace_id(ns):
    return api("GET", f"/namespaces/{enc(ns)}")["id"]

def ensure_project(path, ns, vis, default_branch="master"):
    full = f"{ns}/{path}"
    p = get(f"/projects/{enc(full)}")
    if not p:
        p = api("POST", "/projects", json={"name": path, "path": path, "namespace_id": namespace_id(ns),
                "visibility": vis, "default_branch": default_branch, "initialize_with_readme": False})
    elif p["visibility"] != vis:
        api("PUT", f"/projects/{p['id']}", json={"visibility": vis})
    return p

def ensure_member(pid, uid, level):
    m = get(f"/projects/{pid}/members/{uid}")
    if not m: api("POST", f"/projects/{pid}/members", json={"user_id": uid, "access_level": level})
    elif m["access_level"] != level: api("PUT", f"/projects/{pid}/members/{uid}", json={"access_level": level})

# ---------- deterministic fixture content ----------
def files_for(name, marker, rev):
    slug = name.replace("-", "_")
    f = {
        "README.md": f"# {name}\n\nFixture repository for GitLab Code Search. Marker: `{marker}`.\n\nRevision {rev}.\n",
        f"go/{slug}.go": f'package main\n\nimport "fmt"\n\n// {marker}_GO\nfunc main() {{\n\tfmt.Println("{marker}")\n}}\n',
        f"python/{slug}.py": f'"""{marker}_PY"""\n\n\ndef greet(name: str) -> str:\n    return f"hello {{name}} from {marker}"\n',
        f"ts/{slug}.ts": f'// {marker}_TS\nexport function greet(name: string): string {{\n  return `hello ${{name}} from {marker}`;\n}}\n',
        f"java/{''.join(w.title() for w in name.split('-'))}.java":
            f'// {marker}_JAVA\npublic class {"".join(w.title() for w in name.split("-"))} {{\n'
            f'    public static void main(String[] a) {{ System.out.println("{marker}"); }}\n}}\n',
        "docs/notes.md": f"## Notes\n\nSearch for {marker}_DOCS to find this paragraph.\n",
    }
    if rev >= 2:
        # binary: PNG header + deterministic bytes containing the marker (must NOT be indexed as text)
        f["assets/logo.bin"] = b"\x89PNG\r\n\x1a\n\x00\x00" + bytes(range(256)) * 8 + f"{marker}_BINARY".encode() + b"\x00" * 64
        # large file (~2 MiB) with a marker near the end; tests size limits of the indexer
        line = f"// filler line for {name} large-file fixture\n"
        f["data/large.txt"] = line * (2 * 1024 * 1024 // len(line)) + f"{marker}_LARGE\n"
    if rev >= 3:
        f[f"python/{slug}_util.py"] = f"# {marker}_UTIL\nVALUE = 42\n"
    return f

def git(cwd, *args, env=None):
    subprocess.run(["git", *args], cwd=cwd, check=True, env=env, capture_output=True)

def commit(cwd, files, msg, n):
    for rel, data in files.items():
        p = os.path.join(cwd, rel); os.makedirs(os.path.dirname(p) or cwd, exist_ok=True)
        with open(p, "wb") as fh: fh.write(data if isinstance(data, bytes) else data.encode())
    date = f"2026-01-0{n}T12:00:00Z"
    env = dict(os.environ, GIT_AUTHOR_NAME="Fixture Bot", GIT_AUTHOR_EMAIL="fixtures@fixtures.invalid",
               GIT_COMMITTER_NAME="Fixture Bot", GIT_COMMITTER_EMAIL="fixtures@fixtures.invalid",
               GIT_AUTHOR_DATE=date, GIT_COMMITTER_DATE=date)
    git(cwd, "add", "-A"); git(cwd, "commit", "-q", "-m", msg, env=env)

def build_history(d, name, marker):
    git(d, "init", "-q", "-b", "master")
    for rev in (1, 2, 3):
        commit(d, files_for(name, marker, rev), f"{name}: revision {rev}", rev)
    git(d, "checkout", "-q", "-b", "feature/extra")
    commit(d, {"feature.md": f"Feature branch only: {marker}_BRANCH\n"}, f"{name}: feature branch", 4)
    git(d, "checkout", "-q", "master")

def push_url(full):
    u = urllib.parse.urlparse(GITLAB)
    return f"{u.scheme}://oauth2:{TOKEN}@{u.netloc}/{full}.git"

def ensure_content(p, name, marker):
    full = p["path_with_namespace"]
    with tempfile.TemporaryDirectory() as d:
        build_history(d, name, marker)
        want = subprocess.run(["git", "rev-parse", "master", "feature/extra"], cwd=d, check=True,
                              capture_output=True, text=True).stdout.split()
        have = [(get(f"/projects/{p['id']}/repository/branches/{b}") or {}).get("commit", {}).get("id")
                for b in ("master", "feature%2Fextra")]
        if have == want:
            return "unchanged"
        if have[0] and have[0] != want[0]:
            sys.exit(f"{full}: master diverges from deterministic fixture; delete the project and re-run")
        git(d, "push", "-q", push_url(full), "master", "feature/extra")
        return "pushed"

def ensure_product_repo():
    p = get(f"/projects/{enc('factory/gitlab-code-search')}")
    if not p:
        p = ensure_project("gitlab-code-search", "factory", "public")
    pid = p["id"]
    if not get(f"/projects/{pid}/repository/branches/master"):
        api("POST", f"/projects/{pid}/repository/commits", json={"branch": "master", "commit_message": "Initial commit",
            "actions": [{"action": "create", "file_path": "README.md", "content": "# GitLab Code Search\n"}]})
    if not get(f"/projects/{pid}/repository/branches/develop"):
        api("POST", f"/projects/{pid}/repository/branches", params={"branch": "develop", "ref": "master"})
    pb = get(f"/projects/{pid}/protected_branches/master")
    if pb and (pb["push_access_levels"][0]["access_level"] != 0 or pb.get("allow_force_push")):
        api("DELETE", f"/projects/{pid}/protected_branches/master"); pb = None
    if not pb:
        api("POST", f"/projects/{pid}/protected_branches",
            json={"name": "master", "push_access_level": 0, "merge_access_level": 40, "allow_force_push": False})

def main():
    os.umask(0o077)
    creds = load_creds()
    ids = ensure_users(creds)
    save_creds(creds)
    ensure_groups()
    for path, ns, vis, marker, members in REPOS:
        p = ensure_project(path, ns, vis)
        for user, level in members.items():
            ensure_member(p["id"], ids[user], level)
        print(f"{ns}/{path:<14} {vis:<8} {marker:<22} {ensure_content(p, path, marker)}")
    ensure_product_repo()
    print("factory/gitlab-code-search master(protected, no push)+develop ok")
    print(f"credentials -> {os.path.join(SDIR, 'gcs-fixture-users.json')} (0600)")

if __name__ == "__main__":
    main()
