# 在 Mac 和 Linux 使用本地扩展

这份代码对应社区发行版 v1.3.4。客户端、运行库、个人存档、日志和本机 Wine 环境需自行准备。请使用已有的完整发行目录。操作前停服，备份 `configs`、`runtime/data` 和本地客户端配置。将安装目录放在源码仓库外，保留原始发行文件。

## Apple Silicon Mac

已验证的组合为 macOS 15、Rosetta、WineCX 24.0.7、Template 1.0.31、ONNX Runtime 1.29.0 arm64、Go 1.27 及 Python 3.11。服务端为原生 arm64 程序。桌面客户端由 Wine 运行。所有启动命令在仓库根目录执行。

先建立一个专用目录。下文以 `$HOME/Games/QQTang` 为例，四个桌面入口和 Python 代码会从所在目录定位安装。不要让其他 Wine 应用复用这个目录。

```sh
umask 077
ROOT="$HOME/Games/QQTang"
mkdir -p "$ROOT"/{home,tmp,logs,engine/clock-test,engine/mac-server}
cp -R deploy/macos/. "$ROOT/"
python3.11 -m venv "$ROOT/.venv"
"$ROOT/.venv/bin/python3" -m pip install psutil==6.1.1
```

按以下相对路径放置已准备的组件。

| 路径 | 用途 |
|---|---|
| `QQTang-Local/` | 完整 v1.3.4 发行目录，含 `configs`、`data`、`runtime/client-patched` 和 `runtime/bin` |
| `engine/cx24/wswine.bundle/bin/wine` | WineCX 客户端运行环境 |
| `engine/template/Template-1.0.31.app/Contents/Frameworks` | 配套动态库，包含 GStreamer |
| `QQTang-Local/runtime/onnxruntime/darwin-arm64/libonnxruntime.1.29.0.dylib` | 对应架构的 ONNX Runtime，可将该目录链接到本机运行库的 lib 目录 |

编译原生服务端、Windows 登录助手和时间兼容库。先备份发行目录的登录助手，更新时将它和 `desktop.py` 一起替换。助手在等候点击时降低轮询频率，启动器在认证完成后才限制空闲进程。旧客户端按有符号 32 位毫秒处理运行时间，长期不关机时可能黑屏。启动器只在时间计数进入负值区间时给本次客户端进程加载兼容库。不要把动态库变量写入全局 shell 配置。

```sh
CGO_ENABLED=1 go build -buildvcs=false -mod=readonly -trimpath -tags onnxruntime \
  -o "$ROOT/engine/mac-server/qqt-server" ./cmd/qqt-server
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -mod=readonly -trimpath \
  -o "$ROOT/QQTang-Local/runtime/bin/qqt-login-immediate.exe" ./cmd/qqt-login-immediate
clang -arch x86_64 -dynamiclib deploy/macos/wine_clock_uniform.c \
  -o "$ROOT/engine/clock-test/wine_clock.dylib"
python3.11 -B scripts/prepare_local.py --release-root "$ROOT/QQTang-Local" --target macos
```

在 Wine 下，切换选区、房间和战斗场景时，旧版音频库会同步解码背景音乐。若已有自己的本地曲目，可在退出游戏后用 FFmpeg 一次性生成 PCM 缓存。脚本保留客户端查找的文件名，校验每首曲目解码后的样本，再通过 macOS 文件系统交换目录。启用后原件在 `music.local-alternate`，恢复后该目录存放缓存。不要把任一目录加入版本库或发布包。

```sh
CLIENT="$ROOT/QQTang-Local/runtime/client-patched"
"$ROOT/.venv/bin/python3" "$ROOT/music_cache.py" --client-root "$CLIENT" prepare
"$ROOT/.venv/bin/python3" "$ROOT/music_cache.py" --client-root "$CLIENT" enable
# 若要换回原文件，先退出客户端，再执行以下命令
# "$ROOT/.venv/bin/python3" "$ROOT/music_cache.py" --client-root "$CLIENT" restore
```

新建独立的简体中文 Wine 环境。已有相应环境时先核对 Q 盘路径。下面的初始化在子 shell 内操作，不改变其他 Wine 环境。

```sh
(
  set -eu
  export HOME="$ROOT/home" TMPDIR="$ROOT/tmp/" WINEPREFIX="$ROOT/prefix-cx24"
  export LANG=zh_CN.UTF-8 LC_ALL=zh_CN.UTF-8 WINEESYNC=0 WINEMSYNC=0
  CX="$ROOT/engine/cx24/wswine.bundle/bin"
  FW="$ROOT/engine/template/Template-1.0.31.app/Contents/Frameworks"
  export DYLD_FALLBACK_LIBRARY_PATH="$FW:$FW/GStreamer.framework/Versions/1.0/lib:/usr/lib"
  "$CX/wine" wineboot -u
  "$CX/wineserver" -w
  ln -s "$ROOT/QQTang-Local" "$WINEPREFIX/dosdevices/q:"
)
```

中文显示为方框时检查所用前缀的简体中文代码页和可用中文字体。在本机验证中，Wine 的字体替换将 SimSun、NSimSun、SimHei、Microsoft YaHei 和 MS Shell Dlg 映射到 STSong。

终端可以直接执行 `"$ROOT/qqt.sh" help`。如果 `~/.local/bin` 已在 PATH 中且没有同名命令，可建立快捷入口。

```sh
mkdir -p "$HOME/.local/bin"
ln -s "$ROOT/qqt.sh" "$HOME/.local/bin/qqt"
```

| 命令 | 用途 |
| --- | --- |
| `qqt start` | 启动本机服务端和客户端。自动创建的服务端随最后一个客户端关闭。已有服务端时保留原来的启停方式。 |
| `qqt server` | 只启动本机服务端和 GM，关闭游戏后仍保留服务。 |
| `qqt client` | 在本机服务运行时打开第一个游戏窗口。重复执行不会双开。 |
| `qqt second` | 加开第二个窗口，沿用双开前的资源检查。 |
| `qqt status` | 查看服务端和客户端进程号、进程组内存及本机 GM 地址。 |
| `qqt stop` | 关闭本机两个窗口、服务和保护进程。请先结束对局。 |

命令行启动会在后台保留保护进程，命令返回后可关闭终端。启动日志位于 `$ROOT/logs/launcher.log`。原有 Finder 入口仍可用。

- 双击「启动桌面版.command」启动原生服务端和一个客户端。保留启动窗口。选区只有一个小区时可用 F2 进入大厅，F4 从大厅进商城。
- 双击「加开第二个客户端.command」可再开一个窗口，手动使用不同的本地测试号。只需要管理页时用「只启动本机服务端.command」。
- 正常退出最后一个客户端会停服。也可在启动终端按 Control+C，或双击「关闭桌面版.command」。请先结束对局。
- 本机启动入口固定使用回环地址和 `loopback.sb`。启动器每约 5 秒检查游戏组物理内存、CPU、文件描述符、剩余磁盘和整机内存压力。持续占用 2.5 GiB、单次超过 3.5 GiB 等条件会触发保护停止。需要额外采样时，在安装目录手动运行 `.venv/bin/python3 -B -u resources.py 4 > logs/resources.jsonl`，用 `.venv/bin/python3 -B trends.py logs/resources.jsonl ""` 查看全程趋势。第二个参数可填日志中的 ISO 起始时间。

## Linux 服务端

使用对应架构的完整 Linux 发行环境，保留发行包内的模型和 ONNX Runtime。下例在目标架构的 Linux 上使用 Go 和 CGO 编译。将 `RELEASE` 指向实际的已停服目录。

```sh
RELEASE="$HOME/Games/QQTang/QQTang-Local"
CGO_ENABLED=1 go build -buildvcs=false -mod=readonly -trimpath -tags onnxruntime \
  -o "$RELEASE/runtime/bin/qqt-server-plus-linux-$(go env GOARCH)" ./cmd/qqt-server
cp deploy/linux/start-server-plus.sh "$RELEASE/"
python3 -B scripts/prepare_local.py --release-root "$RELEASE" --target linux
"$RELEASE/start-server-plus.sh"
```

启动脚本识别 Linux x86_64 和 ARM64，读取 `configs/server-plus-linux.json`。部署前核对 `configs/network.json`。默认保留回环访问，GM 只供服务器本机使用。若需联机，先更改预置测试口令，再参阅[网络部署](network-deployment.md)。服务端与客户端需要一致的商城表。

## 新号、商城与锻造

`prepare_local.py` 从仓库模板生成独立配置，沿用紫钻和 99,999,999 糖币。新号从零竞技积分、零探险经验和零战绩开始，配备 AI 对战卡。AI 糖泡编号取自[本版的外观目录](ai-bubble-costumes.md)。修改已有配置前先自行备份，脚本拒绝覆盖内容不同的同名配置。它不会写入账号数据库。

在 GM 左侧的「AI 难度」里选择入门、休闲、标准、高手或原策略。保存后全服下一局生效，配置写到数据库旁的 `.ai.json` 文件。默认休闲档每 0.5 秒作一次决策，两次放泡至少间隔 2.2 秒。入门档约 0.76 秒作一次决策，放泡至少间隔 3.5 秒。

开启 AI 的服务器上，房主持有可用的 AI 对战卡时，在无道具场选择抢包山、英雄或比武的固定地图。真人都在同队时按地图人数和未锁定座位补成平衡两队。有真人对手时保留纯真人对局。准备阶段房主看到的是对方的预备席位，开局时补齐其他 AI。结算后如需继续，可重新选地图或换角色触发补位。拿包子或英雄碎片期间减速并禁止放泡。英雄可以暂放碎片，只有送达本队雕像才计分。

打开[本机 GM](http://127.0.0.1:18100/gm/)的「人物资料」可以设置竞技、探险、声望以及包子、比武、英雄三项等级或累计分。保存后重新登录。GM 修改本机声望，外部支付仍不可用。

商城卡需要在服务端和每个客户端的发行目录各登记一次。命令依赖此版本的 `build-assets/pytools` 和 Go 环境。在启动前执行，已在运行时请先退出客户端并停服。

```sh
RELEASE="$HOME/Games/QQTang/QQTang-Local"
python3 -B scripts/register-score-cards.py --client-root "$RELEASE/runtime/client-patched" \
  --backup "$RELEASE/../before-score-cards-$(date +%Y%m%d-%H%M%S)"
```

糖币专区的「功能 → 经验道具」第 2 页可买 10、100、1000 倍积分卡，每张 1,000 糖币。多档同时在背包时只用最高档，放入收藏柜可暂停使用。一局有实际增长时最多扣一张。糖币、胜负次数和掉落数量保持原规则。

有卡时，竞技积分和当前模式的胜分先合计宠物与所穿装备的百分比，再乘本局生效的胜利双倍、宠物闪耀和卡倍率，最后向下取整。假设基础分为 90、宠物加 36%、胜利双倍生效，使用 1000 倍卡后本局获得 244,800 分。若在包子、比武或英雄模式获胜，只有对应模式增加 2,720 分。探险经验按胜负系数、勇气加成和卡倍率一起计算。进度接近上限时，结算按可入账的部分显示。无卡时沿用原结算规则。

Mac 的准备脚本为 20051 至 20057 补齐指向本机现有水晶图标的相对符号链接，已有文件保持原样。它还会备份 `DlPredefined.xml`，仅关闭匹配旧图片服务器的下载列表。锻造成功率、等级与颜色取自[锻造规则](avatar-forge-rules.md)。

## 复测

```sh
python3 -B -m unittest discover -s scripts -p 'test_prepare_local.py'
python3 -B -m unittest discover -s deploy/macos
node --test internal/server/gm/web_app_test.cjs
go test -count=1 -tags onnxruntime ./cmd/qqt-server ./cmd/qqt-commodity-config ./internal/...
go vet -tags onnxruntime ./cmd/qqt-server ./cmd/qqt-commodity-config ./internal/...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./cmd/qqt-login-immediate
QQT_TEST_AI_OPENINGS=1 go test -count=1 -tags onnxruntime -run '^TestSeededAIOpenings$' -v ./internal/server/probe
```

Mac 启动器测试需要 macOS 和 psutil，实时进程检查需要在对应安装目录内执行并已启动本机服务端。部分 Go 测试需要已有的本地地图、模型和商品配置。测试目录、运行时、客户端、日志、账号和密钥不应加入提交。
