/**
 * The timestamp page.
 *
 * It has two mounts (D-1234): a surface window carries one text entry, while a
 * settings menu page starts without one. Both read the same input — the entry
 * pre-fills it and the menu mount focuses it — so the reader can type or paste
 * a time and see every format as they go. Copying is a host action: the page
 * posts the `copy` message and never touches the clipboard itself. All text
 * reaches the DOM through `textContent`, never HTML.
 */

import { connectSurface } from "./bridge";
import { buildRows, parseTimestamp, SCAN_LIMIT, type TimestampRow } from "./parse";

function one<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector);
  if (element === null) throw new Error(`缺少元素 ${selector}`);
  return element;
}

const summary = one<HTMLElement>("#summary");
const status = one<HTMLElement>("#status");
const input = one<HTMLInputElement>("#source-input");
const rows = one<HTMLDivElement>("#rows");
const empty = one<HTMLElement>("#empty");
const copyAll = one<HTMLButtonElement>("#copy-all");
const nowButton = one<HTMLButtonElement>("#use-now");
const closeButton = one<HTMLButtonElement>("#doc-close");
const scroller = one<HTMLElement>("#scroller");
const statusNote = one<HTMLElement>("#status-note");

const bridge = connectSurface();

let currentRows: TimestampRow[] = [];
/** The entry's title; empty on the menu mount until a chord carries an entry. */
let itemTitle = "";
/** True once the host mounted this page as a menu page (D-1234). */
let menu = false;

function setStatus(text: string): void {
  status.textContent = text;
}

function pad(value: number): string {
  return String(value).padStart(2, "0");
}

/** What 「现在」 writes: local time in one of the formats the parser reads. */
function nowText(): string {
  const date = new Date();
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
    `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

async function copyText(text: string, label: string): Promise<void> {
  const answer = await bridge.copy(text);
  if (!answer.ok) {
    setStatus(answer.message?.trim() || `复制${label}失败`);
    return;
  }
  // A menu page's copy is also a new record (D-1234); a surface's is not.
  setStatus(menu ? `已复制${label}，并记成一条新记录。` : `已复制${label}。`);
}

/** One reading on the sheet; the whole row is its copy control. */
function rowElement(row: TimestampRow): HTMLElement {
  const line = document.createElement("button");
  line.type = "button";
  line.className = "row";
  line.title = `复制${row.label}：${row.value}`;
  line.setAttribute("aria-label", `复制${row.label}`);

  const label = document.createElement("span");
  label.className = "row-label";
  label.textContent = row.label;

  const value = document.createElement("code");
  value.className = "row-value";
  value.textContent = row.value;

  const hint = document.createElement("span");
  hint.className = "row-copy";
  hint.textContent = "复制";

  line.append(label, value, hint);
  line.addEventListener("click", () => {
    void copyText(row.value, ` ${row.label}`);
  });
  return line;
}

function updateTitle(): void {
  summary.textContent = itemTitle || (menu ? "时间戳" : "当前条目");
  summary.title = itemTitle;
}

/** Re-reads the input and repaints every row from it. */
function render(): void {
  rows.replaceChildren();
  currentRows = [];
  copyAll.disabled = true;
  empty.hidden = true;

  const trimmed = input.value.trim();
  if (trimmed === "") {
    empty.hidden = false;
    setStatus(
      menu && itemTitle === ""
        ? "输入或粘贴日期、时间或 Unix 时间戳。"
        : "条目为空，没有可解析的时间。",
    );
    return;
  }

  const parsed = parseTimestamp(trimmed);
  if (!parsed.ok) {
    setStatus(parsed.reason === "out-of-range"
      ? "时间超出 1970–2100 的范围，无法转换。"
      : "无法识别为日期或时间。");
    return;
  }

  currentRows = buildRows(parsed.ms, Date.now());
  for (const row of currentRows) rows.append(rowElement(row));
  copyAll.disabled = false;
  setStatus(parsed.source === "embedded"
    ? `整条内容不是完整时间，已识别出「${parsed.matched}」。`
    : "点一行即复制。");
}

nowButton.addEventListener("click", () => {
  input.value = nowText();
  render();
  input.focus();
  input.setSelectionRange(input.value.length, input.value.length);
});

copyAll.addEventListener("click", () => {
  if (currentRows.length === 0) return;
  const lines = currentRows.map((row) => `${row.label}：${row.value}`);
  void copyText(lines.join("\n"), "全部结果");
});

for (const button of document.querySelectorAll<HTMLButtonElement>("[data-example]")) {
  button.addEventListener("click", () => {
    input.value = button.dataset.example ?? "";
    render();
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
  });
}

input.addEventListener("input", render);

// The sheet's blank ground reads as an editor, so a click on it puts the
// caret back in the one field the page has.
scroller.addEventListener("click", (event) => {
  if (event.target === empty || event.target === scroller || event.target === rows) {
    input.focus();
  }
});

closeButton.addEventListener("click", () => {
  bridge.close();
});

// The host never sees a key pressed inside this frame, so Esc is the page's
// own: it closes the window through the bridge (D-1097).
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  event.preventDefault();
  bridge.close();
});

bridge.onItem(({ item }) => {
  itemTitle = item.title;
  input.value = item.text;
  updateTitle();
  render();
});

// A menu page starts without an entry (D-1234); the one a dock chord carries
// arrives right after this notice (D-1255), so the idle input stays the page
// the reader already has.
bridge.onMenu(() => {
  menu = true;
  document.body.dataset.mode = "menu";
  updateTitle();
  render();
  input.focus();
});

/**
 * D-1252: the one input is this page's working state, so a detach (Cmd+D)
 * asks for it and a window opened with it hands it back. Only the text the
 * reader has in the field crosses — nothing from the host's item delivery,
 * the theme or stored settings — and the rows are recomputed from it on
 * apply. An empty field has nothing to carry.
 */
bridge.setDraftProvider(() => {
  const text = input.value;
  return text.trim() === "" ? null : { v: 1, text };
});

bridge.onDraft((draft) => {
  // The host carries the draft, it does not interpret it: a value that is not
  // one of this page's own drafts is nothing to apply, so the page keeps what
  // it already shows.
  if (typeof draft !== "object" || draft === null) return;
  const carried = draft as { v?: unknown; text?: unknown };
  if (carried.v !== 1 || typeof carried.text !== "string") return;
  if (carried.text.length > SCAN_LIMIT) return;
  input.value = carried.text;
  render();
  input.focus();
  input.setSelectionRange(input.value.length, input.value.length);
});

// The footer names the timezone the rows are read against, so a value never
// has to be guessed: it is the one the host machine resolves.
try {
  const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (zone) statusNote.textContent = `${zone} · 本机计算，不联网`;
} catch {
  // An engine without the Intl timezone list keeps the plain note.
}

updateTitle();
