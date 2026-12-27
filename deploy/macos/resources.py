"""Finite local measurements for this installation only. No service is installed."""

import ctypes
import json
import os
import shutil
import subprocess
import sys
import time
from datetime import datetime
from pathlib import Path, PureWindowsPath

import psutil

BASE = Path(__file__).resolve().parent
ENGINE = str(BASE / "engine") + "/"
MAC_SERVER = BASE / "engine/mac-server/qqt-server"
CX = BASE / "engine/cx24/wswine.bundle/bin"
FRAMEWORKS = BASE / "engine/template/Template-1.0.31.app/Contents/Frameworks"
RUNTIME = BASE / "QQTang-Local/runtime"
MIB = 1024**2
LIBPROC = ctypes.CDLL("/usr/lib/libproc.dylib", use_errno=True)
SAMPLE_SECONDS = 15


def process_info(p, previous, now):
    exe = p.exe()
    if p.name() == MAC_SERVER.name and exe != str(MAC_SERVER):
        return None
    if not exe.startswith(ENGINE):
        if "/winetemp-" not in exe or not os.path.samefile(exe, CX / "wine-preloader"):
            return None
    with p.oneshot():
        args = p.cmdline()
        name = PureWindowsPath(args[0]).name if args else p.name()
        c = p.cpu_times()
        usage = c.user + c.system
        data = (ctypes.c_uint64 * 20)()
        if LIBPROC.proc_pid_rusage(p.pid, 2, ctypes.byref(data)):
            raise OSError(ctypes.get_errno(), "proc_pid_rusage")
        old_time, old_cpu = previous.get((p.pid, p.create_time()), (now, usage))
        cpu = 100 * (usage - old_cpu) / max(0.001, now - old_time)
        return dict(
            pid=p.pid,
            start=p.create_time(),
            name=name,
            cpu=round(cpu, 2),
            cpu_s=usage,
            rss_mib=round(data[8] / MIB, 2),
            footprint_mib=round(data[9] / MIB, 2),
            threads=p.num_threads(),
            fds=p.num_fds(),
            written_mib=round(data[19] / MIB, 3),
        )


def snapshot(previous):
    now = time.monotonic()
    rows = []
    for proc in psutil.process_iter(["name"]):
        name = (proc.info["name"] or "").lower()
        if not (
            name.startswith("wine") or name.endswith(".exe") or name == MAC_SERVER.name
        ):
            continue
        try:
            row = process_info(proc, previous, now)
            if row:
                rows.append(row)
        except (
            psutil.NoSuchProcess,
            ProcessLookupError,
            psutil.ZombieProcess,
            FileNotFoundError,
        ):
            continue
    pressure = subprocess.check_output(
        ["/usr/sbin/sysctl", "-n", "kern.memorystatus_vm_pressure_level"]
    )
    totals = {
        k: round(sum(row[k] for row in rows), 2)
        for k in ("cpu", "footprint_mib", "rss_mib", "threads", "fds")
    }
    return dict(
        timestamp=datetime.now().astimezone().isoformat(timespec="seconds"),
        tick=now,
        processes=rows,
        pressure=int(pressure),
        swap_mib=round(psutil.swap_memory().used / MIB, 2),
        disk_free_gib=round(shutil.disk_usage(BASE).free / MIB / 1024, 2),
        **totals,
    )


def alert_reason(s):
    if s["pressure"] >= 4:
        return "system critical memory pressure"
    if s["footprint_mib"] >= 2560:
        return "game footprint above 2.5 GiB"
    if s["fds"] >= 5000 or s["cpu"] >= 250:
        return "high file descriptor or CPU use"
    if s["disk_free_gib"] < 5:
        return "low disk space"
    return None


def runtime_size():
    total = 0
    for folder in ("logs", "captures", "data"):
        for path in (RUNTIME / folder).rglob("*"):
            try:
                if path.is_file():
                    total += path.stat().st_size
            except FileNotFoundError:
                continue
    return total / MIB


def stop_native():
    for proc in psutil.process_iter(["name"]):
        if proc.info["name"] != MAC_SERVER.name:
            continue
        try:
            if proc.exe() == str(MAC_SERVER):
                proc.terminate()
                # The launcher reaps its child after releasing the stop lock.
                deadline = time.monotonic() + 10
                while proc.is_running() and proc.status() != psutil.STATUS_ZOMBIE:
                    if time.monotonic() >= deadline:
                        raise RuntimeError("本机服务端没有正常退出，请检查进程。")
                    time.sleep(0.1)
        except psutil.NoSuchProcess:
            continue


def stop_game():
    try:
        subprocess.run(
            [CX / "wineserver", "-k"],
            check=False,
            timeout=10,
            env={
                "HOME": str(BASE / "home"),
                "WINEPREFIX": str(BASE / "prefix-cx24"),
                "DYLD_FALLBACK_LIBRARY_PATH": str(FRAMEWORKS) + ":/usr/lib",
            },
        )
    finally:
        stop_native()


def login_stage():
    try:
        info = json.loads(
            (RUNTIME / "logs/local-login-immediate.ready.json").read_bytes()
        )
    except (FileNotFoundError, json.JSONDecodeError):
        return "pending"
    return (
        "authenticated" if info.get("authenticated") else info.get("stage", "pending")
    )


def record(hours):
    start = time.monotonic()
    previous, warnings = {}, 0
    size = runtime_size()
    last_size = start
    while time.monotonic() - start <= hours * 3600:
        s = snapshot(previous)
        if s["tick"] - last_size >= 60:
            size, last_size = runtime_size(), s["tick"]
        reason = alert_reason(s)
        print(
            json.dumps(
                {
                    **s,
                    "runtime_mib": round(size, 3),
                    "alert": reason,
                    "login": login_stage(),
                },
                ensure_ascii=False,
                separators=(",", ":"),
            ),
            flush=True,
        )
        previous = {
            (r["pid"], r["start"]): (s["tick"], r["cpu_s"]) for r in s["processes"]
        }
        warnings = warnings + 1 if reason else 0
        if warnings >= 2 or s["footprint_mib"] > 3584:
            print("Stopping this Wine prefix: " + reason, file=sys.stderr, flush=True)
            stop_game()
            return 2
        time.sleep(SAMPLE_SECONDS)
    return 0


if __name__ == "__main__":
    duration = float(sys.argv[1])
    if not 0 < duration <= 24:
        raise SystemExit("Set a finite number of hours (0, 24].")
    try:
        raise SystemExit(record(duration))
    except KeyboardInterrupt:
        pass
