"""Create 25 deterministic, fictional journeys for the browser benchmark.

No real data or network access. Run with a new output directory. The last
recording is dated one day before the supplied UTC date. Keep that date fixed
between runs. See TestMapLongHistoryWorkload for the corresponding Go profile.
"""
import argparse
import csv
import datetime as dt
import hashlib
import io
import json
import math
from pathlib import Path
import zipfile

SECONDS = 4800
TRIPS = 25


def make_trip(i, date):
    start = dt.datetime.combine(date - dt.timedelta(days=i + 1),
                                dt.time(8), tzinfo=dt.timezone.utc)
    utc = int(start.timestamp()) * 1000
    metadata = {
        "formatVersion": 1, "uuid": f"55550000-0000-4000-affe-{i + 1:012x}",
        "id": 1, "status": "completed",
        "startedUtcMs": utc, "endedUtcMs": utc + SECONDS * 1000,
        "profile": {"device": "Map fixture"},
    }
    data = io.StringIO(newline="")
    w = csv.writer(data, lineterminator="\n")
    w.writerow(["id", "utcMs", "elapsedNanos", "kind", "json"])
    for j in range(SECONDS + 1):
        state = "outage" if (j + 17 * i) % 600 < 120 else "online"
        u = j / SECONDS
        lon = 6 + 0.4 * u
        lat = 46.8 + 0.012 * math.sin(8 * math.pi * u) + i % 4 * 0.0001
        body = (f'{{"latitude":{lat:.7f},"longitude":{lon:.7f},'
                f'"accuracy":5,"operator":"22801","status":"{state}"}}')
        w.writerow([j + 1, utc + 1000 * j, 1_000_000_000 * j, "sample", body])
    z = io.BytesIO()
    with zipfile.ZipFile(z, mode="w") as archive:
        for name, content in [("metadata.json", json.dumps(metadata)),
                              ("observations.csv", data.getvalue())]:
            info = zipfile.ZipInfo("session-1/" + name)
            info.create_system = 3
            archive.writestr(info, content.encode(), compress_type=zipfile.ZIP_DEFLATED)
    return z.getvalue()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--date", type=dt.date.fromisoformat, required=True,
                        help="UTC reference date YYYY-MM-DD")
    args = parser.parse_args()
    args.directory.mkdir(exist_ok=False)
    digest = hashlib.sha256()
    for i in range(TRIPS):
        archive = make_trip(i, args.date)
        digest.update(archive)
        with (args.directory / f"trip-{i+1:02d}.zip").open("xb") as out:
            out.write(archive)
    print(f"{TRIPS} trips, {SECONDS * TRIPS} intervals, SHA-256 {digest.hexdigest()}")


if __name__ == "__main__":
    main()
