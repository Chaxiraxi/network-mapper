"""Build the private NML1 locality index from explicitly supplied source archives.

Sources retrieved on 2027-01-01. Install pyshp==3.0.3, shapely==2.1.2 and
pyproj==3.7.2 in a virtual environment, then run this script with both ZIPs
and the output path server/app/itinerary_places_data.bin.gz.

© swisstopo, official localities, coverage simplified at a 10 m tolerance:
https://data.geo.admin.ch/ch.swisstopo-vd.ortschaftenverzeichnis_plz/ortschaftenverzeichnis_plz/ortschaftenverzeichnis_plz_2056.shp.zip
GeoNames CC BY 4.0, populated places filtered and positions quantized:
https://download.geonames.org/export/dump/cities500.zip
https://creativecommons.org/licenses/by/4.0/
"""
import argparse
import gzip
import hashlib
import io
from pathlib import Path
import zipfile

import shapefile
import shapely
from pyproj import Transformer
from shapely.geometry import shape

SWISSTOPO_SHA256 = "4e19b735c843dc979be01fdb7cb4c2e2b79dc6f5455cc66bc1fa287c48bc8ad1"
GEONAMES_SHA256 = "d087bd790307898890dd0c1cb1ac92b03ce80c28f677093430eae57345af982b"
SCALE = 100_000


def unsigned(file, value):
    while value >= 128:
        file.write(bytes([(value & 127) | 128]))
        value >>= 7
    file.write(bytes([value]))


def signed(file, value):
    unsigned(file, value * 2 if value >= 0 else -2 * value - 1)


def string(file, value):
    data = value.encode("utf-8")
    unsigned(file, len(data))
    file.write(data)


def source(path, digest):
    with path.open("rb") as stream:
        actual = hashlib.file_digest(stream, "sha256").hexdigest()
    if actual != digest:
        raise SystemExit(f"{path}: incorrect source SHA-256 {actual}; review source before updating")
    return zipfile.ZipFile(path)


def official(path):
    with source(path, SWISSTOPO_SHA256) as archive:
        prefix = next(name.removesuffix(".shp") for name in archive.namelist() if name.endswith("LOCALITY.shp"))
        encoding = archive.read(prefix + ".cpg").decode().strip()
        with shapefile.Reader(shp=io.BytesIO(archive.read(prefix + ".shp")),
                              shx=io.BytesIO(archive.read(prefix + ".shx")),
                              dbf=io.BytesIO(archive.read(prefix + ".dbf")), encoding=encoding) as reader:
            records = sorted((row.record["LOCALITYID"], row.record["NAME"], shape(row.shape.__geo_interface__))
                             for row in reader.iterShapeRecords())
    geometries = [row[2] for row in records]
    if not shapely.coverage_is_valid(geometries):
        raise SystemExit("Swiss locality polygons do not form a valid coverage")
    simplified = shapely.coverage_simplify(geometries, 10, simplify_boundary=False)
    if not shapely.coverage_is_valid(simplified):
        raise SystemExit("Simplified Swiss coverage broke topology")
    return [(row[1], geometry) for row, geometry in zip(records, simplified, strict=True)]


def ring(file, coordinates, transform):
    xs, ys = zip(*coordinates[:-1])
    xs, ys = transform(xs, ys)
    points = []
    for lon, lat in zip(xs, ys, strict=True):
        point = round(lon * SCALE), round(lat * SCALE)
        if not points or points[-1] != point:
            points.append(point)
    if len(points) > 1 and points[0] == points[-1]:
        points.pop()
    if len(points) < 3:
        raise SystemExit("Quantization unexpectedly collapsed a Swiss ring")
    unsigned(file, len(points))
    prev_lon = prev_lat = 0
    for lon, lat in points:
        signed(file, lon - prev_lon)
        signed(file, lat - prev_lat)
        prev_lon, prev_lat = lon, lat
    return len(points)


def world(path):
    points = []
    with source(path, GEONAMES_SHA256) as archive, archive.open("cities500.txt") as stream:
        for row in io.TextIOWrapper(stream, encoding="utf-8"):
            fields = row.rstrip("\r\n").split("\t")
            if fields[6] != "P" or fields[7] in {"PPLH", "PPLQ", "PPLW", "PPLX"} or fields[8] in {"CH", "LI"}:
                continue
            points.append((float(fields[4]), float(fields[5]), int(fields[0]), fields[1]))
    return sorted(points)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("swisstopo_zip", type=Path)
    parser.add_argument("geonames_zip", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    localities, points = official(args.swisstopo_zip), world(args.geonames_zip)
    transform = Transformer.from_crs(2056, 4326, always_xy=True).transform
    vertices = 0
    with args.output.open("wb") as raw, gzip.GzipFile(filename="", fileobj=raw, mode="wb", mtime=0) as file:
        file.write(b"NML1")
        unsigned(file, len(localities))
        for name, geometry in localities:
            string(file, name)
            parts = list(geometry.geoms) if geometry.geom_type == "MultiPolygon" else [geometry]
            unsigned(file, len(parts))
            for polygon in parts:
                rings = [polygon.exterior, *polygon.interiors]
                unsigned(file, len(rings))
                for boundary in rings:
                    vertices += ring(file, list(boundary.coords), transform)
        unsigned(file, len(points))
        last_lat = last_lon = 0
        for lat, lon, _, name in points:
            lat, lon = round(lat * SCALE), round(lon * SCALE)
            signed(file, lat - last_lat)
            signed(file, lon - last_lon)
            string(file, name)
            last_lat, last_lon = lat, lon
    print(f"{len(localities)} official localities, {vertices} vertices, {len(points)} international candidates")
    with args.output.open("rb") as stream:
        print(f"{args.output.stat().st_size} bytes; SHA-256 {hashlib.file_digest(stream, 'sha256').hexdigest()}")


if __name__ == "__main__":
    main()
