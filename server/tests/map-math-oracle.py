"""Check deterministic, synthetic map fixtures against independent formulas.

Only Node and the Python standard library are required. No HTTP or trip archive.
The reference computes per-device results before encoding worker inputs, using
different algebraic forms for latency, stability and the time-normalized gap.
"""

import json
import math
import random
import statistics
import subprocess
from pathlib import Path

WEB = Path(__file__).resolve().parents[1] / "app" / "web"


def average(samples):
    present = [sample for sample in samples if sample is not None]
    return statistics.fmean(present) if present else None


def independent_score(online, offline, download, upload, latency, incidents, is_estimate):
    elapsed = online + offline
    assert elapsed > 0
    coefficients = []
    for speed, target in ((download, 50), (upload, 10)):
        if speed is not None:
            coefficients.append(100 * math.log(1 + min(speed, target), 1 + target))
    bandwidth = average(coefficients)
    responsiveness = None
    if latency is not None:
        responsiveness = 100 * math.log10(300 / min(max(latency, 30), 300))
    stability = None
    if elapsed >= 60_000 and incidents is not None:
        stability = 100 * elapsed / (elapsed + 600_000 * incidents)
    valid = [
        (value, fraction)
        for value, fraction in ((bandwidth, 5), (responsiveness, 3), (stability, 2))
        if value is not None
    ]
    available = online / elapsed
    base = sum(v * w for v, w in valid) / sum(w for _, w in valid) if valid else 100
    return {
        "score": available * base,
        "availability": available,
        "throughputScore": bandwidth,
        "latencyScore": responsiveness,
        "stabilityScore": stability,
        "downloadMbps": download,
        "uploadMbps": upload,
        "idleLatencyMs": latency,
        "outageCount": incidents,
        "availabilityOnly": not valid,
        "partial": len(coefficients) < 2 or len(valid) < 3,
        "estimated": any(is_estimate),
        "estimatedDownload": is_estimate[0],
        "estimatedUpload": is_estimate[1],
    }


def independent_quality(devices):
    measurements = [dev["quality"] for dev in devices if dev["id"] is not None]
    if not measurements:
        return {}
    summary = {}
    for key in measurements[0]:
        values = [q[key] for q in measurements]
        if key == "availabilityOnly":
            summary[key] = all(values)
        elif key == "outageCount":
            summary[key] = sum(values) if None not in values else None
        elif any(type(v) is bool for v in values):
            summary[key] = any(values)
        else:
            summary[key] = average(values)
    return summary


def expected_cell(devices):
    totals = []
    means = []
    passages = []
    rows = []
    all_known = all(d["quality"]["outageCount"] is not None for d in devices)
    for phone in devices:
        trips = phone["trips"]
        passages.extend(trips)
        if phone["id"] is not None:
            totals.append(sum(t["lost"] for t in trips) / sum(t["duration"] for t in trips))
            means.append(average(t["lost"] / t["duration"] for t in trips))
            rows.append(
                {
                    "id": f"phone-{phone['id']}",
                    "rate": totals[-1],
                    "meanTripRate": means[-1],
                    "quality": phone["quality"],
                }
            )
        else:
            rows.append({"id": None, "rate": None, "meanTripRate": None, "quality": None})
    durations = sorted(t["lost"] for t in passages if t["lost"] > 0)
    return {
        "trips": len(passages),
        "affectedTrips": sum(t["lost"] > 0 for t in passages),
        "devices": len(totals),
        "observedMs": math.floor(sum(t["duration"] for t in passages) + 0.5),
        "outageMs": math.floor(sum(t["lost"] for t in passages) + 0.5),
        "rate": average(totals),
        "meanTripRate": average(means),
        "quality": independent_quality(devices) or None,
        "byDevice": rows,
        "chart": {
            "incidentCount": len(durations) if all_known else None,
            "incidentDurations": durations if all_known else [],
        },
    }


def playback(seed, rounds):
    rng = random.Random(seed)
    choice = rng.choice
    for r in range(rounds):
        devices = []
        seq = 0
        for i in range(1 + r % 5):
            dev = i + 1 if i or r % 6 else None
            trips = []
            lost_ms, observed_ms = 0, 0
            incomplete = False
            incidents = 0
            for _ in range(1 + rng.randrange(6)):
                seq += 1
                duration = choice(
                    [
                        1,
                        2.25,
                        3.5,
                        49.125,
                        999,
                        1256.5,
                        59888,
                        59999,
                        60000,
                        60001,
                        2 * 3600000,
                        4 * 3600000,
                        7200000.5,
                        90_000_000,
                    ]
                )
                lost = choice([0, 0, duration / 8, duration / 2, duration, duration - 0.5])
                if lost:
                    incomplete |= rng.randrange(17) == 0
                    incidents += 1
                lost_ms += lost
                observed_ms += duration
                trips.append({"id": seq, "duration": duration, "lost": lost})
            dd = choice([None, None, 0, 0.001, 0.25, 2, 15, 50, 250, 3150])
            uu = choice([None, None, 0, 0.005, 1.57, 5, 10, 62, 324])
            latency = choice([None, None, 1, 25, 30, 30.2, 90, 299.9, 300, 451])
            estimates = [
                v is not None and observed_ms > lost_ms and rng.randrange(3) == 0 for v in (dd, uu)
            ]
            expected = independent_score(
                observed_ms - lost_ms,
                lost_ms,
                dd,
                uu,
                latency,
                None if incomplete else incidents,
                estimates,
            )
            devices.append({"id": dev, "trips": trips, "quality": expected})
        yield devices, expected_cell(devices)


def comparison_cases(n):
    rng = random.Random(115005)
    rows = [
        (3_000_000, 2_400_000, 300_000, 156_000 / 2_400_000),
        (60_000, 60_000, 0, 0),
        (60_000, 60_000, 60_000, 1),
        (120_000, 60_000, 60_000, 0),
        (120_000, 60_000, 0, 1),
        (120_000, 0, 0, None),
        (0, 0, 0, None),
        (10_000, 1_103.3, 0.625, 0.123456),
    ]
    for _ in range(n):
        observed = rng.randint(10000, 90_000_000) / 8
        comparable = rng.random() * observed
        actual = rng.random() * comparable
        rate = rng.random()
        rows.append((observed, comparable, actual, rate))
    for observed, comparable, actual, rate in rows:
        available = comparable > 0 and rate is not None
        expected = rate * comparable if available else None
        diff = (actual / comparable - rate) if available else None
        yield (
            [observed, comparable, actual, rate],
            {
                "expectedOutageMs": expected,
                "excessOutageMs": actual - expected if available else None,
                "excessPoints": 100 * diff if available else None,
                "excessMinutesPerHour": 60 * diff if available else None,
                "coverage": comparable / observed if observed > 0 else None,
            },
        )


def compare(want, got, path="response"):
    if isinstance(want, dict):
        if not isinstance(got, dict):
            raise TypeError(f"{path} expected a result object, got {type(got)}")
        for key, value in want.items():
            if key not in got and value is not None:
                raise AssertionError(f"{path} missing {key}")
            compare(value, got.get(key), path + "." + key)
    elif isinstance(want, list):
        if not isinstance(got, list) or len(want) != len(got):
            raise AssertionError(f"{path} expected {len(want)} values")
        for index, (value, seen) in enumerate(zip(want, got)):
            compare(value, seen, f"{path}[{index}]")
    elif isinstance(want, float):
        if type(got) not in (int, float) or not math.isclose(got, want, rel_tol=1e-10, abs_tol=1e-8):
            raise AssertionError(f"{path}: got {got}, expected {want}")
    elif type(want) != type(got) or want != got:
        raise AssertionError(f"{path}: got {got}, expected {want}")


def run(inputs, expected, operation):
    script = """
    const math = require('./map-math.js');
    const cases = JSON.parse(require('node:fs').readFileSync(0,'utf8'));
    const answers = cases.map(item=>math[process.argv[1]](item));
    process.stdout.write(JSON.stringify(answers));
    """
    out = subprocess.run(
        ["node", "-e", script, operation],
        input=json.dumps(inputs, separators=(",", ":")),
        capture_output=True,
        text=True,
        cwd=WEB,
        timeout=90,
        check=False,
    )
    if out.returncode:
        raise RuntimeError(out.stderr[:1500])
    observed = json.loads(out.stdout)
    if len(observed) != len(expected):
        raise AssertionError("Results count differs")
    for index, (want, got) in enumerate(zip(expected, observed)):
        compare(want, got, f"{operation} case {index}")
    print(f"PASS {operation}, {len(inputs)} scenarios")


def score_checks():
    inputs, reference = [], []
    groups = [
        (0, 60000, 50, 10, 30, 1),
        (1, 0, None, None, None, None),
        (59999, 0, 0, None, None, None),
        (60000, 0, 5, 3, 45, 1),
        (600000, 0, None, None, None, 1),
        (3000, 1000, 50, 10, 300, None),
        (120000, 0, None, None, None, 0),
        (1000, 99000, None, None, None, None),
        (60000, 0, 50, 0, 30, 0),
        (500, 500, 50, 10, 90, None),
        (1, 0, 50, None, None, None),
        (60000, 0, 50, 10, 30, 0),
    ]
    for up, down, rx, tx, latency, count in groups:
        inputs.append(
            {
                "availability": up / (up + down),
                "downloadMbps": rx,
                "uploadMbps": tx,
                "idleLatencyMs": latency,
                "outageCount": count,
                "observedMs": up + down,
            }
        )
        reference.append(independent_score(up, down, rx, tx, latency, count, (False, False)))
    for devices, _ in playback(11462, 1250):
        for d in devices:
            result = d["quality"]
            inp = {
                k: result[k]
                for k in (
                    "availability",
                    "downloadMbps",
                    "uploadMbps",
                    "idleLatencyMs",
                    "outageCount",
                    "estimatedDownload",
                    "estimatedUpload",
                )
            }
            inp["observedMs"] = sum(item["duration"] for item in d["trips"])
            inputs.append(inp)
            reference.append(result)
    run(inputs, reference, "quality")


def zone_fixture(devices):
    pieces, incidents, metrics = [], [], []
    for d in devices:
        device = None if d["id"] is None else "phone-" + str(d["id"])
        quality = d["quality"]
        if device is not None:
            rx, tx, latency = (quality[k] for k in ("downloadMbps", "uploadMbps", "idleLatencyMs"))
            rx_weight = 0 if rx is None or quality["estimatedDownload"] else 3250
            tx_weight = 0 if tx is None or quality["estimatedUpload"] else 8100
            n = 0 if latency is None else 7
            metrics.append(
                [
                    device,
                    quality["outageCount"] is not None,
                    (rx or 0) * rx_weight,
                    rx_weight,
                    (tx or 0) * tx_weight,
                    tx_weight,
                    (latency or 0) * n,
                    n,
                    rx if quality["estimatedDownload"] else None,
                    tx if quality["estimatedUpload"] else None,
                ]
            )
        for t in d["trips"]:
            trip = "trip-" + str(t["id"])
            start = 1_737_800_000_000 + 100_000_000 * t["id"]
            duration, loss = t["duration"], t["lost"]
            # Two clipped fragments of the same outage must not count twice.
            if loss > 0:
                mid = start + loss / 2
                for lo, hi in ((start, mid), (mid, start + loss)):
                    pieces.append([trip, device, lo, hi, hi - lo, 1])
                    if quality["outageCount"] is not None:
                        incidents.append([trip, start, lo, hi])
            if duration > loss:
                pieces.append([trip, device, start + loss, start + duration, duration - loss, 0])
    return {
        "quality": True,
        "pieces": pieces,
        "incidents": incidents,
        "metrics": metrics,
        "incidentsComplete": all(d["quality"]["outageCount"] is not None for d in devices),
    }


def zone_checks():
    inputs, reference = [], []
    for devices, expected in playback(11462, 1250):
        one = zone_fixture(devices)
        inputs.append(one)
        reference.append(expected)
    run(inputs, reference, "zone")


def comparison_checks():
    inputs, reference = [], []
    for (total, length, actual, rate), values in comparison_cases(1000):
        inp = {
            "observedMs": round(total),
            "comparableMs": round(length),
            "comparableOutageMs": round(actual),
            "referenceRate": rate,
            "coverage": values["coverage"],
            "expectedOutageMs": None,
            "excessOutageMs": None,
            "excessPoints": None,
            "excessMinutesPerHour": None,
        }
        if length:
            inp["comparisonInput"] = {"comparableMs": length, "comparableOutageMs": actual}
        inputs.append(inp)
        reference.append(values)
    run(inputs, reference, "comparison")


if __name__ == "__main__":
    score_checks()
    comparison_checks()
    zone_checks()
