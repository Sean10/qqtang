import json
import tempfile
import unittest
from pathlib import Path

import prepare_local as local


class LocalSetupTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.release = Path(temp.name)
        (self.release / "configs").mkdir()
        self.client = self.release / "runtime/client-patched"
        self.icons = self.client / "res/uiRes/icon"
        (self.icons / "forge").mkdir(parents=True)
        (self.icons / "item").mkdir()
        for i in range(1, 8):
            (self.icons / f"forge/forge{i}.img").write_text(str(i))
        self.settings = self.client / "config/DlPredefined.xml"
        self.settings.parent.mkdir()
        self.original = (
            b'\xef\xbb\xbf<Predefined>\r\n<Http><ServerList0 count="1">\r\n'
            b'<server ip="qqt-img.qq.com"  port="80" />\r\n'
            b"</ServerList0></Http>\r\n</Predefined>"
        )
        self.settings.write_bytes(self.original)

    def test_macos_uses_local_icons_and_keeps_settings_backup(self):
        for _ in range(2):
            local.prepare(self.release, "macos")
        for i in range(1, 8):
            link = self.icons / f"item/item{20050+i}.img"
            self.assertTrue(link.samefile(self.icons / f"forge/forge{i}.img"))
            self.assertFalse(link.readlink().is_absolute())
        self.assertIn(b'<ServerList0 count="0" />', self.settings.read_bytes())
        self.assertEqual(
            self.settings.with_suffix(".xml.before-local").read_bytes(), self.original
        )
        profile = self.read_config("server-directory-local-ui-macos-arm64.json")
        self.assertEqual(profile["game_info"]["role_id"], 9)

    def read_config(self, name):
        config = json.loads((self.release / "configs" / name).read_bytes())
        self.assertEqual(len(config["competitive_ai"]["bubble_costume_item_ids"]), 295)
        profile = config["player_profile"]
        self.assertEqual(profile["identity"], 8192)
        info = profile["game_info"]
        self.assertEqual((info["money"], info["degree"]), (99999999, 1))
        for key in ("points", "wins", "losses", "draws"):
            self.assertEqual((info[key], info["extended_" + key]), (0, 0))
        self.assertEqual([x["id"] for x in profile["inventory"]].count(30099), 1)
        return profile

    def test_linux_writes_only_the_new_config(self):
        local.prepare(self.release, "linux")
        self.read_config("server-plus-linux.json")
        self.assertEqual(self.settings.read_bytes(), self.original)
        self.assertEqual(list((self.icons / "item").iterdir()), [])

    def test_existing_icon_is_not_replaced(self):
        custom = self.icons / "item/item20057.img"
        custom.write_text("custom")
        local.prepare(self.release, "macos")
        self.assertEqual(custom.read_text(), "custom")

    def test_custom_server_profile_is_not_overwritten(self):
        existing = self.release / "configs/server-plus-linux.json"
        existing.write_text("{}")
        with self.assertRaises(FileExistsError):
            local.prepare(self.release, "linux")
        self.assertEqual(existing.read_text(), "{}")

    def test_missing_source_leaves_client_intact(self):
        (self.icons / "forge/forge7.img").unlink()
        with self.assertRaises(FileNotFoundError):
            local.prepare(self.release, "macos")
        self.assertEqual(self.settings.read_bytes(), self.original)
        self.assertFalse(list((self.icons / "item").iterdir()))


if __name__ == "__main__":
    unittest.main()
