/**
 * The URL tool's menu page.
 *
 * One document holds five tools — URL encoding, link parsing, Base64, JWT
 * decoding and text escaping — and every one of them runs on this machine:
 * the page never fetches, never stores, and never reads an entry by itself.
 * The dock's chord can hand it the record it was pressed on (D-1255); the
 * page then picks the tool that record most likely wants.
 *
 * The page draws the whole menu page (a menu page has no host card around it),
 * and its only write is a copy through the host (D-1234): a menu page's copy
 * also records what it copied, so the status line says so.
 */

import { connectSurface } from "./bridge";
import {
  base64Transform,
  detectTool,
  escapeTransform,
  inspectJwt,
  inspectUrl,
  urlTransform,
  type Base64Alphabet,
  type Direction,
  type EscapeKind,
  type JwtInspection,
  type ToolID,
  type UrlInspection,
  type UrlScope,
} from "./tools";

const bridge = connectSurface();

function one<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector);
  if (element === null) throw new Error(`页面缺少元素 ${selector}`);
  return element;
}

const input = one<HTMLTextAreaElement>("#input");
const output = one<HTMLElement>("#output");
const status = one<HTMLElement>("#status");
const inputCount = one<HTMLElement>("#input-count");
const outputCount = one<HTMLElement>("#output-count");
const outputLabel = one<HTMLElement>("#output-label");
const source = one<HTMLElement>("#doc-source");
const copyButton = one<HTMLButtonElement>("#copy");
const swapButton = one<HTMLButtonElement>("#swap");
const closeButton = one<HTMLButtonElement>("#doc-close");
const hint = one<HTMLElement>("#hint");
const toolButtons = [...document.querySelectorAll<HTMLButtonElement>("[data-tool]")];

const TOOL_IDS = ["url", "parse", "base64", "jwt", "escape"] as const;
const DIRECTIONS = ["encode", "decode"] as const;
const SCOPES = ["component", "full", "form"] as const;
const ALPHABETS = ["standard", "url"] as const;
const ESCAPE_KINDS = ["html", "unicode", "json"] as const;

const TOOL_LABELS: Record<ToolID, string> = {
  url: "URL 编码",
  parse: "URL 解析",
  base64: "Base64",
  jwt: "JWT",
  escape: "转义",
};

const URL_PART_LABELS: Record<UrlInspection["parts"][number]["name"], string> = {
  protocol: "协议",
  username: "用户名",
  password: "密码",
  host: "主机",
  port: "端口",
  path: "路径",
  query: "查询",
  fragment: "片段",
};

const OPTION_GROUPS: Record<ToolID, readonly string[]> = {
  url: ["direction", "scope"],
  parse: [],
  base64: ["direction", "alphabet"],
  jwt: [],
  escape: ["direction", "escape-kind"],
};

const TOOL_HINTS: Record<ToolID, string> = {
  url: "",
  parse: "需要带协议的完整链接",
  base64: "",
  jwt: "只解码，不校验签名",
  escape: "",
};

let tool: ToolID = "url";
let direction: Direction = "encode";
let scope: UrlScope = "component";
let alphabet: Base64Alphabet = "standard";
let escapeKind: EscapeKind = "html";
/** What the copy control would write, or "" when there is nothing to copy. */
let copyText = "";

function isOneOf<T extends string>(values: readonly T[], value: unknown): value is T {
  return typeof value === "string" && (values as readonly string[]).includes(value);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function setStatus(text: string, tone: "normal" | "error" = "normal"): void {
  status.textContent = text;
  status.dataset.tone = tone;
}

function countLabel(text: string): string {
  return `${text.length.toLocaleString("zh-CN")} 字符`;
}

function renderTabs(): void {
  for (const button of toolButtons) {
    const active = button.dataset.tool === tool;
    button.setAttribute("aria-selected", String(active));
    button.tabIndex = active ? 0 : -1;
  }
}

function renderOptions(): void {
  const groups = OPTION_GROUPS[tool];
  for (const group of document.querySelectorAll<HTMLElement>("[data-group]")) {
    group.hidden = !groups.includes(group.dataset.group ?? "");
  }
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-direction]")) {
    button.setAttribute("aria-pressed", String(button.dataset.direction === direction));
  }
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-scope]")) {
    button.setAttribute("aria-pressed", String(button.dataset.scope === scope));
  }
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-alphabet]")) {
    button.setAttribute("aria-pressed", String(button.dataset.alphabet === alphabet));
  }
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-escape-kind]")) {
    button.setAttribute("aria-pressed", String(button.dataset.escapeKind === escapeKind));
  }
  swapButton.hidden = groups.length === 0;
  hint.textContent = TOOL_HINTS[tool];
  outputLabel.textContent = outputTitle();
}

function outputTitle(): string {
  switch (tool) {
    case "parse":
      return "解析结果";
    case "jwt":
      return "解码结果";
    case "url":
    case "base64":
    case "escape":
      return direction === "encode" ? "结果" : "还原结果";
    default:
      return "结果";
  }
}

function clearOutput(): void {
  output.replaceChildren();
}

function showIdle(): void {
  const empty = document.createElement("div");
  empty.className = "empty";
  const title = document.createElement("p");
  title.textContent = "从左边粘入链接或文本";
  const sub = document.createElement("p");
  sub.className = "sub";
  sub.append("按 ");
  const key = document.createElement("kbd");
  key.textContent = "⌃⌥U";
  sub.append(key, " 可在剪切坞把当前记录开到这里");
  empty.append(title, sub);
  output.replaceChildren(empty);
}

function showError(message: string): void {
  const box = document.createElement("div");
  box.className = "error";
  box.setAttribute("role", "alert");
  box.textContent = message;
  output.replaceChildren(box);
  setStatus(message, "error");
}

function renderText(text: string): void {
  const pre = document.createElement("pre");
  pre.className = "result-text";
  pre.textContent = text;
  output.replaceChildren(pre);
}

const COPY_ICON =
  '<svg class="icon" viewBox="0 0 16 16" aria-hidden="true">' +
  '<rect x="5.5" y="5.5" width="8" height="8" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.5"/>' +
  '<path d="M10.5 5.5v-1a1.5 1.5 0 0 0-1.5-1.5H4a1.5 1.5 0 0 0-1.5 1.5V9A1.5 1.5 0 0 0 4 10.5h1" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>' +
  "</svg>";

interface CopyOptions {
  /** The value to copy; an empty value still draws the control, disabled. */
  value: string;
  label: string;
}

async function copyValue(value: string, label: string): Promise<void> {
  if (value === "") return;
  const result = await bridge.copy(value);
  if (result.ok) {
    setStatus(`已复制${label}，并记成一条新记录。`);
  } else {
    setStatus(result.message ?? `复制${label}失败`, "error");
  }
}

function smallCopy(options: CopyOptions): HTMLButtonElement {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "small-copy";
  button.innerHTML = COPY_ICON;
  button.title = options.label === "" ? "复制" : `复制${options.label}`;
  button.setAttribute("aria-label", button.title);
  button.disabled = options.value === "";
  if (options.value !== "") {
    button.addEventListener("click", () => void copyValue(options.value, options.label));
  }
  return button;
}

function sectionTitle(text: string, detail?: string): HTMLElement {
  const heading = document.createElement("h3");
  heading.className = "section";
  heading.append(text);
  if (detail !== undefined) {
    const span = document.createElement("span");
    span.className = "section-detail";
    span.textContent = detail;
    heading.append(span);
  }
  return heading;
}

function renderUrl(inspection: UrlInspection): void {
  const parts = document.createElement("div");
  parts.className = "parts";
  for (const part of inspection.parts) {
    const row = document.createElement("div");
    row.className = "part";
    const name = document.createElement("span");
    name.className = "part-name";
    name.textContent = URL_PART_LABELS[part.name];
    const value = document.createElement("code");
    value.className = "part-value";
    value.textContent = part.value === "" ? "—" : part.value;
    if (part.value === "") value.dataset.empty = "true";
    row.append(name, value, smallCopy({ value: part.value, label: URL_PART_LABELS[part.name] }));
    parts.append(row);
  }

  const heading = sectionTitle(
    "查询参数",
    inspection.query.length === 0 ? "无" : `${inspection.query.length} 项`,
  );

  const fragment = document.createDocumentFragment();
  fragment.append(parts, heading);
  if (inspection.query.length === 0) {
    const none = document.createElement("p");
    none.className = "none";
    none.textContent = "这条链接没有查询参数。";
    fragment.append(none);
  } else {
    const table = document.createElement("table");
    table.className = "params";
    const head = document.createElement("thead");
    const headRow = document.createElement("tr");
    for (const label of ["名称", "值", ""]) {
      const th = document.createElement("th");
      th.textContent = label;
      headRow.append(th);
    }
    head.append(headRow);
    const body = document.createElement("tbody");
    for (const pair of inspection.query) {
      const row = document.createElement("tr");
      const nameCell = document.createElement("td");
      nameCell.className = "param-name";
      nameCell.textContent = pair.name === "" ? "—" : pair.name;
      const valueCell = document.createElement("td");
      valueCell.className = "param-value";
      valueCell.textContent = pair.value === "" ? "—" : pair.value;
      const actionCell = document.createElement("td");
      actionCell.className = "param-action";
      actionCell.append(
        smallCopy({ value: pair.value, label: `参数 ${pair.name}` }),
      );
      row.append(nameCell, valueCell, actionCell);
      body.append(row);
    }
    table.append(head, body);
    fragment.append(table);
  }
  output.replaceChildren(fragment);
}

function pad(value: number): string {
  return String(value).padStart(2, "0");
}

function formatUnix(seconds: number): string {
  const date = new Date(seconds * 1000);
  if (Number.isNaN(date.getTime())) return "—";
  return (
    `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
    `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
  );
}

function relativeTime(seconds: number, now: number): string {
  const delta = seconds - now;
  const magnitude = Math.abs(delta);
  const suffix = delta >= 0 ? "后" : "前";
  if (magnitude < 60) return `${Math.round(magnitude)} 秒${suffix}`;
  if (magnitude < 3600) return `${Math.round(magnitude / 60)} 分钟${suffix}`;
  if (magnitude < 86400) return `${Math.round(magnitude / 3600)} 小时${suffix}`;
  return `${Math.round(magnitude / 86400)} 天${suffix}`;
}

function codeBlock(text: string): HTMLElement {
  const pre = document.createElement("pre");
  pre.className = "code-block";
  pre.textContent = text;
  return pre;
}

function claimRow(
  table: HTMLTableSectionElement,
  label: string,
  value: string,
  note?: { text: string; tone: "danger" | "muted" },
): void {
  const row = document.createElement("tr");
  const nameCell = document.createElement("td");
  nameCell.className = "claim-name";
  nameCell.textContent = label;
  const valueCell = document.createElement("td");
  valueCell.className = "claim-value";
  valueCell.textContent = value;
  if (note !== undefined) {
    const tag = document.createElement("span");
    tag.className = "tag";
    tag.dataset.tone = note.tone;
    tag.textContent = note.text;
    valueCell.append(tag);
  }
  row.append(nameCell, valueCell);
  table.append(row);
}

function renderJwt(inspection: JwtInspection): void {
  const fragment = document.createDocumentFragment();
  fragment.append(sectionTitle("头部"), codeBlock(inspection.header.pretty));
  fragment.append(sectionTitle("载荷"), codeBlock(inspection.payload.pretty));

  const signature = document.createElement("p");
  signature.className = "signature";
  signature.textContent = inspection.signature === ""
    ? "签名段为空（alg 为 none，或令牌被截断）"
    : `签名 ${inspection.signature.length} 个字符，未校验：本页不联网，也不持有签发者的密钥。`;
  fragment.append(sectionTitle("签名"), signature);

  const table = document.createElement("table");
  table.className = "claims";
  const body = document.createElement("tbody");
  const now = Math.floor(Date.now() / 1000);
  if (inspection.alg !== null) claimRow(body, "算法", inspection.alg);
  if (inspection.typ !== null) claimRow(body, "类型", inspection.typ);
  if (inspection.kid !== null) claimRow(body, "密钥", inspection.kid);
  if (inspection.iss !== null) claimRow(body, "签发者", inspection.iss);
  if (inspection.sub !== null) claimRow(body, "主体", inspection.sub);
  if (inspection.aud !== null) claimRow(body, "受众", inspection.aud);
  if (inspection.jti !== null) claimRow(body, "编号", inspection.jti);
  if (inspection.iat !== null) {
    claimRow(body, "签发时间", `${formatUnix(inspection.iat)}（${relativeTime(inspection.iat, now)}）`);
  }
  if (inspection.nbf !== null) {
    const future = inspection.nbf > now;
    claimRow(
      body,
      "生效时间",
      `${formatUnix(inspection.nbf)}（${relativeTime(inspection.nbf, now)}）`,
      future ? { text: "尚未生效", tone: "danger" } : undefined,
    );
  }
  if (inspection.exp !== null) {
    const expired = inspection.exp <= now;
    claimRow(
      body,
      "过期时间",
      `${formatUnix(inspection.exp)}（${relativeTime(inspection.exp, now)}）`,
      expired ? { text: "已过期", tone: "danger" } : undefined,
    );
  }
  if (body.childElementCount > 0) {
    table.append(body);
    fragment.append(sectionTitle("声明"), table);
  } else {
    fragment.append(sectionTitle("声明"), (() => {
      const none = document.createElement("p");
      none.className = "none";
      none.textContent = "载荷里没有可读的注册声明。";
      return none;
    })());
  }
  output.replaceChildren(fragment);
}

/**
 * Runs the current tool over the input and repaints the right pane. Every
 * branch sets `copyText` to exactly what the copy control writes, and to ""
 * when there is nothing worth copying.
 */
function recompute(): void {
  const text = input.value;
  inputCount.textContent = countLabel(text);
  copyText = "";
  outputCount.textContent = "";

  if (text === "") {
    showIdle();
    setStatus("输入为空 · 粘贴一条链接或文本，或在剪切坞按 ⌃⌥U 带入当前记录");
    updateCopy();
    return;
  }

  switch (tool) {
    case "url": {
      const result = urlTransform(text, scope, direction);
      if (!result.ok) {
        showError(result.error ?? "无法编码或解码");
      } else {
        renderText(result.output);
        copyText = result.output;
        status.textContent = "";
        status.dataset.tone = "normal";
      }
      break;
    }
    case "base64": {
      const result = base64Transform(text, alphabet, direction);
      if (!result.ok) {
        showError(result.error ?? "无法编码或解码");
      } else {
        renderText(result.output);
        copyText = result.output;
        status.textContent = "";
        status.dataset.tone = "normal";
      }
      break;
    }
    case "escape": {
      const result = escapeTransform(text, escapeKind, direction);
      if (!result.ok) {
        showError(result.error ?? "无法转义或还原");
      } else {
        renderText(result.output);
        copyText = result.output;
        setStatus("");
      }
      break;
    }
    case "parse": {
      const result = inspectUrl(text);
      if (!result.ok) {
        showError(result.error);
        break;
      }
      renderUrl(result);
      const copy = {
        href: result.href,
        ...Object.fromEntries(
          result.parts.filter((part) => part.value !== "").map((part) => [part.name, part.value]),
        ),
        query: result.query,
      };
      copyText = JSON.stringify(copy, null, 2);
      setStatus(result.query.length === 0 ? "链接没有查询参数" : "");
      break;
    }
    case "jwt": {
      const result = inspectJwt(text);
      if (!result.ok) {
        showError(result.error);
        break;
      }
      renderJwt(result);
      copyText = JSON.stringify(
        {
          header: result.header.value ?? result.header.raw,
          payload: result.payload.value ?? result.payload.raw,
          signature: result.signature,
        },
        null,
        2,
      );
      if (result.exp === null) {
        setStatus("令牌没有声明过期时间");
      } else if (result.exp <= Math.floor(Date.now() / 1000)) {
        setStatus("令牌已过期");
      } else {
        setStatus("");
      }
      break;
    }
  }
  if (copyText !== "") outputCount.textContent = countLabel(copyText);
  updateCopy();
}

function updateCopy(): void {
  copyButton.disabled = copyText === "";
}

function copyLabel(): string {
  if (tool === "parse") return "解析结果";
  if (tool === "jwt") return "解码结果";
  return "结果";
}

function selectTool(next: ToolID, focus = false): void {
  if (tool === next) {
    renderTabs();
    return;
  }
  tool = next;
  renderTabs();
  renderOptions();
  if (focus) {
    toolButtons.find((button) => button.dataset.tool === next)?.focus();
  }
  recompute();
}

function swap(): void {
  if (copyText === "") return;
  input.value = copyText;
  direction = direction === "encode" ? "decode" : "encode";
  renderOptions();
  recompute();
}

function applyDraft(value: unknown): void {
  if (!isRecord(value)) return;
  if (isOneOf(TOOL_IDS, value.tool)) tool = value.tool;
  if (isOneOf(DIRECTIONS, value.direction)) direction = value.direction;
  if (isOneOf(SCOPES, value.scope)) scope = value.scope;
  if (isOneOf(ALPHABETS, value.alphabet)) alphabet = value.alphabet;
  if (isOneOf(ESCAPE_KINDS, value.escapeKind)) escapeKind = value.escapeKind;
  input.value = typeof value.input === "string" ? value.input : "";
  renderTabs();
  renderOptions();
  recompute();
}

// ---- wiring -------------------------------------------------------------

input.addEventListener("input", () => {
  recompute();
});

copyButton.addEventListener("click", () => void copyValue(copyText, copyLabel()));
swapButton.addEventListener("click", swap);
closeButton.addEventListener("click", () => bridge.close());

for (const button of toolButtons) {
  button.addEventListener("click", () => {
    const value = button.dataset.tool;
    if (isOneOf(TOOL_IDS, value)) selectTool(value);
  });
  button.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    const index = toolButtons.indexOf(button);
    const delta = event.key === "ArrowRight" ? 1 : -1;
    const next = toolButtons[(index + delta + toolButtons.length) % toolButtons.length];
    if (!next) return;
    const value = next.dataset.tool;
    if (isOneOf(TOOL_IDS, value)) selectTool(value, true);
  });
}

for (const button of document.querySelectorAll<HTMLButtonElement>("[data-direction]")) {
  button.addEventListener("click", () => {
    if (isOneOf(DIRECTIONS, button.dataset.direction)) direction = button.dataset.direction;
    renderOptions();
    recompute();
  });
}
for (const button of document.querySelectorAll<HTMLButtonElement>("[data-scope]")) {
  button.addEventListener("click", () => {
    if (isOneOf(SCOPES, button.dataset.scope)) scope = button.dataset.scope;
    renderOptions();
    recompute();
  });
}
for (const button of document.querySelectorAll<HTMLButtonElement>("[data-alphabet]")) {
  button.addEventListener("click", () => {
    if (isOneOf(ALPHABETS, button.dataset.alphabet)) alphabet = button.dataset.alphabet;
    renderOptions();
    recompute();
  });
}
for (const button of document.querySelectorAll<HTMLButtonElement>("[data-escape-kind]")) {
  button.addEventListener("click", () => {
    if (isOneOf(ESCAPE_KINDS, button.dataset.escapeKind)) escapeKind = button.dataset.escapeKind;
    renderOptions();
    recompute();
  });
}

document.addEventListener("keydown", (event) => {
  if (!(event.metaKey || event.ctrlKey) || event.altKey) return;
  const index = Number.parseInt(event.key, 10);
  if (!Number.isInteger(index) || index < 1 || index > TOOL_IDS.length) return;
  const next = TOOL_IDS[index - 1];
  if (!next) return;
  event.preventDefault();
  selectTool(next);
});

bridge.onMenu(() => {
  document.body.dataset.mode = "menu";
});

bridge.onDraft((draft) => {
  applyDraft(draft);
});

bridge.setDraftProvider(() => ({
  tool,
  direction,
  scope,
  alphabet,
  escapeKind,
  input: input.value,
}));

bridge.onItem(({ item }) => {
  input.value = item.text;
  const detection = detectTool(item.text);
  tool = detection.tool;
  direction = detection.direction;
  if (detection.alphabet !== undefined) alphabet = detection.alphabet;
  source.textContent = `· ${item.title}`;
  source.hidden = false;
  renderTabs();
  renderOptions();
  recompute();
});

renderTabs();
renderOptions();
recompute();
