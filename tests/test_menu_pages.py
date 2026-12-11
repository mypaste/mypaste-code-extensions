"""The tool packages offer their one document as a settings menu page.

The host mounts a `menus[]` entry as a sandboxed settings page (D-1234): the
same document runs without an item, so the page has to draw an idle state and
work from what the reader types. These tests pin the two halves of that
contract: the manifest names one menu document per package, and the shipped
page knows the host's menu notice.
"""

from __future__ import annotations

import json
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

# Package id -> the menu the manifest declares: (id, title, order, icon,
# panelShortcut, launcher). The icon word comes from the host's closed glyph
# set (D-1238); a word the host does not draw is refused when the package is
# read. None means the manifest declares no word and the host's folded page
# stands in — the vocabulary has no calculation glyph yet. A non-empty chord is
# the menu's dock-local shortcut (D-1232): pressing it in the clipboard dock
# opens the menu's own window with the selected entry. `launcher` puts an
# "open the page" row in ⌘K (D-1175).
MENUS = {
    "com.mypaste.calculator": (
        "calculator.panel",
        "计算稿纸",
        59,
        None,
        "Ctrl+Alt+K",
        True,
    ),
    "com.mypaste.json": ("json.panel", "JSON", 61, "braces", "Ctrl+Alt+J", True),
    "com.mypaste.sql": ("sql.panel", "SQL", 62, "database", "", True),
    "com.mypaste.code-edit": ("code-edit.panel", "代码编辑", 63, "code", "", True),
    "com.mypaste.code-card": ("code-card.panel", "代码卡片", 64, "card", "", True),
    "com.mypaste.httpstat": ("httpstat.panel", "httpstat", 65, "gauge", "", True),
    "com.mypaste.image-edit": ("image-edit.panel", "图片编辑", 66, "image", "", True),
    "com.mypaste.timestamp": (
        "timestamp.panel",
        "时间戳",
        67,
        "gauge",
        "Ctrl+Alt+T",
        True,
    ),
}


def manifest_of(package_id: str) -> dict:
    path = ROOT / "plugins" / package_id / "mypaste.plugin.json"
    return json.loads(path.read_text(encoding="utf-8"))


class MenuDeclarationTests(unittest.TestCase):
    def test_each_package_declares_its_one_menu_page(self) -> None:
        for package_id, (menu_id, title, order, icon, chord, launcher) in MENUS.items():
            with self.subTest(package=package_id):
                manifest = manifest_of(package_id)
                expected = {
                    "id": menu_id,
                    "title": title,
                    "entry": "preview.html",
                    "order": order,
                }
                if icon is not None:
                    expected["icon"] = icon
                if chord:
                    expected["panelShortcut"] = chord
                if launcher:
                    expected["launcher"] = True
                self.assertEqual(manifest["menus"], [expected])
                # One document, two mounts: the menu page is the surface page,
                # never a copy of it.
                self.assertEqual(
                    manifest["menus"][0]["entry"],
                    manifest["surface"]["entry"],
                )
                self.assertLessEqual(len(title), 24)

    def test_menu_orders_are_distinct(self) -> None:
        orders = [entry[2] for entry in MENUS.values()]
        self.assertEqual(len(orders), len(set(orders)))

    def test_the_menu_entry_ships_with_the_package(self) -> None:
        for package_id in MENUS:
            with self.subTest(package=package_id):
                entry = manifest_of(package_id)["menus"][0]["entry"]
                self.assertTrue(
                    (ROOT / "plugins" / package_id / entry).is_file(),
                    f"{package_id}: {entry} is not in the package",
                )


class MenuPageTests(unittest.TestCase):
    def test_each_page_knows_the_host_menu_notice(self) -> None:
        for package_id in MENUS:
            with self.subTest(package=package_id):
                src = ROOT / "plugins" / package_id / "src"
                bridge = (src / "bridge.ts").read_text(encoding="utf-8")
                self.assertIn("isMenuMode", bridge)
                self.assertIn('type === "menu"', bridge)
                main = (src / "main.ts").read_text(encoding="utf-8")
                self.assertIn("bridge.onMenu(", main)
                # The shipped page carries the same notice, so a stale bundle
                # cannot ship a page that never leaves its waiting state.
                built = (ROOT / "plugins" / package_id / "preview.html").read_text(
                    encoding="utf-8")
                self.assertIn('type==="menu"', built)

    def test_each_page_draws_an_idle_state_for_the_menu_mount(self) -> None:
        for package_id in MENUS:
            with self.subTest(package=package_id):
                template = (
                    ROOT / "plugins" / package_id / "src" / "preview.html"
                ).read_text(encoding="utf-8")
                self.assertTrue(
                    'data-mode="menu"' in template or "image-idle" in template,
                    f"{package_id}: the menu mount has no idle state",
                )


if __name__ == "__main__":
    unittest.main()
