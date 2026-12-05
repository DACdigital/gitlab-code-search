"""Shared helpers for the harness checks (GIT-24). Python 3.9+, stdlib only.

Every check:
- takes `--root DIR` (default: the repo root), so fixtures can be checked like the real repo;
- prints `FAIL <file>:<line>: <message>` for each problem and exits 1;
- prints `SKIP: <reason>` and exits 0 when there is nothing to check yet;
- prints `OK: <summary>` and exits 0 otherwise.
"""
import argparse
import os
import sys

# Never scanned by any content check. The fixtures are known-bad on purpose.
EXCLUDE_DIRS = {".git", "node_modules", "dist", "build", "vendor", ".venv", "venv",
                "__pycache__", ".cache", "coverage", "target"}
EXCLUDE_PATHS = {"scripts/checks/fixtures"}
# Test-runner metadata inside fixture cases, never part of the checked tree.
FIXTURE_META = {"EXPECT", "ARGS"}
BINARY_EXT = {".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".woff", ".woff2", ".ttf",
              ".otf", ".pdf", ".zip", ".gz", ".tgz", ".jar", ".bin", ".so", ".pyc"}


def parse_args(description, extra=None):
    p = argparse.ArgumentParser(description=description)
    default_root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
    p.add_argument("--root", default=default_root, help="directory to check (default: repo root)")
    if extra:
        extra(p)
    a = p.parse_args()
    a.root = os.path.abspath(a.root)
    return a


def walk(root, exts=None, under=None):
    """Yield (relpath, abspath) of text files below root (or below root/<under>)."""
    start = os.path.join(root, under) if under else root
    if not os.path.isdir(start):
        return
    for d, dirs, files in os.walk(start):
        rel_d = os.path.relpath(d, root).replace(os.sep, "/")
        dirs[:] = sorted(x for x in dirs if x not in EXCLUDE_DIRS
                         and (x if rel_d == "." else rel_d + "/" + x) not in EXCLUDE_PATHS)
        for f in sorted(files):
            if f in FIXTURE_META:
                continue
            ext = os.path.splitext(f)[1].lower()
            if ext in BINARY_EXT:
                continue
            if exts is not None and ext not in exts:
                continue
            ap = os.path.join(d, f)
            rp = os.path.relpath(ap, root).replace(os.sep, "/")
            yield rp, ap


def read_text(path):
    with open(path, "rb") as fh:
        data = fh.read()
    if b"\0" in data[:8192]:
        return None
    return data.decode("utf-8", errors="replace")


class Report:
    def __init__(self, name):
        self.name = name
        self.errors = []

    def fail(self, where, msg):
        self.errors.append(f"FAIL {where}: {msg}")

    def skip(self, reason):
        print(f"SKIP: {self.name}: {reason}")
        sys.exit(0)

    def finish(self, ok_summary):
        if self.errors:
            for e in self.errors:
                print(e)
            print(f"{self.name}: {len(self.errors)} problem(s)")
            sys.exit(1)
        print(f"OK: {self.name}: {ok_summary}")
        sys.exit(0)


def line_of(text, index):
    return text.count("\n", 0, index) + 1
