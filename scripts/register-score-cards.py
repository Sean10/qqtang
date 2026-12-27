"""Register three local one-round cards in the installed v1.3.4 shop tables."""

import argparse
import os
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
TABLES = {"item": "itemList", "commodity": "commodityList"}
CARDS = ((30100, 57, 10), (30101, 56, 100), (30102, 55, 1000))


def card_rows(table):
    for item_id, icon, multiplier in CARDS:
        name = f"{multiplier}倍积分卡"
        help_text = (
            f"竞技积分、探险勇气和模式积分按奖励乘{multiplier}，可叠加宠物、装备。"
            "每局有收益时用一张，优先使用最高倍。放入收藏柜可暂停。"
        )
        extra = ("", 0) if table == "item" else ()
        yield item_id, ("card", icon, name, help_text, *extra)


def register(directory, table, tools):
    path = directory / "object" / (table + "CFG.py")
    source = path.read_bytes()
    marker = (TABLES[table] + " = {\r\n").encode()
    if source.count(marker) != 1:
        raise ValueError(f"Unrecognized registry: {path.name}")
    additions = []
    for item_id, values in card_rows(table):
        row = f"\t{item_id}:{values!r},\r\n".encode("gbk")
        if re.search(rb"(?m)^\s*" + str(item_id).encode() + rb"\s*:", source):
            if row not in source:
                raise ValueError(f"Another entry uses ID {item_id}")
        else:
            additions.append(row)
        encoded = tuple(v.encode("gbk") if isinstance(v, str) else v for v in values)
        tools["patch_dictionary_pyc"](
            path.with_suffix(".pyc"), TABLES[table], item_id, encoded, False
        )
    path.write_bytes(source.replace(marker, marker + b"".join(additions)))


def stage(client, work):
    tools = runpy.run_path(str(ROOT / "scripts/patch-python23-item-registry.py"))
    tools["configure_xdis"](ROOT / "build-assets/pytools")
    (work / "object").mkdir()
    for table in TABLES:
        for ext in (".py", ".pyc"):
            path = Path("object") / (table + "CFG" + ext)
            shutil.copyfile(client / path, work / path)
        register(work, table, tools)
    subprocess.run(
        [
            "go",
            "run",
            "-mod=readonly",
            "./cmd/qqt-commodity-config",
            "-client-root",
            str(work),
        ],
        cwd=ROOT,
        check=True,
    )


def install(client, backup):
    with tempfile.TemporaryDirectory(dir=client) as tmp:
        work = Path(tmp)
        stage(client, work)
        paths = [p.relative_to(work) for p in work.rglob("*") if p.is_file()]
        changed = [
            p for p in paths if (client / p).read_bytes() != (work / p).read_bytes()
        ]
        if not changed:
            return
        backup.mkdir(parents=True, exist_ok=False)
        for path in changed:
            (backup / path).parent.mkdir(exist_ok=True)
            shutil.copyfile(client / path, backup / path)
        applied = []
        try:
            for path in changed:
                os.replace(work / path, client / path)
                applied.append(path)
        except BaseException:
            for path in applied:
                shutil.copyfile(backup / path, client / path)
            raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", type=Path, required=True)
    parser.add_argument("--backup", type=Path, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    install(args.client_root.resolve(), args.backup.resolve())
