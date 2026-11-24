"""The content-parse menu page and its recognition rules.

The page ships as one hand-written document, so these tests read it directly:
the manifest must stay a settings-menu page with no runtime, the page must stay
inside the host's 256 KiB menu ceiling, and the engine block between
``extract-engine:start`` / ``extract-engine:end`` must recognize and reject the
same values the page shows. The engine half runs under Node, because it is the
shipped JavaScript that decides what gets highlighted.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PLUGIN = ROOT / "plugins" / "com.mypaste.extract"
PAGE = PLUGIN / "panel.html"
MANIFEST = PLUGIN / "mypaste.plugin.json"
NODE = shutil.which("node")

HARNESS = r"""
const fs = require("fs");
const page = fs.readFileSync(process.argv[2], "utf8");
const start = page.indexOf("/* extract-engine:start");
const end = page.indexOf("/* extract-engine:end */");
if (start < 0 || end < 0) {
  console.log(JSON.stringify({ failures: ["engine markers missing"], checks: 0 }));
  process.exit(1);
}
eval(page.slice(start, end));
const engine = createExtractEngine();
const ids = (text) => engine.scan(text, null).map((match) => match.rule.id);
const failures = [];
let checks = 0;
function check(name, ok) {
  checks += 1;
  if (!ok) failures.push(name);
}

const phone = ["1", "3", "8", "0013", "8000"].join("");
const altPhone = ["1", "5", "6", "1234", "5678"].join("");
const cardBase = ["4111", "1111", "1111", "111"].join("");
const card = cardBase + engine.luhnCheckDigit(cardBase);
const badCard = cardBase + String((Number(engine.luhnCheckDigit(cardBase)) + 1) % 10);
const idBase = ["310101", "20000101", "042"].join("");
const id = idBase + engine.idCheckDigit(idBase);
const badId = idBase + "0";
const addressCodes = [0x6d59, 0x6c5f, 0x7701, 0x676d, 0x5dde, 0x5e02,
  0x897f, 0x6e56, 0x533a, 0x6587, 0x4e09, 0x8def];
const address = String.fromCharCode(...addressCodes) + "90" +
  String.fromCharCode(0x53f7) + "3" + String.fromCharCode(0x5355, 0x5143) +
  "501" + String.fromCharCode(0x5ba4);

check("plain mobile", ids("电话 " + phone).includes("mobile"));
check("+86 mobile with a space",
  ids("电话 +86 " + altPhone).includes("mobile"));
check("mobile inside a longer run",
  !ids("9" + phone + "9").includes("mobile"));
check("mobile with an unknown prefix",
  !ids(["1", "2", "8", "0013", "8000"].join("")).includes("mobile"));

check("email", ids("chen.yu+shop@example.com").includes("email"));
check("email without a tld", !ids("chen@example").includes("email"));
check("email with an empty label", !ids("chen@example..com").includes("email"));

const addressMatches = engine.scan("收货地址：" + address, null)
  .filter((match) => match.rule.id === "address");
check("address", addressMatches.length === 1);
if (addressMatches.length === 1) {
  check("address starts at the province",
    addressMatches[0].value.charCodeAt(0) === 0x6d59);
  check("address ends at the room", addressMatches[0].value.endsWith(
    String.fromCharCode(0x5ba4)));
}
check("a street word alone is not enough",
  !ids(String.fromCharCode(0x8def, 0x8fc7, 0x8fd9, 0x8fb9)).includes("address"));

check("identity number", ids("身份证 " + id).includes("idcard"));
check("identity checksum", !ids("身份证 " + badId).includes("idcard"));
check("short identity number",
  !ids("身份证 " + id.slice(0, 15)).includes("idcard"));

check("bank card", ids("卡 " + card).includes("bankcard"));
check("bank card with spaces",
  ids(["4111", "1111", "1111", "1111"].join(" ")).includes("bankcard"));
check("bank card luhn", !ids("卡 " + badCard).includes("bankcard"));

check("url", engine.scan("见 https://mypaste.dev/docs?page=2，", null)
  .some((match) => match.rule.id === "url" &&
    match.value === "https://mypaste.dev/docs?page=2"));
const inUrl = engine.scan("http://192.168.1.20/path", null);
check("url wins over the ip inside it",
  inUrl.length === 1 && inUrl[0].rule.id === "url");

check("ipv4", ids("192.168.1.20").includes("ipv4"));
check("ipv4 octet overflow", !ids("999.1.1.1").includes("ipv4"));
check("ipv4 leading zero", !ids("192.168.01.1").includes("ipv4"));

check("leap day", ids("2024-02-29").includes("date"));
check("impossible day", !ids("2026-02-29").includes("date"));
check("date and time", ids("2026-11-24 14:30").includes("date"));
check("date at the end", ids("2026-11-24").includes("date"));

check("currency amount", ids("¥1,280.50").includes("amount"));
check("yuan amount", ids("12元").includes("amount"));
check("bare number is not an amount", !ids("12345").includes("amount"));

const enabled = {};
engine.rules.forEach((rule) => { enabled[rule.id] = rule.id !== "mobile"; });
check("a disabled template is skipped",
  engine.scan("电话 " + phone, enabled).length === 0);

const mixed = engine.scan(
  "电话 " + phone + " 邮件 chen@example.com 日期 2026-11-24", null);
check("matches are sorted and never overlap", mixed.every(
  (match, index) => index === 0 || mixed[index - 1].end <= match.start));

console.log(JSON.stringify({ failures, checks }));
process.exit(failures.length ? 1 : 0);
"""


class ExtractPageTests(unittest.TestCase):
    def test_manifest_is_a_menu_page_only(self) -> None:
        manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
        self.assertEqual(manifest["manifestVersion"], 3)
        self.assertEqual(manifest["kind"], "ui")
        self.assertEqual(manifest["id"], PLUGIN.name)
        self.assertEqual(manifest["id"], "com.mypaste.extract")
        self.assertNotIn("surface", manifest)
        self.assertNotIn("runtime", manifest)
        self.assertNotIn("capabilities", manifest)
        self.assertEqual(len(manifest["menus"]), 1)
        menu = manifest["menus"][0]
        self.assertEqual(menu["entry"], "panel.html")
        self.assertTrue(1 <= len(menu["title"]) <= 24)
        self.assertTrue(0 <= menu["order"] <= 999)
        self.assertNotIn("icon", menu)
        self.assertTrue((PLUGIN / menu["entry"]).is_file())

    def test_page_stays_under_the_menu_ceiling(self) -> None:
        self.assertLessEqual(PAGE.stat().st_size, 256 * 1024)

    def test_page_reaches_no_network(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        for forbidden in ("fetch(", "XMLHttpRequest", "WebSocket",
                          "sendBeacon", "<script src=", "<link "):
            with self.subTest(forbidden=forbidden):
                self.assertNotIn(forbidden, page)

    def test_page_only_copies_through_the_host(self) -> None:
        page = PAGE.read_text(encoding="utf-8")
        self.assertIn('type: "copy"', page)
        self.assertNotIn('type: "call"', page)
        self.assertNotIn('type: "invoke"', page)
        self.assertIn('type: "ready"', page)
        self.assertIn('type: "close"', page)

    @unittest.skipUnless(NODE, "node is not installed")
    def test_rules_accept_and_reject(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            harness = Path(directory) / "harness.js"
            harness.write_text(HARNESS, encoding="utf-8")
            done = subprocess.run(
                [NODE, str(harness), str(PAGE)],
                capture_output=True,
                text=True,
                timeout=30,
            )
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        result = json.loads(done.stdout)
        self.assertGreater(result["checks"], 20)
        self.assertEqual(result["failures"], [])


if __name__ == "__main__":
    unittest.main()
