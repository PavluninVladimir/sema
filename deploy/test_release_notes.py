import os
from pathlib import Path
import subprocess
import sys
import unittest


GENERATOR = Path(__file__).with_name("release_notes.py")


class ReleaseNotesTest(unittest.TestCase):
    def test_links_use_the_release_tag_and_build_commit(self):
        repo = "https://github.com/PavluninVladimir/sema"
        commit = "0123456789abcdef0123456789abcdef01234567"
        assets = [
            "dist/sema-linux-amd64.tar.gz",
            "dist/sema-linux-arm64.tar.gz",
            "dist/sema-update.py",
            "dist/SHA256SUMS",
            "dist/extra.txt",
        ]
        env = {
            **os.environ,
            "GITHUB_SERVER_URL": "https://github.com",
            "GITHUB_REPOSITORY": "PavluninVladimir/sema",
            "GITHUB_SHA": commit,
            "VERSION": "1.0.8",
        }
        run = subprocess.run(
            [sys.executable, str(GENERATOR), *assets],
            env=env, capture_output=True, text=True,
        )
        self.assertEqual(run.returncode, 0, run.stderr)
        notes = run.stdout
        self.assertTrue(notes.startswith("## Файлы выпуска\n"))
        self.assertIn(f"{repo}/tree/1.0.8", notes)
        self.assertIn(f"{repo}/commit/{commit}", notes)
        for extension in ("zip", "tar.gz"):
            self.assertIn(f"{repo}/archive/refs/tags/1.0.8.{extension}", notes)
        for asset in assets:
            self.assertIn(f"{repo}/releases/download/1.0.8/{Path(asset).name}", notes)
        self.assertNotIn("/main", notes)


if __name__ == "__main__":
    unittest.main()
