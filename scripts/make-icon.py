#!/usr/bin/env python3
"""Draws the chill icon (a snowflake on a cool blue tile) as a 512x512 PNG.

Uses only the standard library. Usage: python3 scripts/make-icon.py OUT.png
"""
import math
import struct
import sys
import zlib

SIZE = 512
RADIUS = 112  # corner radius of the tile
TOP, BOTTOM = (79, 195, 247), (21, 101, 192)


def segments():
    c = SIZE / 2
    segs = []
    for k in range(6):
        a = math.pi / 2 + k * math.pi / 3
        dx, dy = math.cos(a), -math.sin(a)
        end = (c + 168 * dx, c + 168 * dy)
        segs.append(((c, c), end, 13))
        for at, length in ((0.5, 62), (0.78, 40)):
            base = (c + 168 * at * dx, c + 168 * at * dy)
            for side in (-1, 1):
                b = a + side * math.pi / 4
                tip = (base[0] + length * math.cos(b), base[1] - length * math.sin(b))
                segs.append((base, tip, 10))
    return segs


def dist(px, py, a, b):
    ax, ay = a
    bx, by = b
    vx, vy = bx - ax, by - ay
    t = max(0.0, min(1.0, ((px - ax) * vx + (py - ay) * vy) / (vx * vx + vy * vy)))
    return math.hypot(px - (ax + t * vx), py - (ay + t * vy))


def tile_alpha(x, y):
    # Rounded square, anti-aliased.
    cx = min(max(x, RADIUS), SIZE - RADIUS)
    cy = min(max(y, RADIUS), SIZE - RADIUS)
    d = math.hypot(x - cx, y - cy)
    return max(0.0, min(1.0, RADIUS + 0.5 - d)) if d else 1.0


def main(out):
    segs = segments()
    rows = []
    for y in range(SIZE):
        row = bytearray([0])
        t = y / (SIZE - 1)
        bg = [round(TOP[i] + (BOTTOM[i] - TOP[i]) * t) for i in range(3)]
        for x in range(SIZE):
            px, py = x + 0.5, y + 0.5
            a = tile_alpha(px, py)
            if a == 0:
                row += bytes(4)
                continue
            cover = 0.0
            for s0, s1, half in segs:
                if abs(px - SIZE / 2) > 240 or abs(py - SIZE / 2) > 240:
                    break
                cover = max(cover, min(1.0, max(0.0, half + 0.5 - dist(px, py, s0, s1))))
                if cover >= 1:
                    break
            rgb = [round(bg[i] + (255 - bg[i]) * cover) for i in range(3)]
            row += bytes(rgb + [round(255 * a)])
        rows.append(bytes(row))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    png = b"\x89PNG\r\n\x1a\n"
    png += chunk(b"IHDR", struct.pack(">IIBBBBB", SIZE, SIZE, 8, 6, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(b"".join(rows), 9))
    png += chunk(b"IEND", b"")
    with open(out, "wb") as f:
        f.write(png)


if __name__ == "__main__":
    main(sys.argv[1])
