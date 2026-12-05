#!/usr/bin/env python3
"""Watchdog drift check (GIT-22 follow-up).

The GitLab watchdog runs from the installed copy `~/.local/bin/gitlab-watchdog.sh`, not from
the repo. It must equal `tools/gitlab-watchdog.sh` as merged on `origin/develop`
(falls back to the working tree when that ref is not available, e.g. in fixtures).
Skips cleanly where the watchdog is not installed (CI, other hosts).
Fix a drift with: install -m 755 tools/gitlab-watchdog.sh ~/.local/bin/  (from an up-to-date develop)
"""
import os
import subprocess

from checklib import Report, parse_args

REL = "tools/gitlab-watchdog.sh"


def reference(root):
    try:
        top = subprocess.run(["git", "-C", root, "rev-parse", "--show-toplevel"],
                             capture_output=True, check=True, text=True).stdout.strip()
        if os.path.realpath(top) != os.path.realpath(root):
            raise FileNotFoundError  # root is a fixture inside the repo, not a checkout
        return subprocess.run(["git", "-C", root, "show", f"origin/develop:{REL}"],
                              capture_output=True, check=True).stdout, f"origin/develop:{REL}"
    except (subprocess.CalledProcessError, FileNotFoundError):
        path = os.path.join(root, REL)
        if os.path.isfile(path):
            with open(path, "rb") as fh:
                return fh.read(), REL
    return None, REL


def main():
    def extra(p):
        p.add_argument("--installed", default=os.path.expanduser("~/.local/bin/gitlab-watchdog.sh"),
                       help="installed copy (relative paths are resolved against --root)")
    args = parse_args(__doc__, extra)
    r = Report("watchdog")
    installed = os.path.join(args.root, args.installed)
    if not os.path.isfile(installed):
        r.skip(f"watchdog not installed on this host ({args.installed})")
    ref, name = reference(args.root)
    if ref is None:
        r.skip(f"{REL} not in this tree")
    with open(installed, "rb") as fh:
        if fh.read() != ref:
            r.fail(installed, f"differs from {name}; reinstall: install -m 755 {REL} ~/.local/bin/")
    r.finish(f"installed watchdog matches {name}")


if __name__ == "__main__":
    main()
