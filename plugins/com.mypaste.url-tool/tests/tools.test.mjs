/**
 * The page's conversions are pure functions, so they are tested here against
 * the same bundle the page ships (scripts/build-tests.mjs). DOM-only behaviour
 * — the entity decoder's browser path and everything drawn — is exercised in
 * the page harness, not here.
 */

import assert from "node:assert/strict";
import test from "node:test";

import {
  base64Transform,
  detectTool,
  escapeTransform,
  inspectJwt,
  inspectUrl,
  urlTransform,
} from "../.test-build/tools.mjs";

test("URL component encoding round-trips", () => {
  const encoded = urlTransform("a b&c/你", "component", "encode");
  assert.equal(encoded.ok, true);
  assert.equal(encoded.output, "a%20b%26c%2F" + "%E4%BD%A0");
  assert.deepEqual(urlTransform(encoded.output, "component", "decode"), {
    ok: true,
    output: "a b&c/你",
  });
});

test("URL full-link encoding keeps the reserved characters", () => {
  const encoded = urlTransform("https://example.com/a b?x=1&y=2", "full", "encode");
  assert.equal(encoded.ok, true);
  assert.equal(encoded.output, "https://example.com/a%20b?x=1&y=2");
  assert.deepEqual(urlTransform(encoded.output, "full", "decode"), {
    ok: true,
    output: "https://example.com/a b?x=1&y=2",
  });
});

test("form encoding writes spaces as plus and escapes the form set", () => {
  const encoded = urlTransform("a b+c!'()*", "form", "encode");
  assert.equal(encoded.ok, true);
  assert.equal(encoded.output, "a+b%2Bc%21%27%28%29%2A");
  assert.deepEqual(urlTransform(encoded.output, "form", "decode"), {
    ok: true,
    output: "a b+c!'()*",
  });
});

test("a bad percent escape is reported with its position", () => {
  const result = urlTransform("ok %zz", "component", "decode");
  assert.equal(result.ok, false);
  assert.match(result.error, /第 4 个字符/);
});

test("an incomplete UTF-8 percent run is refused", () => {
  const result = urlTransform("%E4%BD", "component", "decode");
  assert.equal(result.ok, false);
  assert.match(result.error, /UTF-8/);
});

test("a lone surrogate cannot be percent-encoded", () => {
  const result = urlTransform("\uD800", "component", "encode");
  assert.equal(result.ok, false);
  assert.match(result.error, /代理项/);
});

test("Base64 round-trips UTF-8 and URL-safe output", () => {
  const standard = base64Transform("你好, world", "standard", "encode");
  assert.equal(standard.ok, true);
  assert.equal(standard.output, "5L2g5aW9LCB3b3JsZA==");
  assert.deepEqual(base64Transform(standard.output, "standard", "decode"), {
    ok: true,
    output: "你好, world",
  });

  const urlSafe = base64Transform("~~~", "url", "encode");
  assert.equal(urlSafe.ok, true);
  assert.equal(urlSafe.output, "fn5-");
  assert.deepEqual(base64Transform(urlSafe.output, "url", "decode"), {
    ok: true,
    output: "~~~",
  });
});

test("Base64 decoding accepts missing padding but not stray characters", () => {
  assert.deepEqual(base64Transform("aGVsbG8", "standard", "decode"), {
    ok: true,
    output: "hello",
  });
  assert.equal(base64Transform("aGVsbG8*", "standard", "decode").ok, false);
  assert.equal(base64Transform("a", "standard", "decode").ok, false);
});

test("Base64 bytes that are not UTF-8 are refused", () => {
  const result = base64Transform("//79", "standard", "decode");
  assert.equal(result.ok, false);
  assert.match(result.error, /UTF-8/);
});

test("HTML entities encode and decode", () => {
  assert.deepEqual(escapeTransform('<a href="x">&\'</a>', "html", "encode"), {
    ok: true,
    output: "&lt;a href=&quot;x&quot;&gt;&amp;&#39;&lt;/a&gt;",
  });
  assert.deepEqual(escapeTransform("&lt;b&gt; &#65; &#x1F600; &nbsp;", "html", "decode"), {
    ok: true,
    output: "<b> A 😀  ",
  });
});

test("Unicode escapes round-trip, including astral planes", () => {
  const encoded = escapeTransform("A你😀\\u0042", "unicode", "encode");
  assert.equal(encoded.ok, true);
  assert.equal(encoded.output, "A\\u4f60\\ud83d\\ude00\\\\u0042");
  assert.deepEqual(escapeTransform(encoded.output, "unicode", "decode"), {
    ok: true,
    output: "A你😀\\u0042",
  });
  assert.deepEqual(escapeTransform("\\u{1F600}", "unicode", "decode"), {
    ok: true,
    output: "😀",
  });
  assert.equal(escapeTransform("\\u12", "unicode", "decode").ok, false);
});

test("JSON string escaping round-trips", () => {
  const encoded = escapeTransform('a "quoted"\nline\\', "json", "encode");
  assert.equal(encoded.ok, true);
  assert.deepEqual(escapeTransform(encoded.output, "json", "decode"), {
    ok: true,
    output: 'a "quoted"\nline\\',
  });
  assert.equal(escapeTransform('a "b"', "json", "decode").ok, false);
});

test("a URL is split into parts and decoded query pairs", () => {
  const result = inspectUrl(
    "https://user:pw@example.com:8443/a/b?x=1&y=%E4%BD%A0&x=2#frag",
  );
  assert.equal(result.ok, true);
  const parts = Object.fromEntries(result.parts.map((part) => [part.name, part.value]));
  assert.equal(parts.protocol, "https");
  assert.equal(parts.username, "user");
  assert.equal(parts.password, "pw");
  assert.equal(parts.host, "example.com");
  assert.equal(parts.port, "8443");
  assert.equal(parts.path, "/a/b");
  assert.equal(parts.query, "?x=1&y=%E4%BD%A0&x=2");
  assert.equal(parts.fragment, "#frag");
  assert.deepEqual(result.query, [
    { name: "x", value: "1" },
    { name: "y", value: "你" },
    { name: "x", value: "2" },
  ]);
});

test("a URL without a scheme is refused with a hint", () => {
  const result = inspectUrl("example.com/path");
  assert.equal(result.ok, false);
  assert.match(result.error, /https/);
});

function base64url(text) {
  return Buffer.from(text, "utf8").toString("base64url");
}

test("a JWT header and payload decode with their registered claims", () => {
  const header = base64url(JSON.stringify({ alg: "HS256", typ: "JWT", kid: "k1" }));
  const payload = base64url(JSON.stringify({
    sub: "42",
    iss: "issuer",
    aud: ["a", "b"],
    exp: 4102444800,
    iat: 1700000000,
    nbf: 1700000001,
    jti: "id",
  }));
  const result = inspectJwt(`${header}.${payload}.signature`);
  assert.equal(result.ok, true);
  assert.equal(result.alg, "HS256");
  assert.equal(result.typ, "JWT");
  assert.equal(result.kid, "k1");
  assert.equal(result.sub, "42");
  assert.equal(result.iss, "issuer");
  assert.equal(result.aud, "a, b");
  assert.equal(result.jti, "id");
  assert.equal(result.exp, 4102444800);
  assert.equal(result.iat, 1700000000);
  assert.equal(result.nbf, 1700000001);
  assert.equal(result.signature, "signature");
  assert.match(result.payload.pretty, /"sub": "42"/);
});

test("a JWT with a broken segment is refused", () => {
  assert.equal(inspectJwt("not-a-token").ok, false);
  assert.equal(inspectJwt("a.b").ok, false);
  const bad = `${base64url("{}")}.${base64url("{}")}.`;
  assert.equal(inspectJwt(bad).ok, true);
});

test("detection picks the tool a pasted record wants", () => {
  assert.deepEqual(detectTool(""), { tool: "url", direction: "encode" });
  assert.deepEqual(detectTool("https://example.com/a?b=1"), {
    tool: "parse",
    direction: "decode",
  });
  assert.deepEqual(detectTool("a%20b"), { tool: "url", direction: "decode" });
  assert.deepEqual(detectTool("hello world"), { tool: "url", direction: "encode" });
  assert.deepEqual(detectTool("aGVsbG8gd29ybGQ="), {
    tool: "base64",
    direction: "decode",
    alphabet: "standard",
  });
  assert.deepEqual(detectTool("fn5-fn5-"), {
    tool: "base64",
    direction: "decode",
    alphabet: "url",
  });
  const jwt = `${base64url('{"alg":"HS256"}')}.${base64url('{"sub":"1"}')}.sig`;
  assert.deepEqual(detectTool(jwt), { tool: "jwt", direction: "decode" });
});
