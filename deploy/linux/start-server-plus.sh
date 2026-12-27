#!/bin/sh
set -eu
umask 077
cd "$(CDPATH='' cd -P -- "$(dirname -- "$0")" && pwd)"
case "$(uname -s)/$(uname -m)" in
  Linux/x86_64|Linux/amd64) arch=amd64 ;;
  Linux/aarch64|Linux/arm64) arch=arm64 ;;
  *) echo "仅支持 Linux x86_64 或 ARM64。" >&2; exit 1 ;;
esac
server="runtime/bin/qqt-server-plus-linux-$arch"
libs="$PWD/runtime/onnxruntime/linux-$arch"
config="configs/server-plus-linux.json"
for file in "$server" "$config" configs/network.json "$libs/libonnxruntime.so.1.29.0" \
    runtime/client-patched/config/Commodity.ini data/qqt_competitive_map_rules.json; do
  if [ ! -r "$file" ]; then
    echo "缺少 $file ，请在完整的 QQTang-Local v1.3.4 目录内安装扩展。" >&2
    exit 1
  fi
done
if [ ! -x "$server" ]; then
  echo "请先执行 chmod u+x $server" >&2
  exit 1
fi
mkdir -p runtime/data runtime/logs runtime/captures
export LD_LIBRARY_PATH="$libs${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
printf '启动 Linux %s 服务端，网络设置见 configs/network.json，按 Ctrl+C 停止。\n' "$arch"
exec "$server" -config "$config" "$@"
