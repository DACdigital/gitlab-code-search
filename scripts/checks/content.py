#!/usr/bin/env python3
"""Content check (goal: English only; GIT-8 §0: no external requests).

1. English only: no non-ASCII letters (e.g. Polish or German diacritics, Cyrillic, CJK) in any
   text file of the repo. Symbols, arrows and typographic punctuation are fine.
   A line that must keep such a letter (a person's name, a test string) ends with the marker
   `check:allow-non-english`.
2. No external CDN or tracker URLs in the web and landing sources (`web/`, `landing/`,
   `shared/`, and every .html/.css file): known CDN/tracker hosts anywhere, and any
   resource loaded from another origin (<script src>, <link href>, <img src>, <iframe>,
   CSS url()/@import, JS import from http). Plain <a href> links are fine.
   Override per line with `check:allow-url` (explain why in the MR).
"""
import re
import unicodedata

from checklib import Report, line_of, parse_args, read_text, walk

WEB_DIRS = ("web/", "landing/", "shared/")
WEB_EXTS = {".html", ".htm", ".css", ".scss", ".js", ".mjs", ".ts", ".tsx", ".jsx", ".vue",
            ".svelte", ".svg", ".json", ".astro"}
SKIP_FILES = {"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "go.sum", "Cargo.lock"}
HOSTS = re.compile(r"""(?ix)(?:https?:)?//(?:[\w-]+\.)*(?:
    jsdelivr\.net|unpkg\.com|cdnjs\.cloudflare\.com|cdnjs\.com|code\.jquery\.com|
    (?:ajax|fonts|maps)\.googleapis\.com|fonts\.gstatic\.com|bootstrapcdn\.com|cdn\.tailwindcss\.com|
    esm\.sh|skypack\.dev|jspm\.io|kit\.fontawesome\.com|use\.typekit\.net|
    googletagmanager\.com|google-analytics\.com|doubleclick\.net|googlesyndication\.com|
    connect\.facebook\.net|facebook\.com/tr|plausible\.io|hotjar\.com|segment\.(?:com|io)|
    mixpanel\.com|amplitude\.com|matomo\.cloud|clarity\.ms|fullstory\.com|heap(?:analytics)?\.(?:com|io)|
    sentry-cdn\.com|browser\.sentry-cdn\.com|newrelic\.com|nr-data\.net|cloudflareinsights\.com|
    intercom\.io|hs-scripts\.com|hubspot\.com|youtube\.com/embed|player\.vimeo\.com
)""")
EXTERNAL = r"""(?:https?:)?//(?!localhost[:/]|127\.0\.0\.1)"""
RESOURCE = re.compile(
    r"""(?is)<(?:script|link|img|iframe|source|video|audio|embed|object|track|image|use)\b[^>]*?"""
    r"""\b(?:src|href|data|srcset|poster|xlink:href)\s*=\s*["']?""" + EXTERNAL
    + r"""|(?<![\w$.])(?<!new )url\(\s*["']?""" + EXTERNAL  # CSS url(), not JS identifiers like loginUrl( (GIT-14)
    + r"""|@import\s+(?:url\()?\s*["']""" + EXTERNAL
    + r"""|\bimport\b[^;\n]*?\bfrom\s*["']""" + EXTERNAL
    + r"""|\bimport\(\s*["']""" + EXTERNAL)


def bad_letters(line):
    out = []
    for ch in line:
        if ord(ch) > 127 and unicodedata.category(ch).startswith("L"):
            out.append(ch)
    return out


def main():
    args = parse_args(__doc__)
    r = Report("content")
    n_files = n_web = 0
    for rel, ap in walk(args.root):
        if rel.rsplit("/", 1)[-1] in SKIP_FILES:
            continue
        text = read_text(ap)
        if text is None:
            continue
        n_files += 1
        for n, line in enumerate(text.split("\n"), 1):
            if "check:allow-non-english" in line:
                continue
            letters = bad_letters(line)
            if letters:
                r.fail(f"{rel}:{n}", "non-English text (" + "".join(dict.fromkeys(letters))[:12]
                       + "); the product and the repo are English only")
        ext = "." + rel.rsplit(".", 1)[-1].lower() if "." in rel else ""
        if ext in WEB_EXTS and (rel.startswith(WEB_DIRS) or ext in (".html", ".htm", ".css")):
            n_web += 1
            for rx, why in ((HOSTS, "external CDN/tracker URL"), (RESOURCE, "resource loaded from another origin")):
                for m in rx.finditer(text):
                    ln = line_of(text, m.start())
                    if "check:allow-url" in text.split("\n")[ln - 1]:
                        continue
                    r.fail(f"{rel}:{ln}", f"{why}: {m.group(0).strip()[:80]} (GIT-8 §0: no external requests)")
    if n_files == 0:
        r.skip("no text files")
    r.finish(f"{n_files} files English only, {n_web} web/landing files without external requests")


if __name__ == "__main__":
    main()
