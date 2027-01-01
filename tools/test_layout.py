"""Keep the launcher small and the contributor navigation usable."""
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class LayoutTest(unittest.TestCase):
    def test_launcher(self):
        self.assertEqual([p.name for p in ROOT.glob("*.go")], ["main.go"])

    def test_desktop_dependencies(self):
        for source in (ROOT / "internal").glob("*/*.go"):
            if source.parent.name != "desktop" and not source.name.endswith("_test.go"):
                self.assertNotIn('"zalo-go/internal/desktop"', source.read_text(encoding="utf-8"), str(source))

    def test_navigation(self):
        for name in ("README.md", "CONTRIBUTING.md", "docs/ARCHITECTURE.md", "docs/API-SCREEN-AUDIT.md"):
            doc = ROOT / name
            for link in re.findall(r"\]\(([^#\s)]+)", doc.read_text(encoding="utf-8")):
                if ":" not in link:
                    self.assertTrue((doc.parent / link).exists(), f"{name} -> {link}")
