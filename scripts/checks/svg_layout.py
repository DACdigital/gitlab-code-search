#!/usr/bin/env python3
"""SVG layout check for diagrams (knowledge seed #2; diagram spec GIT-8 §4).

Checks every SVG that contains <text> (standalone .svg files and inline <svg> in .html):
1. it has a viewBox, and every shape and every text box lies inside it;
2. no two text boxes overlap;
3. a text box is either fully inside or fully outside each <rect> (a label never
   straddles a node edge or the group outline);
4. no two <rect>s partially overlap (they are nested or disjoint).

Text width is estimated like the GIT-8 spec: 0.55 em per character, 0.6 em for
font-weight ≥ 600. The box is 1 em high: baseline − 0.8 em … baseline + 0.2 em
(centred on y with dominant-baseline middle/central).
Font size, weight and text-anchor must be attributes on the element or an
ancestor <g> (CSS classes are not read). Supported transforms: translate();
anything under another transform (e.g. scaled icons) is skipped, except text,
which fails because it cannot be measured.
Skips cleanly while no SVG with <text> exists.
"""
import re
from html.parser import HTMLParser

from checklib import Report, parse_args, read_text, walk

EPS = 0.01
NUM = re.compile(r"[-+]?(?:\d*\.\d+|\d+\.?)(?:[eE][-+]?\d+)?")


class Node:
    def __init__(self, tag, attrs, parent, line):
        self.tag, self.attrs, self.parent, self.line = tag, dict(attrs), parent, line
        self.children, self.text = [], ""


class TreeBuilder(HTMLParser):
    """Collects <svg> subtrees from HTML or SVG text (lenient, keeps line numbers)."""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.roots, self.stack = [], []

    def handle_starttag(self, tag, attrs):
        if not self.stack and tag != "svg":
            return
        n = Node(tag, attrs, self.stack[-1] if self.stack else None, self.getpos()[0])
        if self.stack:
            self.stack[-1].children.append(n)
        else:
            self.roots.append(n)
        self.stack.append(n)

    def handle_startendtag(self, tag, attrs):
        self.handle_starttag(tag, attrs)
        if self.stack and self.stack[-1].tag == tag:
            self.stack.pop()

    def handle_endtag(self, tag):
        if tag in [n.tag for n in self.stack]:
            while self.stack:
                if self.stack.pop().tag == tag:
                    break

    def handle_data(self, data):
        if self.stack:
            self.stack[-1].text += data


def inherited(node, name, default=None):
    while node is not None:
        if name in node.attrs:
            return node.attrs[name]
        style = node.attrs.get("style", "")
        m = re.search(r"(?:^|;)\s*" + re.escape(name) + r"\s*:\s*([^;]+)", style)
        if m:
            return m.group(1).strip()
        node = node.parent
    return default


def num(v, default=0.0):
    if v is None:
        return default
    m = NUM.match(v.strip())
    return float(m.group(0)) if m else default


def offset(node, root):
    """Sum of translate() on ancestors up to root; None if another transform is involved."""
    dx = dy = 0.0
    n = node
    while n is not None and n is not root:
        t = n.attrs.get("transform")
        if t:
            parts = re.findall(r"(\w+)\s*\(([^)]*)\)", t)
            for fn, args in parts:
                if fn != "translate":
                    return None
                v = [float(x) for x in NUM.findall(args)] + [0.0]
                dx, dy = dx + v[0], dy + v[1]
        n = n.parent
    return dx, dy


def path_points(d):
    pts, x, y, sx, sy = [], 0.0, 0.0, 0.0, 0.0
    for cmd, args in re.findall(r"([MmLlHhVvCcSsQqTtAaZz])([^MmLlHhVvCcSsQqTtAaZz]*)", d):
        v = [float(a) for a in NUM.findall(args)]
        rel = cmd.islower()
        c = cmd.upper()
        step = {"M": 2, "L": 2, "T": 2, "H": 1, "V": 1, "C": 6, "S": 4, "Q": 4, "A": 7, "Z": 0}[c]
        if c == "Z":
            x, y = sx, sy
            continue
        for i in range(0, len(v) - step + 1, step):
            a = v[i:i + step]
            if c == "H":
                x = x + a[0] if rel else a[0]
            elif c == "V":
                y = y + a[0] if rel else a[0]
            else:
                ex, ey = a[-2], a[-1]
                x, y = (x + ex, y + ey) if rel else (ex, ey)
            if c == "M" and i == 0:
                sx, sy = x, y
            pts.append((x, y))
    return pts


def overlap(a, b):
    return min(a[2], b[2]) - max(a[0], b[0]) > EPS and min(a[3], b[3]) - max(a[1], b[1]) > EPS


def contains(outer, inner):
    return (inner[0] >= outer[0] - EPS and inner[1] >= outer[1] - EPS
            and inner[2] <= outer[2] + EPS and inner[3] <= outer[3] + EPS)


def text_lines(t):
    """Yield (node, string, x, y) per rendered line of a <text> (tspans with x/y/dy start a new line)."""
    x, y = num(t.attrs.get("x")), num(t.attrs.get("y"))
    own = t.text.strip()
    if own:
        yield t, own, x, y
    for s in t.children:
        if s.tag != "tspan":
            continue
        if "x" in s.attrs:
            x = num(s.attrs["x"])
        if "y" in s.attrs:
            y = num(s.attrs["y"])
        y += num(s.attrs.get("dy"))
        x += num(s.attrs.get("dx"))
        if s.text.strip():
            yield s, " ".join(s.text.split()), x, y


def check_svg(svg, rel, r):
    where = f"{rel}:{svg.line}"
    vb = [float(v) for v in NUM.findall(svg.attrs.get("viewbox", ""))]
    if len(vb) != 4:
        r.fail(where, "diagram <svg> has no valid viewBox")
        return 0
    view = (vb[0], vb[1], vb[0] + vb[2], vb[1] + vb[3])
    rects, texts, shapes = [], [], []

    def visit(n):
        for c in n.children:
            if c.tag in ("defs", "marker", "symbol", "clippath", "mask", "pattern", "title", "desc", "style"):
                continue
            off = offset(c, svg)
            if off is None:
                if c.tag == "text" or any(x.tag == "text" for x in iter_all(c)):
                    r.fail(f"{rel}:{c.line}", "text under a non-translate transform cannot be measured")
                continue
            dx, dy = off
            a = c.attrs
            if c.tag in ("rect", "svg", "image", "foreignobject") and c is not svg:
                x, y = num(a.get("x")) + dx, num(a.get("y")) + dy
                box = (x, y, x + num(a.get("width")), y + num(a.get("height")))
                rects.append((c, box))
                shapes.append((c, box))
                if c.tag == "svg":
                    continue  # nested icon: its own coordinate system
            elif c.tag == "circle":
                cx, cy, rr = num(a.get("cx")) + dx, num(a.get("cy")) + dy, num(a.get("r"))
                shapes.append((c, (cx - rr, cy - rr, cx + rr, cy + rr)))
            elif c.tag == "ellipse":
                cx, cy = num(a.get("cx")) + dx, num(a.get("cy")) + dy
                rx, ry = num(a.get("rx")), num(a.get("ry"))
                shapes.append((c, (cx - rx, cy - ry, cx + rx, cy + ry)))
            elif c.tag == "line":
                for px, py in ((a.get("x1"), a.get("y1")), (a.get("x2"), a.get("y2"))):
                    shapes.append((c, (num(px) + dx, num(py) + dy) * 2))
            elif c.tag in ("polyline", "polygon"):
                v = [float(t) for t in NUM.findall(a.get("points", ""))]
                for i in range(0, len(v) - 1, 2):
                    shapes.append((c, (v[i] + dx, v[i + 1] + dy) * 2))
            elif c.tag == "path":
                for px, py in path_points(a.get("d", "")):
                    shapes.append((c, (px + dx, py + dy) * 2))
            elif c.tag == "text":
                for node, s, x, y in text_lines(c):
                    fs = num(inherited(node, "font-size"), 16.0)
                    weight = inherited(node, "font-weight", "400")
                    heavy = weight in ("bold", "bolder") or num(weight, 400) >= 600
                    w = len(s) * fs * (0.6 if heavy else 0.55)
                    anchor = inherited(node, "text-anchor", "start")
                    x0 = x + dx - (w / 2 if anchor == "middle" else w if anchor == "end" else 0)
                    base = inherited(node, "dominant-baseline", "")
                    top = y + dy - (fs / 2 if base in ("middle", "central") else 0.8 * fs)
                    texts.append((node, s, (x0, top, x0 + w, top + fs)))
                continue
            visit(c)

    visit(svg)
    if not texts:
        return 0
    for c, box in shapes + [(n, b) for n, _, b in texts]:
        if not contains(view, box):
            label = f'"{c.text.strip()}"' if c.tag in ("text", "tspan") else f"<{c.tag}>"
            r.fail(f"{rel}:{c.line}", f"{label} at {fmt(box)} crosses the viewBox {fmt(view)}")
    for i, (n1, s1, b1) in enumerate(texts):
        for n2, s2, b2 in texts[i + 1:]:
            if overlap(b1, b2):
                r.fail(f"{rel}:{n2.line}", f'text "{s2}" {fmt(b2)} overlaps "{s1}" {fmt(b1)}')
        for rn, rb in rects:
            if overlap(b1, rb) and not contains(rb, b1):
                r.fail(f"{rel}:{n1.line}", f'text "{s1}" {fmt(b1)} straddles the edge of <{rn.tag}> '
                       f"at line {rn.line} {fmt(rb)}")
    for i, (n1, b1) in enumerate(rects):
        for n2, b2 in rects[i + 1:]:
            if overlap(b1, b2) and not contains(b1, b2) and not contains(b2, b1):
                r.fail(f"{rel}:{n2.line}", f"<{n2.tag}> {fmt(b2)} partially overlaps <{n1.tag}> "
                       f"at line {n1.line} {fmt(b1)}")
    return len(texts)


def iter_all(n):
    for c in n.children:
        yield c
        yield from iter_all(c)


def fmt(b):
    return "[" + ", ".join(f"{v:g}" for v in (b[0], b[1], b[2], b[3])) + "]"


def main():
    args = parse_args(__doc__)
    r = Report("svg_layout")
    diagrams = texts = 0
    for rel, ap in walk(args.root, {".svg", ".html", ".htm"}):
        src = read_text(ap)
        if not src or "<text" not in src:
            continue
        tb = TreeBuilder()
        tb.feed(src)
        tb.close()
        for svg in tb.roots:
            if any(n.tag == "text" for n in iter_all(svg)):
                diagrams += 1
                texts += check_svg(svg, rel, r)
    if diagrams == 0:
        r.skip("no SVG diagram with <text> yet")
    r.finish(f"{diagrams} diagram(s), {texts} text boxes inside their viewBox, no overlaps")


if __name__ == "__main__":
    main()
