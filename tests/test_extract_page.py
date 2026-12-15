"""The content-parse package: one page, one runtime, two surfaces.

The page ships as one hand-written document that serves the settings-window
menu and the dock's preview surface. It holds no matcher: every rule lives in
the package's Go runtime (``src/internal/extract``), which the Go suite
exercises directly. These tests keep the wiring honest — the manifest declares
exactly the commands the page calls, the page stays inside the host's 256 KiB
menu ceiling, reaches no network, and talks to the host only through the menu
channel it is allowed to use.
"""

from __future__ import annotations

import json
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PLUGIN = ROOT / "plugins" / "com.mypaste.extract"
PAGE = PLUGIN / "panel.html"
MANIFEST = PLUGIN / "mypaste.plugin.json"
MAIN = PLUGIN / "src" / "cmd" / "mypaste-extract" / "main.go"
SPECS = ROOT / "scripts" / "official_packages.py"

PACKAGE_CAPABILITIES = {"entity.read", "storage.plugin", "clipboard.write"}


class ExtractPageTests(unittest.TestCase):
    def manifest(self) -> dict:
        return json.loads(MANIFEST.read_text(encoding="utf-8"))

    def test_manifest_is_a_menu_page_and_preview_surface(self) -> None:
        manifest = self.manifest()
        self.assertEqual(manifest["manifestVersion"], 3)
        self.assertEqual(manifest["kind"], "ui")
        self.assertEqual(manifest["id"], PLUGIN.name)
        self.assertEqual(manifest["id"], "com.mypaste.extract")
        self.assertRegex(manifest["version"], r"^\d+\.\d+\.\d+$")
        self.assertEqual(len(manifest["menus"]), 1)
        menu = manifest["menus"][0]
        self.assertEqual(menu["entry"], "panel.html")
        self.assertTrue(1 <= len(menu["title"]) <= 24)
        self.assertTrue(0 <= menu["order"] <= 999)
        self.assertNotIn("icon", menu)
        self.assertTrue((PLUGIN / menu["entry"]).is_file())
        # The preview surface reuses the same document: the page hides its input
        # half and reads the host's item text instead (PLUGINS.md §5.3).
        surface = manifest["surface"]
        self.assertEqual(surface["role"], "preview")
        self.assertEqual(surface["entry"], menu["entry"])
        self.assertEqual(surface["forms"], ["text", "link"])
        self.assertNotIn("chrome", surface)
        self.assertTrue((PLUGIN / surface["entry"]).is_file())

    def test_manifest_declares_the_runtime_and_its_commands(self) -> None:
        manifest = self.manifest()
        self.assertEqual(set(manifest["capabilities"]), PACKAGE_CAPABILITIES)
        runtime = manifest["runtime"]
        self.assertEqual(runtime["protocolVersion"], 2)
        self.assertEqual(runtime["mode"], "command")
        self.assertEqual(runtime["entrypoint"], "extract")
        self.assertNotIn("networkHosts", runtime)

        commands = {command["id"]: command for command in manifest["commands"]}
        self.assertEqual(
            set(commands),
            {"extract.scan", "extract.templates", "extract.keyinfo"},
        )
        for command in commands.values():
            self.assertEqual(command["forms"], ["text"])
            self.assertTrue(
                set(command["capabilities"]) <= PACKAGE_CAPABILITIES,
                command["id"],
            )
            self.assertTrue(1 <= len(command["title"]) <= 24, command["id"])

        # The two page-only commands never appear in a menu or on a card.
        self.assertNotIn("placement", commands["extract.scan"])
        self.assertNotIn("placement", commands["extract.templates"])
        self.assertEqual(
            set(commands["extract.scan"]["capabilities"]), {"entity.read"}
        )
        self.assertEqual(
            set(commands["extract.templates"]["capabilities"]),
            {"entity.read", "storage.plugin"},
        )

        # The card action is the one placed command, and the only one that may
        # write the clipboard.
        keyinfo = commands["extract.keyinfo"]
        self.assertEqual(keyinfo["placement"], ["card-action"])
        self.assertEqual(
            set(keyinfo["capabilities"]),
            {"entity.read", "storage.plugin", "clipboard.write"},
        )
        for command_id, command in commands.items():
            if command_id == "extract.keyinfo":
                continue
            self.assertNotIn("clipboard.write", command["capabilities"])

    def test_runtime_answers_every_declared_command(self) -> None:
        source = MAIN.read_text(encoding="utf-8")
        for command in self.manifest()["commands"]:
            with self.subTest(command=command["id"]):
                self.assertIn('"%s"' % command["id"], source)

    def test_page_calls_only_its_own_commands(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('var PLUGIN_ID = "com.mypaste.extract";', page)
        self.assertIn('"extract.scan"', page)
        self.assertIn('"extract.templates"', page)
        # The card action has no page: it runs from the card, not from here.
        self.assertNotIn("extract.keyinfo", page)

    def test_page_handles_preview_items(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('message.type === "item"', page)
        self.assertIn('data-mode="preview"', page)

    def test_page_answers_a_detach_draft_synchronously(self) -> None:
        # D-1252: the host asks for the page's working state and waits only
        # 150 ms, so the answer is the standard result posted in the same turn
        # — no invoke, no promise — carrying the provider's value.
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('message.type === "draft"', page)
        self.assertIn('typeof message.requestId === "number"', page)
        self.assertIn('type: "result", requestId: message.requestId', page)
        self.assertIn("ok: true, value: draftProvider()", page)
        self.assertIn("parent.postMessage(message, \"*\")", page)

    def test_page_carries_only_the_reader_state(self) -> None:
        # The draft is the reader's text and silenced chips, never the host's
        # item; an untouched menu page has nothing to carry.
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn("function draftProvider()", page)
        self.assertIn('if (mode !== "menu") return null;', page)
        self.assertIn(
            'if (state.source === "" && Object.keys(state.off).length === 0) '
            "return null;",
            page,
        )

    def test_page_applies_a_well_shaped_draft(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn("function applyDraft(value)", page)
        self.assertIn("source.value = value.source;", page)
        # The preview/result is recomputed from the carried source.
        self.assertIn("render(true);", page)
        # The draft arrives before the theme, so it is held until invokes work.
        self.assertIn("carriedWaiting", page)
        self.assertIn('if ("value" in message && mode === "menu")', page)

    def test_page_rejects_a_malformed_draft(self) -> None:
        # Wrong shape returns before anything is written, so the page is left
        # exactly as it was.
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn(
            'if (!value || typeof value !== "object" || Array.isArray(value)) '
            "return;",
            page,
        )
        self.assertIn('typeof value.source !== "string"', page)
        self.assertIn("value.source.length > MAX_SCAN", page)
        self.assertIn(
            "if (raw[keys[index]] !== true || keys[index].length > 128) return;",
            page,
        )

    def test_manifest_version_is_bumped(self) -> None:
        self.assertEqual(self.manifest()["version"], "2.0.5")

    def test_page_offers_the_template_editor(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('id="editor"', page)
        self.assertIn('id="editor-list"', page)
        self.assertIn("editor.showModal()", page)
        self.assertIn('op: "save"', page)
        self.assertIn('op: "read"', page)

    def test_page_holds_no_matcher_of_its_own(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        for marker in (
            "extract-engine:start",
            "createExtractEngine",
            "luhnCheckDigit",
            "idCheckDigit",
            "function scan(",
        ):
            with self.subTest(marker=marker):
                self.assertNotIn(marker, page)

    def test_page_stays_under_the_menu_ceiling(self) -> None:
        self.assertLessEqual(PAGE.stat().st_size, 256 * 1024)

    def test_page_reaches_no_network(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        for forbidden in (
            "fetch(",
            "XMLHttpRequest",
            "WebSocket",
            "sendBeacon",
            "<script src=",
            "<link ",
        ):
            with self.subTest(forbidden=forbidden):
                self.assertNotIn(forbidden, page)

    def test_page_uses_only_the_menu_channel(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('type: "copy"', page)
        self.assertIn('type: "invoke"', page)
        self.assertIn('type: "ready"', page)
        self.assertIn('type: "close"', page)
        self.assertNotIn('type: "call"', page)
        self.assertNotIn('type: "save"', page)

    def test_ready_and_close_carry_the_protocol_version(self) -> None:
        # Both host frames accept `ready` and `close` only as exactly
        # {v: 1, type}; a message without the version is dropped, and a
        # dropped `ready` means the theme never arrives.
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('post({ v: 1, type: "ready" });', page)
        self.assertIn('post({ v: 1, type: "close" });', page)
        self.assertNotIn('post({ type: "ready" })', page)
        self.assertNotIn('post({ type: "close" })', page)

    def test_page_fills_the_frame_the_host_gives_it(self) -> None:
        # The host sizes the settings menu canvas and the dock stage; a fixed
        # workspace floor makes the page overflow a 500x380pt menu window.
        page = PAGE.read_text(encoding="utf-8")
        self.assertNotIn("min-height: 330px", page)
        self.assertIn("min-height: 0;", page)
        self.assertIn("@media (max-height: 480px)", page)

    def test_page_takes_its_palette_from_the_host(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        # `line-strong` is not a host token, so the page derives it from the
        # ones it is given; a literal per scheme would be a second palette.
        self.assertIn(
            "--line-strong: color-mix(in srgb, var(--line) 70%, var(--ink-soft));",
            page)
        # The first frame guesses the system appearance; the host's theme
        # message remains the authority once it arrives.
        self.assertIn("prefers-color-scheme: dark", page)
        self.assertIn('root.dataset.scheme = message.scheme === "dark"', page)

    def test_packaging_stages_the_runtime_beside_the_page(self) -> None:
        specs = SPECS.read_text(encoding="utf-8")
        block = specs[specs.index('"com.mypaste.extract"'):]
        block = block[: block.index("},")]
        for expected in (
            '"menus": True',
            '"surface": True',
            '"module": "plugins/com.mypaste.extract/src"',
            '"entrypoint": "extract"',
            '"package": "./cmd/mypaste-extract"',
            '"goos": "darwin"',
            '"goarch": "arm64"',
        ):
            with self.subTest(expected=expected):
                self.assertIn(expected, block)


if __name__ == "__main__":
    unittest.main()
