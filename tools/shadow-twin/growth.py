#!/usr/bin/env python3
"""Summarise resource growth from ``longwatch.py`` TSV output.

The report is grouped by record kind and side/name.  For each numeric value it
reports the first sample at or after ten minutes, the least-squares slope of all
samples from that point onward in units per hour, the standard deviation of the
successive interval slopes, and a 24-hour projection from the ten-minute value.
"""
from __future__ import annotations

import argparse
import csv
import json
import math
import statistics
import sys
from collections import defaultdict
from pathlib import Path
from typing import Iterable

CUTOVER_SECONDS = 10 * 60.0
PROJECTION_HOURS = 24.0

P_FIELDS = ("rss_kb", "rss_anon_kb", "vmsize_kb", "vmlck_kb", "threads", "open_files", "cpu_seconds")


def _number(value: str) -> float | None:
    try:
        number = float(value)
    except (TypeError, ValueError):
        return None
    return number if math.isfinite(number) else None


def _record(row: list[str]) -> tuple[str, str, str, dict[str, float]] | None:
    if len(row) < 2 or row[0].startswith("#"):
        return None
    kind = row[0]
    at = _number(row[1])
    if at is None:
        return None
    if kind == "P" and len(row) >= 12:
        side, name = row[2], row[3]
        values = dict(zip(P_FIELDS, (_number(v) for v in row[5:12])))
    elif kind == "D" and len(row) >= 6:
        side, name = row[2], row[3]
        values = {"bytes": _number(row[4]), "files": _number(row[5])}
    elif kind == "F" and len(row) >= 5:
        side, name = row[2], row[3]
        values = {"bytes": _number(row[4])}
    elif kind == "L" and len(row) >= 5:
        side, name = row[2], row[3]
        values = {"bytes": _number(row[4])}
    elif kind == "H" and len(row) >= 5:
        side, name = "host", "host"
        values = {
            "mem_available_kb": _number(row[2]),
            "load_1m": _number(row[3]),
            "free_bytes": _number(row[4]),
        }
    else:
        return None
    clean = {key: value for key, value in values.items() if value is not None}
    return kind, f"{side}/{name}", at, clean


def read_samples(path: str | Path) -> dict[tuple[str, str, str], list[tuple[float, float]]]:
    """Read the longwatch TSV into ``(kind, identity, metric)`` time series."""
    series: dict[tuple[str, str, str], list[tuple[float, float]]] = defaultdict(list)
    with (sys.stdin if str(path) == "-" else Path(path).open(newline="")) as stream:
        for row in csv.reader(stream, delimiter="\t"):
            parsed = _record(row)
            if parsed is None:
                continue
            kind, identity, at, values = parsed
            for metric, value in values.items():
                series[(kind, identity, metric)].append((at, value))
    for values in series.values():
        values.sort()
    return series


def _linear_slope(points: list[tuple[float, float]]) -> float | None:
    if len(points) < 2:
        return None
    xs = [point[0] / 3600.0 for point in points]
    ys = [point[1] for point in points]
    mean_x = statistics.fmean(xs)
    mean_y = statistics.fmean(ys)
    denominator = sum((x - mean_x) ** 2 for x in xs)
    if denominator == 0:
        return None
    return sum((x - mean_x) * (y - mean_y) for x, y in zip(xs, ys)) / denominator


def _interval_spread(points: list[tuple[float, float]]) -> float | None:
    rates: list[float] = []
    for (t0, v0), (t1, v1) in zip(points, points[1:]):
        if t1 > t0:
            rates.append((v1 - v0) * 3600.0 / (t1 - t0))
    if not rates:
        return None
    return statistics.stdev(rates) if len(rates) > 1 else 0.0


def summarise(series: dict[tuple[str, str, str], list[tuple[float, float]]], cutover: float = CUTOVER_SECONDS) -> list[dict[str, object]]:
    rows: list[dict[str, object]] = []
    for (kind, identity, metric), points in sorted(series.items()):
        post = [point for point in points if point[0] >= cutover]
        if not post:
            rows.append({"kind": kind, "identity": identity, "metric": metric, "value_at_10m": None,
                         "slope_per_hour": None, "slope_spread": None, "projected_24h": None,
                         "samples_after_10m": 0})
            continue
        value_at_10m = post[0][1]
        slope = _linear_slope(post)
        spread = _interval_spread(post)
        projected = value_at_10m + slope * PROJECTION_HOURS if slope is not None else None
        rows.append({"kind": kind, "identity": identity, "metric": metric,
                     "value_at_10m": value_at_10m, "slope_per_hour": slope,
                     "slope_spread": spread, "projected_24h": projected,
                     "samples_after_10m": len(post)})
    return rows


def _fmt(value: object) -> str:
    if value is None:
        return "n/a"
    if isinstance(value, float):
        return f"{value:.3f}"
    return str(value)


def main(argv: Iterable[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tsv", help="longwatch TSV file, or - for stdin")
    parser.add_argument("--json", action="store_true", dest="as_json", help="emit machine-readable JSON")
    args = parser.parse_args(argv)
    rows = summarise(read_samples(args.tsv))
    if args.as_json:
        json.dump(rows, sys.stdout, indent=2)
        sys.stdout.write("\n")
        return 0
    print("kind\tidentity\tmetric\tvalue_at_10m\tslope_per_hour\tslope_spread\tprojected_24h\tsamples")
    for row in rows:
        print("\t".join(_fmt(row[key]) for key in (
            "kind", "identity", "metric", "value_at_10m", "slope_per_hour",
            "slope_spread", "projected_24h", "samples_after_10m")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
