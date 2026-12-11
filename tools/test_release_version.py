import subprocess
import sys
import unittest
from pathlib import Path

from release_version import next_version, parse


class ReleaseVersionTests(unittest.TestCase):
    def test_rollover(self):
        for current, expected in (
            ("0.0.0", "0.0.1"),
            ("1.2.98", "1.2.99"),
            ("1.2.99", "1.3.0"),
            ("1.99.99", "2.0.0"),
            ("99.99.98", "99.99.99"),
        ):
            with self.subTest(current=current):
                self.assertEqual(next_version(current), expected)
                parse(expected)

    def test_invalid_versions(self):
        for version in ("v1.3.0", "1.3", "01.3.0", "1.3.0-rc.1", "100.0.0"):
            with self.subTest(version=version):
                with self.assertRaises(ValueError):
                    parse(version)

    def test_exhausted_version_cli(self):
        with self.assertRaises(ValueError):
            next_version("99.99.99")
        result = subprocess.run(
            [sys.executable, str(Path(__file__).with_name("release_version.py")),
             "next", "99.99.99"],
            capture_output=True, text=True, check=False,
        )
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "")
        self.assertNotIn("Traceback", result.stderr)


if __name__ == "__main__":
    unittest.main()
