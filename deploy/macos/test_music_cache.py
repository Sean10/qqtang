from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from unittest import TestCase, skipUnless

import music_cache


@skipUnless(sys.platform == "darwin" and shutil.which("ffmpeg"), "Mac + FFmpeg")
class MusicCacheTests(TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.music = self.root / "music"
        self.music.mkdir()
        self.track = self.music / "Level 1.ogg"
        subprocess.run(
            [
                "ffmpeg",
                "-nostdin",
                "-v",
                "error",
                "-f",
                "lavfi",
                "-i",
                "anullsrc=r=44100:cl=stereo",
                "-t",
                "0.12",
                "-c:a",
                "libvorbis",
                str(self.track),
            ],
            check=True,
        )
        self.original = self.track.read_bytes()

    def test_build_only_then_switch_and_restore_exact_original(self):
        music_cache.prepare(self.root)
        self.assertEqual(self.track.read_bytes(), self.original)
        music_cache.switch(self.root, True)
        music_cache.switch(self.root, True)
        self.assertEqual(self.track.read_bytes()[:4], b"RIFF")
        music_cache.switch(self.root, False)
        music_cache.switch(self.root, False)
        self.assertEqual(self.track.read_bytes(), self.original)
        music_cache.switch(self.root, True)
        self.assertEqual(self.track.read_bytes()[:4], b"RIFF")

    def test_failed_conversion_keeps_originals(self):
        (self.music / "damaged.ogg").write_bytes(b"OggSbad")
        with self.assertRaises((ValueError, subprocess.CalledProcessError)):
            music_cache.prepare(self.root)
        self.assertEqual(self.track.read_bytes(), self.original)
        self.assertFalse((self.root / music_cache.ALTERNATE).exists())

    def test_no_overwrite_or_following_links(self):
        alt = self.root / music_cache.ALTERNATE
        alt.mkdir()
        with self.assertRaises(FileExistsError):
            music_cache.prepare(self.root)
        alt.rmdir()
        (self.music / "link.ogg").symlink_to(self.track)
        with self.assertRaises(ValueError):
            music_cache.prepare(self.root)

    def test_refuse_modified_files_but_restore_even_if_cache_is_broken(self):
        music_cache.prepare(self.root)
        self.track.write_bytes(b"new local content")
        with self.assertRaises(ValueError):
            music_cache.switch(self.root, True)
        self.track.write_bytes(self.original)
        music_cache.switch(self.root, True)
        self.track.write_bytes(b"broken cache")
        music_cache.switch(self.root, False)
        self.assertEqual(self.track.read_bytes(), self.original)
        with self.assertRaises(ValueError):
            music_cache.switch(self.root, True)
