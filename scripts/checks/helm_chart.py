#!/usr/bin/env python3
"""Helm chart stays in line with compose (GIT-17). Owners: GIT-6 (names, ADR-4/7), GIT-16 (compose).

The chart in deploy/helm/gitlab-code-search re-states three things compose already defines. Drift
would ship a cluster that routes or configures differently from the tested compose stack:

1. Every environment variable the chart sets (env names, ConfigMap keys, Secret key defaults) is
   declared in .env.example, and every ConfigMap key a container reads exists in the ConfigMap.
2. The proxy Caddyfile in the chart has the same routes (paths, upstream service, port, order) as
   deploy/compose/Caddyfile, and the proxy-less Ingress routes the same paths to the same places.
3. The chart's image repositories are exactly the images compose builds.

Rendering and schema validation need helm/kubeconform: tools/verify-helm.sh (`make helm-check`).
"""
import os
import re

from checklib import Report, parse_args, read_text

CHART = "deploy/helm/gitlab-code-search"
COMPOSE_CADDY = "deploy/compose/Caddyfile"
COMPOSE_FILE = "deploy/compose/docker-compose.yml"
CONFIGMAP = CHART + "/templates/configmap.yaml"
INGRESS = CHART + "/templates/ingress.yaml"

DECL = re.compile(r"^#?\s*([A-Z][A-Z0-9_]*)=")
ENV_NAME = re.compile(r"-\s*\{?\s*name:\s*([A-Z][A-Z0-9_]{2,})\b")
QUOTED_UPPER = re.compile(r"\"([A-Z][A-Z0-9_]{2,})\"")
CM_KEY = re.compile(r"^  ([A-Z][A-Z0-9_]*):\s")
SECRET_KEY_DEFAULT = re.compile(r"^\s{4}\w+:\s*([A-Z][A-Z0-9_]*)\s*$")
UPSTREAM = re.compile(r"reverse_proxy\s+(?:\S*-)?([a-z][a-z-]*?):(\d+)")
MATCHER_DEF = re.compile(r"^\s*@(\w+)\s+path\s+(.+?)\s*$")
HANDLE = re.compile(r"^\s*handle(?:\s+(\S+))?\s*\{")
COMPOSE_IMAGE = re.compile(r"^\s+image:\s*\$\{IMAGE_REGISTRY[^}]*\}/([a-z0-9-]+):")
REPOSITORY = re.compile(r"^\s+repository:\s*([a-z0-9-]+)\s*$")
ING_PATH = re.compile(r"^\s*- path:\s*(\S+)")
ING_SVC = re.compile(r"^\s*name:\s*\{\{\s*\$p\s*\}\}-([a-z-]+)\s*$")
ING_PORT = re.compile(r"^\s*number:\s*(\d+)")


def norm_path(paths):
    """'/app/api/*' -> '/app/api', '/mcp /mcp/*' -> '/mcp', None (catch-all) -> '/'."""
    if not paths:
        return "/"
    first = paths.split()[0]
    return first[:-2] if first.endswith("/*") else first


def caddy_routes(text):
    """Ordered [(path, upstream, port)] of a Caddyfile's handle blocks."""
    matchers, routes, pending = {}, [], None
    for line in text.split("\n"):
        m = MATCHER_DEF.match(line)
        if m:
            matchers[m.group(1)] = m.group(2)
            continue
        m = HANDLE.match(line)
        if m:
            arg = m.group(1)
            pending = norm_path(matchers.get(arg[1:]) if arg and arg.startswith("@") else arg)
            continue
        m = UPSTREAM.search(line)
        if m and pending is not None:
            routes.append((pending, m.group(1), m.group(2)))
            pending = None
    return routes


def main():
    args = parse_args(__doc__)
    r = Report("helm_chart")
    root = args.root
    if not os.path.isfile(os.path.join(root, CHART, "Chart.yaml")):
        r.skip("no Helm chart yet")

    declared = set()
    for line in read_text(os.path.join(root, ".env.example")).split("\n"):
        m = DECL.match(line)
        if m:
            declared.add(m.group(1))

    # 1. Variable names.
    tdir = os.path.join(root, CHART, "templates")
    cm_keys, cm_reads, n_env = set(), [], 0
    cm_text = read_text(os.path.join(root, CONFIGMAP)) or ""
    for line in cm_text.split("\n"):
        if line.startswith("---"):
            break  # only the env ConfigMap, not the Caddyfile one
        m = CM_KEY.match(line)
        if m:
            cm_keys.add(m.group(1))
    for f in sorted(os.listdir(tdir)):
        rel = f"{CHART}/templates/{f}"
        for n, line in enumerate(read_text(os.path.join(tdir, f)).split("\n"), 1):
            names = set()
            if "gcs.configEnv" in line:
                found = QUOTED_UPPER.findall(line)
                names |= set(found)
                cm_reads += [(rel, n, k) for k in found]
            elif "gcs.secretEnv" in line:
                names |= set(QUOTED_UPPER.findall(line)[:1])
            else:
                names |= set(ENV_NAME.findall(line))
                if f == "configmap.yaml":
                    m = CM_KEY.match(line)
                    if m:
                        names.add(m.group(1))
            for name in sorted(names):
                n_env += 1
                if name not in declared:
                    r.fail(f"{rel}:{n}", f"{name} is not declared in .env.example; use the ADR-7 name "
                           "(owner GIT-6) or add it there and to docs/architecture.md first")
    for rel, n, key in cm_reads:
        if key not in cm_keys:
            r.fail(f"{rel}:{n}", f"{key} is read from the ConfigMap but {CONFIGMAP} does not define it")
    values_path = os.path.join(root, CHART, "values.yaml")
    values = read_text(values_path) or ""
    in_keys = False
    for n, line in enumerate(values.split("\n"), 1):
        if re.match(r"^\s{2}keys:\s*$", line):
            in_keys = True
            continue
        if in_keys:
            m = SECRET_KEY_DEFAULT.match(line)
            if not m:
                in_keys = False
                continue
            if m.group(1) not in declared:
                r.fail(f"{CHART}/values.yaml:{n}", f"Secret key {m.group(1)} is not declared in .env.example")

    # 2. Routes.
    compose_routes = caddy_routes(read_text(os.path.join(root, COMPOSE_CADDY)) or "")
    chart_caddy = cm_text.split("Caddyfile: |", 1)[1] if "Caddyfile: |" in cm_text else ""
    chart_routes = caddy_routes(chart_caddy)
    if not compose_routes:
        r.fail(COMPOSE_CADDY, "no routes found (handle blocks with reverse_proxy)")
    if chart_routes != compose_routes:
        r.fail(CONFIGMAP, f"proxy routes differ from {COMPOSE_CADDY} (ADR-4): chart {chart_routes} "
               f"!= compose {compose_routes}; copy the compose route table, only the host names differ")
    ing_routes, cur = [], {}
    for line in (read_text(os.path.join(root, INGRESS)) or "").split("\n"):
        m = ING_PATH.match(line)
        if m:
            cur = {"path": m.group(1)}
            continue
        m = ING_SVC.match(line)
        if m and "path" in cur:
            cur["svc"] = m.group(1)
            continue
        m = ING_PORT.match(line)
        if m and "svc" in cur:
            if cur["svc"] != "proxy":
                ing_routes.append((cur["path"], cur["svc"], m.group(1)))
            cur = {}
    # Ingress picks the longest prefix, Caddy the first match: compare as sets.
    want = set(compose_routes)
    if set(ing_routes) != want:
        r.fail(INGRESS, f"proxy-less Ingress routes {sorted(set(ing_routes))} differ from "
               f"{COMPOSE_CADDY} {sorted(want)} (ADR-4)")

    # 3. Images.
    compose_images = {m.group(1) for line in (read_text(os.path.join(root, COMPOSE_FILE)) or "").split("\n")
                      for m in [COMPOSE_IMAGE.match(line)] if m}
    chart_images = {m.group(1) for line in values.split("\n") for m in [REPOSITORY.match(line)] if m}
    for img in sorted(compose_images - chart_images):
        r.fail(f"{CHART}/values.yaml", f"compose builds image '{img}' but the chart never deploys it "
               "(no `repository: " + img + "`)")
    for img in sorted(chart_images - compose_images):
        r.fail(f"{CHART}/values.yaml", f"repository '{img}' is not an image compose builds (docs/deploy.md)")

    r.finish(f"{n_env} variable references declared; {len(compose_routes)} routes match compose "
             f"(proxy and Ingress); {len(chart_images)} images match compose")


if __name__ == "__main__":
    main()
