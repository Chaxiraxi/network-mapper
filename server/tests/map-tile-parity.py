"""Compare the original and tiled APIs on an isolated, synthetic long history."""

import argparse
import gzip
import http.client
import json
import math
import os
import ssl
import time
import urllib.parse
from collections import OrderedDict
from pathlib import Path


def cases(grid):
    base = "resolution=17&bbox=6.18,46.79,6.22,46.81"
    movement = "resolution=17&bbox=6.187,46.79,6.227,46.81"
    views = [
        ("initial", "resolution=12"),
        ("zoom", base),
        ("mouvement", movement),
        ("retour", base),
        ("qualite", base + "&quality=1"),
        ("traces", base + "&paths=1"),
        ("meridien", "resolution=18&bbox=179,-1,-179,1"),
        ("detail", "resolution=18&bbox=6.199,46.799,6.201,46.801"),
        ("monde-repete", "resolution=13&bbox=366.1,46.74,366.3,46.86"),
        ("sans-mesures", base + "&operator=99999"),
    ]
    for label, query in views:
        yield label, query + "&adaptive=1" + ("&grid=hex" if grid == "hex" else "")


class TestClient:
    """Only allow a TLS tunnel bound to the local machine."""

    def __init__(self, port, ca_file):
        self.port = port
        self.tls = ssl.create_default_context(cafile=ca_file)
        self.token = None

    def request(self, path, payload=None):
        connection = http.client.HTTPSConnection(
            "127.0.0.1", self.port, context=self.tls, timeout=90
        )
        headers = {"Accept": "application/json", "Accept-Encoding": "gzip"}
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if payload is not None:
            headers["Content-Type"] = "application/json"
        try:
            before = time.monotonic()
            connection.request(
                "POST" if payload is not None else "GET",
                "/api/v1/" + path,
                None if payload is None else json.dumps(payload),
                headers,
            )
            result = connection.getresponse()
            raw = result.read()
            delay = round((time.monotonic() - before) * 1000, 1)
            size = len(raw)
            if result.status not in (200, 204):
                raise RuntimeError(f"{path.split('?')[0]} returned HTTP {result.status}")
            if path.startswith("map?"):
                assert "no-store" in result.getheader("Cache-Control", "")
            if result.getheader("Content-Encoding") == "gzip":
                raw = gzip.decompress(raw)
            return json.loads(raw) if raw else {}, size, delay
        finally:
            connection.close()


def compare(first, second, field=""):
    """Tolerate rounding in rates, never tolerate lost milliseconds."""
    if isinstance(first, dict):
        assert isinstance(second, dict) and first.keys() == second.keys(), field
        for name in first:
            compare(first[name], second[name], field + "/" + name)
    elif isinstance(first, list):
        assert isinstance(second, list) and len(first) == len(second), field
        for i, (a, b) in enumerate(zip(first, second)):
            compare(a, b, field + "/" + str(i))
    elif type(first) is float and type(second) in (int, float):
        assert math.isclose(first, second, rel_tol=1e-12, abs_tol=1e-9), field
    else:
        assert type(first) is type(second) and first == second, field


def rendered_cells(response, cache, offered):
    assert response["transportVersion"] == 1
    seen = set()
    out = []
    reused = 0
    for fragment in response["tiles"]:
        key = fragment["id"]
        assert key not in seen, "fragment returned twice"
        seen.add(key)
        if "cells" in fragment:
            cache[key] = fragment["key"], fragment["cells"]
        else:
            assert key in offered and fragment["key"] == offered[key], "missing fragment"
            reused += 1
        out.extend(cache[key][1])
        cache.move_to_end(key)
    while len(cache) > 64:
        cache.popitem(last=False)
    assert len({c["id"] for c in out}) == len(out), "cell returned twice"
    return sorted(out, key=lambda cell: cell["id"]), reused


def run(client, grid):
    cache = OrderedDict()
    hits = 0
    for label, query in cases(grid):
        offered = {key: value[0] for key, value in cache.items()}
        params = [("transport", "tiles")]
        if label == "initial":
            params.append(("includeExtent", "1"))
        params.extend(("known", name + "." + key) for name, key in offered.items())
        path = "map?" + query
        classic, size, delay = client.request(path)
        new, wire, elapsed = client.request(path + "&" + urllib.parse.urlencode(params))
        for data in (classic, new):
            assert not data["indexing"] and not data["indexFailures"]
        for k in ("revision", "version", "grid", "resolution", "pendingTrips", "pathsTruncated"):
            compare(classic[k], new[k], label + "/" + k)
        compare(classic.get("paths") or [], new.get("paths") or [], label + "/paths")
        if label == "initial":
            compare(classic.get("extent"), new.get("extent"), label + "/extent")
        cells, reused = rendered_cells(new, cache, offered)
        expected = sorted(classic["cells"], key=lambda cell: cell["id"])
        compare(expected, cells, grid + "/" + label)
        if label in ("meridien", "sans-mesures"):
            assert not cells, "expected an empty result for the synthetic fixture"
        else:
            assert cells, "load the 25 synthetic archives before running this test"
        hits += reused
        print(f"{grid:6} {label:15} cells={len(cells):4} reused={reused:3} "
              f"bytes={size}/{wire} ms={delay}/{elapsed}")
    assert hits, "no valid fragments reused"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ca", required=True, help="Development TLS certificate")
    parser.add_argument("--port", default=34643, type=int, help="Local HTTPS tunnel port")
    args = parser.parse_args()
    if not __debug__:
        parser.error("run without -O to keep all checks enabled")
    user = os.environ["NM_BENCH_USER"]
    accounts = json.loads(Path(os.environ["NM_BENCH_CREDENTIALS"]).read_text("utf-8-sig"))
    client = TestClient(args.port, args.ca)
    account, _, _ = client.request("auth/login", {"username": user, "password": accounts[user]})
    client.token = account["token"]
    try:
        assert account["username"] == user and client.token
        for grid in ("square", "hex"):
            run(client, grid)
    finally:
        client.request("auth/logout", {})


if __name__ == "__main__":
    main()
