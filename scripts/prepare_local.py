"""Generate a local server profile and resolve existing macOS crystal icons."""

import argparse
import json
import os
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PROFILES = {
    "macos": "server-directory-local-ui-macos-arm64.json",
    "linux": "server-plus-linux.json",
}
IMAGE_SERVER = re.compile(
    rb'<ServerList0 count="1">\s*<server ip="qqt-img\.qq\.com"\s+port="80"\s*/>\s*</ServerList0>'
)


def profile_for(target):
    source = ROOT / "configs/server-directory-local-ui.json"
    cfg = json.loads(source.read_bytes())
    profile = cfg["player_profile"]
    profile["tutorial_completed"] = False
    info = profile["game_info"]
    for field in ("wins", "losses", "draws", "points"):
        info[field] = info["extended_" + field] = 0
    info.update(degree=1, role_id=9)
    profile["inventory"].append({"id": 30099, "quantity": 1})
    if target == "linux":
        for account in cfg["initial_accounts"]:
            account.pop("identity", None)

    table = (ROOT / "docs/ai-bubble-costumes.md").read_text(encoding="utf-8")
    bubbles = [int(x) for x in re.findall(r"^\|\s*([0-9]+)\s*\|", table, re.M)]
    if len(bubbles) != 295 or len(set(bubbles)) != len(bubbles):
        raise ValueError("Unexpected AI bubble catalogue for v1.3.4")
    cfg["competitive_ai"].update(
        bubble_costume_item_ids=bubbles,
        bubble_costume_color_ids=list(range(1, 6)),
        bubble_costume_effect_levels=list(range(1, 6)),
    )
    return cfg


def prepare_icons(client):
    icons = client / "res/uiRes/icon"
    for i in range(1, 8):
        source = icons / f"forge/forge{i}.img"
        if not source.is_file():
            raise FileNotFoundError(source)

    settings = client / "config/DlPredefined.xml"
    original = settings.read_bytes()
    # Disable only the legacy remote image list. Leave custom lists untouched.
    offline = IMAGE_SERVER.sub(b'<ServerList0 count="0" />', original)
    if offline != original:
        with settings.with_suffix(".xml.before-local").open("xb") as backup:
            backup.write(original)
        settings.write_bytes(offline)

    for i in range(1, 8):
        link = icons / f"item/item{20050+i}.img"
        if not os.path.lexists(link):
            link.symlink_to(f"../forge/forge{i}.img")


def prepare(release, target):
    path = release / "configs" / PROFILES[target]
    config = profile_for(target)
    if path.exists() and json.loads(path.read_bytes()) != config:
        raise FileExistsError(f"Refusing to overwrite customized profile: {path}")
    if target == "macos":
        prepare_icons(release / "runtime/client-patched")
    if not path.exists():
        with path.open("x", encoding="utf-8") as out:
            json.dump(config, out, ensure_ascii=False, indent=2)
            out.write("\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release-root", type=Path, required=True)
    parser.add_argument("--target", choices=PROFILES, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    prepare(args.release_root.resolve(strict=True), args.target)
