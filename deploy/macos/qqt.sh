#!/bin/sh
set -eu

usage() {
    cat <<'HELP'
用法  qqt <子命令>
  start    启动本机服务端和客户端，已有服务端时直接复用
  server   只启动本机服务端，退出游戏后仍保留
  client   连接已启动的本机服务端，打开第一个游戏窗口
  second   加开第二个客户端，请用不同的本机账号
  status   显示本机进程、内存占用和 GM 地址
  stop     关闭本机游戏窗口并停服，请先结束对局
  help     显示帮助

命令返回后可关闭终端。start 自动开的服务随最后一个客户端退出。
如需保留服务端，先用 server，再用 client。
HELP
}

case "$#:${1-}" in
    0:|1:help|1:-h|1:--help) usage; exit 0 ;;
    1:start|1:server|1:client|1:second|1:status|1:stop) ;;
    *) usage >&2; exit 2 ;;
esac
root=$(dirname "$(realpath "$0")")
exec "$root/.venv/bin/python3" -B -u "$root/qqt_cli.py" "$1"
