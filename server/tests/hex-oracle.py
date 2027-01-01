#!/usr/bin/env python3
"""Compare private map cells to direct geometric clipping on a read-only copy."""

import argparse
import collections
import json
import math
import pathlib
import sqlite3
import sys


ROOT3 = math.sqrt(3)
STRIDE = ROOT3 / 2
RADIUS = 1 / ROOT3
NORMALS = ((1, 0), (0.5, STRIDE), (-0.5, STRIDE))


def clipped(x, y, dx, dy):
    """Range of a segment inside the hexagon centered at the origin."""
    low, high = 0.0, 1.0
    for nx, ny in NORMALS:
        start, change = nx * x + ny * y, nx * dx + ny * dy
        if abs(change) < 1e-14:
            if abs(start) > 0.5 + 1e-14:
                return None
            continue
        a, b = (-0.5 - start) / change, (0.5 - start) / change
        low = max(low, min(a, b))
        high = min(high, max(a, b))
        if low >= high:
            return None
    return low, high


def fractions(x, y, u, v, scale):
    """Intersect candidate polygons independently, without sampling midpoints."""
    x, y, u, v = x * scale, y * scale, u * scale, v * scale
    dx, dy = u - x, v - y
    pieces = []
    first = math.ceil((min(y, v) - RADIUS) / STRIDE)
    last = math.floor((max(y, v) + RADIUS) / STRIDE)
    for row in range(first, last + 1):
        offset = (row % 2) / 2
        start_x, end_x = x, u
        if dy:
            enter = (row * STRIDE - RADIUS - y) / dy
            leave = (row * STRIDE + RADIUS - y) / dy
            start_x = x + dx * max(0.0, min(enter, leave))
            end_x = x + dx * min(1.0, max(enter, leave))
        left = math.ceil(min(start_x, end_x) - 0.5 - offset)
        right = math.floor(max(start_x, end_x) + 0.5 - offset)
        for col in range(left, right + 1):
            hit = clipped(x - col - offset, y - row * STRIDE, dx, dy)
            if hit and hit[1] - hit[0] > 1e-12:
                pieces.append((hit[0], hit[1], row, col % scale))
    total = math.fsum(end - start for start, end, _, _ in pieces)
    if math.isclose(total, 1, rel_tol=0, abs_tol=1e-10):
        for start, end, row, col in pieces:
            yield (col, row), end - start
        return
    # A segment may lie exactly along an edge or at a common vertex.
    # Intersections with closed polygons overlap there. Use the lower row
    # and then the lower wrapped column to count the shared duration once.
    current = set()
    endpoints = collections.defaultdict(list)
    for idx, (start, end, row, col) in enumerate(pieces):
        endpoints[start].append((True, (row, col, idx)))
        endpoints[end].append((False, (row, col, idx)))
    last = covered = 0.0
    for end, updates in sorted(endpoints.items()):
        if current and end > last:
            row, col, _ = min(current)
            yield (col, row), end - last
            covered += end - last
        for add, item in updates:
            if add:
                current.add(item)
            else:
                current.remove(item)
        last = end
    if abs(covered - 1) > 1e-8:
        raise ValueError("incomplete polygon coverage")


def summarize(db, zoom):
    if db.execute("SELECT COUNT(DISTINCT account_id), COUNT(DISTINCT device_id), "
                  "MIN(device_id <> '') FROM map_segments").fetchone() != (1, 1, 1):
        raise ValueError("use a copy with one account and one attributed device")
    cells = collections.defaultdict(lambda: collections.defaultdict(lambda: [0.0, 0.0]))
    observed = lost = count = 0
    records = db.execute("SELECT uuid, x0, y0, x1, y1, end_ms-start_ms, outage FROM map_segments")
    for uuid, x, y, u, v, ms, outage in records:
        observed += ms
        lost += ms * outage
        count += 1
        for key, share in fractions(x, y, u, v, 1 << zoom):
            data = cells[key][uuid]
            data[0] += share * ms
            data[1] += share * ms * outage
    areas = {}
    measured, down = 0.0, 0.0
    for (i, j), trips in cells.items():
        elapsed = math.fsum(t for t, _ in trips.values())
        offline = math.fsum(d for _, d in trips.values())
        measured += elapsed
        down += offline
        areas[f"h/{zoom}/{i}/{j}"] = {
            "observedMs": math.floor(elapsed + 0.5),
            "outageMs": math.floor(offline + 0.5),
            "rate": offline / elapsed,
            "meanTripRate": math.fsum(d / t for t, d in trips.values()) / len(trips),
            "trips": len(trips),
            "affectedTrips": sum(d > 0 for _, d in trips.values()),
        }
    if abs(measured - observed) > 0.01 or abs(down - lost) > 0.01:
        raise ValueError("global duration not conserved")
    print(f"z={zoom} segments={count} cells={len(cells)} observed_ms={observed:.3f} offline_ms={lost:.3f}")
    return areas


def compare(areas, response):
    actual = {cell["id"]: cell for cell in response["cells"]}
    if len(actual) != len(response["cells"]) or set(areas) != set(actual):
        raise ValueError(f"cell count or identity differs ({len(areas)} expected, {len(actual)} distinct)")
    max_error = collections.defaultdict(float)
    for key, expected in areas.items():
        for metric, want in expected.items():
            got = actual[key][metric]
            if not isinstance(got, (int, float)) or not math.isfinite(got):
                raise ValueError(f"{metric} not numeric")
            max_error[metric] = max(max_error[metric], abs(want - got))
    print("largest absolute differences", dict(max_error))
    for metric, error in max_error.items():
        tolerance = 1 if metric.endswith("Ms") else 1e-7 if metric in ("rate", "meanTripRate") else 0
        if error > tolerance:
            raise ValueError(f"{metric} outside tolerance")
    print("comparison OK")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("database", type=pathlib.Path)
    parser.add_argument("--zoom", type=int, choices=range(1, 21), default=12)
    parser.add_argument("--compare", action="store_true", help="read a private map response from stdin")
    args = parser.parse_args()
    path = args.database.resolve().as_uri()
    with sqlite3.connect(f"{path}?mode=ro&immutable=1", uri=True) as db:
        expected = summarize(db, args.zoom)
    if args.compare:
        compare(expected, json.load(sys.stdin))


if __name__ == "__main__":
    main()
