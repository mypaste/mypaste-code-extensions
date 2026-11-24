"""Contract tests for com.mypaste.hoppscotch.

The manifest, the page and the Go runtime are three descriptions of one
protocol: the page builds a JSON call, the runtime answers it, and the host
carries the lines in between. Nothing at build time compares them, so these
tests pin every place where a rename on one side would leave the other
silently broken — plus the local-only promise the package makes in its name.
"""

from __future__ import annotations

import importlib.util
import json
import re
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.hoppscotch"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
PAGE = (PACKAGE / "panel.html").read_text(encoding="utf-8")
MAIN = (PACKAGE / "src" / "cmd" / "mypaste-hoppscotch" / "main.go").read_text(
    encoding="utf-8")
API_GO = (PACKAGE / "src" / "internal" / "api" / "api.go").read_text(
    encoding="utf-8")
STATE_GO = (PACKAGE / "src" / "internal" / "state" / "state.go").read_text(
    encoding="utf-8")
HOOK_GO = (PACKAGE / "src" / "internal" / "hook" / "client.go").read_text(
    encoding="utf-8")
WS_GO = (PACKAGE / "src" / "internal" / "ws" / "ws.go").read_text(
    encoding="utf-8")
GO_MOD = (PACKAGE / "src" / "go.mod").read_text(encoding="utf-8")

ALL_GO = "\n".join([MAIN, API_GO, STATE_GO, HOOK_GO, WS_GO])


def load_build():
    sys.path.insert(0, str(ROOT / "scripts"))
    spec = importlib.util.spec_from_file_location(
        "build_official", ROOT / "scripts" / "build-official.py")
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def declared_menus() -> list[tuple[Path, dict]]:
    """Every menu any package in this repository declares, with its source."""
    menus = []
    for path in sorted((ROOT / "plugins").glob("*/mypaste.plugin.json")):
        manifest = json.loads(path.read_text(encoding="utf-8"))
        for menu in manifest.get("menus", []):
            menus.append((path, menu))
    return menus


class ManifestTests(unittest.TestCase):
    def test_one_menu_one_internal_command(self) -> None:
        self.assertEqual(MANIFEST["id"], "com.mypaste.hoppscotch")
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        self.assertIn("本地", MANIFEST["name"])
        # The runtime owns the network and the one saved document; nothing
        # else. entity.read is the host's requirement for any menu page that
        # hands text to its runtime (runtime.go refuses pipe input without
        # it), not a capability this package uses: hook.client calls only
        # storage.plugin.
        self.assertEqual(MANIFEST["capabilities"],
                         ["entity.read", "storage.plugin"])
        runtime = MANIFEST["runtime"]
        self.assertEqual(runtime["protocolVersion"], 2)
        self.assertEqual(runtime["mode"], "command")
        self.assertEqual(runtime["entrypoint"], "hoppscotch")

        menus = MANIFEST["menus"]
        self.assertEqual(len(menus), 1)
        self.assertEqual(menus[0]["id"], "hoppscotch.panel")
        self.assertEqual(menus[0]["title"], "Hoppscotch")
        self.assertEqual(menus[0]["entry"], "panel.html")
        self.assertEqual(menus[0]["order"], 55)
        self.assertEqual(menus[0]["icon"], "server")
        self.assertTrue((PACKAGE / menus[0]["entry"]).is_file())

        commands = MANIFEST["commands"]
        self.assertEqual(len(commands), 1)
        command = commands[0]
        self.assertEqual(command["id"], "hoppscotch.call")
        # One send may wait on a slow endpoint; the host only raises the
        # budget for a command that declares it.
        self.assertTrue(command["longRunning"])
        self.assertEqual(command["capabilities"], MANIFEST["capabilities"])
        # An internal command must not become a card action or palette entry.
        self.assertNotIn("placement", command)

    def test_the_menu_shortcut_is_its_own_chord(self) -> None:
        menu = MANIFEST["menus"][0]
        shortcut = menu["shortcut"]
        self.assertRegex(shortcut, r"^(?:Cmd|Ctrl|Alt|Shift)\+(?:Cmd|Ctrl|Alt|Shift)\+")
        others = [(path, other) for path, other in declared_menus()
                  if other.get("id") != menu["id"]]
        for path, other in others:
            self.assertNotEqual(other.get("shortcut"), shortcut,
                                f"{path} already registers {shortcut}")
            self.assertNotEqual(other.get("order"), menu["order"],
                                f"{path} already uses menu order {menu['order']}")

    def test_the_manifest_states_no_server(self) -> None:
        # Local-only is a property of the package, not a line in a README:
        # no endpoint, account or cloud host may be named anywhere in the
        # manifest or the page.
        text = json.dumps(MANIFEST, ensure_ascii=False) + PAGE
        self.assertNotIn("hoppscotch.io", text)
        self.assertNotIn("hoppscotch.com", text)
        self.assertNotIn("cloud", text.lower())
        self.assertNotIn("telemetry", text.lower())

    def test_version_agrees_with_the_runtime(self) -> None:
        version = re.search(r'const Version = "([^"]+)"', MAIN)
        self.assertIsNotNone(version)
        self.assertEqual(version.group(1), MANIFEST["version"])

    def test_the_official_spec_names_the_same_entrypoint(self) -> None:
        build = load_build()
        spec = build.OFFICIAL["com.mypaste.hoppscotch"]
        self.assertEqual(spec["entrypoint"], MANIFEST["runtime"]["entrypoint"])
        self.assertTrue((ROOT / spec["module"]).is_dir())
        self.assertEqual(spec["assets"], {"panel.html": "panel.html"})
        goarch = sorted(target["goarch"] for target in spec["targets"])
        self.assertEqual(goarch, ["amd64", "arm64"])
        for target in spec["targets"]:
            self.assertEqual(target["goos"], "darwin")
        self.assertEqual(spec["package"], "./cmd/mypaste-hoppscotch")


class PageTests(unittest.TestCase):
    def test_the_page_is_one_document_inside_the_host_cap(self) -> None:
        self.assertLess(len(PAGE.encode("utf-8")), 256 * 1024)
        self.assertNotIn("<link", PAGE)
        self.assertNotIn("<script src=", PAGE)
        self.assertNotIn("document.write", PAGE)
        self.assertNotIn("eval(", PAGE)

    def test_page_talks_only_through_the_host_bridge(self) -> None:
        # "WebSocket" may appear as a word in copy and in generated snippets;
        # constructing one would be a second network path, so the page never
        # calls the constructor or the global.
        for forbidden in ("fetch(", "XMLHttpRequest", "new WebSocket(",
                          "window.WebSocket", "localStorage", "sessionStorage",
                          "indexedDB", "navigator.clipboard"):
            self.assertNotIn(forbidden, PAGE, forbidden)
        # Exactly one ready announcement, after every listener exists.
        self.assertEqual(PAGE.count('type: "ready"'), 1)
        self.assertIn('var PLUGIN_ID = "com.mypaste.hoppscotch";', PAGE)
        self.assertIn('var COMMAND_ID = "hoppscotch.call";', PAGE)
        self.assertIn('pluginId: PLUGIN_ID, commandId: COMMAND_ID', PAGE)
        # The page's own Escape closes its layers; leaving the settings
        # window stays the host's decision (D-1107).
        self.assertNotIn('type: "close"', PAGE)

    def test_the_pages_actions_are_the_runtimes_cases(self) -> None:
        asked = set(re.findall(r'action:\s*"([a-z]+)"', PAGE))
        served = set(re.findall(r'case "([a-z]+)":', MAIN))
        self.assertEqual(asked, {"send", "ws", "load", "save"})
        self.assertEqual(asked, served)

    def test_the_two_sides_use_the_same_field_names(self) -> None:
        # Request shape: api.Request's tags are what the page writes.
        for field in ("method", "url", "headers", "body", "timeoutMs"):
            self.assertIn(f'json:"{field}', API_GO)
        self.assertIn("method: current.method", PAGE)
        self.assertIn("url: url,", PAGE)
        self.assertIn("timeoutMs: 30000", PAGE)
        # Header rows are name/value/enabled on both sides.
        self.assertIn('"name"', API_GO)
        self.assertIn("name: name, value:", PAGE)
        # Answer shape: ok, response, state, error are read by name.
        for field in ("OK", "Response", "State", "Error"):
            self.assertIn(field, MAIN)
        for field in ("answer.ok", "answer.response", "answer.state", "answer.error"):
            self.assertIn(field, PAGE)

    def test_page_takes_its_appearance_from_the_host(self) -> None:
        self.assertIn('message.type === "theme"', PAGE)
        self.assertIn('root.style.setProperty("--" + name, tokens[name])', PAGE)
        self.assertIn('root.style.removeProperty("--" + name)', PAGE)
        self.assertIn('setAttribute("data-scheme"', PAGE)
        # It never picks its own scheme: the attribute comes from the host
        # message, and the page has no theme listener of its own.
        self.assertNotIn("prefers-color-scheme", PAGE)

    def test_the_page_uses_the_radius_ladder_and_no_decoration(self) -> None:
        values = [value.strip() for value in
                  re.findall(r"border-radius:\s*([^;]+);", PAGE)]
        self.assertTrue(values)
        allowed = re.compile(r"^(?:50%|var\(--radius-(?:xs|sm|md|lg|pill)\))$")
        for value in values:
            self.assertRegex(value, allowed)
        self.assertNotIn("gradient", PAGE)

    def test_absolute_urls_load_nothing(self) -> None:
        urls = set(re.findall(r"""https?://[^\s"'<>)]+""", PAGE))
        # One example in the URL field's placeholder; nothing is requested.
        self.assertEqual(urls, {"https://api.example.com/users"})

    def test_the_page_keeps_what_it_saves_small(self) -> None:
        self.assertIn("var MAX_BODY = 256 * 1024;", PAGE)
        self.assertIn("var STATE_BUDGET = 256 * 1024;", PAGE)
        # The runtime refuses a document over 512 KiB; the page stays under
        # half so escaping cannot push a save over it.
        budget = int(re.search(r"STATE_BUDGET = (\d+) \* 1024", PAGE).group(1))
        limit = int(re.search(r"MaxBytes\s+= (\d+) << 10", STATE_GO).group(1))
        self.assertLessEqual(budget * 1024, (limit << 10) // 2)
        self.assertIn("state.history.slice(0, 100)", PAGE)

    def test_the_page_composes_auth_headers_in_one_place(self) -> None:
        self.assertIn('"Bearer " + token', PAGE)
        self.assertIn('"Basic " + base64(', PAGE)
        # An explicit Authorization header is replaced by the auth tab, not
        # sent twice.
        self.assertEqual(
            PAGE.count('name.toLowerCase() === "authorization"'), 1)

    def test_a_saved_response_stays_attached_and_bounded(self) -> None:
        # Examples live on the saved request beside history, so a reload keeps
        # them and the runtime's one document stays under budget.
        self.assertIn("var EXAMPLE_BODY = 16 * 1024;", PAGE)
        self.assertIn("var MAX_EXAMPLES = 3;", PAGE)
        self.assertIn("request.examples = normalizeExamples(raw.examples);", PAGE)
        self.assertIn("first.request.examples = first.request.examples.filter(", PAGE)
        for node in ("example-pick", "save-example", "example-delete"):
            self.assertIn(f'id="{node}"', PAGE)
        # The example is cut on bytes, never mid-character.
        self.assertIn('new TextDecoder("utf-8", { fatal: false })', PAGE)

    def test_import_reads_postman_collections_in_the_page(self) -> None:
        # The file never leaves the page: the picker hands it to File.text(),
        # and the parser maps Postman's shapes onto this plugin's model.
        self.assertIn("function parsePostman(source)", PAGE)
        self.assertIn("function toPostmanRequest(item, folderId, inheritedAuth, notes)", PAGE)
        self.assertIn("file.text().then(function (value)", PAGE)
        self.assertIn("params.push({", PAGE)
        self.assertIn("result.contentType = \"application/x-www-form-urlencoded\";", PAGE)
        self.assertIn("truncateBytes(result.text, MAX_BODY)", PAGE)
        for node in ("collection-import", "dialog-import", "import-file", "import-confirm"):
            self.assertIn(f'id="{node}"', PAGE)

    def test_import_also_reads_a_curl_command(self) -> None:
        # A pasted curl loads the editor; the shell words are read in the page
        # so the command never leaves it.
        for function in ("looksLikeCurl(value)", "shellTokens(value)",
                         "parseCurl(source)", "runCurlImport(source)",
                         "applyCurlImport(parsed)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("if (looksLikeCurl(source)) {", PAGE)
        self.assertIn('accept=".json,.sh,.txt,application/json,text/plain"', PAGE)
        for flag in ('case "-X":', 'case "--header":', 'case "-d":',
                     'case "--data-raw":', 'case "--data-urlencode":',
                     'case "-u":', 'case "-G":', 'case "-I":', 'case "--json":'):
            self.assertIn(flag, PAGE)

    def test_the_page_generates_the_request_as_code(self) -> None:
        # Postman's code action: the shape the send button would use, written
        # for five languages. Generation never runs anything.
        self.assertIn("function generateSnippet(shape, language)", PAGE)
        self.assertIn("function openCodeDialog()", PAGE)
        self.assertIn(
            'current.method === "WS" ? buildSession() : buildOutgoing()', PAGE)
        for language in ("curl", "python", "go", "node", "php"):
            self.assertIn(f'data-clang="{language}"', PAGE)
            self.assertIn(f'case "{language}":', PAGE)
        for builder in ("codeCurl", "codePython", "codeGo", "codeNode",
                        "codePhp", "codeCurlSession", "codePythonSession",
                        "codeGoSession", "codeNodeSession", "codePhpSession"):
            self.assertIn(f"function {builder}(", PAGE)
        self.assertIn('id="generate-code"', PAGE)
        self.assertIn('"dialog-import", "dialog-code"', PAGE)
        # A session's snippets say what the one-shot session does.
        self.assertIn("等收集窗口结束后关闭", PAGE)

    def test_a_websocket_request_is_one_session(self) -> None:
        self.assertIn('"OPTIONS", "WS"]', PAGE)
        self.assertIn("var HOLD_CHOICES = [1000, 3000, 10000];", PAGE)
        for node in ("messages-text", "ws-hold", "response-frames"):
            self.assertIn(f'id="{node}"', PAGE)
        self.assertIn("sendSession();", PAGE)
        self.assertIn('action: "ws", session', PAGE)
        self.assertIn('json:"session,omitempty"', MAIN)
        for field in ("messages", "holdMs"):
            self.assertIn(f'json:"{field}', WS_GO)

    def test_a_dialog_lifts_off_the_page_without_a_scrim(self) -> None:
        # The overlay is a transparent hit target; the dialog separates itself
        # with a raised surface, a strong hairline and a shadow, so the
        # workbench stays readable behind it.
        block = re.search(r"\.overlay \{(.*?)\}", PAGE, re.S)
        self.assertIsNotNone(block)
        self.assertNotIn("background", block.group(1))
        self.assertIn("border: 1px solid var(--line-strong);", PAGE)
        self.assertIn("background: var(--surface-raised);", PAGE)
        # A question stacked on a dialog has to read higher than it.
        self.assertIn("#side-overlay .dialog", PAGE)

    def test_one_control_height_and_two_button_kinds(self) -> None:
        # Every text field and framed button shares --control-h; the quiet
        # button is the only other kind, so a toolbar cannot invent a size.
        self.assertIn("--control-h: 30px;", PAGE)
        self.assertNotIn("height: 36px;", PAGE)
        # No second height survives for the rail header either: the section's
        # text actions are the same 30px row as the buttons below them.
        self.assertNotIn("height: 22px;", PAGE)
        self.assertNotIn("ghost small", PAGE)
        self.assertNotIn("link-button", PAGE)
        self.assertIn("height: var(--control-h);", PAGE)
        # Per-collection counts are gone; the section keeps its own total.
        self.assertNotIn("tree-count", PAGE)
        self.assertIn('id="collection-total"', PAGE)


class RuntimeTests(unittest.TestCase):
    def test_go_module_and_floor(self) -> None:
        self.assertIn("module github.com/", GO_MOD)
        self.assertIn("go 1.27.1", GO_MOD)

    def test_the_runtime_enforces_the_command_and_storage_key(self) -> None:
        self.assertIn('commandCall = "hoppscotch.call"', MAIN)
        self.assertIn('storageKey  = "workspace.json"', MAIN)
        self.assertIn("requested.CommandID != commandCall", MAIN)
        self.assertIn('requested.Method != "invoke"', MAIN)

    def test_the_runtime_calls_only_private_storage(self) -> None:
        services = set(re.findall(r'c\.Call\(ctx, "([a-z.]+)"', HOOK_GO))
        self.assertEqual(services, {"storage.plugin"})

    def test_the_runtime_bounds_the_network(self) -> None:
        # Only the two URL schemes exist; a file or ssh URL is refused
        # before any dial happens.
        self.assertIn('!= "http"', API_GO)
        self.assertIn('!= "https"', API_GO)
        for limit in ("MaxResponseBytes", "MaxRequestBytes", "MaxHeaders",
                      "MaxHeaderBytes", "MaxURLBytes", "MaxResponseHeaderBytes",
                      "DefaultTimeout", "MaxTimeout", "maxRedirects"):
            self.assertIn(limit, API_GO)
        self.assertIn("CheckRedirect", API_GO)
        # A body that is actually machine bytes — NUL, invalid UTF-8 or a
        # control-heavy text — is reported, never sent to the page.
        self.assertIn("func isBinary", API_GO)
        self.assertIn("utf8.Valid", API_GO)

    def test_the_runtime_bounds_a_websocket_session(self) -> None:
        # One session is bounded on every axis that grows: messages sent,
        # frames kept, text per frame and the whole transcript.
        for limit in ("MaxMessages", "MaxMessageBytes", "MaxSendBytes",
                      "MaxFrameBytes", "MaxFrames", "MaxFrameText",
                      "MaxTranscriptBytes", "MaxHeaders", "MaxHeaderBytes",
                      "MaxURLBytes", "DefaultHoldMs", "MinHoldMs", "MaxHoldMs",
                      "DefaultTimeout", "MaxTimeout"):
            self.assertIn(limit, WS_GO)
        # Only ws and wss are dialled; the scheme gate runs before a socket.
        self.assertIn('target.Scheme != "ws"', WS_GO)
        self.assertIn('target.Scheme != "wss"', WS_GO)
        # The client masks what it sends and refuses a masked server frame
        # (RFC 6455 §5.1), and answers ping/close instead of dropping them.
        self.assertIn("func readFrame(", WS_GO)
        self.assertIn("func writeFrame(", WS_GO)
        self.assertIn("Sec-WebSocket-Key", WS_GO)
        # A session reaches the page through the ws package's own type.
        self.assertIn("*ws.Request", MAIN)
        self.assertIn("*ws.Session", MAIN)

    def test_the_runtime_writes_no_log(self) -> None:
        # No URL, header or body may reach a log; the only writes are the
        # protocol lines the host reads.
        self.assertNotIn('"log"', ALL_GO)
        self.assertNotIn("fmt.Print", ALL_GO)
        self.assertNotIn("log.Print", ALL_GO)
        self.assertIn("os.Stdout", MAIN)

    def test_state_validation_bounds_the_document(self) -> None:
        self.assertIn("MaxBytes", STATE_GO)
        self.assertIn("MaxItems", STATE_GO)
        self.assertIn("func Validate(", STATE_GO)
        # The three lists are the whole document shape.
        for key in ('"collections"', '"history"', '"environments"'):
            self.assertIn(key, STATE_GO)


class PackageTests(unittest.TestCase):
    def test_the_archive_carries_the_binaries_and_the_page(self) -> None:
        build = load_build()
        spec = build.OFFICIAL["com.mypaste.hoppscotch"]
        with tempfile.TemporaryDirectory() as raw:
            staging = Path(raw)
            manifest = build.stage_package(
                "com.mypaste.hoppscotch", spec, staging)
            self.assertEqual(manifest["version"], MANIFEST["version"])
            names = sorted(
                str(path.relative_to(staging))
                for path in staging.rglob("*") if path.is_file())
        expected = ["bin/darwin/amd64/" + spec["entrypoint"],
                    "bin/darwin/arm64/" + spec["entrypoint"],
                    "mypaste.plugin.json",
                    "panel.html"]
        self.assertEqual(names, expected)
        self.assertFalse(any(name.endswith(".go") for name in names))


if __name__ == "__main__":
    unittest.main()
