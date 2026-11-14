"""Unit tests for the response-header and certificate page.

The page's pure module (`src/report.ts`) is bundled with the same esbuild the
surface build uses and executed under Node. Fixtures are synthetic inspection
reports: no request is made, no entry is read, and the module never touches
the network or the clipboard. The Go runtime has its own `go test` suite in
the package.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.response-inspector"
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

const work = process.argv[2];
const {
  parseReport, statusVerdict, statusTone, formatDuration, commonName,
  validity, validityState, validityLabel, formatInstant, formatReport,
} = await import(pathToFileURL(path.join(work, "report.mjs")).href);

const checks = [];

const fixture = {
  requestUrl: "https://example.com/a",
  finalUrl: "https://www.example.com/b",
  status: 200,
  statusText: "OK",
  proto: "HTTP/2.0",
  durationMs: 183,
  redirects: [
    { from: "https://example.com/a", to: "https://www.example.com/b", status: 301 },
  ],
  headers: [
    { name: "content-type", value: "text/html; charset=UTF-8" },
    { name: "strict-transport-security", value: "max-age=31536000" },
  ],
  tls: {
    version: "TLS 1.3",
    cipherSuite: "TLS_AES_128_GCM_SHA256",
    alpn: "h2",
    serverName: "www.example.com",
    verified: true,
    chain: [
      {
        subject: "CN=www.example.com,O=Example",
        issuer: "CN=Example Intermediate CA,O=Example",
        serial: "01ab",
        notBefore: "2026-01-01T00:00:00Z",
        notAfter: "2027-01-01T00:00:00Z",
        dnsNames: ["www.example.com", "example.com"],
        ipAddresses: [],
        isCa: false,
        signatureAlgorithm: "SHA256-RSA",
        publicKeyAlgorithm: "ECDSA",
        publicKeyBits: 256,
        sha256: "aa:bb",
      },
      {
        subject: "CN=Example Intermediate CA,O=Example",
        issuer: "CN=Example Root CA,O=Example",
        serial: "02cd",
        notBefore: "2020-01-01T00:00:00Z",
        notAfter: "2030-01-01T00:00:00Z",
        dnsNames: [],
        ipAddresses: [],
        isCa: true,
        signatureAlgorithm: "SHA256-RSA",
        publicKeyAlgorithm: "RSA",
        publicKeyBits: 4096,
        sha256: "cc:dd",
      },
    ],
  },
};

const report = parseReport(JSON.stringify(fixture));
assert.equal(report.status, 200);
assert.equal(report.headers.length, 2);
assert.equal(report.tls.version, "TLS 1.3");
assert.equal(report.tls.chain.length, 2);
assert.equal(report.tls.chain[0].publicKeyBits, 256);
assert.deepEqual(report.tls.chain[0].dnsNames, ["www.example.com", "example.com"]);
checks.push("parse keeps the runtime's fields");

const plain = parseReport(JSON.stringify({ ...fixture, tls: undefined }));
assert.equal(plain.tls, null);
checks.push("a report without TLS stays readable");

for (const broken of [
  "not json",
  JSON.stringify({}),
  JSON.stringify({ status: "200" }),
  JSON.stringify(null),
]) {
  assert.equal(parseReport(broken), null);
}
checks.push("a malformed report is null, not a guess");

assert.equal(statusVerdict(200), "成功");
assert.equal(statusVerdict(301), "重定向");
assert.equal(statusVerdict(404), "客户端错误");
assert.equal(statusVerdict(503), "服务端错误");
assert.equal(statusVerdict(103), "信息响应");
assert.equal(statusTone(204), "success");
assert.equal(statusTone(301), "redirect");
assert.equal(statusTone(404), "error");
assert.equal(statusTone(0), "neutral");
checks.push("status codes read as words and tones");

assert.equal(formatDuration(0), "0 ms");
assert.equal(formatDuration(183), "183 ms");
assert.equal(formatDuration(1234), "1.23 s");
checks.push("durations read well");

assert.equal(commonName("CN=example.com,O=Example"), "example.com");
assert.equal(commonName("O=Example,CN=example.com"), "example.com");
assert.equal(commonName("CN=a\\,b,O=Example"), "a,b");
assert.equal(commonName("O=Example"), "O=Example");
checks.push("common names are read once");

assert.equal(validityState(report.tls.chain[0], Date.parse("2026-06-01T00:00:00Z")), "valid");
assert.equal(validityState(report.tls.chain[0], Date.parse("2027-06-01T00:00:00Z")), "expired");
assert.equal(validityState(report.tls.chain[0], Date.parse("2025-01-01T00:00:00Z")), "pending");
assert.equal(validityState({ ...report.tls.chain[0], notBefore: "" }), "unknown");
assert.equal(validityLabel("expired"), "已过期");
assert.equal(validity(report.tls.chain[0]), "2026-01-01 00:00:00 UTC → 2027-01-01 00:00:00 UTC");
assert.equal(formatInstant("2025-03-04T05:06:07Z"), "2025-03-04 05:06:07 UTC");
assert.equal(formatInstant("not a date"), "not a date");
checks.push("validity is a label, not a filter");

const text = formatReport(report);
for (const expected of [
  "请求地址：https://example.com/a",
  "最终地址：https://www.example.com/b",
  "状态：200 OK",
  "301 https://example.com/a → https://www.example.com/b",
  "content-type: text/html; charset=UTF-8",
  "验证：通过",
  "版本：TLS 1.3",
  "密码套件：TLS_AES_128_GCM_SHA256",
  "1. CN=www.example.com,O=Example",
  "DNS：www.example.com, example.com",
  "这是 CA 证书",
  "SHA-256：aa:bb",
]) {
  assert.ok(text.includes(expected), `copy report is missing ${expected}`);
}
checks.push("the copy report carries headers, redirects and the chain");

const failed = parseReport(JSON.stringify({
  ...fixture,
  tls: { ...fixture.tls, verified: false, verifyError: "证书已过期" },
}));
const failureText = formatReport(failed);
assert.ok(failureText.includes("验证：失败 — 证书已过期"), failureText);
assert.ok(failureText.includes("1. CN=www.example.com,O=Example"));
checks.push("a failed verification still lists the chain");

const hostless = parseReport(JSON.stringify({
  ...fixture, finalUrl: fixture.requestUrl, redirects: [],
  headers: [{ name: "server", value: "x" }],
  tls: { ...fixture.tls, alpn: "", serverName: "" },
}));
const hostlessText = formatReport(hostless);
assert.ok(!hostlessText.includes("最终地址"));
assert.ok(!hostlessText.includes("ALPN"));
checks.push("the report omits what did not happen");

console.log(JSON.stringify(checks));
"""


class ResponseInspectorPageTests(unittest.TestCase):
    def test_report_module(self) -> None:
        if NODE is None or not ESBUILD.exists():
            raise unittest.SkipTest("node and esbuild are needed for the response-inspector test")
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
            self.assertGreaterEqual(len(checks), 9)

    def test_manifest_declares_the_internal_inspect(self) -> None:
        manifest = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["kind"], "ui")
        self.assertEqual(manifest["surface"]["forms"], ["link"])
        self.assertEqual(manifest["surface"]["role"], "open")
        self.assertEqual(manifest["surface"]["chrome"], "page")
        self.assertEqual(manifest["runtime"], {
            "protocolVersion": 2, "mode": "command", "entrypoint": "response-inspector",
        })
        commands = manifest["commands"]
        self.assertEqual([command["id"] for command in commands], ["inspect"])
        self.assertNotIn("placement", commands[0])
        # The page hands the typed address to `inspect` as pipe input, and the
        # host refuses pipe input to a command that has not declared
        # entity.read (`internal/extension/runtime.go`). Without it the surface
        # mounts and the very first check fails with 管道输入需要声明 entity.read.
        self.assertEqual(
            commands[0]["capabilities"], ["entity.read", "network.inspect"],
        )
        self.assertIn("network.inspect", manifest["capabilities"])
        self.assertIn("entity.read", manifest["capabilities"])
        # The page never loads remote subresources: the host performs the one
        # request, so the document keeps the host's closed CSP.
        self.assertNotIn("surface.network", manifest["capabilities"])

    def test_built_page_is_self_contained(self) -> None:
        page = PACKAGE / "preview.html"
        if not page.exists():
            self.skipTest("run scripts/build-surfaces.mjs first")
        document = page.read_text(encoding="utf-8")
        self.assertIn("响应头与证书", document)
        self.assertNotIn("<script src", document)
        self.assertNotIn("http://", document.split("<script>", 1)[0])
        self.assertLess(len(document.encode("utf-8")), 1 << 20)


if __name__ == "__main__":
    unittest.main()
