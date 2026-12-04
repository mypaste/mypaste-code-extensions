/**
 * The host's menu-page bridge, as seen from inside the tool document.
 *
 * A menu page runs in a sandboxed frame with an opaque origin and holds no
 * host binding. It hears one `menu` notice (D-1234), may be handed the record
 * the dock's chord was pressed on (D-1255), receives the application's
 * resolved theme, and can ask the host for exactly one action: write text to
 * the clipboard. There is no save request on this channel.
 *
 * D-1256: a detach asks this page for its working state through one `draft`
 * message, answered with the channel's standard result; a window opened with
 * a draft delivers it right after the menu notice. The bridge carries the
 * value; the page decides what it means.
 */

export type SurfaceTextItem = { kind: "text"; title: string; text: string };

export interface BridgeResult {
  ok: boolean;
  id?: number;
  message?: string;
}

interface ResultMessage extends BridgeResult {
  requestId: number;
  /** The value a draft ask was answered with. */
  value?: unknown;
}

export interface SurfaceDelivery {
  item: SurfaceTextItem;
}

export interface SurfaceBridge {
  readonly delivery: SurfaceDelivery | null;
  /** Registers the one receiver for the delivery; it fires at most once. */
  onItem(listener: (delivery: SurfaceDelivery) => void): void;
  /** True once the host mounted this page as a menu page (D-1234). */
  readonly menu: boolean;
  /** Registers the one receiver for the menu notice; at most once. */
  onMenu(listener: () => void): void;
  /**
   * Registers where this page's working state comes from (D-1256): a detach
   * asks for it through one draft message, and the page answers with the
   * channel's standard result carrying the value.
   */
  setDraftProvider(provider: (() => unknown) | null): void;
  /** Registers the one receiver for a carried draft; at most once. */
  onDraft(listener: (draft: unknown) => void): void;
  copy(text: string): Promise<BridgeResult>;
  close(): void;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/** The host's first message to a menu page, before the theme (D-1234). */
function isMenuMode(data: unknown): boolean {
  return isRecord(data) && data.v === 1 && data.type === "menu";
}

/** The host asks a mounted page for its working state before a detach. */
function isDraftAsk(data: unknown): data is { v: 1; type: "draft"; requestId: number } {
  return isRecord(data) && data.v === 1 && data.type === "draft" &&
    typeof data.requestId === "number";
}

/** The host hands a window's page the draft a detach carried in. */
function isDraftDelivery(data: unknown): data is { v: 1; type: "draft"; value: unknown } {
  return isRecord(data) && data.v === 1 && data.type === "draft" && "value" in data;
}

type SurfaceScheme = "light" | "dark";

/** Resolved host tokens; keys are the host's CSS names without `--` (D-1043). */
type SurfaceTokens = Record<string, string>;

interface ParsedTheme {
  scheme: SurfaceScheme;
  tokens: SurfaceTokens;
}

const TOKEN_NAME = /^[a-z][a-z0-9-]*$/;

function parseTheme(data: unknown): ParsedTheme | null {
  if (!isRecord(data) || data.v !== 1 || data.type !== "theme") return null;
  if (data.scheme !== "light" && data.scheme !== "dark") return null;
  const tokens: SurfaceTokens = {};
  if (isRecord(data.tokens)) {
    for (const [name, value] of Object.entries(data.tokens)) {
      if (typeof value === "string" && value !== "" && TOKEN_NAME.test(name)) {
        tokens[name] = value;
      }
    }
  }
  return { scheme: data.scheme, tokens };
}

/** Writes the host's resolved values onto this document as `--mp-<name>`. */
function applyTheme(theme: ParsedTheme): void {
  const root = document.documentElement;
  root.dataset.scheme = theme.scheme;
  for (const [name, value] of Object.entries(theme.tokens)) {
    root.style.setProperty(`--mp-${name}`, value);
  }
}

function parseTextItem(value: unknown): SurfaceTextItem | null {
  if (!isRecord(value) || value.kind !== "text" ||
    typeof value.title !== "string" || typeof value.text !== "string") {
    return null;
  }
  return { kind: "text", title: value.title, text: value.text };
}

function parseItem(data: unknown): SurfaceTextItem | null {
  if (!isRecord(data) || data.v !== 1 || data.type !== "item") return null;
  return parseTextItem(data.item);
}

/**
 * connectSurface wires the bridge and tells the host the document is ready.
 * The host answers with `menu`, then (when the dock's chord carried one) the
 * item, then the theme.
 */
export function connectSurface(): SurfaceBridge {
  let menu = false;
  let delivery: SurfaceDelivery | null = null;
  let draft: { value: unknown } | null = null;
  let carriedDraft: { value: unknown } | null = null;
  let draftProvider: (() => unknown) | null = null;
  let nextRequestId = 1;
  const pending = new Map<number, (result: ResultMessage) => void>();
  const itemListeners: ((delivery: SurfaceDelivery) => void)[] = [];
  const menuListeners: (() => void)[] = [];
  const draftListeners: ((draft: unknown) => void)[] = [];

  function post(message: Record<string, unknown>): void {
    parent.postMessage({ v: 1, ...message }, "*");
  }

  function request(message: Record<string, unknown>): Promise<ResultMessage> {
    const requestId = nextRequestId;
    nextRequestId = requestId >= 2 ** 31 - 1 ? 1 : requestId + 1;
    return new Promise((resolve) => {
      pending.set(requestId, resolve);
      post({ ...message, v: 1, requestId });
    });
  }

  function deliver(item: SurfaceTextItem): void {
    if (delivery !== null) return;
    delivery = { item };
    for (const listener of itemListeners.splice(0)) listener(delivery);
  }

  function announceMenu(): void {
    if (menu) return;
    menu = true;
    for (const listener of menuListeners.splice(0)) listener();
    if (draft !== null) {
      const value = draft.value;
      draft = null;
      carriedDraft = { value };
      for (const listener of draftListeners.splice(0)) listener(value);
    }
  }

  // The system appearance only covers the moment before the host speaks; the
  // host sends the scheme the application actually resolved (D-1042).
  document.documentElement.dataset.scheme =
    matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";

  window.addEventListener("message", (event) => {
    if (event.source !== parent) return;
    const data = event.data;
    const item = parseItem(data);
    if (item) {
      deliver(item);
      return;
    }
    if (isMenuMode(data)) {
      announceMenu();
      return;
    }
    if (isDraftDelivery(data)) {
      if (menu) {
        carriedDraft = { value: data.value };
        for (const listener of draftListeners.splice(0)) listener(data.value);
      } else {
        draft = { value: data.value };
      }
      return;
    }
    if (isDraftAsk(data)) {
      let value: unknown = null;
      try {
        value = draftProvider ? draftProvider() : null;
      } catch {
        value = null;
      }
      const ok = value !== undefined;
      post({ type: "result", requestId: data.requestId, ok, value: ok ? value : null });
      return;
    }
    const theme = parseTheme(data);
    if (theme) {
      applyTheme(theme);
      return;
    }
    if (isRecord(data) && data.v === 1 && data.type === "result" &&
      typeof data.requestId === "number") {
      const resolve = pending.get(data.requestId);
      if (resolve) {
        pending.delete(data.requestId);
        resolve(data as unknown as ResultMessage);
      }
    }
  });

  // The host waits for this before it sends the menu notice; without it the
  // page would sit empty forever.
  post({ type: "ready" });

  return {
    get delivery() {
      return delivery;
    },
    onItem(listener) {
      if (delivery !== null) listener(delivery);
      else itemListeners.push(listener);
    },
    get menu() {
      return menu;
    },
    onMenu(listener) {
      if (menu) listener();
      else menuListeners.push(listener);
    },
    setDraftProvider(provider) {
      draftProvider = provider;
    },
    onDraft(listener) {
      if (carriedDraft !== null) listener(carriedDraft.value);
      else draftListeners.push(listener);
    },
    async copy(text) {
      const message = await request({ type: "copy", text });
      return { ok: message.ok, id: message.id, message: message.message };
    },
    close() {
      post({ type: "close" });
    },
  };
}
