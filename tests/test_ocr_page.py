"""Contract tests for com.mypaste.ocr.

The manifest, the menu page and the resident Go runtime are three descriptions
of one protocol. These tests pin the places where they agree — the command id,
the action names, the declared hosts, the version — and the promises the page
makes: it reads pixels through the host, copies through the host, and never
opens a socket or a file of its own.
"""

from __future__ import annotations

import importlib.util
import json
import re
import sys
import unittest
from pathlib import Path
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.ocr"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
PAGE = (PACKAGE / "panel.html").read_text(encoding="utf-8")
MAIN = (PACKAGE / "src" / "cmd" / "mypaste-ocr" / "main.go").read_text(
    encoding="utf-8")
CLIENT = (PACKAGE / "src" / "internal" / "host" / "client.go").read_text(
    encoding="utf-8")
TRANSLATE = (PACKAGE / "src" / "internal" / "translate" / "translate.go").read_text(
    encoding="utf-8")
PICK = (PACKAGE / "src" / "internal" / "pick" / "grid.go").read_text(
    encoding="utf-8")

ACTIONS = {"capture", "recognize", "sample", "translate"}
HOST_SERVICES = {
    "screen.capture", "ocr.read", "asset.read", "entity.read",
    "network.outbound",
}


def load_module(name: str, path: Path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def load_official() -> dict:
    sys.path.insert(0, str(ROOT / "scripts"))
    return load_module("official_packages",
                       ROOT / "scripts" / "official_packages.py").OFFICIAL


class ManifestTests(unittest.TestCase):
    def test_one_menu_page_and_one_internal_command(self) -> None:
        self.assertEqual(MANIFEST["id"], "com.mypaste.ocr")
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        self.assertEqual(MANIFEST["version"], "1.0.1")

        menus = MANIFEST["menus"]
        self.assertEqual(len(menus), 1)
        menu = menus[0]
        self.assertEqual(menu["id"], "ocr.panel")
        self.assertEqual(menu["title"], "取字取色")
        self.assertEqual(menu["entry"], "panel.html")
        self.assertEqual(menu["order"], 69)
        self.assertEqual(menu["icon"], "image")
        self.assertEqual(menu["shortcut"], "Ctrl+Alt+X")
        # Host D-1329: the dock chord opens this page on the selected record.
        self.assertEqual(menu["panelShortcut"], "Ctrl+Alt+O")
        self.assertIs(menu["launcher"], True)

        commands = MANIFEST["commands"]
        self.assertEqual(len(commands), 1)
        command = commands[0]
        self.assertEqual(command["id"], "ocr.request")
        self.assertNotIn("placement", command)
        self.assertIs(command.get("longRunning"), True)
        self.assertEqual(command["output"], ["text"])

        self.assertTrue((PACKAGE / menu["entry"]).is_file())

    def test_the_runtime_is_resident_and_bounded_to_one_host(self) -> None:
        runtime = MANIFEST["runtime"]
        self.assertEqual(runtime["protocolVersion"], 2)
        self.assertEqual(runtime["mode"], "resident")
        self.assertEqual(runtime["entrypoint"], "ocr")
        self.assertEqual(runtime["networkHosts"], ["translate.googleapis.com"])

        endpoint_host = urlparse(
            re.search(r'Endpoint = "([^"]+)"', TRANSLATE).group(1)).hostname
        self.assertEqual(endpoint_host, runtime["networkHosts"][0])

    def test_the_closed_services_are_the_only_capabilities(self) -> None:
        self.assertEqual(set(MANIFEST["capabilities"]), HOST_SERVICES)
        self.assertEqual(set(MANIFEST["commands"][0]["capabilities"]),
                         HOST_SERVICES)
        self.assertIn("screen.capture", MANIFEST["capabilities"])
        self.assertIn("ocr.read", MANIFEST["capabilities"])
        for service in HOST_SERVICES:
            if service == "entity.read":
                # entity.read is the page's, not the runtime's: the host hands
                # the dock's selected record to the window itself (D-1329).
                continue
            self.assertIn('"%s"' % service, CLIENT)

    def test_the_manifest_version_is_the_runtime_version(self) -> None:
        version = re.search(r'const Version = "([^"]+)"', MAIN)
        self.assertIsNotNone(version)
        self.assertEqual(version.group(1), MANIFEST["version"])


class PackageTests(unittest.TestCase):
    def test_the_official_builder_ships_the_page_and_both_architectures(self) -> None:
        spec = load_official()["com.mypaste.ocr"]
        self.assertIs(spec["menus"], True)
        self.assertEqual(spec["entrypoint"], MANIFEST["runtime"]["entrypoint"])
        self.assertEqual(spec["package"], "./cmd/mypaste-ocr")
        module = ROOT / spec["module"]
        self.assertTrue((module / "go.mod").is_file())
        self.assertTrue((module / "cmd" / "mypaste-ocr" / "main.go").is_file())
        self.assertEqual(
            spec["targets"],
            [{"goos": "darwin", "goarch": "arm64"},
             {"goos": "darwin", "goarch": "amd64"}],
        )

    def test_the_packager_knows_the_new_services(self) -> None:
        services = load_module("package_services",
                               ROOT / "scripts" / "package.py").SERVICES
        self.assertIn("screen.capture", services)
        self.assertIn("ocr.read", services)
        self.assertLessEqual(HOST_SERVICES, services)


class PageTests(unittest.TestCase):
    def test_the_page_is_small_enough_for_a_menu_document(self) -> None:
        self.assertLessEqual(len(PAGE.encode("utf-8")), 256 * 1024)

    def test_the_first_frame_follows_the_system_appearance(self) -> None:
        head = PAGE.index("</head>")
        script = PAGE.index("prefers-color-scheme")
        self.assertLess(script, head)
        self.assertIn('document.documentElement.dataset.scheme = "dark"',
                      PAGE)
        self.assertIn(':root[data-scheme="dark"]', PAGE)

    def test_the_page_speaks_the_menu_channel(self) -> None:
        for required in ('type: "ready"', 'type: "invoke"', 'type: "copy"',
                         'type: "close"', 'message.type === "menu"',
                         'message.type === "item"', 'message.type === "theme"',
                         'message.type === "draft"',
                         "PLUGIN_ID = \"com.mypaste.ocr\"",
                         "COMMAND_ID = \"ocr.request\""):
            self.assertIn(required, PAGE)
        for action in ACTIONS:
            self.assertIn('invoke("%s"' % action, PAGE)
            self.assertIn('case "%s"' % action, MAIN)
        # A second view answers the split-window draft in the same event and
        # carries only the reader's own work state.
        self.assertIn("draftValue()", PAGE)
        self.assertIn("applyDraft(", PAGE)
        self.assertIn('value: draftValue()', PAGE)
        for carried in ("preview", "lines", "translation", "sample", "mode"):
            self.assertIn(carried + ":", PAGE)

    def test_a_carried_image_is_recognized_when_the_window_opens(self) -> None:
        # Host D-1329 hands the page the dock's record itself: an image is
        # already a data URL, and its entryId is all ocr.read needs. The page
        # starts recognizing once the theme arrives, unless a draft restored
        # this page's own state; a record that is not an image only gets a
        # notice and leaves the empty state alone.
        self.assertIn("carriedEntry = applyItem(message.item)", PAGE)
        self.assertIn("state.preview !== item.dataURL", PAGE)
        self.assertIn("if (carriedEntry && !draftRestored) recognize();", PAGE)
        self.assertIn("这个条目没有图片", PAGE)
        self.assertIn("draftRestored = applyDraft(value) || draftRestored", PAGE)

    def test_the_page_is_interactive_and_says_so(self) -> None:
        self.assertIn("可交互", PAGE)
        self.assertIn("移动指针取色", PAGE)
        for control in ("capture-region", "capture-full", "tab-text",
                        "tab-color", "recognize", "translate",
                        "copy-text", "copy-both", "copy-color"):
            self.assertIn('id="%s"' % control, PAGE)

    def test_the_page_reads_and_copies_only_through_the_host(self) -> None:
        for forbidden in ("fetch(", "XMLHttpRequest", "WebSocket",
                          "localStorage", "sessionStorage", "<form",
                          "document.cookie"):
            self.assertNotIn(forbidden, PAGE, forbidden)
        self.assertNotIn("user-select", PAGE)
        # Results and the translation are content a reader may select; the
        # host's base style keeps the rest of the UI unselectable (D-1301).
        self.assertIn('text.className = "text selectable"', PAGE)
        self.assertIn('class="translation-text selectable"', PAGE)

    def test_the_page_loads_no_outside_resource(self) -> None:
        self.assertIsNone(re.search(r"<script[^>]+src=", PAGE, re.I))
        self.assertIsNone(re.search(r"<link\b", PAGE, re.I))
        self.assertIsNone(re.search(r"@import", PAGE, re.I))
        self.assertIsNone(re.search(r"https?://", PAGE))

    def test_geometry_and_materials_come_from_the_house_rules(self) -> None:
        self.assertNotIn("!important", PAGE)
        self.assertIsNone(re.search(r"gradient\(", PAGE, re.I))
        allowed = {"var(--radius-xs)", "var(--radius-sm)", "var(--radius-md)",
                   "var(--radius-lg)", "var(--radius-xl)", "var(--radius-pill)",
                   "50%"}
        values = re.findall(r"border-radius:\s*([^;]+);", PAGE)
        self.assertTrue(values)
        for value in values:
            self.assertIn(value.strip(), allowed, value)
        # The host owns horizontal page margins; the page sets vertical
        # rhythm only.
        self.assertIn("padding: 20px 0 24px;", PAGE)

    def test_values_and_copy_targets_are_the_host_s_notations(self) -> None:
        self.assertIn("hex", PAGE)
        self.assertIn("rgb", PAGE)
        self.assertIn("hsl", PAGE)
        self.assertIn("copyText(", PAGE)
        self.assertNotIn("WriteAndBaseline", PAGE)


class RuntimeTests(unittest.TestCase):
    def test_the_runtime_opens_no_socket_and_no_file(self) -> None:
        for forbidden in ('"net/http"', '"net"', "os.ReadFile", "os.Open",
                          "os.WriteFile", "exec.Command", "ioutil"):
            self.assertNotIn(forbidden, MAIN, forbidden)
        # Only the host answers network requests; the runtime asks it.
        self.assertIn("r.client", MAIN)
        self.assertNotIn("http.Post", MAIN)
        self.assertNotIn("http.NewRequest", MAIN)

    def test_the_runtime_caches_one_grid_and_names_its_entry(self) -> None:
        self.assertIn("r.grid != nil && r.grid.EntryID == entryID", MAIN)
        self.assertIn("entryId", MAIN)
        self.assertIn("Sample", MAIN)

    def test_the_pixel_grid_keeps_a_mechanical_ceiling(self) -> None:
        self.assertIn("maxSourcePixels", PICK)
        self.assertIn("previewBase64Limit", PICK)

    def test_the_runtime_answers_with_its_own_ok_and_code(self) -> None:
        self.assertIn('json:"ok"', MAIN)
        self.assertIn('json:"code,omitempty"', MAIN)
        for code in ("bad-request", "capture-failed", "recognize-failed",
                     "sample-failed", "translate-failed", "unknown-command"):
            self.assertIn('"%s"' % code, MAIN)


if __name__ == "__main__":
    unittest.main()
