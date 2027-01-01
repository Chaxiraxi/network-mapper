#!/usr/bin/env python3
"""Measure neighboring-cell throughput estimates on a consistent, offline SQLite copy."""

import argparse
import bisect
import collections
import csv
import io
import json
import math
import pathlib
import re
import sqlite3
import statistics
import time
import zipfile
from dataclasses import dataclass

DAY_MS = 86_400_000
SAME_PHASE_MS = 21_000
SAME_TRIP_MS = 30 * 60_000
OTHER_TRIP_MS = 7 * DAY_MS
SIGNAL_FRESH_MS = 3_000
OPERATOR = re.compile(r"[0-9]{5,6}\Z")
csv.field_size_limit(4 * 1024**2)


@dataclass(frozen=True)
class Signal:
    measured_ms: int
    operator: str
    technology: tuple
    dbm: int


@dataclass(frozen=True)
class Sample:
    account: str
    trip: str
    device: str
    operator: str
    time_ms: float
    bounds: tuple
    kind: str
    value: float
    signal: Signal | None
    row_id: int

    @property
    def center(self):
        a, b, c, d = self.bounds
        return (a + c) / 2, (b + d) / 2


def signals_by_trip(db):
    result = {}
    ages = []
    total, fresh = 0, 0
    for account, trip, start, end, origin in db.execute(
        "SELECT account_id,uuid,started_ms,json_extract(summary,'$.endedUtcMs'),"
        "json_extract(detail,'$.timeOriginMs') FROM trips"
    ):
        archive = b"".join(
            chunk
            for (chunk,) in db.execute(
                "SELECT content FROM archive_chunks WHERE account_id=? AND uuid=? ORDER BY chunk",
                (account, trip),
            )
        )
        if not archive:
            continue
        samples = []
        with zipfile.ZipFile(io.BytesIO(archive)) as zip_file:
            names = zip_file.namelist()
            with zip_file.open(next(p for p in names if p.endswith("/metadata.json"))) as source:
                meta = json.load(source)
            profile = meta.get("profile", {})
            if isinstance(profile, str):
                profile = json.loads(profile)
            elapsed_start = profile.get("startedElapsedNanos", -1) // 1_000_000
            with zip_file.open(next(p for p in names if p.endswith("/observations.csv"))) as source:
                reader = csv.reader(io.TextIOWrapper(source, encoding="utf-8", newline=""), strict=True)
                next(reader)
                for index, row in enumerate(reader):
                    if index == 0:
                        offset = start - elapsed_start if 0 <= elapsed_start <= origin and origin - elapsed_start <= end - start else int(row[1]) - origin
                    if row[3] != "sample":
                        continue
                    event = json.loads(row[-1])
                    dbm = event.get("signalDbm")
                    age = event.get("signalAgeMs")
                    if not isinstance(dbm, int) or not -160 <= dbm <= -20:
                        continue
                    total += 1
                    if not isinstance(age, int) or age < 0:
                        continue
                    ages.append(age)
                    op = str(event.get("operator", ""))
                    radio = event.get("radioType")
                    if age > SIGNAL_FRESH_MS or not isinstance(radio, int) or radio <= 0 or not OPERATOR.fullmatch(op):
                        continue
                    fresh += 1
                    actual = offset + int(row[2]) // 1_000_000 - age
                    samples.append(Signal(actual, op, (radio, event.get("displayType", -1)), dbm))
        by_operator = collections.defaultdict(list)
        for sample in samples:
            by_operator[sample.operator].append(sample)
        for op, values in by_operator.items():
            values.sort(key=lambda x: x.measured_ms)
            result[account, trip, op] = [x.measured_ms for x in values], values
    p95 = statistics.quantiles(ages, n=100, method="inclusive")[94] if len(ages) > 1 else None
    print(f"radio samples={total}, known-age={len(ages)}, age-p95-ms={p95}, fresh-known-tech/operator={fresh}")
    return result


def closest_signal(series, at):
    if series is None:
        return None
    times, values = series
    pos = bisect.bisect_left(times, at)
    candidate = min(values[max(0, pos - 1):pos + 1], key=lambda x: abs(x.measured_ms - at), default=None)
    return candidate if candidate is not None and abs(candidate.measured_ms - at) <= SIGNAL_FRESH_MS else None


def read_samples(db, signals):
    query = (
        "SELECT account_id,uuid,device_id,operator_id,start_ms,end_ms,"
        "min_x,min_y,max_x,max_y,kind,value,id FROM map_quality_samples "
        "WHERE kind IN ('download','upload') ORDER BY id"
    )
    for account, trip, device, operator, start, end, x1, y1, x2, y2, kind, value, row_id in db.execute(query):
        if not device or not OPERATOR.fullmatch(operator) or end <= start or not math.isfinite(value) or value < 0:
            continue
        at = (start + end) / 2
        signal = closest_signal(signals.get((account, trip, operator)), at)
        yield Sample(account, trip, device, operator, at, (x1, y1, x2, y2), kind, value, signal, row_id)


def distance(x, y, xx, yy):
    lat = math.atan(math.sinh(math.pi * (1 - 2 * y)))
    other = math.atan(math.sinh(math.pi * (1 - 2 * yy)))
    arc = math.sin((other - lat) / 2)**2 + math.cos(lat) * math.cos(other) * math.sin(math.pi * (x - xx))**2
    return 12_742_000 * math.asin(min(1, math.sqrt(arc)))


def score(value, kind):
    return min(100, 100 * math.log1p(value) / math.log1p(50 if kind == "download" else 10))


def locate(sample, n):
    x1, y1, x2, y2 = sample.bounds
    cell = lambda x, y: (max(0, min(n - 1, int(x * n))), max(0, min(n - 1, int(y * n))))
    first = cell(x1, y1)
    return first if first == cell(x2, y2) else None


def summarize(records, denominator):
    if not records:
        return f"pairs=0/{denominator}"
    columns = list(zip(*records))
    return (
        f"pairs={len(records)}/{denominator}; score MAE={statistics.mean(columns[0]):.2f}→{statistics.mean(columns[1]):.2f}; "
        f"median abs Mbit/s={statistics.median(columns[2]):.2f}→{statistics.median(columns[3]):.2f}"
    )


def evaluate(rows, z, late_start):
    n = 2**z
    buckets = collections.defaultdict(list)
    for sample in rows:
        cell = locate(sample, n)
        if cell is not None:
            buckets[sample.account, sample.device, sample.operator, sample.kind, *cell].append(sample)
    observations = collections.Counter()
    results = collections.defaultdict(list)
    signal_pairs = collections.Counter()
    for (account, device, operator, kind, x, y), targets in buckets.items():
        cx, cy = (x + .5) / n, (y + .5) / n
        adjacent = []
        for dx in (-1, 0, 1):
            for dy in (-1, 0, 1):
                if (dx, dy) == (0, 0):
                    continue
                key = account, device, operator, kind, (x + dx) % n, y + dy
                for source in buckets.get(key, ()):
                    dist = distance(cx, cy, *source.center)
                    if dist <= 1000:
                        adjacent.append((source, dist))
        for target in targets:
            late = late_start is not None and target.time_ms >= late_start
            observations[kind, "all"] += 1
            observations[kind, "late"] += late
            base = []
            for source, dist in adjacent:
                age = abs(source.time_ms - target.time_ms)
                same = source.trip == target.trip
                # The cell is already held out. Suppress likely seconds of
                # the same phase when assessing transfer to unknown data.
                if (same and not SAME_PHASE_MS <= age <= SAME_TRIP_MS) or (not same and age > OTHER_TRIP_MS):
                    continue
                base.append((not same, dist, age, source))
            if not base:
                continue
            priority = not any(not row[0] for row in base)
            nearest = min(base, key=lambda row: (*row[:3], row[3].row_id))[3].value
            median = statistics.median(row[3].value for row in base if row[0] == priority)

            def record(name, estimate, reference=nearest):
                results[kind, name].append((abs(score(reference, kind) - score(target.value, kind)),
                                            abs(score(estimate, kind) - score(target.value, kind)),
                                            abs(reference - target.value), abs(estimate - target.value)))

            record("all", median)
            if late:
                record("late", median)
                past = [row for row in base if row[3].time_ms < target.time_ms]
                if past:
                    level = min(row[0] for row in past)
                    nearest_past = min(past, key=lambda row: (*row[:3], row[3].row_id))[3].value
                    record("late past donors only", statistics.median(row[3].value for row in past if row[0] == level), nearest_past)
            for name, limited in (
                ("radius 300m", [row for row in base if row[1] <= 300]),
                ("age 15min/3d", [row for row in base if row[2] <= (3 * DAY_MS if row[0] else SAME_TRIP_MS / 2)]),
            ):
                if limited:
                    level = min(row[0] for row in limited)
                    record(name, statistics.median(row[3].value for row in limited if row[0] == level))
            if target.signal is not None:
                comparable = [row for row in base if row[3].signal is not None and row[3].signal.technology == target.signal.technology]
                if comparable:
                    signal_pairs[kind] += 1
                # Unknown radio never serves as a reason to reject a donor.
                rejected_ids = {row[3].row_id for row in comparable if abs(row[3].signal.dbm - target.signal.dbm) > 15}
                filtered = [row for row in base if row[3].row_id not in rejected_ids]
                if comparable and filtered:
                    level = min(row[0] for row in filtered)
                    record("signal <=15dB on known pairs", statistics.median(row[3].value for row in filtered if row[0] == level))
                    record("signal comparable baseline", median)
    for kind in ("download", "upload"):
        print(f"z{z} {kind}, same-tech radio pairs={signal_pairs[kind]}")
        for key in ("all", "late", "late past donors only", "radius 300m", "age 15min/3d", "signal comparable baseline", "signal <=15dB on known pairs"):
            denominator = observations[kind, "late" if key.startswith("late") else "all"]
            print(f"  {key}: {summarize(results[kind, key], denominator)}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=pathlib.Path, help="path to an offline, consistent SQLite backup")
    args = parser.parse_args()
    uri = args.snapshot.resolve(strict=True).as_uri() + "?mode=ro&immutable=1"
    start = time.monotonic()
    with sqlite3.connect(uri, uri=True) as db:
        db.execute("PRAGMA query_only=ON")
        if db.execute("PRAGMA quick_check").fetchone() != ("ok",):
            raise SystemExit("Snapshot integrity check failed")
        signals = signals_by_trip(db)
        rows = list(read_samples(db, signals))
        print(f"Throughput windows={len(rows)}, trips={len({(r.account, r.trip) for r in rows})}, "
              f"known fresh signals={sum(r.signal is not None for r in rows)}")
        trip_start = {}
        for sample in rows:
            key = sample.account, sample.trip
            trip_start[key] = min(trip_start.get(key, math.inf), sample.time_ms)
        times = sorted(trip_start.values())
        late_start = times[2 * len(times) // 3] if times else None
        for zoom in (15, 17, 19):
            evaluate(rows, zoom, late_start)
    print(f"Elapsed {time.monotonic() - start:.2f}s")


if __name__ == "__main__":
    main()
