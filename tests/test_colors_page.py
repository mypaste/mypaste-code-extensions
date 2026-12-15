"""The colors menu page carries the dock's selected colour into its picker.

The page is one hand-written document beside a Go runtime. The runtime owns the
stored palettes; the page mirrors the runtime's colour parser so a record the
dock hands over and a colour typed into the picker mean the same thing.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PLUGIN = ROOT / "plugins" / "com.mypaste.colors"
PAGE = (PLUGIN / "panel.html").read_text(encoding="utf-8")
MANIFEST = json.loads((PLUGIN / "mypaste.plugin.json").read_text(encoding="utf-8"))
NODE = shutil.which("node")


class ColorsManifestTests(unittest.TestCase):
    def test_menu_window_carries_the_dock_record(self) -> None:
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        self.assertIn("entity.read", MANIFEST["capabilities"])
        self.assertTrue(MANIFEST["menus"])
        self.assertTrue(MANIFEST["menus"][0].get("panelShortcut"))

    def test_page_handles_the_carried_item(self) -> None:
        self.assertIn('if (message.type === "item") { adoptCarriedItem(message.item); return; }', PAGE)
        self.assertIn("carriedToken += 1;", PAGE)
        self.assertLess(len(PAGE.encode("utf-8")), 256 * 1024)


class ColorsPageParserTests(unittest.TestCase):
    @unittest.skipIf(NODE is None, "node is required for the page parser test")
    def test_parse_color_matches_the_runtime_forms(self) -> None:
        start = PAGE.index("function normalizeHex")
        end = PAGE.index("function icon(kind)", start)
        parser = PAGE[start:end]
        cases = [
            ("#abc", "#AABBCC"),
            ("#a1b2c3", "#A1B2C3"),
            ("rgb(255, 0, 128)", "#FF0080"),
            ("rgba(10, 20, 30, 0.5)", "#0A141E"),
            (" rgba( 10 , 20 , 30 , 50% ) ", "#0A141E"),
            ("hsl(0, 100%, 50%)", "#FF0000"),
            ("hsla(120, 100%, 50%, 0.25)", "#00FF00"),
            ("hsl(-60, 100%, 50%)", "#FF00FF"),
            ("banana", ""),
            ("rgb(300, 0, 0)", ""),
            ("rgba(1, 2, 3, 2)", ""),
            ("hsl(0, 50, 50)", ""),
        ]
        script = parser + "\nconst cases = " + json.dumps(cases) + ";\n" + """
for (const [input, want] of cases) {
  const got = parseColor(input);
  if (got !== want) {
    console.error(JSON.stringify({input, want, got}));
    process.exit(1);
  }
}
"""
        done = subprocess.run([NODE, "-e", script], capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
