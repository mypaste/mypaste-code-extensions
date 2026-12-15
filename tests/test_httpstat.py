"""Unit tests for the HTTP timing page's report module.

The package's pure module (`src/report.ts`) is bundled with the same esbuild
the surface build uses and executed under Node. Fixtures are synthetic timing
reports: no request is made, no entry is read, and the module never touches
the network or the clipboard.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.httpstat"
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

const work = process.argv[2];
const {
  parseReport, phases, marks, formatDuration, formatBytes, formatSpeed,
  formatPercent, formatReport, encodeDraft, decodeDraft,
} = await import(pathToFileURL(path.join(work, "report.mjs")).href);

const checks = [];

const secure = {
  url: "https://example.com/",
  method: "GET",
  status: 200,
  statusText: "OK",
  statusLine: "HTTP/2.0 200 OK",
  proto: "HTTP/2.0",
  remoteAddr: "203.0.113.5:443",
  remoteIp: "203.0.113.5",
  remotePort: "443",
  tls: { version: "TLS 1.3", cipher: "TLS_AES_128_GCM_SHA256", protocol: "h2" },
  contentType: "text/html; charset=UTF-8",
  contentLength: 1256,
  size: 1256,
  bodyTruncated: false,
  headers: [{ name: "Content-Type", value: "text/html; charset=UTF-8" }],
  timings: {
    dns: 12, connect: 30, tls: 40, server: 20, transfer: 2, total: 104,
    namelookup: 12, pretransfer: 82, starttransfer: 102,
  },
};

const report = parseReport(JSON.stringify(secure));
assert.equal(report.status, 200);
assert.equal(report.tls.version, "TLS 1.3");
assert.equal(report.headers.length, 1);
checks.push("parse keeps the runtime's fields");

const layout = phases(report);
assert.deepEqual(layout.map((phase) => phase.key), ["dns", "connect", "tls", "server", "transfer"]);
assert.deepEqual(layout.map((phase) => phase.label), ["DNS 查询", "TCP 连接", "TLS 握手", "等待响应", "内容传输"]);
assert.equal(layout[0].start, 0);
assert.equal(layout[1].start, 12);
assert.equal(layout[2].start, 42);
assert.equal(layout[3].start, 82);
assert.equal(layout[4].start, 102);
const widths = layout.reduce((sum, phase) => sum + phase.width, 0);
assert.ok(Math.abs(widths - 1) < 1e-9, `phase widths sum to ${widths}`);
for (let index = 1; index < layout.length; index += 1) {
  assert.ok(layout[index].offset >= layout[index - 1].offset, "offsets stay ordered");
}
checks.push("phases reconstruct the timeline from the marks");

const secureMarks = marks(report);
assert.deepEqual(secureMarks.map((mark) => mark.value), [12, 82, 102, 104]);
assert.deepEqual(secureMarks.map((mark) => mark.label), ["解析完成", "握手完成", "开始响应", "总计"]);
assert.ok(Math.abs(secureMarks[0].ratio - 12 / 104) < 1e-9, "the first mark sits at its share");
assert.equal(secureMarks[3].ratio, 1);
for (let index = 1; index < secureMarks.length; index += 1) {
  assert.ok(secureMarks[index].ratio >= secureMarks[index - 1].ratio, "mark ratios stay ordered");
}
checks.push("marks expose the cumulative checkpoints and where they land");

const plain = parseReport(JSON.stringify({
  ...secure,
  url: "http://example.com/",
  statusLine: "HTTP/1.1 200 OK",
  proto: "HTTP/1.1",
  tls: undefined,
  timings: { ...secure.timings, tls: 0, pretransfer: 42 },
}));
assert.equal(plain.tls, undefined);
assert.deepEqual(phases(plain).map((phase) => phase.key), ["dns", "connect", "server", "transfer"]);
assert.deepEqual(marks(plain).map((mark) => mark.label), ["解析完成", "连接完成", "开始响应", "总计"]);
checks.push("plain HTTP has no handshake row");

const zero = parseReport(JSON.stringify({
  ...secure,
  timings: { dns: 0, connect: 0, tls: 0, server: 0, transfer: 0, total: 1, namelookup: 0, pretransfer: 0, starttransfer: 1 },
}));
assert.ok(phases(zero).every((phase) => phase.width === 0));
assert.equal(zero.timings.total, 1);
checks.push("zero spans stay on the track without inventing width");

for (const broken of [
  "not json",
  JSON.stringify({ ...secure, status: 99 }),
  JSON.stringify({ ...secure, timings: {} }),
  JSON.stringify({ ...secure, timings: { ...secure.timings, total: 0 } }),
]) {
  assert.throws(() => parseReport(broken), /计时/);
}
checks.push("a malformed report is an error, not zeroes");

const manyHeaders = parseReport(JSON.stringify({
  ...secure,
  headers: Array.from({ length: 200 }, (_, index) => ({ name: `X-${index}`, value: "v" })),
}));
assert.equal(manyHeaders.headers.length, 128);
checks.push("header lists are bounded");

// D-1252: a detach carries the typed URL and the report on screen, drops the
// response headers, and refuses anything malformed.
const encoded = encodeDraft("https://example.com/", report);
assert.equal(encoded.v, 1);
assert.equal(encoded.url, "https://example.com/");
assert.equal(encoded.report.status, 200);
assert.equal(encoded.report.timings.total, 104);
assert.equal(encoded.report.headers, undefined);
assert.equal("body" in encoded.report, false);
assert.deepEqual(encoded.report.tls, secure.tls);
assert.equal(encodeDraft("", null), null);
assert.equal(encodeDraft("", report) !== null, true);
checks.push("a draft carries the URL and the report, never the headers");

const restored = decodeDraft(encoded);
assert.equal(restored.url, "https://example.com/");
assert.deepEqual(restored.report, { ...secure, headers: [] });
checks.push("a well-shaped draft restores the same answer");

const typed = decodeDraft({ v: 1, url: "https://example.org/", report: null });
assert.equal(typed.url, "https://example.org/");
assert.equal(typed.report, null);
checks.push("a draft with only a typed URL is accepted");

// Headers a draft smuggles in are ignored: the second window shows none.
const smuggled = decodeDraft({
  ...encoded,
  report: { ...encoded.report, headers: [{ name: "Set-Cookie", value: "secret" }] },
});
assert.deepEqual(smuggled.report.headers, []);

for (const broken of [
  null,
  "draft",
  42,
  {},
  { v: 2, url: "https://example.com/", report: null },
  { v: 1, url: 7, report: null },
  { v: 1, url: "x".repeat(4097), report: null },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, status: 99 } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, status: 200.5 } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, timings: { ...encoded.report.timings, total: 0 } } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, timings: { ...encoded.report.timings, total: Number.POSITIVE_INFINITY } } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, timings: { ...encoded.report.timings, dns: -1 } } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, bodyTruncated: "no" } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, tls: { version: 1, cipher: "x" } } },
  { v: 1, url: "https://example.com/", report: { ...encoded.report, contentType: 5 } },
]) {
  assert.equal(decodeDraft(broken), null, `malformed draft was accepted: ${JSON.stringify(broken)}`);
}
checks.push("a malformed draft is refused and leaves the page unchanged");

assert.equal(formatDuration(0.4), "0.4 ms");
assert.equal(formatDuration(93.84), "93.8 ms");
assert.equal(formatDuration(1234), "1.23 s");
assert.equal(formatDuration(12500), "12.5 s");
assert.equal(formatBytes(648), "648 B");
assert.equal(formatBytes(2048), "2.0 KB");
assert.equal(formatBytes(1572864), "1.50 MB");
assert.equal(formatSpeed(2048, 1000), "2.0 KB/s");
assert.equal(formatSpeed(0, 10), "");
assert.equal(formatPercent(0.333), "33%");
assert.equal(formatPercent(0.001), "<1%");
assert.equal(formatPercent(0), "—");
checks.push("durations, sizes and shares read well");

const text = formatReport(report);
for (const expected of [
  "HTTP/2.0 200 OK",
  "地址: https://example.com/",
  "IP: 203.0.113.5:443",
  "TLS: TLS 1.3 · TLS_AES_128_GCM_SHA256 (h2)",
  "DNS 查询: 12.0 ms",
  "TCP 连接: 30.0 ms",
  "TLS 握手: 40.0 ms",
  "等待响应: 20.0 ms",
  "内容传输: 2.0 ms",
  "总计: 104.0 ms",
  "解析完成 12.0 ms · 握手完成 82.0 ms · 开始响应 102.0 ms · 总计 104.0 ms",
]) {
  assert.ok(text.includes(expected), `report is missing ${expected}`);
}
checks.push("the copy report carries every phase");

console.log(JSON.stringify(checks));
"""


class HttpstatReportTests(unittest.TestCase):
    def test_report_module(self) -> None:
        if NODE is None or not ESBUILD.exists():
            raise unittest.SkipTest("node and esbuild are needed for the httpstat test")
        with tempfile.TemporaryDirectory() as work:
            bundled = Path(work) / "report.mjs"
            subprocess.run(
                [str(ESBUILD), str(PACKAGE / "src" / "report.ts"), "--bundle",
                 "--format=esm", "--platform=node", f"--outfile={bundled}"],
                check=True,
                capture_output=True,
                text=True,
            )
            runner = Path(work) / "runner.mjs"
            runner.write_text(RUNNER, encoding="utf-8")
            done = subprocess.run(
                [NODE, str(Path(work) / "runner.mjs"), work],
                check=False,
                capture_output=True,
                text=True,
                timeout=60,
            )
            if done.returncode != 0:
                self.fail(done.stderr.strip() or done.stdout.strip())
            checks = json.loads(done.stdout.strip().splitlines()[-1])
            self.assertGreaterEqual(len(checks), 7)

    def test_manifest_declares_the_internal_probe(self) -> None:
        manifest = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["kind"], "ui")
        self.assertEqual(manifest["name"], "httpstat")
        self.assertEqual(manifest["surface"]["forms"], ["link"])
        self.assertEqual(manifest["surface"]["role"], "open")
        self.assertEqual(manifest["surface"]["chrome"], "page")
        self.assertEqual(manifest["runtime"], {
            "protocolVersion": 2, "mode": "command", "entrypoint": "httpstat",
        })
        commands = manifest["commands"]
        self.assertEqual([command["id"] for command in commands], ["probe"])
        self.assertNotIn("placement", commands[0])
        self.assertEqual(commands[0]["capabilities"], ["entity.read"])
        self.assertIn("entity.read", manifest["capabilities"])
        self.assertIn("clipboard.write", manifest["capabilities"])
        # The page never loads remote subresources: the request happens in the
        # runtime, so the document keeps the host's closed CSP.
        self.assertNotIn("surface.network", manifest["capabilities"])

    def test_page_answers_the_detach_draft(self) -> None:
        """D-1252: the mounted page answers a detach synchronously from memory."""
        bridge = (PACKAGE / "src" / "bridge.ts").read_text(encoding="utf-8")
        main = (PACKAGE / "src" / "main.ts").read_text(encoding="utf-8")
        # The ask reuses the channel's standard result and carries the
        # provider's value back in the same turn.
        self.assertIn('function isDraftAsk(', bridge)
        self.assertIn('function isDraftDelivery(', bridge)
        self.assertIn('type: "result"', bridge)
        self.assertIn("requestId: data.requestId", bridge)
        self.assertIn("ok: true", bridge)
        self.assertIn("value: draftProvider ? draftProvider() : null", bridge)
        # The delivery lands at most once and a late receiver still learns it.
        self.assertIn("if (draftDelivered) return;", bridge)
        self.assertIn("listener(carriedDraft);", bridge)
        # The page feeds its own working state and applies a validated draft.
        self.assertIn(
            "bridge.setDraftProvider(() => encodeDraft(urlInput.value, lastReport))",
            main,
        )
        self.assertIn("bridge.onDraft((draft) => {", main)
        self.assertIn("const carried = decodeDraft(draft);", main)
        self.assertIn("if (carried === null) return;", main)
        # The shipped page keeps the same markers once bundled.
        page = PACKAGE / "preview.html"
        if page.exists():
            html = page.read_text(encoding="utf-8")
            for marker in ('"draft"', 'type:"result"', "requestId:", '"value"'):
                self.assertIn(marker, html)

    def test_manifest_version_is_bumped(self) -> None:
        manifest = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["version"], "1.1.4")
        # No other package source declares a version, so the manifest is the
        # single owner; no stale copy of the previous one may remain.
        for source in list((PACKAGE / "src").rglob("*.ts")) + list((PACKAGE / "src").rglob("*.go")):
            self.assertNotIn("1.1.2", source.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
