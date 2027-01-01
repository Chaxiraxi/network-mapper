#!/usr/bin/env python3
"""Cross-check Go segment boundaries against the independent polygon oracle."""

import collections
import json
import os
import pathlib
import random
import runpy
import subprocess
import tempfile


HERE = pathlib.Path(__file__).resolve().parent
APP = HERE.parent / "app"
fractions = runpy.run_path(str(HERE / "hex-oracle.py"))["fractions"]
BRIDGE = """package main

import (
    "encoding/json"
    "fmt"
    "os"
    "testing"
)

func TestHexProjectionCrossCheck(t *testing.T) {
    f, err := os.Open(os.Getenv("HEX_PROPERTY_INPUT"))
    if err != nil { t.Fatal(err) }
    defer f.Close()
    out, err := os.Create(os.Getenv("HEX_PROPERTY_OUTPUT"))
    if err != nil { t.Fatal(err) }
    defer out.Close()
    enc := json.NewEncoder(out)
    var parts [][5]float64
    if err := json.NewDecoder(f).Decode(&parts); err != nil { t.Fatal(err) }
    for _, p := range parts {
        fragment := mapFragment{a: mapPoint{p[0], p[1]}, b: mapPoint{p[2], p[3]}, start: 0, end: 1}
        weights := map[string]float64{}
        fragment.visitHexRanges(int(p[4]), func(id mapCellID, lo, hi float64) {
            weights[fmt.Sprintf("%d,%d", id.x, id.y)] += hi - lo
        })
        if err := enc.Encode(weights); err != nil { t.Fatal(err) }
    }
}
"""


def examples():
    rng = random.Random(231953508)
    for z in range(23):
        scale = 1 << z
        for i in range(160):
            x, y = rng.random(), rng.random()
            u = max(0, min(1, x + (rng.random() - 0.5) * 10 / scale))
            v = max(0, min(1, y + (rng.random() - 0.5) * 10 / scale))
            match i % 15:
                case 1:
                    u, v = x, y
                case 2:
                    u = x
                case 3:
                    v = y
                case 4:
                    x, y = 0.0, 0.0
                    u, v = min(1, 0.7 / scale), min(1, 1.12 / scale)
                case 5:
                    x = u = 1.0
                    v = y
                case 6:
                    x = u = 0.0
                    v = y
            yield x, y, u, v, z


def project(cases):
    with tempfile.TemporaryDirectory() as tmp:
        folder = pathlib.Path(tmp)
        bridge = folder / "hex_crosscheck_test.go"
        bridge.write_text(BRIDGE, encoding="utf-8")
        inputs, outputs = folder / "segments.json", folder / "areas.jsonl"
        inputs.write_text(json.dumps(cases), encoding="utf-8")
        overlay = folder / "overlay.json"
        replace = {"Replace": {str(APP / bridge.name): str(bridge)}}
        overlay.write_text(json.dumps(replace), encoding="utf-8")
        env = dict(os.environ, HEX_PROPERTY_INPUT=str(inputs), HEX_PROPERTY_OUTPUT=str(outputs))
        subprocess.run(
            ["go", "test", "-overlay", str(overlay), "-count=1", "-run", "^TestHexProjectionCrossCheck$", "."],
            check=True, cwd=APP, env=env,
        )
        return [json.loads(line) for line in outputs.read_text("utf-8").splitlines()]


def main():
    cases = list(examples())
    worst = 0.0
    for i, (segment, got) in enumerate(zip(cases, project(cases), strict=True)):
        x, y, u, v, z = segment
        want = collections.defaultdict(float)
        for key, weight in fractions(x, y, u, v, 1 << z):
            want["%d,%d" % key] += weight
        error = max(abs(want[k] - got.get(k, 0)) for k in set(want) | set(got))
        if error > 1e-7 or abs(sum(got.values()) - 1) > 1e-9:
            raise ValueError(f"synthetic case {i}, z={z}, error={error}")
        worst = max(worst, error)
    print(f"OK: {len(cases)} synthetic segments, max absolute error {worst:g}")


if __name__ == "__main__":
    main()
