/**
 * The host's surface bridge, as seen from inside the JSON document.
 * The document runs in a sandboxed frame with an opaque origin and holds no
 * host binding: it can only read the invoked item, receive the application's
 * resolved theme, and ask the host to perform a copy (the host owns the
 * clipboard write). Every request carries exactly the fields it needs.
 *
 * D-1252: the page's working state crosses a detach through the host. A detach
 * asks this document for it through one message, answered synchronously in the
 * same turn with the channel's standard result; a window opened with a draft
 * receives it right after the menu notice. The bridge carries the value; the
 * document decides what it means.
 */

export type SurfaceTextItem = { kind: "text"; title: string; text: string };

export interface BridgeResult {
  ok: boolean;
  id?: number;
  message?: string;
}

interface ResultMessage extends BridgeResult {
  requestId: number;
}

export interface SurfaceDelivery {
  item: SurfaceTextItem;
}

export interface SurfaceBridge {
  readonly delivery: SurfaceDelivery | null;
  /** Registers the one receiver for the delivery; it fires at most once. */
  onItem(listener: (delivery: SurfaceDelivery) => void): void;
  /**
   * True once the host mounted this page as a settings menu page (D-1234):
   * it has no item, so the page draws its own idle state, and only the copy
   * request is answered — save and the registry are not in that channel.
   */
  readonly menu: boolean;
  /** Registers the one receiver for the menu notice; at most once. */
  onMenu(listener: () => void): void;
  /**
   * Registers where this page's working state comes from (D-1252): a detach
   * asks for it through one draft message, and the page answers with the
   * channel's standard result carrying the value. The answer is synchronous,
   * from memory, so the host's short wait never ends with a missing draft.
   * The bridge carries the value; what it means is the page's business.
   */
  setDraftProvider(provider: (() => unknown) | null): void;
  /**
   * Registers the one receiver for the draft a detach carried into this
   * window (D-1252). The host delivers it once, right after the menu notice,
   * and a late receiver still learns what was carried.
   */
  onDraft(listener: (draft: unknown) => void): void;
  copy(text: string): Promise<BridgeResult>;
  /** Asks the host to close the surface; the page owns the card (D-1097). */
  close(): void;
}

/** The host's first message to a menu page, before the theme (D-1234). */
function isMenuMode(data: unknown): boolean {
  return isRecord(data) && data.v === 1 && data.type === "menu";
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/**
 * The host asks a mounted page for its working state before a detach opens
 * the page's second window (D-1252). The page answers with the channel's
 * standard result, so an ask and every other request share one reply shape.
 */
function isDraftAsk(data: unknown): data is { v: 1; type: "draft"; requestId: number } {
  return isRecord(data) && data.v === 1 && data.type === "draft" &&
    typeof data.requestId === "number";
}

/**
 * The host hands a window's page the draft a detach carried in, right after
 * the menu notice (D-1252): the page knows it is a menu page before it
 * applies the state handed to it.
 */
function isDraftDelivery(data: unknown): data is {
  v: 1; type: "draft"; value: unknown;
} {
  return isRecord(data) && data.v === 1 && data.type === "draft" && "value" in data;
}

/** The application's resolved colour scheme (D-1042). */
type SurfaceScheme = "light" | "dark";

/** Resolved host tokens; keys are the host's CSS names without `--` (D-1043). */
type SurfaceTokens = Record<string, string>;

interface ParsedTheme {
  scheme: SurfaceScheme;
  tokens: SurfaceTokens;
}

/** The only shape a token name may take once it is prefixed with `--mp-`. */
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

/**
 * Writes the host's resolved values onto this document's root as
 * `--mp-<name>`; the stylesheet prefers them and keeps its own palette as the
 * fallback for an older host. The frame's own prefers-color-scheme follows the
 * system, not the appearance chosen in MyPaste, so the message is authoritative.
 */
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
 * The host delivers the item only after that, so a document that renders first
 * and asks later would race a host that already delivered.
 */
export function connectSurface(): SurfaceBridge {
  let delivery: SurfaceDelivery | null = null;
  const listeners: ((delivery: SurfaceDelivery) => void)[] = [];
  const menuListeners: (() => void)[] = [];
  const pending = new Map<number, (result: ResultMessage) => void>();
  let nextRequest = 1;
  let delivering = false;
  let menu = false;
  // Draft carries (D-1252): where the page's working state comes from, the
  // receivers for a draft a detach carried in, and the last one for a receiver
  // that registers after the delivery landed.
  let draftProvider: (() => unknown) | null = null;
  const draftListeners: ((draft: unknown) => void)[] = [];
  let carriedDraft: unknown = null;
  let draftDelivered = false;

  function post(message: unknown): void {
    parent.postMessage(message, "*");
  }

  function request(message: Record<string, unknown>): Promise<ResultMessage> {
    const requestId = nextRequest++;
    return new Promise((resolve) => {
      pending.set(requestId, resolve);
      post({ ...message, v: 1, requestId });
    });
  }

  function deliver(item: SurfaceTextItem): void {
    if (delivering) return;
    delivering = true;
    delivery = { item };
    for (const listener of listeners.splice(0)) listener(delivery);
  }

  document.documentElement.dataset.scheme =
    matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";

  window.addEventListener("message", (event) => {
    if (event.source !== parent) return;
    const data = event.data;
    if (isMenuMode(data)) {
      menu = true;
      for (const listener of menuListeners.splice(0)) listener();
      return;
    }
    // D-1252: a draft ask is answered here, synchronously, from the page's
    // own memory. Nothing is awaited, so the host reads the reply on the same
    // turn the ask was posted and its short wait cannot expire first.
    if (isDraftAsk(data)) {
      post({
        v: 1,
        type: "result",
        requestId: data.requestId,
        ok: true,
        value: draftProvider ? draftProvider() : null,
      });
      return;
    }
    if (isDraftDelivery(data)) {
      carriedDraft = data.value;
      draftDelivered = true;
      for (const listener of draftListeners.splice(0)) listener(data.value);
      return;
    }
    const item = parseItem(data);
    if (item) {
      deliver(item);
      return;
    }
    const theme = parseTheme(data);
    if (theme) {
      applyTheme(theme);
      return;
    }
    if (!isRecord(data) || data.v !== 1 || data.type !== "result") return;
    if (typeof data.requestId !== "number") return;
    const resolve = pending.get(data.requestId);
    if (!resolve) return;
    pending.delete(data.requestId);
    resolve({
      requestId: data.requestId,
      ok: data.ok === true,
      id: typeof data.id === "number" ? data.id : undefined,
      message: typeof data.message === "string" ? data.message : undefined,
    });
  });

  post({ v: 1, type: "ready" });

  return {
    get delivery() {
      return delivery;
    },
    onItem(listener) {
      if (delivery !== null) listener(delivery);
      else listeners.push(listener);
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
      // A page that registers after the delivery landed still learns what was
      // carried, the same way a late item or menu listener does.
      if (draftDelivered) {
        listener(carriedDraft);
        return;
      }
      draftListeners.push(listener);
    },
    copy(text) {
      return request({ type: "copy", text });
    },
    close() {
      post({ v: 1, type: "close" });
    },
  };
}
