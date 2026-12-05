#!/usr/bin/env python3
"""Zoekt version pin (GIT-9, ADR-1 in docs/architecture.md).

The indexer links the Zoekt Go module (go.mod) and zoekt-webserver is built from
deploy/docker/zoekt.Dockerfile (ARG ZOEKT_VERSION). Both must be the same version, otherwise the
webserver may not read the shards the indexer writes.
"""
import os
import re

from checklib import Report, line_of, parse_args, read_text

GO_MOD = "go.mod"
DOCKERFILE = "deploy/docker/zoekt.Dockerfile"
MOD_RE = re.compile(r"^\s*(?:require\s+)?github\.com/sourcegraph/zoekt\s+(\S+)", re.M)
ARG_RE = re.compile(r"^\s*ARG\s+ZOEKT_VERSION=(\S+)", re.M)


def main():
    args = parse_args(__doc__)
    r = Report("zoekt_version")
    mod_path = os.path.join(args.root, GO_MOD)
    df_path = os.path.join(args.root, DOCKERFILE)
    if not os.path.isfile(df_path):
        r.skip(f"no {DOCKERFILE}")
    df = read_text(df_path)
    arg = ARG_RE.search(df)
    if not arg:
        r.fail(f"{DOCKERFILE}:1", "no `ARG ZOEKT_VERSION=<version>`; pin the zoekt-webserver version")
        r.finish("")
    mod = read_text(mod_path) if os.path.isfile(mod_path) else ""
    dep = MOD_RE.search(mod)
    if not dep:
        r.skip("go.mod does not depend on github.com/sourcegraph/zoekt yet")
    if dep.group(1) != arg.group(1):
        r.fail(f"{DOCKERFILE}:{line_of(df, arg.start())}",
               f"ZOEKT_VERSION={arg.group(1)} but go.mod requires github.com/sourcegraph/zoekt "
               f"{dep.group(1)} (go.mod:{line_of(mod, dep.start())}); set both to the same version")
    r.finish(f"go.mod and {DOCKERFILE} pin zoekt {arg.group(1)}")


if __name__ == "__main__":
    main()
