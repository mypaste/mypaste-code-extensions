/**
 * The entry drawn as a collapsible tree.
 *
 * The preview reads the parsed document instead of its text: every object and
 * array becomes a `<details>` the reader can fold by hand, every leaf is one
 * row whose value keeps the pane's syntax colours. The tree is a reading
 * surface — it never writes, copies or edits — so the raw panes stay the only
 * place a document changes.
 *
 * The shape has mechanical ceilings, not a promise of "all of it": a document
 * past the node budget stops with a note that says so, and a long string is
 * cut with an ellipsis. The raw view always holds the complete text, so a
 * truncated preview is a limit of this view, never of the document.
 */

import type { JsonValue } from "./json";

/** Mechanical ceilings for one tree; the raw panes carry everything else. */
export const TREE_LIMITS = {
  /** Nodes painted before the tree stops and says it stopped. */
  nodes: 4000,
  /** Nesting levels painted; deeper values show as one compact row. */
  depth: 48,
  /** Characters of one string value painted before the ellipsis. */
  value: 240,
} as const;

export interface TreeResult {
  /** Nodes painted, the truncation note included. */
  nodes: number;
  /** Whether the node budget stopped the walk. */
  truncated: boolean;
}

interface Budget {
  left: number;
  truncated: boolean;
}

function isBranch(value: JsonValue): value is JsonValue[] | { [key: string]: JsonValue } {
  return typeof value === "object" && value !== null;
}

function entriesOf(value: JsonValue[] | { [key: string]: JsonValue }): [string | number, JsonValue][] {
  if (Array.isArray(value)) return value.map((child, index) => [index, child]);
  return Object.entries(value);
}

function countWords(value: JsonValue[] | { [key: string]: JsonValue }): string {
  return Array.isArray(value) ? `${value.length} 项` : `${Object.keys(value).length} 个键`;
}

/** What the document is, in the words the pane head prints beside it. */
export function describeTree(root: JsonValue): string {
  if (Array.isArray(root)) return `数组 · ${root.length} 项`;
  if (isBranch(root)) return `对象 · ${Object.keys(root).length} 个键`;
  return "单个值";
}

function span(className: string, text: string): HTMLSpanElement {
  const element = document.createElement("span");
  element.className = className;
  element.textContent = text;
  return element;
}

function keySpan(key: string | number): HTMLSpanElement {
  // An array's index reads as a position, not as a quoted key.
  return typeof key === "number"
    ? span("tree-key tree-index", `[${key}]`)
    : span("tree-key", JSON.stringify(key));
}

/** The key and its colon as one unit, so the value keeps one gap from both. */
function keyWithColon(key: string | number): HTMLSpanElement {
  const element = keySpan(key);
  element.append(":");
  return element;
}

function braceOf(value: JsonValue[] | { [key: string]: JsonValue }): string {
  return Array.isArray(value) ? "[]" : "{}";
}

function valueSpan(value: Exclude<JsonValue, object>, limit: number): HTMLSpanElement {
  if (value === null) return span("tree-value tok-keyword", "null");
  switch (typeof value) {
    case "string": {
      const cut = value.length > limit ? `${value.slice(0, limit)}…` : value;
      return span("tree-value tok-string", JSON.stringify(cut));
    }
    case "number":
      return span("tree-value tok-number", String(value));
    case "boolean":
      return span("tree-value tok-keyword", String(value));
    default:
      return span("tree-value", String(value));
  }
}

/** One chevron, drawn once in the page's 16-grid; CSS turns it. */
function chevron(): SVGSVGElement {
  const namespace = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(namespace, "svg");
  svg.setAttribute("class", "chevron");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(namespace, "path");
  path.setAttribute("d", "M6.5 4.5 10 8l-3.5 3.5");
  path.setAttribute("fill", "none");
  path.setAttribute("stroke", "currentColor");
  path.setAttribute("stroke-width", "1.4");
  path.setAttribute("stroke-linecap", "round");
  path.setAttribute("stroke-linejoin", "round");
  svg.append(path);
  return svg;
}

function node(
  key: string | number,
  value: JsonValue,
  depth: number,
  budget: Budget,
  limits: typeof TREE_LIMITS,
): HTMLElement {
  budget.left -= 1;
  if (!isBranch(value) || depth > limits.depth) {
    const row = document.createElement("div");
    row.className = "tree-leaf";
    row.append(keyWithColon(key), valueSpan(value as Exclude<JsonValue, object>, limits.value));
    return row;
  }
  const entries = entriesOf(value);
  // An empty object or array has nothing to unfold, so it stays one row:
  // `"data": []` reads as a value, not as a branch that opens onto nothing.
  if (entries.length === 0) {
    const row = document.createElement("div");
    row.className = "tree-leaf";
    row.append(keyWithColon(key), span("tree-brace", braceOf(value)));
    return row;
  }

  const details = document.createElement("details");
  details.className = "tree-branch";
  // The first two levels arrive open: the document's own shape stays visible
  // before the reader has clicked anything.
  details.open = depth < 2;

  const summary = document.createElement("summary");
  summary.className = "tree-summary";
  const braces = Array.isArray(value) ? ["[", "]"] : ["{", "}"];
  summary.append(
    chevron(),
    keyWithColon(key),
    span("tree-count", `${braces[0]} ${countWords(value)} ${braces[1]}`),
  );

  const children = document.createElement("div");
  children.className = "tree-children";
  for (const [childKey, childValue] of entries) {
    if (budget.left <= 0) {
      budget.truncated = true;
      break;
    }
    children.append(node(childKey, childValue, depth + 1, budget, limits));
  }

  details.append(summary, children);
  return details;
}

function note(text: string): HTMLElement {
  const element = document.createElement("p");
  element.className = "tree-note";
  element.textContent = text;
  return element;
}

/**
 * Paints the parsed document into `host`, replacing what was there.
 *
 * The page owns the DOM nodes; every value reaches it through `textContent`,
 * never as markup.
 */
export function renderTree(
  root: JsonValue,
  host: HTMLElement,
  limits: typeof TREE_LIMITS = TREE_LIMITS,
): TreeResult {
  const budget: Budget = { left: limits.nodes, truncated: false };
  const fragment = document.createDocumentFragment();

  if (isBranch(root)) {
    for (const [key, value] of entriesOf(root)) {
      if (budget.left <= 0) {
        budget.truncated = true;
        break;
      }
      fragment.append(node(key, value, 1, budget, limits));
    }
    if (entriesOf(root).length === 0) {
      fragment.append(note("空文档：没有任何键或项。"));
    }
  } else {
    // A bare scalar parses but has no key and nothing to fold; the value is
    // the whole row, so it does not invent a name for itself.
    const row = document.createElement("div");
    row.className = "tree-leaf tree-root";
    row.append(valueSpan(root, limits.value));
    fragment.append(row);
  }

  if (budget.truncated) {
    fragment.append(note(`内容过长，预览在这里停住；完整内容请查看原始数据。`));
  }

  host.replaceChildren(fragment);
  return { nodes: limits.nodes - budget.left, truncated: budget.truncated };
}
