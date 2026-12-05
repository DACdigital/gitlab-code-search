#!/usr/bin/env python3
"""Handover docs stay correct (GIT-19). Owner of README.md, docs/install.md, docs/configuration.md,
docs/operations.md: GIT-19.

1. Links: every relative Markdown link in README.md, docs/*.md, e2e/README.md and the Helm chart
   README points to an existing file, and every `#anchor` to an existing heading (GitLab slugs).
2. docs/configuration.md "Environment variables" table lists every variable of .env.example (also
   the commented ones) and nothing else. A backticked default must equal the .env.example value; a
   "—" default is allowed only where .env.example has no value or the variable is required (R).
3. Helm keys: every key cited in that table exists in values.yaml, and every values.yaml key
   annotated with `[VAR]` is cited in VAR's row. Every other values.yaml leaf is listed in the
   "Helm values" table, either exactly or as `<component>.<rest>`.
"""
import os
import re

from checklib import Report, parse_args, read_text

DOC_FILES = ["README.md", "e2e/README.md", "deploy/helm/gitlab-code-search/README.md"]
DOCS_DIR = "docs"
CONFIG_DOC = "docs/configuration.md"
ENV_EXAMPLE = ".env.example"
VALUES = "deploy/helm/gitlab-code-search/values.yaml"
COMPONENTS = {"proxy", "landing", "web", "api", "mcp", "indexer", "zoekt"}
# Subtrees documented as a whole (their inner keys are Kubernetes objects, not chart options).
COLLAPSE = {"resources", "podSecurityContext", "containerSecurityContext", "keys",
            "ingressNamespaceSelector", "readiness", "liveness", "startup", "requests", "limits"}

LINK = re.compile(r"(?<!!)\[[^\]]*\]\(([^)\s]+)\)|!\[[^\]]*\]\(([^)\s]+)\)")
HEADING = re.compile(r"^(#{1,6})\s+(.*?)\s*#*\s*$")
DECL = re.compile(r"^(#?)\s*([A-Z][A-Z0-9_]*)=(.*)$")
TICK = re.compile(r"`([^`]*)`")
VAL_LINE = re.compile(r"^(\s*)([A-Za-z_][\w-]*):(.*)$")
ANNOT = re.compile(r"\[([A-Z][A-Z0-9_]+)\]")


def slug(text):
    """GitLab heading anchor: lowercase, drop non-word characters, spaces to hyphens, collapse hyphens."""
    t = re.sub(r"[^\w\- ]", "", text.strip().lower())
    return re.sub(r"-{2,}", "-", t.replace(" ", "-"))


def anchors(path):
    out, in_code = set(), False
    for line in read_text(path).split("\n"):
        if line.startswith("```"):
            in_code = not in_code
            continue
        m = None if in_code else HEADING.match(line)
        if m:
            out.add(slug(m.group(2)))
    return out


def check_links(root, r):
    files = [f for f in DOC_FILES if os.path.isfile(os.path.join(root, f))]
    ddir = os.path.join(root, DOCS_DIR)
    if os.path.isdir(ddir):
        files += sorted(DOCS_DIR + "/" + f for f in os.listdir(ddir) if f.endswith(".md"))
    n = 0
    for rel in files:
        ap = os.path.join(root, rel)
        in_code = False
        for ln, line in enumerate(read_text(ap).split("\n"), 1):
            if line.startswith("```"):
                in_code = not in_code
                continue
            if in_code:
                continue
            for m in LINK.finditer(line):
                target = m.group(1) or m.group(2)
                if re.match(r"^[a-z]+:", target) or target.startswith("//"):
                    continue
                n += 1
                path, _, frag = target.partition("#")
                dest = os.path.normpath(os.path.join(os.path.dirname(ap), path)) if path else ap
                if not os.path.exists(dest):
                    r.fail(f"{rel}:{ln}", f"broken link {target}: {os.path.relpath(dest, root)} does not exist")
                    continue
                if frag and dest.endswith(".md") and frag not in anchors(dest):
                    r.fail(f"{rel}:{ln}", f"broken anchor {target}: no heading with slug #{frag} "
                           f"in {os.path.relpath(dest, root)}")
    return len(files), n


def env_decls(root):
    out = {}
    for ln, line in enumerate(read_text(os.path.join(root, ENV_EXAMPLE)).split("\n"), 1):
        m = DECL.match(line)
        if m:
            out[m.group(2)] = (m.group(3).strip(), ln)
    return out


def values_leaves(root):
    """{dotted path: (line, annotation var or None)} of values.yaml leaves (collapsed subtrees)."""
    leaves, stack, pending_annot = {}, [], None
    for ln, line in enumerate(read_text(os.path.join(root, VALUES)).split("\n"), 1):
        s = line.strip()
        if s.startswith("#"):
            a = ANNOT.search(s)
            if a:
                pending_annot = a.group(1)
            continue
        m = VAL_LINE.match(line)
        if not m:
            pending_annot = None  # blank line or list item: an annotation applies to the next key only
            continue
        indent, key, rest = len(m.group(1)), m.group(2), m.group(3).split(" #")[0].strip()
        annot, pending_annot = pending_annot, None
        while stack and stack[-1][0] >= indent:
            stack.pop()
        parents = [k for _, k in stack]
        if rest == "":
            stack.append((indent, key))
        if any(k in COLLAPSE for k in parents):
            continue
        if rest != "" or key in COLLAPSE:
            leaves[".".join(parents + [key])] = (ln, annot)
    return leaves


def table_rows(text, heading):
    """Rows (line, [cells]) of the first table after `## heading`."""
    rows, inside, started = [], False, False
    for ln, line in enumerate(text.split("\n"), 1):
        if line.startswith("## "):
            if inside and started:
                break
            inside = line[3:].strip() == heading
            continue
        if inside and line.startswith("|"):
            started = True
            cells = [c.strip() for c in line.strip().strip("|").split("|")]
            if set(cells[0]) <= set("-: ") or cells[0] in ("Variable", "Value"):
                continue
            rows.append((ln, cells))
        elif inside and started:
            break
    return rows


def check_config(root, r):
    doc = os.path.join(root, CONFIG_DOC)
    text = read_text(doc)
    decls = env_decls(root)
    have_values = os.path.isfile(os.path.join(root, VALUES))
    leaves = values_leaves(root) if have_values else {}
    rows = table_rows(text, "Environment variables")
    if not rows:
        r.fail(CONFIG_DOC, "no table under '## Environment variables'")
        return 0
    seen, cited = {}, {}
    for ln, cells in rows:
        names = TICK.findall(cells[0])
        if len(cells) < 4 or len(names) != 1:
            r.fail(f"{CONFIG_DOC}:{ln}", "row must start with | `VAR` | Helm value | Default | flags |")
            continue
        var = names[0]
        seen[var] = ln
        if var not in decls:
            r.fail(f"{CONFIG_DOC}:{ln}", f"{var} is not declared in {ENV_EXAMPLE}")
            continue
        value = decls[var][0]
        dflt = TICK.findall(cells[2])
        if dflt and dflt[0] != value:
            r.fail(f"{CONFIG_DOC}:{ln}", f"default of {var} is `{dflt[0]}` but {ENV_EXAMPLE} has "
                   f"`{value}`; one of them is out of date")
        if not dflt and value and "R" not in cells[3].split():
            r.fail(f"{CONFIG_DOC}:{ln}", f"{var} has no default here but {ENV_EXAMPLE} sets `{value}`")
        for key in TICK.findall(cells[1]):
            cited.setdefault(key, set()).add(var)
            if have_values and key not in leaves:
                r.fail(f"{CONFIG_DOC}:{ln}", f"Helm value `{key}` does not exist in {VALUES}")
    for var, (_, ln) in sorted(decls.items(), key=lambda kv: kv[1][1]):
        if var not in seen:
            r.fail(f"{ENV_EXAMPLE}:{ln}", f"{var} is missing from the table in {CONFIG_DOC}")
    if not have_values:
        return len(seen)
    helm_text = "\n".join(" ".join(c) for _, c in table_rows(text, "Helm values"))
    documented = set(TICK.findall(helm_text))
    for path, (ln, annot) in sorted(leaves.items(), key=lambda kv: kv[1][0]):
        if annot:
            if annot not in cited.get(path, set()):
                r.fail(f"{VALUES}:{ln}", f"`{path}` sets [{annot}] but the {annot} row in {CONFIG_DOC} "
                       f"does not cite it")
            continue
        first, _, rest = path.partition(".")
        if path in documented or path + ".*" in documented or any(
                path.startswith(d + ".") for d in documented if d.split(".")[-1] in COLLAPSE):
            continue
        if first in COMPONENTS and rest and "<component>." + rest in documented:
            continue
        r.fail(f"{VALUES}:{ln}", f"Helm value `{path}` is not documented in the 'Helm values' table "
               f"of {CONFIG_DOC} (as `{path}` or `<component>.{rest or path}`)")
    return len(seen)


def main():
    args = parse_args(__doc__)
    r = Report("docs")
    if not os.path.isfile(os.path.join(args.root, CONFIG_DOC)):
        print(f"SKIP: docs: {CONFIG_DOC} does not exist yet")
        return
    n_files, n_links = check_links(args.root, r)
    n_vars = check_config(args.root, r)
    r.finish(f"{n_links} links in {n_files} files resolve; {n_vars} variables and the Helm values "
             f"documented in {CONFIG_DOC}")


if __name__ == "__main__":
    main()
