/**
 * The page's conversions, kept away from the DOM so they can be tested on
 * their own. Everything here is a pure function of the text the reader
 * supplied: nothing reads the clipboard, the network, or the host.
 *
 * The page never trusts a conversion to be lossless: every function answers
 * with the text it produced or the reason it could not, and the page shows
 * that reason verbatim.
 */

export type ToolID = "url" | "parse" | "base64" | "jwt" | "escape";
export type Direction = "encode" | "decode";
export type UrlScope = "component" | "full" | "form";
export type Base64Alphabet = "standard" | "url";
export type EscapeKind = "html" | "unicode" | "json";

export interface Conversion {
  ok: boolean;
  output: string;
  error?: string;
}

export interface Failure {
  ok: false;
  error: string;
}

const utf8Decoder = new TextDecoder("utf-8", { fatal: true });

/** The first byte index where a `%` is not followed by two hex digits. */
function badPercentAt(text: string): number | null {
  for (let index = 0; index < text.length; index += 1) {
    if (text[index] !== "%") continue;
    if (!/^[0-9A-Fa-f]{2}$/.test(text.slice(index + 1, index + 3))) return index;
  }
  return null;
}

/**
 * application/x-www-form-urlencoded: a space is `+`, and the characters
 * encodeURIComponent leaves alone that a form does not (`!'()*`).
 */
function formEncode(text: string): string {
  return encodeURIComponent(text)
    .replace(/[!'()*]/g, (char) => `%${char.charCodeAt(0).toString(16).toUpperCase()}`)
    .replace(/%20/g, "+");
}

export function urlTransform(
  text: string,
  scope: UrlScope,
  direction: Direction,
): Conversion {
  if (text === "") return { ok: true, output: "" };
  if (direction === "encode") {
    try {
      const output =
        scope === "component"
          ? encodeURIComponent(text)
          : scope === "full"
            ? encodeURI(text)
            : formEncode(text);
      return { ok: true, output };
    } catch {
      return {
        ok: false,
        output: "",
        error: "编码失败：文本里有未成对的代理项，无法写成百分号形式",
      };
    }
  }
  const input = scope === "form" ? text.replace(/\+/g, "%20") : text;
  const bad = badPercentAt(input);
  if (bad !== null) {
    return {
      ok: false,
      output: "",
      error: `解码失败：第 ${bad + 1} 个字符的 % 后面不是两位十六进制`,
    };
  }
  try {
    const output = scope === "full" ? decodeURI(input) : decodeURIComponent(input);
    return { ok: true, output };
  } catch {
    return {
      ok: false,
      output: "",
      error: "解码失败：百分号编码不是合法的 UTF-8 字节序列",
    };
  }
}

/** String.fromCharCode over a byte array, chunked so a MiB never overflows. */
function bytesToBinary(bytes: Uint8Array): string {
  let binary = "";
  const step = 0x4000;
  for (let offset = 0; offset < bytes.length; offset += step) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + step));
  }
  return binary;
}

export function base64Transform(
  text: string,
  alphabet: Base64Alphabet,
  direction: Direction,
): Conversion {
  if (direction === "encode") {
    const binary = bytesToBinary(new TextEncoder().encode(text));
    const encoded = btoa(binary);
    return {
      ok: true,
      output: alphabet === "url"
        ? encoded.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")
        : encoded,
    };
  }
  let input = text.replace(/\s+/g, "");
  if (input === "") return { ok: true, output: "" };
  if (alphabet === "url") input = input.replace(/-/g, "+").replace(/_/g, "/");
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(input)) {
    return {
      ok: false,
      output: "",
      error: "解码失败：含有字母表之外的字符",
    };
  }
  if (input.length % 4 === 1) {
    return { ok: false, output: "", error: "解码失败：长度不是 Base64 的合法长度" };
  }
  const padded = input + "=".repeat((4 - (input.length % 4)) % 4);
  let binary: string;
  try {
    binary = atob(padded);
  } catch {
    return { ok: false, output: "", error: "解码失败：不是合法的 Base64" };
  }
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  try {
    return { ok: true, output: utf8Decoder.decode(bytes) };
  } catch {
    return {
      ok: false,
      output: "",
      error: "解码出的字节不是 UTF-8 文本，无法按文本显示",
    };
  }
}

const NAMED_ENTITIES: Record<string, string> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: " ",
  copy: "©",
  reg: "®",
  trade: "™",
  hellip: "…",
  mdash: "—",
  ndash: "–",
  laquo: "«",
  raquo: "»",
  times: "×",
  divide: "÷",
  middot: "·",
  deg: "°",
  plusmn: "±",
  euro: "€",
  pound: "£",
  yen: "¥",
  cent: "¢",
  sect: "§",
  para: "¶",
  bull: "•",
  larr: "←",
  rarr: "→",
  uarr: "↑",
  darr: "↓",
  harr: "↔",
  check: "✓",
};

/**
 * The browser decodes every entity the HTML parser knows; the fallback keeps
 * the common ones and numeric references for the node test runner, which has
 * no document. The textarea is inert: markup inside it is text, never nodes.
 */
function decodeHtmlEntities(text: string): string {
  if (typeof document !== "undefined") {
    const area = document.createElement("textarea");
    area.innerHTML = text;
    return area.value;
  }
  return text.replace(/&(#x[0-9a-fA-F]+|#[0-9]+|[a-zA-Z][a-zA-Z0-9]*);/g, (whole, body: string) => {
    if (body.startsWith("#x") || body.startsWith("#X")) {
      const code = Number.parseInt(body.slice(2), 16);
      return Number.isFinite(code) && code <= 0x10ffff ? String.fromCodePoint(code) : whole;
    }
    if (body.startsWith("#")) {
      const code = Number.parseInt(body.slice(1), 10);
      return Number.isFinite(code) && code <= 0x10ffff ? String.fromCodePoint(code) : whole;
    }
    return NAMED_ENTITIES[body.toLowerCase()] ?? whole;
  });
}

function htmlEncode(text: string): string {
  return text
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

/** `\uXXXX` for every code unit outside printable ASCII; a backslash doubles. */
function unicodeEncode(text: string): string {
  let output = "";
  for (let index = 0; index < text.length; index += 1) {
    const char = text[index]!;
    const code = text.charCodeAt(index);
    if (char === "\\") {
      output += "\\\\";
    } else if (code >= 0x20 && code <= 0x7e) {
      output += char;
    } else {
      output += `\\u${code.toString(16).padStart(4, "0")}`;
    }
  }
  return output;
}

function unicodeDecode(text: string): Conversion {
  let output = "";
  for (let index = 0; index < text.length; index += 1) {
    const char = text[index]!;
    if (char !== "\\") {
      output += char;
      continue;
    }
    const next = text[index + 1];
    if (next === "\\") {
      output += "\\";
      index += 1;
      continue;
    }
    if (next !== "u") {
      output += char;
      continue;
    }
    if (text[index + 2] === "{") {
      const end = text.indexOf("}", index + 3);
      if (end < 0) {
        return {
          ok: false,
          output: "",
          error: `解码失败：第 ${index + 1} 个字符处的 \\u{ 没有闭合`,
        };
      }
      const hex = text.slice(index + 3, end);
      if (!/^[0-9A-Fa-f]{1,6}$/.test(hex)) {
        return {
          ok: false,
          output: "",
          error: `解码失败：第 ${index + 1} 个字符处 \\u{ 里不是十六进制`,
        };
      }
      const code = Number.parseInt(hex, 16);
      if (code > 0x10ffff) {
        return {
          ok: false,
          output: "",
          error: `解码失败：第 ${index + 1} 个字符处的码位超出 Unicode 范围`,
        };
      }
      output += String.fromCodePoint(code);
      index = end;
      continue;
    }
    const hex = text.slice(index + 2, index + 6);
    if (!/^[0-9A-Fa-f]{4}$/.test(hex)) {
      return {
        ok: false,
        output: "",
        error: `解码失败：第 ${index + 1} 个字符处的 \\u 后面不是四位十六进制`,
      };
    }
    output += String.fromCharCode(Number.parseInt(hex, 16));
    index += 5;
  }
  return { ok: true, output };
}

export function escapeTransform(
  text: string,
  kind: EscapeKind,
  direction: Direction,
): Conversion {
  if (text === "") return { ok: true, output: "" };
  if (kind === "html") {
    return { ok: true, output: direction === "encode" ? htmlEncode(text) : decodeHtmlEntities(text) };
  }
  if (kind === "unicode") {
    return direction === "encode"
      ? { ok: true, output: unicodeEncode(text) }
      : unicodeDecode(text);
  }
  if (direction === "encode") {
    return { ok: true, output: JSON.stringify(text).slice(1, -1) };
  }
  try {
    const value: unknown = JSON.parse(`"${text}"`);
    if (typeof value !== "string") throw new Error("not a string");
    return { ok: true, output: value };
  } catch {
    return {
      ok: false,
      output: "",
      error: "解码失败：不是合法的 JSON 字符串内容（引号、反斜杠与换行需要转义）",
    };
  }
}

export interface UrlPart {
  name: "protocol" | "username" | "password" | "host" | "port" | "path" | "query" | "fragment";
  value: string;
}

export interface QueryPair {
  name: string;
  value: string;
}

export interface UrlInspection {
  ok: true;
  href: string;
  parts: UrlPart[];
  query: QueryPair[];
}

/**
 * Splits an absolute URL with the platform parser and decodes the query the
 * same way a browser would (a `+` is a space, each name and value is
 * percent-decoded). Repeated names are kept in order, not collapsed.
 */
export function inspectUrl(text: string): UrlInspection | Failure {
  const value = text.trim();
  if (value === "") return { ok: false, error: "没有可解析的链接" };
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return {
      ok: false,
      error: "无法解析：链接需要带协议，例如 https://example.com/path",
    };
  }
  const query: QueryPair[] = [];
  url.searchParams.forEach((pairValue, name) => query.push({ name, value: pairValue }));
  return {
    ok: true,
    href: url.href,
    parts: [
      { name: "protocol", value: url.protocol.replace(/:$/, "") },
      { name: "username", value: url.username },
      { name: "password", value: url.password },
      { name: "host", value: url.hostname },
      { name: "port", value: url.port },
      { name: "path", value: url.pathname },
      { name: "query", value: url.search },
      { name: "fragment", value: url.hash },
    ],
    query,
  };
}

interface JsonBlock {
  raw: string;
  /** The parsed value, or null when the segment is not JSON. */
  value: unknown | null;
  /** Pretty JSON when parsed, otherwise the raw segment. */
  pretty: string;
}

export interface JwtInspection {
  ok: true;
  header: JsonBlock;
  payload: JsonBlock;
  signature: string;
  alg: string | null;
  typ: string | null;
  kid: string | null;
  iss: string | null;
  sub: string | null;
  aud: string | null;
  jti: string | null;
  exp: number | null;
  iat: number | null;
  nbf: number | null;
}

function decodeJwtSegment(segment: string): Conversion {
  if (!/^[A-Za-z0-9_-]*$/.test(segment)) {
    return { ok: false, output: "", error: "含有 Base64URL 之外的字符" };
  }
  const decoded = base64Transform(segment, "url", "decode");
  if (!decoded.ok) return decoded;
  return decoded;
}

function jsonBlock(raw: string): JsonBlock {
  try {
    const value: unknown = JSON.parse(raw);
    const pretty =
      typeof value === "object" && value !== null
        ? JSON.stringify(value, null, 2)
        : JSON.stringify(value);
    return { raw, value, pretty };
  } catch {
    return { raw, value: null, pretty: raw };
  }
}

function stringField(record: Record<string, unknown> | null, key: string): string | null {
  const value = record?.[key];
  if (typeof value === "string") return value;
  if (Array.isArray(value) && value.every((item) => typeof item === "string")) {
    return value.join(", ");
  }
  return null;
}

function numberField(record: Record<string, unknown> | null, key: string): number | null {
  const value = record?.[key];
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

/**
 * Decodes the JOSE header and the payload. The signature is carried but never
 * checked: that needs the issuer's key, and this page stays offline.
 */
export function inspectJwt(text: string): JwtInspection | Failure {
  const value = text.trim();
  if (value === "") return { ok: false, error: "没有可解码的 JWT" };
  const parts = value.split(".");
  if (parts.length !== 2 && parts.length !== 3) {
    return { ok: false, error: "不是 JWT：应为用点分隔的两段或三段" };
  }
  const headerText = decodeJwtSegment(parts[0]!);
  if (!headerText.ok) {
    return { ok: false, error: `头部解码失败：${headerText.error ?? "不是 Base64URL"}` };
  }
  const payloadText = decodeJwtSegment(parts[1]!);
  if (!payloadText.ok) {
    return { ok: false, error: `载荷解码失败：${payloadText.error ?? "不是 Base64URL"}` };
  }
  const header = jsonBlock(headerText.output);
  const payload = jsonBlock(payloadText.output);
  const headerRecord =
    typeof header.value === "object" && header.value !== null
      ? (header.value as Record<string, unknown>)
      : null;
  const payloadRecord =
    typeof payload.value === "object" && payload.value !== null
      ? (payload.value as Record<string, unknown>)
      : null;
  return {
    ok: true,
    header,
    payload,
    signature: parts[2] ?? "",
    alg: stringField(headerRecord, "alg"),
    typ: stringField(headerRecord, "typ"),
    kid: stringField(headerRecord, "kid"),
    iss: stringField(payloadRecord, "iss"),
    sub: stringField(payloadRecord, "sub"),
    aud: stringField(payloadRecord, "aud"),
    jti: stringField(payloadRecord, "jti"),
    exp: numberField(payloadRecord, "exp"),
    iat: numberField(payloadRecord, "iat"),
    nbf: numberField(payloadRecord, "nbf"),
  };
}

export interface Detection {
  tool: ToolID;
  direction: Direction;
  /** The Base64 dialect the text used, when the tool is Base64. */
  alphabet?: Base64Alphabet;
}

function looksLikeJwt(value: string): boolean {
  const parts = value.split(".");
  if (parts.length !== 3) return false;
  if (!parts.every((part) => /^[A-Za-z0-9_-]+$/.test(part))) return false;
  for (const part of parts.slice(0, 2)) {
    const decoded = decodeJwtSegment(part);
    if (!decoded.ok) return false;
    const block = jsonBlock(decoded.output);
    if (typeof block.value !== "object" || block.value === null) return false;
  }
  return true;
}

function isAbsoluteUrl(value: string): boolean {
  return /^[a-z][a-z0-9+.-]*:\/\//i.test(value) || /^(mailto|tel|urn):/i.test(value);
}

/**
 * A string that decodes as UTF-8 text with no binary control characters is
 * worth offering as Base64. A probability check would only add guesses.
 */
function base64AlphabetOf(value: string): Base64Alphabet | null {
  const compact = value.replace(/\s+/g, "");
  if (compact.length < 8) return null;
  if (!/^[A-Za-z0-9+/_-]+={0,2}$/.test(compact)) return null;
  if (compact.length % 4 === 1) return null;
  const alphabet: Base64Alphabet = /[-_]/.test(compact) ? "url" : "standard";
  const decoded = base64Transform(compact, alphabet, "decode");
  if (!decoded.ok || decoded.output === "") return null;
  let printable = 0;
  for (const char of decoded.output) {
    const code = char.codePointAt(0)!;
    if (code < 0x20 && code !== 0x09 && code !== 0x0a && code !== 0x0d) return null;
    if (code >= 0x20 && code !== 0x7f) printable += 1;
  }
  return printable >= 3 ? alphabet : null;
}

/**
 * Picks the tool a pasted record most likely wants, so the dock's chord opens
 * with an answer instead of an empty page. Anything unrecognized goes to URL
 * encoding, the page's default.
 */
export function detectTool(text: string): Detection {
  const value = text.trim();
  if (value === "") return { tool: "url", direction: "encode" };
  if (looksLikeJwt(value)) return { tool: "jwt", direction: "decode" };
  if (isAbsoluteUrl(value)) return { tool: "parse", direction: "decode" };
  const base64Alphabet = base64AlphabetOf(value);
  if (base64Alphabet !== null) {
    return { tool: "base64", direction: "decode", alphabet: base64Alphabet };
  }
  if (/%[0-9A-Fa-f]{2}/.test(value)) return { tool: "url", direction: "decode" };
  return { tool: "url", direction: "encode" };
}
