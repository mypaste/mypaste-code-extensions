"""The settings menu pages leave the page gutter to the host.

The host's settings form owns the horizontal page margin (`--settings-pad-x`,
24px, and 20 / 16px at narrower windows; D-1085 and D-1115 in the MyPaste app
repository). A menu page draws inside that form, so a side padding of its own
would inset its content against every built-in panel beside it. These tests
pin the rule on the four pages that carry a page-level container.
"""

from __future__ import annotations

import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

# The page-level containers of each menu page and the value each one is
# expected to keep for its vertical rhythm.
PAGES = {
    "com.mypaste.sync": ".page",
    "com.mypaste.data-settings": "body",
    "com.mypaste.data-stats": ".page",
    "com.mypaste.extract": ".page",
    "com.mypaste.logs": "body",
}


def rule_blocks(css: str, selector: str) -> list[str]:
    """Every rule whose selector is exactly this one, media overrides included.

    A mode-scoped rule such as ``body[data-mode="preview"] .page`` is a
    different rule: it draws on the surface canvas, which the host gives no
    padding of its own.
    """
    pattern = r"(?:^|[{};])\s*" + re.escape(selector) + r"\s*\{([^}]*)\}"
    return re.findall(pattern, css, re.S)


def declarations(css: str, selector: str) -> list[str]:
    """Every padding declaration a selector carries, media overrides included."""
    found = []
    for block in rule_blocks(css, selector):
        for value in re.findall(r"(?:^|;)\s*padding\s*:\s*([^;]+);", block):
            found.append(value.strip())
    return found


def side_declarations(css: str, selector: str) -> list[str]:
    return [
        value.strip()
        for block in rule_blocks(css, selector)
        for value in re.findall(
            r"(?:^|;)\s*padding-(?:left|right)\s*:\s*([^;]+);", block)
    ]


class MenuCanvasTests(unittest.TestCase):
    def test_pages_leave_the_side_gutter_to_the_settings_canvas(self) -> None:
        for package, selector in PAGES.items():
            with self.subTest(package=package):
                page = (ROOT / "plugins" / package / "panel.html").read_text(
                    encoding="utf-8")
                css = re.sub(r"/\*[\s\S]*?\*/", "", page)
                # A padding declared on a descendant is fine; only the page's
                # own container must keep its sides clear.
                for value in side_declarations(css, selector):
                    self.assertIn(
                        value, ("0", "0px"),
                        f"{package} {selector} sets a side padding: {value}")
                for value in declarations(css, selector):
                    parts = value.split()
                    # 1 value pads both sides, 2+ pad the horizontal second.
                    horizontal = parts[0] if len(parts) == 1 else parts[1]
                    self.assertIn(
                        horizontal, ("0", "0px"),
                        f"{package} {selector} adds a side gutter: {value}")

    def test_pages_keep_their_vertical_rhythm(self) -> None:
        expected = {
            "com.mypaste.sync": ["24px 0", "12px 0", "18px 0 20px"],
            "com.mypaste.data-settings": ["22px 0 28px"],
            "com.mypaste.data-stats": ["10px 0 6px", "16px 0 20px"],
            "com.mypaste.extract": ["10px 0 12px"],
            "com.mypaste.logs": ["22px 0 26px"],
        }
        for package, values in expected.items():
            with self.subTest(package=package):
                page = (ROOT / "plugins" / package / "panel.html").read_text(
                    encoding="utf-8")
                css = re.sub(r"/\*[\s\S]*?\*/", "", page)
                found = declarations(css, PAGES[package])
                for value in values:
                    self.assertIn(value, found)


if __name__ == "__main__":
    unittest.main()
