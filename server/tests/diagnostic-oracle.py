#!/usr/bin/env python3
"""Check a single phone's all-time, world-cell diagnostic on an offline SQLite copy."""

import argparse
import json
import math
import pathlib
import sqlite3
import statistics
import sys


def summarize(db):
    # No location, device or account identifier leaves SQLite. Ignore unassigned imports.
    devices = db.execute("""
        SELECT count(*) FROM (
            SELECT DISTINCT account_id, device_id FROM map_segments WHERE device_id <> ''
        )""").fetchone()[0]
    if devices != 1:
        raise ValueError("The reference requires exactly one mapped phone")
    observed, lost, trips, affected = db.execute("""
        SELECT sum(end_ms-start_ms), sum((end_ms-start_ms)*outage),
               count(DISTINCT uuid), count(DISTINCT CASE WHEN outage=1 THEN uuid END)
        FROM map_segments WHERE device_id <> ''""").fetchone()
    if not observed or not 0 <= lost <= observed:
        raise ValueError("Invalid observation durations")
    # The same incident may leave and re-enter the mapped area. Keep its observed parts.
    durations = [row[0] for row in db.execute("""
        SELECT sum(min(m.end_ms, e.end_ms) - max(m.start_ms, e.start_ms)) AS duration
        FROM map_quality_episodes e JOIN map_segments m
          ON m.account_id=e.account_id AND m.uuid=e.uuid
         AND m.start_ms<e.end_ms AND m.end_ms>e.start_ms
        WHERE m.outage=1 AND m.device_id <> ''
        GROUP BY e.account_id, e.uuid, e.start_ms ORDER BY duration""")]
    if not math.isclose(math.fsum(durations), lost, abs_tol=1):
        raise ValueError("The episode index does not represent all mapped outage time")
    count = len(durations)
    frequency = count * 3_600_000 / observed if observed >= 60_000 else None
    measures = dict(db.execute("""
        WITH phone AS (SELECT DISTINCT account_id,device_id FROM map_segments WHERE device_id <> '')
        SELECT kind, CASE WHEN kind='latency' THEN avg(value)
                          ELSE sum(value*(end_ms-start_ms))/sum(end_ms-start_ms) END
        FROM map_quality_samples JOIN phone USING(account_id,device_id)
        WHERE end_ms>start_ms GROUP BY kind"""))
    directions = [min(1, math.log1p(measures[kind]) / math.log1p(target))
                  for kind, target in (("download", 50), ("upload", 10)) if kind in measures]
    parts = []
    if directions:
        parts.append((50, statistics.mean(directions)))
    if "latency" in measures:
        parts.append((30, max(0, math.log10(300 / max(30, measures["latency"])))))
    if frequency is not None:
        parts.append((20, 1 / (1 + frequency / 6)))
    availability = 1 - lost / observed
    base = sum(w * v for w, v in parts) / sum(w for w, _ in parts) if parts else 1
    return {
        "observedMs": math.floor(observed + .5), "outageMs": math.floor(lost + .5),
        "diagnosticDetails": {
            "trips": trips, "affectedTrips": affected, "outageCount": count,
            "outagesPerHour": frequency,
            "medianOutageMs": statistics.median(durations) if durations else None,
            "p95OutageMs": math.floor(durations[math.ceil(.95 * count) - 1] + .5) if durations else None,
        },
        "quality": {
            "downloadMbps": measures.get("download"), "uploadMbps": measures.get("upload"),
            "idleLatencyMs": measures.get("latency"), "score": 100 * availability * base,
        },
    }


def check(expected, actual, prefix=""):
    for field, value in expected.items():
        name = prefix + field
        if not isinstance(actual, dict) or field not in actual:
            raise ValueError(f"Missing field {name}")
        other = actual[field]
        if isinstance(value, dict):
            check(value, other, name + ".")
        elif value is None and other is None:
            continue
        elif value is None or type(other) not in (int, float) or not math.isclose(value, other, abs_tol=.001):
            raise ValueError(f"Mismatch in {name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=pathlib.Path, help="consistent, offline SQLite copy")
    parser.add_argument("--compare", action="store_true", help="compare against API JSON read on stdin")
    args = parser.parse_args()
    uri = args.snapshot.resolve(strict=True).as_uri() + "?mode=ro&immutable=1"
    with sqlite3.connect(uri, uri=True) as db:
        db.execute("PRAGMA query_only=ON")
        if db.execute("PRAGMA quick_check").fetchone() != ("ok",):
            raise ValueError("Snapshot integrity check failed")
        expected = summarize(db)
    if args.compare:
        data = json.load(sys.stdin)
        if not isinstance(data, dict):
            raise ValueError("Expected a comparison object")
        check(expected, data.get("summary", data))
        print("Diagnostic matches the offline reference")
    else:
        print(json.dumps(expected, indent=2, allow_nan=False))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, sqlite3.Error) as error:
        sys.exit(str(error))
