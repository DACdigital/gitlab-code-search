#!/usr/bin/env python3
"""Production image rules (GIT-16, docs/deploy.md).

For every deploy/docker/*.Dockerfile:
1. Every external base image is pinned by tag AND digest (`name:tag@sha256:...`), directly in
   FROM or through an `ARG NAME=default` used in FROM. Stage names (`FROM build`) are fine.
2. The final stage switches to a numeric non-root user (`USER 10001:10001`); never root/0.
3. No secret is baked in: no ENV/ARG whose name looks like a secret (SECRET, TOKEN, PASSWORD,
   PRIVATE_KEY) and no `COPY`/`ADD` of .env files, *.token, *.pem or *.key.
And for deploy/compose/docker-compose.yml: every service that has `build:` also names its
`image:` (so `make images` tags are documented and stable).
"""
import os
import re

from checklib import Report, parse_args, read_text, walk

DOCKER_DIR = "deploy/docker"
COMPOSE = "deploy/compose/docker-compose.yml"
SECRET = re.compile(r"SECRET|TOKEN|PASSWORD|PRIVATE_KEY")
PINNED = re.compile(r"^[\w./:-]+:[\w.-]+@sha256:[0-9a-f]{64}$")
FROM_RE = re.compile(r"^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?\s*$", re.I)
ARG_RE = re.compile(r"^ARG\s+([A-Za-z_][A-Za-z0-9_]*)(?:=(\S*))?\s*$", re.I)
ENV_RE = re.compile(r"^ENV\s+(.*)$", re.I)
USER_RE = re.compile(r"^USER\s+(\S+)\s*$", re.I)
COPY_RE = re.compile(r"^(?:COPY|ADD)\s+(.*)$", re.I)
BAD_COPY = re.compile(r"(^|[\s/])(\.env(\.\S*)?|\S*\.token|\S*\.pem|\S*\.key)(\s|$)")


def logical_lines(text):
    """(line number, instruction) with `\\` continuations joined and comments dropped."""
    buf, start = "", 0
    for n, raw in enumerate(text.split("\n"), 1):
        line = raw.strip()
        if not buf and (not line or line.startswith("#")):
            continue
        if not buf:
            start = n
        if line.endswith("\\"):
            buf += line[:-1] + " "
            continue
        yield start, buf + line
        buf = ""
    if buf:
        yield start, buf


def check_dockerfile(r, rel, text):
    args, stages, final_user, final_from = {}, set(), None, None
    for n, ins in logical_lines(text):
        where = f"{rel}:{n}"
        m = ARG_RE.match(ins)
        if m:
            name, default = m.group(1), m.group(2)
            if default is not None and final_from is None:
                args[name] = default
            if SECRET.search(name.upper()):
                r.fail(where, f"ARG {name} looks like a secret; secrets come from the environment at run time, never the image")
            continue
        m = FROM_RE.match(ins)
        if m:
            image, alias = m.group(1), m.group(2)
            ref = re.fullmatch(r"\$\{?(\w+)\}?", image)
            resolved = args.get(ref.group(1), "") if ref else image
            if image in stages:
                pass
            elif not PINNED.match(resolved):
                r.fail(where, f"base image {resolved or image} is not pinned by tag and digest; "
                       "use name:tag@sha256:<digest> (docker buildx imagetools inspect name:tag)")
            if alias:
                stages.add(alias)
            final_from, final_user = n, None
            continue
        m = ENV_RE.match(ins)
        if m:
            for name in re.findall(r"([A-Za-z_][A-Za-z0-9_]*)=", m.group(1)) or m.group(1).split()[:1]:
                if SECRET.search(name.upper()):
                    r.fail(where, f"ENV {name} looks like a secret; never bake secrets into an image")
            continue
        m = USER_RE.match(ins)
        if m:
            final_user = (n, m.group(1))
            continue
        m = COPY_RE.match(ins)
        if m and BAD_COPY.search(m.group(1)):
            r.fail(where, "COPY/ADD of a secret-looking file (.env, *.token, *.pem, *.key)")
    if final_from is None:
        r.fail(f"{rel}:1", "no FROM")
        return
    if final_user is None:
        r.fail(f"{rel}:{final_from}", "final stage has no USER; run as a numeric non-root user, e.g. USER 10001:10001")
        return
    n, user = final_user
    uid = user.split(":")[0]
    if not uid.isdigit() or uid == "0":
        r.fail(f"{rel}:{n}", f"USER {user}: use a numeric non-root uid (10001), so runtimes can enforce runAsNonRoot")


def check_compose(r, root):
    path = os.path.join(root, COMPOSE)
    if not os.path.isfile(path):
        return
    text = read_text(path)
    in_services, svc, svc_line, has = False, None, 0, set()

    def close():
        if svc and "build" in has and "image" not in has:
            r.fail(f"{COMPOSE}:{svc_line}", f"service {svc} has build: but no image:; name the image "
                   "${IMAGE_REGISTRY:-gitlab-code-search}/<service>:${IMAGE_TAG:-dev}")

    for n, line in enumerate(text.split("\n"), 1):
        if re.match(r"^services:\s*$", line):
            in_services = True
            continue
        if in_services and re.match(r"^\S", line):
            close()
            in_services, svc = False, None
            continue
        if not in_services:
            continue
        m = re.match(r"^  ([\w.-]+):\s*$", line)
        if m:
            close()
            svc, svc_line, has = m.group(1), n, set()
            continue
        m = re.match(r"^    (build|image):", line)
        if m and svc:
            has.add(m.group(1))
    close()


def main():
    args = parse_args(__doc__)
    r = Report("dockerfiles")
    files = [(rel, ap) for rel, ap in walk(args.root, under=DOCKER_DIR) if rel.endswith(".Dockerfile") or os.path.basename(rel) == "Dockerfile"]
    if not files:
        r.skip(f"no Dockerfiles in {DOCKER_DIR}")
    for rel, ap in files:
        check_dockerfile(r, rel, read_text(ap))
    check_compose(r, args.root)
    r.finish(f"{len(files)} Dockerfiles: base images pinned by digest, non-root, no baked-in secrets")


if __name__ == "__main__":
    main()
