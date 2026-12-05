#!/usr/bin/env python3
"""WCAG 2.x contrast check for the token pairs (knowledge seed #2, tokens owner GIT-7 §10.2).

Reads `shared/tokens.css`:
- light values: the first top-level `:root { … }` block;
- dark values: `:root[data-theme="dark"] { … }`, which must match the
  `@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) { … } }` block if both exist.
Checks every pair in `contrast-pairs.txt` (next to this script) in both themes.
Skips cleanly while `shared/tokens.css` does not exist.
"""
import os
import re

from checklib import Report, parse_args, read_text

TOKENS = "shared/tokens.css"
PAIRS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "contrast-pairs.txt")
DECL = re.compile(r"(--[A-Za-z0-9_-]+)\s*:\s*([^;}]+)")


def block_after(css, selector_re):
    """Return the body of the first `{…}` block whose selector matches selector_re."""
    m = re.search(selector_re + r"\s*\{", css)
    if not m:
        return None
    i, depth = m.end(), 1
    start = i
    while i < len(css) and depth:
        if css[i] == "{":
            depth += 1
        elif css[i] == "}":
            depth -= 1
        i += 1
    return css[start:i - 1]


def decls(body):
    return {n: v.strip() for n, v in DECL.findall(body or "")}


def parse_color(v):
    v = v.strip().lower()
    m = re.fullmatch(r"#([0-9a-f]{3,8})", v)
    if m:
        h = m.group(1)
        if len(h) in (3, 4):
            h = "".join(c * 2 for c in h)
        if len(h) not in (6, 8):
            return None
        rgb = [int(h[i:i + 2], 16) for i in (0, 2, 4)]
        a = int(h[6:8], 16) / 255 if len(h) == 8 else 1.0
        return rgb + [a]
    m = re.fullmatch(r"rgba?\(([^)]*)\)", v)
    if m:
        parts = re.split(r"[\s,/]+", m.group(1).strip())
        if len(parts) not in (3, 4):
            return None
        rgb = [float(p[:-1]) * 2.55 if p.endswith("%") else float(p) for p in parts[:3]]
        a = 1.0
        if len(parts) == 4:
            a = float(parts[3][:-1]) / 100 if parts[3].endswith("%") else float(parts[3])
        return rgb + [a]
    named = {"white": [255, 255, 255, 1.0], "black": [0, 0, 0, 1.0]}
    return named.get(v)


def resolve(name, theme, depth=0):
    v = theme.get(name)
    if v is None or depth > 10:
        return None
    m = re.fullmatch(r"var\(\s*(--[A-Za-z0-9_-]+)\s*(?:,\s*(.+))?\)", v.strip())
    if m:
        return resolve(m.group(1), theme, depth + 1) or (parse_color(m.group(2)) if m.group(2) else None)
    return parse_color(v)


def blend(top, bottom):
    a = top[3]
    return [top[i] * a + bottom[i] * (1 - a) for i in range(3)] + [1.0]


def luminance(c):
    def ch(x):
        x /= 255
        return x / 12.92 if x <= 0.04045 else ((x + 0.055) / 1.055) ** 2.4
    return 0.2126 * ch(c[0]) + 0.7152 * ch(c[1]) + 0.0722 * ch(c[2])


def ratio(fg, bg):
    a, b = luminance(fg), luminance(bg)
    hi, lo = max(a, b), min(a, b)
    return (hi + 0.05) / (lo + 0.05)


def main():
    args = parse_args(__doc__)
    r = Report("contrast")
    path = os.path.join(args.root, TOKENS)
    if not os.path.isfile(path):
        r.skip(f"{TOKENS} does not exist yet")
    css = re.sub(r"/\*.*?\*/", "", read_text(path) or "", flags=re.S)

    top_level = re.sub(r"@media[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}", "", css)
    light = decls(block_after(top_level, r"(?<![\w\]-]):root"))
    if not light:
        r.fail(TOKENS, "no top-level `:root { … }` block with light values")
    dark_attr = decls(block_after(css, r""":root\[data-theme=["']?dark["']?\]"""))
    dark_media = decls(block_after(css, r""":root:not\(\[data-theme=["']?light["']?\]\)"""))
    if dark_attr and dark_media and dark_attr != dark_media:
        diff = sorted(k for k in set(dark_attr) | set(dark_media) if dark_attr.get(k) != dark_media.get(k))
        r.fail(TOKENS, "dark values differ between [data-theme=dark] and the prefers-color-scheme block: "
               + ", ".join(diff))
    themes = {"light": light}
    dark = dark_attr or dark_media
    if dark:
        themes["dark"] = {**light, **dark}

    pairs = []
    with open(PAIRS, encoding="utf-8") as fh:
        for n, line in enumerate(fh, 1):
            line = line.split("#", 1)[0].strip()
            if line:
                fg, bg, minimum = line.split()
                pairs.append((n, fg, bg, float(minimum)))

    checked = 0
    for tname, theme in themes.items():
        for n, fg_name, bg_name, minimum in pairs:
            fg, bg = resolve(fg_name, theme), resolve(bg_name, theme)
            if fg is None or bg is None:
                missing = fg_name if fg is None else bg_name
                r.fail(f"{TOKENS} ({tname})", f"{missing} is missing or not a colour "
                       f"(needed by contrast-pairs.txt:{n})")
                continue
            if bg[3] < 1:
                base = resolve("--color-bg", theme) or [255, 255, 255, 1.0]
                bg = blend(bg, base)
            if fg[3] < 1:
                fg = blend(fg, bg)
            checked += 1
            got = ratio(fg, bg)
            if got + 1e-9 < minimum:
                r.fail(f"{TOKENS} ({tname})", f"{fg_name} on {bg_name} = {got:.2f}:1, needs ≥ {minimum}:1")
    r.finish(f"{checked} pairs checked ({', '.join(themes)})")


if __name__ == "__main__":
    main()
