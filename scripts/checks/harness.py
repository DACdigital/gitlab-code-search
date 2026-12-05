#!/usr/bin/env python3
"""Harness check for CLAUDE.md, knowledge/ and .claude/ (GIT-22 layout, GIT-24 check).

1. Every relative Markdown link points to an existing file.
2. Every knowledge/ entry has exactly one H1 title, and no two entries share a title.
3. Every knowledge/ entry is listed in knowledge/README.md (no orphans).
4. No file is over its size budget (keeps entries short; split or trim instead).
"""
import os
import re

from checklib import Report, parse_args, read_text, walk

BUDGETS = [  # (path prefix or exact file, max bytes); first match wins
    ("CLAUDE.md", 8192),
    ("knowledge/README.md", 6144),
    ("knowledge/", 5120),
    (".claude/", 8192),
]
LINK = re.compile(r"!?\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\s*\)")
FENCE = re.compile(r"^(```|~~~).*?^\1\s*$", re.S | re.M)
INLINE_CODE = re.compile(r"`[^`\n]*`")


def budget(rel):
    for prefix, limit in BUDGETS:
        if rel == prefix or (prefix.endswith("/") and rel.startswith(prefix)):
            return limit
    return None


def norm_title(t):
    return re.sub(r"[^a-z0-9]+", " ", t.lower()).strip()


def main():
    args = parse_args(__doc__)
    r = Report("harness")
    files = []
    if os.path.isfile(os.path.join(args.root, "CLAUDE.md")):
        files.append(("CLAUDE.md", os.path.join(args.root, "CLAUDE.md")))
    files += list(walk(args.root, {".md"}, "knowledge"))
    files += list(walk(args.root, {".md"}, ".claude"))
    if not files:
        r.skip("no CLAUDE.md, knowledge/ or .claude/ yet")

    links = 0
    titles = {}
    for rel, ap in files:
        text = read_text(ap) or ""
        size = os.path.getsize(ap)
        limit = budget(rel)
        if limit and size > limit:
            r.fail(rel, f"{size} bytes, over its budget of {limit}; split it into topics or trim it")

        body = FENCE.sub(lambda m: "\n" * m.group(0).count("\n"), text)
        for n, line in enumerate(body.split("\n"), 1):
            for m in LINK.finditer(INLINE_CODE.sub("", line)):
                target = m.group(1)
                if re.match(r"^[a-zA-Z][a-zA-Z0-9+.-]*:", target) or target.startswith(("#", "/")):
                    continue  # URL, anchor, or absolute (Paperclip) path
                links += 1
                path = target.split("#", 1)[0].split("?", 1)[0]
                full = os.path.normpath(os.path.join(os.path.dirname(ap), path))
                if not os.path.exists(full):
                    r.fail(f"{rel}:{n}", f"broken link ({target})")

        if rel.startswith("knowledge/") and rel != "knowledge/README.md":
            h1 = [ln[2:].strip() for ln in body.split("\n") if ln.startswith("# ")]
            if len(h1) != 1:
                r.fail(rel, f"needs exactly one '# ' title, found {len(h1)}")
                continue
            key = norm_title(h1[0])
            if key in titles:
                r.fail(rel, f'duplicate title "{h1[0]}" (also in {titles[key]}); update that entry instead')
            else:
                titles[key] = rel

    index = os.path.join(args.root, "knowledge", "README.md")
    if titles:
        listed = set()
        if os.path.isfile(index):
            for m in LINK.finditer(read_text(index) or ""):
                listed.add(os.path.normpath(os.path.join(args.root, "knowledge", m.group(1).split("#")[0])))
        for rel in titles.values():
            if os.path.normpath(os.path.join(args.root, rel)) not in listed:
                r.fail(rel, "not listed in knowledge/README.md")

    r.finish(f"{len(files)} files, {links} relative links, {len(titles)} unique titles, all within budget")


if __name__ == "__main__":
    main()
