#!/usr/bin/env python3
"""Prints the raven of raven.svg as Swift path calls, mirrored (beak to the left).

The numbers go into Sources/PreenUI/PreenMark.swift and Tools/make-icon.swift.
Units: the 430 box of the drawing is 1, the origin is the middle of the bird, y is down.
Usage: raven-path.py [--straight]
"""
import math
import re
import sys

BOX = 430.0
# The visible strokes of the drawing: (path data, shift x, shift y).
STROKES = [
    ("M-18.232-17.262-32.16-2.924l22.5 23.162h39.32", 229.66, 354.762),
    ("m-2.16-20.12-22.5 22.805 22.5 22.804h24.32", 262.16, 349.511),
    ("M338.31 231.284c7.391 1.955 15.528 1.103 22.672-3.022l-20.934-36.387v.032m-.052-1.11"
     "c7.285 3.594 17.442 5.812 28.978-.543l-34.2-59.509m4.272-39.76c-.841-23.183-20.845-41.504"
     "-44.485-39.735-18.656 1.396-34.061 15.124-37.588 33.497l-21.757 80.455m99.386-34.485 "
     "4.407-35.884a42 42 0 0 0 .037-3.848m-103.83 74.217L22.001 378.417l29.699 4.242a40 40 0 0 0 "
     "33.941-11.313l16.734-16.735 139.18-25.414c50.285-9.182 88.444-48.903 96.755-97.913", 0, 0),
    ("m80.676-26.741-40.63 40.63a40 40 0 0 1-43.785 8.59l-15.048-6.326M28.29-30.925l-50.132 "
     "50.133a40 40 0 0 1-43.786 8.59l-11.526-4.845", 189.672, 269.945),
]
# The beak: filled and stroked.
BEAK = ("M337.671 107.184 408 95.387l-12.371-16.018a30 30 0 0 0-21.727-11.594l-45.276-3.049", 0, 0)

TOKEN = re.compile(r"[MmLlHhVvCcAa]|-?(?:\d+\.?\d*|\.\d+)(?:e-?\d+)?")
COUNT = {"M": 2, "L": 2, "H": 1, "V": 1, "C": 6, "A": 7}


def arc(x0, y0, rx, ry, phi, large, sweep, x, y):
    """An SVG arc as cubic curves: a list of (c1x, c1y, c2x, c2y, x, y)."""
    if rx == 0 or ry == 0:
        return [(x0, y0, x, y, x, y)]
    phi = math.radians(phi)
    cp, sp = math.cos(phi), math.sin(phi)
    dx, dy = (x0 - x) / 2, (y0 - y) / 2
    x1, y1 = cp * dx + sp * dy, -sp * dx + cp * dy
    rx, ry = abs(rx), abs(ry)
    lam = x1 * x1 / (rx * rx) + y1 * y1 / (ry * ry)
    if lam > 1:
        rx, ry = rx * math.sqrt(lam), ry * math.sqrt(lam)
    num = rx * rx * ry * ry - rx * rx * y1 * y1 - ry * ry * x1 * x1
    den = rx * rx * y1 * y1 + ry * ry * x1 * x1
    k = math.sqrt(max(0.0, num / den)) * (-1 if large == sweep else 1)
    cx1, cy1 = k * rx * y1 / ry, -k * ry * x1 / rx
    cx, cy = cp * cx1 - sp * cy1 + (x0 + x) / 2, sp * cx1 + cp * cy1 + (y0 + y) / 2

    def ang(ux, uy, vx, vy):
        a = math.atan2(ux * vy - uy * vx, ux * vx + uy * vy)
        return a

    t1 = ang(1, 0, (x1 - cx1) / rx, (y1 - cy1) / ry)
    dt = ang((x1 - cx1) / rx, (y1 - cy1) / ry, (-x1 - cx1) / rx, (-y1 - cy1) / ry)
    if not sweep and dt > 0:
        dt -= 2 * math.pi
    if sweep and dt < 0:
        dt += 2 * math.pi
    n = max(1, math.ceil(abs(dt) / (math.pi / 2) - 1e-9))
    out, step = [], dt / n
    t = 4 / 3 * math.tan(step / 4)
    for i in range(n):
        a, b = t1 + i * step, t1 + (i + 1) * step

        def pt(th):
            return (cx + rx * math.cos(th) * cp - ry * math.sin(th) * sp,
                    cy + rx * math.cos(th) * sp + ry * math.sin(th) * cp)

        def der(th):
            return (-rx * math.sin(th) * cp - ry * math.cos(th) * sp,
                    -rx * math.sin(th) * sp + ry * math.cos(th) * cp)

        (ax, ay), (bx, by) = pt(a), pt(b)
        (dax, day), (dbx, dby) = der(a), der(b)
        out.append((ax + t * dax, ay + t * day, bx - t * dbx, by - t * dby, bx, by))
    return out


def parse(data, sx, sy):
    """Path data as a list of ('M'|'L', x, y) and ('C', c1x, c1y, c2x, c2y, x, y), absolute."""
    tok = TOKEN.findall(data)
    ops, i, cmd, x, y = [], 0, None, 0.0, 0.0
    while i < len(tok):
        if tok[i].isalpha():
            cmd = tok[i]
            i += 1
        up, rel = cmd.upper(), cmd.islower()
        a = [float(v) for v in tok[i:i + COUNT[up]]]
        i += COUNT[up]
        if up == "M":
            x, y = (x + a[0], y + a[1]) if rel else (a[0], a[1])
            ops.append(("M", x, y))
            cmd = "l" if rel else "L"
        elif up == "L":
            x, y = (x + a[0], y + a[1]) if rel else (a[0], a[1])
            ops.append(("L", x, y))
        elif up == "H":
            x = x + a[0] if rel else a[0]
            ops.append(("L", x, y))
        elif up == "V":
            y = y + a[0] if rel else a[0]
            ops.append(("L", x, y))
        elif up == "C":
            p = [(x if rel else 0) + a[0], (y if rel else 0) + a[1], (x if rel else 0) + a[2],
                 (y if rel else 0) + a[3], (x if rel else 0) + a[4], (y if rel else 0) + a[5]]
            ops.append(("C", *p))
            x, y = p[4], p[5]
        elif up == "A":
            ex, ey = (x + a[5], y + a[6]) if rel else (a[5], a[6])
            for c in arc(x, y, a[0], a[1], a[2], a[3] != 0, a[4] != 0, ex, ey):
                ops.append(("C", *c))
            x, y = ex, ey
    return [(o[0], *[v + (sx if n % 2 == 0 else sy) for n, v in enumerate(o[1:])]) for o in ops]


def main():
    mirror = "--straight" not in sys.argv
    strokes = [op for d in STROKES for op in parse(*d)]
    beak = parse(*BEAK)
    xs = [v for o in strokes + beak for v in o[1::2]]
    ys = [v for o in strokes + beak for v in o[2::2]]
    mx, my = (min(xs) + max(xs)) / 2, (min(ys) + max(ys)) / 2

    def n(o):
        vals = []
        for k, v in enumerate(o[1:]):
            if k % 2 == 0:
                v = (v - mx) / BOX
                vals.append(-v if mirror else v)
            else:
                vals.append((v - my) / BOX)
        return vals

    def emit(name, ops):
        print(f"    // {name}")
        for o in ops:
            v = [f"{t:.4f}" for t in n(o)]
            if o[0] == "M":
                print(f"    p.move(to: CGPoint(x: {v[0]}, y: {v[1]}))")
            elif o[0] == "L":
                print(f"    p.addLine(to: CGPoint(x: {v[0]}, y: {v[1]}))")
            else:
                print(f"    p.addCurve(to: CGPoint(x: {v[4]}, y: {v[5]}), control1: CGPoint(x: {v[0]}, y: {v[1]}), "
                      f"control2: CGPoint(x: {v[2]}, y: {v[3]}))")

    emit("strokes", strokes)
    emit("beak", beak)
    print(f"    // size of the bird: {(max(xs) - min(xs)) / BOX:.4f} x {(max(ys) - min(ys)) / BOX:.4f}, "
          f"stroke {12 / BOX:.4f}")


main()
