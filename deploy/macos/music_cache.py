"""Build a reversible PCM cache for an existing, local Mac installation."""

import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import wave

ALTERNATE = "music.local-alternate"
MARKER = ".pcm-cache.json"
RENAME_SWAP = 0x00000002  # macOS sys/stdio.h


def hashes(folder):
    if folder.is_symlink() or not folder.is_dir():
        raise ValueError(f"需要本机音乐目录 {folder}")
    tracks = {}
    for path in sorted(folder.iterdir()):
        if path.name.startswith("."):
            continue
        if path.is_symlink() or not path.is_file() or path.suffix.lower() != ".ogg":
            raise ValueError(f"跳过含其他文件或链接的目录 {folder}")
        with path.open("rb") as stream:
            tracks[path.name] = hashlib.file_digest(stream, "sha256").hexdigest()
    if not tracks:
        raise ValueError("没有找到本机背景音乐")
    return tracks


def decode(path, *output):
    return subprocess.check_output(
        [
            "ffmpeg",
            "-nostdin",
            "-v",
            "error",
            "-xerror",
            "-threads",
            "1",
            "-protocol_whitelist",
            "file",
            "-f",
            "ogg",
            "-i",
            str(path),
            "-map",
            "0:a:0",
            "-map_metadata",
            "-1",
            "-c:a",
            "pcm_s16le",
            *output,
        ],
        timeout=120,
    )


def convert(source, dest):
    # The original client asks for fixed .ogg names. The audio library reads
    # the container header, so leave the names alone and supply PCM WAV data.
    decode(source, "-f", "wav", "-n", str(dest))
    expected = decode(source, "-f", "hash", "-hash", "sha256", "-").strip()
    digest = hashlib.sha256()
    with wave.open(str(dest), "rb") as track:
        if not track.getnframes() or track.getsampwidth() != 2:
            raise ValueError(f"音轨无效 {source.name}")
        while block := track.readframes(65536):
            digest.update(block)
    if expected != b"SHA256=" + digest.hexdigest().encode():
        raise ValueError(f"音频校验失败 {source.name}")


def prepare(root):
    music, alt = root / "music", root / ALTERNATE
    if alt.exists() or alt.is_symlink() or (music / MARKER).exists():
        raise FileExistsError("已有备用目录，请直接启用或恢复")
    original = hashes(music)
    with tempfile.TemporaryDirectory(dir=root, prefix=".music-stage-") as tmp:
        stage = Path(tmp) / "music"
        stage.mkdir(mode=0o700)
        for name in original:
            convert(music / name, stage / name)
        manifest = {"original": original, "pcm": hashes(stage)}
        (stage / MARKER).write_text(json.dumps(manifest), encoding="utf-8")
        stage.rename(alt)
    return len(original)


def switch(root, enable):
    music, alt = root / "music", root / ALTERNATE
    active = (music / MARKER).is_file()
    cache, source = (music, alt) if active else (alt, music)
    marker = cache / MARKER
    if cache.is_symlink() or marker.is_symlink() or not marker.is_file():
        raise ValueError("请先生成本机音乐缓存")
    manifest = json.loads(marker.read_text(encoding="utf-8"))
    if hashes(source) != manifest["original"]:
        raise ValueError("原文件已变化，保留当前目录")
    if enable and hashes(cache) != manifest["pcm"]:
        raise ValueError("缓存校验失败，保留当前目录")
    if active != enable:
        # Atomic directory exchange. A crash cannot leave the music path empty.
        libc = ctypes.CDLL(None, use_errno=True)
        if libc.renamex_np(os.fsencode(music), os.fsencode(alt), RENAME_SWAP):
            err = ctypes.get_errno()
            raise OSError(err, os.strerror(err))
    return len(manifest["original"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", type=Path, required=True)
    parser.add_argument("action", choices=("prepare", "enable", "restore"))
    args = parser.parse_args()
    os.umask(0o077)
    root = args.client_root.resolve(strict=True)
    if args.action == "prepare":
        print(f"已生成并校验 {prepare(root)} 首缓存，原目录未切换。")
    else:
        import psutil

        if any(
            (p.info["name"] or "").lower() == "client.exe"
            for p in psutil.process_iter(["name"])
        ):
            raise SystemExit("请先退出游戏再切换音乐。")
        count = switch(root, args.action == "enable")
        print(f"已切换 {count} 首本机音乐。")


if __name__ == "__main__":
    main()
