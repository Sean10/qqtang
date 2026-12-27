"""Start the native Mac server and the local Wine desktop client."""

import fcntl
import json
import os
import signal
import subprocess
import sys
import time
from contextlib import suppress
from pathlib import PureWindowsPath

import psutil

from resources import (
    BASE,
    CX,
    FRAMEWORKS,
    RUNTIME,
    MAC_SERVER,
    alert_reason,
    snapshot,
    stop_native,
)

LOGIN_STATE = RUNTIME / "logs/local-login-immediate.ready.json"
LOG = BASE / "logs"
HELPER = "qqt-login-immediate.exe"
CLIENT = "Client.exe"
SERVER = MAC_SERVER.name
SECOND_CLIENT_LIMIT_MIB = 1600
REGION_IDLE_SECONDS = 30


def command(action):
    if action not in ("start-client", "stop-clients", "start-server"):
        raise ValueError("不支持的本地操作")
    base = [
        "/usr/bin/sandbox-exec",
        "-D",
        f"QQ_BASE={BASE}",
        "-f",
        str(BASE / "loopback.sb"),
        "/usr/bin/env",
        "-i",
        f"HOME={BASE}/home",
        f"TMPDIR={BASE}/tmp/",
        "LANG=zh_CN.UTF-8",
        "LC_ALL=zh_CN.UTF-8",
        "GOMAXPROCS=2",
    ]
    if action == "start-server":
        return [
            *base,
            "PATH=/usr/bin:/bin",
            "GOMEMLIMIT=384MiB",
            str(MAC_SERVER),
            "-config",
            "configs/server-directory-local-ui-macos-arm64.json",
        ]
    env = [
        f"PATH=/usr/bin:/bin:/usr/sbin:/sbin:{CX}",
        f'USER={os.environ["USER"]}',
        f'LOGNAME={os.environ["USER"]}',
        f"WINEPREFIX={BASE}/prefix-cx24",
        "WINEESYNC=0",
        "WINEDEBUG=fixme-all",
        "WINEMSYNC=0",
        "GODEBUG=asyncpreemptoff=1",
        f"DYLD_FALLBACK_LIBRARY_PATH={FRAMEWORKS}:{FRAMEWORKS}/GStreamer.framework/Versions/1.0/lib:/usr/lib",
    ]
    # macOS continuous uptime includes sleep. This client treats ticks as signed.
    uptime_ms = time.clock_gettime_ns(time.CLOCK_MONOTONIC_RAW) // 1_000_000
    if uptime_ms & 0x80000000:
        env.append(f"DYLD_INSERT_LIBRARIES={BASE}/engine/clock-test/wine_clock.dylib")
    options = (
        ["-server-ip", "127.0.0.1", "-max-fps", "60"]
        if action == "start-client"
        else []
    )
    return [
        *base,
        *env,
        str(CX / "wine"),
        r"Q:\runtime\bin\qqt-launcher-core.exe",
        "-root",
        "Q:\\",
        "-action",
        action,
        *options,
    ]


def start_native():
    path = LOG / "native-server.log"
    with path.open("wb") as out:
        child = subprocess.Popen(
            command("start-server"),
            cwd=BASE / "QQTang-Local",
            stdout=out,
            stderr=subprocess.STDOUT,
            start_new_session=True,
        )
    for _ in range(150):
        if child.poll() is not None:
            raise RuntimeError(f"本机服务端启动失败，请查阅 {path}")
        with path.open("rb") as stream:
            if b'"event":"server_ready"' in stream.read(65536):
                return child
        time.sleep(0.1)
    child.terminate()
    child.wait(timeout=10)
    raise RuntimeError(f"本机服务端启动超时，请查阅 {path}")


def control(action, *, second=False):
    if action == "start-server":
        return start_native()
    if action == "stop-server":
        return stop_native()
    log_dir = LOG / "second" if second else LOG
    log_dir.mkdir(exist_ok=True)
    out = log_dir / f"desktop-{action}.json"
    with out.open("wb") as stdout, out.with_suffix(".err").open("wb") as stderr:
        run = subprocess.run(
            command(action),
            cwd=BASE / "QQTang-Local",
            stdout=stdout,
            stderr=stderr,
            start_new_session=True,
            timeout=70,
        )
    if not out.stat().st_size:
        raise RuntimeError(f"{action} 未返回状态，详情见 {stderr.name}")
    result = json.loads(out.read_bytes())
    if run.returncode or not result.get("ok"):
        raise RuntimeError(result.get("message") or f"{action} 失败")
    return result["status"]


def helper_is_idle(path, client_pid=None):
    try:
        state = json.loads(path.read_bytes())
        if client_pid is not None and state.get("pid") != client_pid:
            return False
        if state.get("stage") == "login_replayed":
            # Keep full speed during login and the initial directory handoff.
            return (
                state.get("authenticated") is True
                and time.time() - path.stat().st_mtime >= REGION_IDLE_SECONDS
            )
    except (FileNotFoundError, json.JSONDecodeError):
        return False
    if state.get("stage") == "lobby_prepared":
        return state.get("authenticated") is True
    return (
        state.get("stage") == "armed"
        and state.get("authenticated") is False
        and not state.get("sso_module_loaded")
        and not state.get("auth_attempts")
    )


def pids(state, name):
    return [p["pid"] for p in state["processes"] if p["name"].lower() == name.lower()]


def helper_details(pid):
    try:
        p = psutil.Process(pid)
        if p.name() != HELPER or not os.path.samefile(p.exe(), CX / "wine-preloader"):
            return None
        args = p.cmdline()
        filename = PureWindowsPath(args[args.index("-ready") + 1]).name
        if filename not in (LOGIN_STATE.name, "local-login-immediate.ready-2.json"):
            return None
        return p, LOGIN_STATE.with_name(filename), int(args[args.index("-pid") + 1])
    except (psutil.NoSuchProcess, FileNotFoundError, IndexError, ValueError):
        return None


def limit_idle_wait(helpers, seconds):
    """Reduce only idle polling, matching each helper to its own client."""
    deadline = time.monotonic() + seconds
    bindings = [details for pid in helpers if (details := helper_details(pid))]
    while time.monotonic() < deadline:
        paused = []
        try:
            for p, path, client_pid in bindings:
                if helper_is_idle(path, client_pid) and p.is_running():
                    paused.append(p)
                    with suppress(psutil.NoSuchProcess):
                        p.suspend()
            time.sleep(0.16 if paused else max(0, deadline - time.monotonic()))
        finally:
            for p in paused:
                with suppress(psutil.NoSuchProcess):
                    p.resume()
        if paused:
            time.sleep(0.015)


def second_client():
    with (LOG / "stop.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        state = snapshot({})
        if len(pids(state, CLIENT)) != 1 or len(pids(state, SERVER)) != 1:
            raise RuntimeError(
                "先开启一个桌面客户端和本机服务。已有两个客户端时请切换窗口。"
            )
        if alert_reason(state) or state["footprint_mib"] >= SECOND_CLIENT_LIMIT_MIB:
            raise RuntimeError("当前资源余量不足，保留第一个窗口，不再双开。")
        print("正在启动第二个窗口，请手动切换到另一个本地账号，如 1000002（糖二）。")
        control("start-client", second=True)


def stop():
    with (LOG / "stop.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        try:
            if pids(snapshot({}), CLIENT):
                control("stop-clients")
        finally:
            if pids(snapshot({}), SERVER):
                control("stop-server")


def watch(server_only=False):
    prev = {}
    warnings = 0
    while True:
        state = snapshot(prev)
        if not server_only and not pids(state, CLIENT):
            print("游戏客户端已关闭。")
            return
        if not pids(state, SERVER):
            if server_only:
                print("本机服务端已退出。")
                return
            raise RuntimeError("本地服务端已退出。")
        prev = {
            (p["pid"], p["start"]): (state["tick"], p["cpu_s"])
            for p in state["processes"]
        }
        warning = alert_reason(state)
        warnings = warnings + 1 if warning else 0
        if warnings >= 4 or state["footprint_mib"] > 3584:
            raise RuntimeError("资源保护触发，正在停服。" + warning)
        helpers = pids(state, HELPER)
        if helpers:
            limit_idle_wait(helpers, 5)
        else:
            time.sleep(5)


def run(server_only=False):
    initial = snapshot({})
    if pids(initial, CLIENT) or pids(initial, SERVER):
        print("已存在桌面版进程，请先查看游戏窗口，避免重复启动。")
        return
    if alert_reason(initial):
        raise RuntimeError("当前内存或磁盘压力过高，未启动。")
    child = None
    try:
        print("正在启动 QQ 堂 Mac 原生服务端…")
        child = control("start-server")
        print("本机 GM 管理页 http://127.0.0.1:18100/gm/")
        if server_only:
            print("仅本机管理。保留此窗口，按 Control+C 停服。")
            watch(server_only=True)
            return
        print("正在启动桌面客户端…")
        control("start-client")
        print(
            "仅本机。账号 1000001（糖一），请使用发行版测试口令，不要输入真实 QQ 密码。"
        )
        print("保留此窗口。游戏退出后自动停服，也可在此按 Control+C。")
        watch()
    finally:
        stop()
        if child is not None:
            child.wait(timeout=10)


def main():
    os.umask(0o077)
    LOG.mkdir(mode=0o700, exist_ok=True)
    signal.signal(signal.SIGHUP, signal.default_int_handler)
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    if sys.argv[1:] == ["stop"]:
        stop()
        return
    if sys.argv[1:] == ["second"]:
        second_client()
        return
    with (LOG / "desktop.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            print("桌面版已运行，请切换至现有游戏窗口。")
            return
        run(server_only=sys.argv[1:] == ["serve"])


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("已结束本机游戏会话。")
    except (
        OSError,
        RuntimeError,
        subprocess.TimeoutExpired,
        json.JSONDecodeError,
    ) as error:
        print("启动或停止未完成。", error, file=sys.stderr)
        sys.exit(1)
