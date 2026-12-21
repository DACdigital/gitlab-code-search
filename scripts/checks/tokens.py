#!/usr/bin/env python3
"""Tokens check (knowledge seed #1, owner of tokens: GIT-7 §10).

- `shared/tokens.css` (web app) and `landing/src/brand.css` (landing page, DAC.digital brand) are
  the only files that define design tokens (CSS custom properties).
  Component-private custom properties are allowed only with the `--_` prefix.
- Every `var(--x)` used anywhere in the sources is defined in `shared/tokens.css`
  or `landing/src/brand.css` (or is a `--_` private property defined somewhere in the sources).
"""
import re

from checklib import Report, line_of, parse_args, read_text, walk

TOKENS = "shared/tokens.css"
BRAND = "landing/src/brand.css"
EXTS = {".css", ".scss", ".sass", ".less", ".html", ".htm", ".svg", ".js", ".mjs", ".cjs",
        ".ts", ".tsx", ".jsx", ".vue", ".svelte", ".astro"}
DEF_RE = re.compile(r"""(?<![\w-])['"]?(--[A-Za-z0-9_-]+)['"]?\s*:""")
USE_RE = re.compile(r"var\(\s*(--[A-Za-z0-9_-]+)")
CSS_COMMENT = re.compile(r"/\*.*?\*/", re.S)


def strip_comments(text):
    # keep line numbers: replace comments with the same number of newlines
    return CSS_COMMENT.sub(lambda m: "\n" * m.group(0).count("\n"), text)


def main():
    args = parse_args(__doc__)
    r = Report("tokens")
    files = {}
    for rp, ap in walk(args.root, EXTS):
        t = read_text(ap)
        if t is not None:
            files[rp] = strip_comments(t)

    defined, private = set(), set()
    if TOKENS in files:
        defined = {m.group(1) for m in DEF_RE.finditer(files[TOKENS])}
        if not defined:
            r.fail(TOKENS, "defines no custom properties")
    if BRAND in files:
        defined |= {m.group(1) for m in DEF_RE.finditer(files[BRAND])}
    for rp, t in files.items():
        for m in DEF_RE.finditer(t):
            name = m.group(1)
            if name.startswith("--_"):
                private.add(name)
            elif rp not in (TOKENS, BRAND):
                r.fail(f"{rp}:{line_of(t, m.start())}",
                       f"defines token {name}; only {TOKENS} may define tokens "
                       f"(owner GIT-7 §10). Use var({name}) or a private --_ name")

    uses = 0
    for rp, t in files.items():
        for m in USE_RE.finditer(t):
            uses += 1
            name = m.group(1)
            if name in defined or name in private:
                continue
            why = "is not defined in " + TOKENS if TOKENS in files else f"is used but {TOKENS} does not exist"
            r.fail(f"{rp}:{line_of(t, m.start())}", f"var({name}) {why}")

    if not files or (TOKENS not in files and uses == 0 and not r.errors):
        r.skip(f"no {TOKENS} and no var(--…) usage yet")
    r.finish(f"{len(defined)} tokens in {TOKENS}, {uses} var() uses in {len(files)} files")


if __name__ == "__main__":
    main()
