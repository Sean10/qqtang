"""Summarize one desktop game test period without conflating different launches."""

import json
import sys
from datetime import datetime
from pathlib import Path
from statistics import median

FIRST_WINDOW = 900
FIELDS = (
    "footprint_mib",
    "rss_mib",
    "cpu",
    "fds",
    "threads",
    "swap_mib",
    "runtime_mib",
)
METRICS = (
    *FIELDS,
    "client_mib",
    "primary_mib",
    "guest_mib",
    "server_mib",
    "other_mib",
    "process_count",
)


def extract(raw):
    processes = raw["processes"]
    clients = [p for p in processes if p["name"].lower() == "client.exe"]
    clients.sort(key=lambda p: (p["start"], p["pid"]))
    servers = [
        p
        for p in processes
        if p["name"].lower() in ("qqt-server", "qqt-server-local.exe")
    ]
    client = sum(p["footprint_mib"] for p in clients)
    primary = clients[0]["footprint_mib"] if clients else 0
    server = sum(p["footprint_mib"] for p in servers)
    keys = ("tick", "timestamp", "pressure", "alert", *FIELDS)
    return {
        **{k: raw[k] for k in keys},
        "client_mib": client,
        "primary_mib": primary,
        "guest_mib": round(client - primary, 2),
        "client_count": len(clients),
        "server_mib": server,
        "other_mib": round(raw["footprint_mib"] - client - server, 2),
        "process_count": len(processes),
        "identity": tuple((p["pid"], p["start"]) for p in clients[:1] + servers),
        "missing": len(clients) not in (1, 2) or len(servers) != 1,
    }


def stats(rows, key):
    values = [r[key] for r in rows]
    span = min(FIRST_WINDOW, (rows[-1]["tick"] - rows[0]["tick"]) / 2)
    first = median(r[key] for r in rows if r["tick"] <= rows[0]["tick"] + span)
    last = median(r[key] for r in rows if r["tick"] >= rows[-1]["tick"] - span)
    return {
        "first": round(first, 2),
        "last": round(last, 2),
        "change": round(last - first, 2),
        "min": min(values),
        "peak": max(values),
        "median": round(median(values), 2),
        "p95": sorted(values)[int(0.95 * (len(values) - 1))],
    }


def summarize(rows):
    if not rows:
        raise ValueError("所选时间范围没有记录")
    intervals = [b["tick"] - a["tick"] for a, b in zip(rows, rows[1:])]
    wall = [datetime.fromisoformat(r["timestamp"]) for r in rows]
    elapsed = [(b - a).total_seconds() for a, b in zip(wall, wall[1:])]
    gap = max(intervals, default=0)
    missing = sum(r["missing"] for r in rows)
    consistent = len({r["identity"] for r in rows}) == 1
    return {
        "from": rows[0]["timestamp"],
        "to": rows[-1]["timestamp"],
        "samples": len(rows),
        "duration_s": round(rows[-1]["tick"] - rows[0]["tick"], 2),
        "max_gap_s": round(gap, 2),
        "max_wall_gap_s": max(elapsed, default=0),
        "dual_samples": sum(r["client_count"] == 2 for r in rows),
        "missing_samples": missing,
        "continuous": not missing
        and consistent
        and bool(intervals)
        and min(elapsed) > 0
        and max(elapsed) <= 45
        and min(intervals) > 0
        and gap <= 45,
        "pressure_warning_samples": sum(r["pressure"] == 2 for r in rows),
        "critical_samples": sum(r["pressure"] >= 4 for r in rows),
        "guard_alert_samples": sum(bool(r["alert"]) for r in rows),
        "metrics": {k: stats(rows, k) for k in METRICS},
    }


if __name__ == "__main__":
    with Path(sys.argv[1]).open() as stream:
        samples = [
            extract(r) for r in map(json.loads, stream) if r["timestamp"] >= sys.argv[2]
        ]
    print(json.dumps(summarize(samples), indent=2, ensure_ascii=False))
