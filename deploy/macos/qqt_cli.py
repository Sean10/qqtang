"""Noninteractive entry point for the same guarded local Mac launcher."""

import fcntl
import os
from pathlib import Path
import subprocess
import sys
import time

import desktop


def status(state):
    servers = desktop.pids(state, desktop.SERVER)
    clients = desktop.pids(state, desktop.CLIENT)
    print("服务端", ", ".join(map(str, servers)) or "已停止")
    print("客户端", ", ".join(map(str, clients)) or "未运行")
    print(f"进程组内存 {state['footprint_mib']:.1f} MiB")
    if servers:
        print("GM  http://127.0.0.1:18100/gm/")


def background(args):
    log = desktop.LOG / "launcher.log"
    with log.open("wb") as stream:
        child = subprocess.Popen(
            [sys.executable, "-B", "-u", str(Path(desktop.__file__).resolve()), *args],
            stdin=subprocess.DEVNULL,
            stdout=stream,
            stderr=subprocess.STDOUT,
            start_new_session=True,
        )
    # The server and Wine controller have separate startup deadlines.
    deadline = time.monotonic() + (20 if args else 90)
    while time.monotonic() < deadline:
        if child.poll() is not None:
            raise RuntimeError(f"启动器已退出，请查看 {log}")
        state = desktop.snapshot({})
        if desktop.pids(state, desktop.SERVER):
            if args:
                with (desktop.LOG / "native-server.log").open("rb") as stream:
                    if b'"event":"server_ready"' in stream.read(65536):
                        return
            elif desktop.pids(state, desktop.CLIENT) and desktop.pids(
                state, desktop.HELPER
            ):
                return
        time.sleep(0.25)
    child.terminate()
    raise RuntimeError(f"启动超时，已通知启动器退出，请查看 {log}")


def wait_until_stopped():
    # The old guard's finally block also calls stop(). Don't let a subsequent
    # start race that cleanup, even when the previous client exited manually.
    with (desktop.LOG / "desktop.lock").open("a") as guard:
        deadline = time.monotonic() + 15
        while True:
            try:
                fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
                return
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise RuntimeError("启动器仍在清理，请用 qqt status 核对进程。")
                time.sleep(0.1)


def start(action):
    with (desktop.LOG / "stop.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        state = desktop.snapshot({})
        server = desktop.pids(state, desktop.SERVER)
        client = desktop.pids(state, desktop.CLIENT)
        if client and not server:
            raise RuntimeError("客户端缺少本机服务端，请先用 qqt stop 关闭残留窗口。")
        if client or (server and action == "server"):
            return
        if desktop.alert_reason(state):
            raise RuntimeError("系统资源余量不足，未启动。")
        if server:
            desktop.control("start-client")
            return
        if action == "client":
            raise RuntimeError(
                "本机服务端未启动，请先用 qqt server 或直接用 qqt start。"
            )
    wait_until_stopped()
    background(["serve"] if action == "server" else [])


def run(action):
    if action == "status":
        status(desktop.snapshot({}))
        return
    desktop.LOG.mkdir(mode=0o700, exist_ok=True)
    with (desktop.LOG / "cli.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if action == "stop":
            desktop.stop()
            wait_until_stopped()
        elif action == "second":
            desktop.second_client()
        elif action in ("start", "server", "client"):
            start(action)
        else:
            raise ValueError("未知操作，请查看 qqt help。")
        status(desktop.snapshot({}))


if __name__ == "__main__":
    os.umask(0o077)
    try:
        run(sys.argv[1])
    except (
        OSError,
        ValueError,
        RuntimeError,
        subprocess.TimeoutExpired,
    ) as error:
        print(f"qqt  {error}", file=sys.stderr)
        sys.exit(1)
