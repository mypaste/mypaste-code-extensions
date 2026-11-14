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
  formatPercent, formatReport,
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


if __name__ == "__main__":
    unittest.main()
