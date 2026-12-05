#!/usr/bin/env python3
"""Measure "can read code?" per user x repo with real credentials and compare with EXPECTED.

Two probes per cell: REST raw file (README.md on master) and `git ls-remote` over HTTP.
The matrix counts as readable only if both succeed. Exit code 1 on any mismatch.
"""
import json, os, subprocess, sys, time, urllib.parse
import requests

GITLAB = os.environ.get("GITLAB_URL", "http://gitlab.example.com")
SDIR = os.environ.get("GCS_SECRETS_DIR", os.path.expanduser("~/.secrets"))
CREDS = json.load(open(os.path.join(SDIR, "gcs-fixture-users.json")))
REPOS = ["acme/public-gamma", "acme/internal-beta", "acme/private-alpha", "admin-user/private-delta"]
EXPECTED = {  # source of truth for permission tests (GIT-5)
    "anonymous":      [True,  False, False, False],
    "admin-user":     [True,  True,  True,  True],
    "dev-alice":      [True,  True,  True,  False],
    "guest-bob":      [True,  True,  False, False],
    "outsider-carol": [True,  True,  False, False],
    "blocked-dave":   [False, False, False, False],
}

def rest(user, repo):
    h = {}
    if user != "anonymous":
        h["PRIVATE-TOKEN"] = CREDS[user]["token"]
    r = requests.get(f"{GITLAB}/api/v4/projects/{urllib.parse.quote(repo, safe='')}/repository/files/README.md/raw",
                     params={"ref": "master"}, headers=h)
    return r.status_code == 200 and "MARKER_" in r.text

def git(user, repo):
    u = urllib.parse.urlparse(GITLAB)
    if user == "anonymous":
        auth = ""
    else:
        secret = CREDS[user]["token"]
        auth = f"{urllib.parse.quote(user)}:{urllib.parse.quote(secret, safe='')}@"
    env = dict(os.environ, GIT_TERMINAL_PROMPT="0", GIT_ASKPASS="/bin/true")
    r = subprocess.run(["git", "-c", "credential.helper=", "ls-remote", "--heads", f"{u.scheme}://{auth}{u.netloc}/{repo}.git"],
                       env=env, capture_output=True, text=True)
    return r.returncode == 0 and "refs/heads/master" in r.stdout

def check_expiry():
    """An expired PAT also yields "no" everywhere; fail instead of letting it pass for a blocked user."""
    today = time.strftime("%Y-%m-%d", time.gmtime())
    stale = [u for u in EXPECTED if u != "anonymous"
             and (not CREDS.get(u, {}).get("expires_at") or CREDS[u]["expires_at"] <= today)]
    if stale:
        sys.exit(f"FAIL: PAT missing/expired for {', '.join(stale)}; re-run seed.py (it re-mints them)")

def main():
    check_expiry()
    bad = 0
    print("| user | " + " | ".join(REPOS) + " |\n|---|" + "---|" * len(REPOS))
    for user, exp in EXPECTED.items():
        cells = []
        for repo, e in zip(REPOS, exp):
            a, b = rest(user, repo), git(user, repo)
            got = a and b
            mark = ("yes" if got else "no") + ("" if a == b else f" (rest={a},git={b})")
            if got != e: mark += " **MISMATCH**"; bad += 1
            cells.append(mark)
        print(f"| {user} | " + " | ".join(cells) + " |")
    print(f"\n{'OK' if not bad else f'{bad} mismatches'}")
    sys.exit(1 if bad else 0)

if __name__ == "__main__":
    main()
