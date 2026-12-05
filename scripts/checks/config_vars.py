#!/usr/bin/env python3
"""Config variable check (GIT-6, ADR-7 in docs/architecture.md: env vars only, one owner of names).

`.env.example` is the single list of config variable names. Active lines `NAME=value` are what
an operator sets; commented lines `# NAME=` are read by a service but set by compose/Helm or
only used in special modes.

1. Every `${VAR}` and every UPPER_CASE environment key in deploy/compose/*.yml is declared.
2. Every variable read by Go code (os.Getenv/LookupEnv, config.Loader getters) is declared.
3. Every active variable is used by compose (no dead config).
4. Secrets (*SECRET*, *TOKEN*, *PASSWORD*, *PRIVATE_KEY*) have no value in .env.example.
5. No variable is declared twice.
6. The variable table in docs/architecture.md (ADR-7) lists exactly the declared variables.
"""
import os
import re

from checklib import Report, parse_args, read_text, walk

ACTIVE = re.compile(r"^([A-Z][A-Z0-9_]*)=(.*)$")
COMMENTED = re.compile(r"^#\s*([A-Z][A-Z0-9_]*)=(.*)$")
SECRET = re.compile(r"SECRET|TOKEN|PASSWORD|PRIVATE_KEY")
COMPOSE_REF = re.compile(r"\$\{([A-Z_][A-Z0-9_]*)")
COMPOSE_KEY = re.compile(r"^\s+([A-Z][A-Z0-9_]*):(?:\s|$)")
GO_READ = re.compile(r"""\b(?:Getenv|LookupEnv|String|Required|Secret|Duration|Int|Bool)\(\s*"([A-Z][A-Z0-9_]*)\"""")
COMPOSE_DIR = "deploy/compose"
DOC = "docs/architecture.md"
DOC_ROW = re.compile(r"^\|\s*`([A-Z][A-Z0-9_]*)`")


def main():
    args = parse_args(__doc__)
    r = Report("config_vars")
    env_path = os.path.join(args.root, ".env.example")
    if not os.path.isfile(env_path):
        r.skip("no .env.example yet")

    active, declared = {}, {}
    for n, line in enumerate(read_text(env_path).split("\n"), 1):
        m = ACTIVE.match(line) or COMMENTED.match(line)
        if not m:
            continue
        name, value = m.group(1), m.group(2).strip()
        if name in declared:
            r.fail(f".env.example:{n}", f"{name} is declared twice (first on line {declared[name]})")
            continue
        declared[name] = n
        if ACTIVE.match(line):
            active[name] = n
        if SECRET.search(name) and value:
            r.fail(f".env.example:{n}", f"{name} is a secret and must be empty here; real values go to "
                   "Paperclip secrets or ~/.secrets (knowledge/decisions/credentials.md)")

    used_by_compose = set()
    n_compose = 0
    for rel, ap in walk(args.root, exts={".yml", ".yaml"}, under=COMPOSE_DIR):
        n_compose += 1
        for n, line in enumerate(read_text(ap).split("\n"), 1):
            names = set(COMPOSE_REF.findall(line))
            used_by_compose |= names
            m = COMPOSE_KEY.match(line)
            if m:
                names.add(m.group(1))
            for name in sorted(names):
                if name not in declared:
                    r.fail(f"{rel}:{n}", f"{name} is not declared in .env.example; add it there "
                           "(and to the table in docs/architecture.md ADR-7)")

    n_go = 0
    for rel, ap in walk(args.root, exts={".go"}):
        if rel.endswith("_test.go"):
            continue
        n_go += 1
        for n, line in enumerate(read_text(ap).split("\n"), 1):
            for name in GO_READ.findall(line):
                if name not in declared:
                    r.fail(f"{rel}:{n}", f"{name} is read from the environment but not declared in "
                           ".env.example; add it there (and to docs/architecture.md ADR-7)")

    if n_compose:
        for name, n in sorted(active.items(), key=lambda kv: kv[1]):
            if name not in used_by_compose:
                r.fail(f".env.example:{n}", f"{name} is set but no compose file uses ${{{name}}}; "
                       "wire it into deploy/compose or comment it out as internal")

    doc_path = os.path.join(args.root, DOC)
    if os.path.isfile(doc_path):
        documented = {}
        for n, line in enumerate(read_text(doc_path).split("\n"), 1):
            m = DOC_ROW.match(line)
            if m:
                documented.setdefault(m.group(1), n)
        for name, n in sorted(declared.items(), key=lambda kv: kv[1]):
            if name not in documented:
                r.fail(f".env.example:{n}", f"{name} is missing from the variable table in {DOC} (ADR-7)")
        for name, n in sorted(documented.items(), key=lambda kv: kv[1]):
            if name not in declared:
                r.fail(f"{DOC}:{n}", f"{name} is documented but not declared in .env.example")

    r.finish(f"{len(declared)} variables declared ({len(active)} active); "
             f"{n_compose} compose file(s), {n_go} Go file(s) consistent")


if __name__ == "__main__":
    main()
