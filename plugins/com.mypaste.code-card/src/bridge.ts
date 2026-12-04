/**
 * The host's surface bridge, as seen from inside the document. The document
 * runs in a sandboxed frame with an opaque origin: it holds no host binding and
 * can reach the host only through these messages. Each one carries exactly the
 * fields it needs, and the host answers every save and copy with a result the
 * document shows on its own status line.
 *
 * D-1042/D-1043: the host also sends the application's resolved colour scheme
 * and the design tokens that scheme resolved to; the page paints by them
 * instead of by the system's appearance or a palette of its own. The card's
 * "follow the host" theme reads the same values, so an exported image matches
 * the code surface the reader is looking at.
 *
 * D-1252: the page's working state crosses a detach through the host. A detach
 * asks this document for it through one message, answered with the standard
 * result; a window opened with a draft delivers it right after the menu
 * notice. The bridge carries the value; the document decides what it means.
 */

export type SurfaceItem =
  | { kind: "text"; title: string; text: string }
  | { kind: "image"; title: string; mime: string; dataURL: string };

/** The application's resolved colour scheme (D-1042). */
export type SurfaceScheme = "light" | "dark";

/** Resolved host tokens; keys are the host's CSS names without `--` (D-1043). */
export type SurfaceTokens = Record<string, string>;

/** The application's resolved theme, as the host sends it. */
export interface SurfaceTheme {
  scheme: SurfaceScheme;
  tokens: SurfaceTokens;
}

export interface BridgeResult {
  ok: boolean;
  id?: number;
  message?: string;
}

/** A result carries the request it answers; only the bridge reads that field. */
interface ResultMessage extends BridgeResult {
  requestId: number;
}

export interface SurfaceBridge {
  /** The item this invocation was opened on, once the host has delivered it. */
  readonly item: SurfaceItem | null;
  /** The host theme, once delivered; the page's fallback until then. */
  readonly theme: SurfaceTheme | null;
  /** Registers the one receiver for the item; it fires at most once. */
  onItem(listener: (item: SurfaceItem) => void): void;
  /**
   * True once the host mounted this page as a settings menu page (D-1234):
   * it has no item, so the page types into its own empty card and the copy
   * records the picture; `save` is not part of that channel.
   */
  readonly menu: boolean;
  /** Registers the one receiver for the menu notice; at most once. */
  onMenu(listener: () => void): void;
  /**
   * Registers where this page's working state comes from (D-1252): a detach
   * asks for it through one draft message, and the page answers with the
   * channel's standard result carrying the value. The bridge carries the
   * value; what it means is the page's business.
   */
  setDraftProvider(provider: (() => unknown) | null): void;
  /**
   * Registers the one receiver for the draft a detach carried into this
   * window (D-1252). The host delivers it once, right after the menu notice,
   * and a late receiver still learns what was carried.
   */
  onDraft(listener: (draft: unknown) => void): void;
  /** Registers the one receiver for theme changes; fires again on each change. */
  onTheme(listener: (theme: SurfaceTheme) => void): void;
  save(dataURL: string, title: string): Promise<BridgeResult>;
  copy(dataURL: string): Promise<BridgeResult>;
  close(): void;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/** The host's first message to a menu page, before the theme (D-1234). */
function isMenuMode(data: unknown): boolean {
  return isRecord(data) && data.v === 1 && data.type === "menu";
}

/**
 * The host asks a mounted page for its working state before a detach opens the
 * menu's window (D-1252). The page answers with the channel's standard result,
 * so the ask and every other request use one reply shape.
 */
function isDraftAsk(data: unknown): data is { v: 1; type: "draft"; requestId: number } {
  return isRecord(data) && data.v === 1 && data.type === "draft" &&
    typeof data.requestId === "number";
}

/**
 * The host hands a window's page the draft a detach carried in, right after
 * the menu notice (D-1252): the page knows it is a menu page before it applies
 * the state that is being handed to it.
 */
function isDraftDelivery(data: unknown): data is {
  v: 1; type: "draft"; value: unknown;
} {
  return isRecord(data) && data.v === 1 && data.type === "draft" && "value" in data;
}

function parseItem(data: unknown): SurfaceItem | null {
  if (!isRecord(data) || data.v !== 1 || data.type !== "item") return null;
  const item = data.item;
  if (!isRecord(item) || typeof item.title !== "string") return null;
  if (item.kind === "text") {
    return typeof item.text === "string"
      ? { kind: "text", title: item.title, text: item.text }
      : null;
  }
  if (item.kind === "image") {
    if (typeof item.mime !== "string" || typeof item.dataURL !== "string") return null;
    return {
      kind: "image",
      title: item.title,
      mime: item.mime,
      dataURL: item.dataURL,
    };
  }
  return null;
}

/** The only shape a token name may take once it is prefixed with `--mp-`. */
const TOKEN_NAME = /^[a-z][a-z0-9-]*$/;

/**
 * parseTheme reads the scheme the host resolved from the application's
 * appearance. The frame's own prefers-color-scheme follows the system, so it
 * cannot answer this question on its own.
 */
function parseTheme(data: unknown): SurfaceTheme | null {
  if (!isRecord(data) || data.v !== 1 || data.type !== "theme") return null;
  if (data.scheme !== "light" && data.scheme !== "dark") return null;
  const tokens: SurfaceTokens = {};
  // Unknown keys are ignored: the page has no registry of the host's theme,
  // and a value it has no rule for sets a variable nothing reads. Only
  // non-empty strings reach CSS.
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
 * applyTheme writes the host's resolved values onto this document's root as
 * `--mp-<name>` (D-1043). The stylesheet prefers those variables and keeps
 * its own palette as the fallback, so an older host that sends no tokens still
 * paints, and a new host repaints whenever the pair changes.
 */
function applyTheme(theme: SurfaceTheme): void {
  const root = document.documentElement;
  root.dataset.scheme = theme.scheme;
  for (const [name, value] of Object.entries(theme.tokens)) {
    root.style.setProperty(`--mp-${name}`, value);
  }
}

/**
 * connectSurface wires the bridge and tells the host the document is ready.
 * The host delivers the item only after that message, so nothing may be drawn
 * before it arrives.
 */
export function connectSurface(): SurfaceBridge {
  let item: SurfaceItem | null = null;
  let itemListener: ((item: SurfaceItem) => void) | null = null;
  let menu = false;
  let menuListener: (() => void) | null = null;
  let theme: SurfaceTheme | null = null;
  let themeListener: ((theme: SurfaceTheme) => void) | null = null;
  let nextRequest = 1;
  const pending = new Map<number, (result: BridgeResult) => void>();
  // Draft carries (D-1252): where the page's working state comes from, the
  // receivers for a draft a detach carried in, and the last one for a receiver
  // that registered after the delivery landed.
  let draftProvider: (() => unknown) | null = null;
  const draftListeners: ((draft: unknown) => void)[] = [];
  let carriedDraft: unknown = null;
  let draftDelivered = false;

  function settle(result: ResultMessage): void {
    const resolve = pending.get(result.requestId);
    if (!resolve) return;
    pending.delete(result.requestId);
    resolve(result);
  }

  window.addEventListener("message", (event) => {
    if (event.source !== window.parent) return;
    if (isMenuMode(event.data)) {
      if (menu) return;
      menu = true;
      menuListener?.();
      return;
    }
    const parsed = parseItem(event.data);
    if (parsed) {
      if (item) return;
      item = parsed;
      itemListener?.(parsed);
      return;
    }
    if (isDraftAsk(event.data)) {
      // D-1252: the host waits only 150 ms, so the provider is read and
      // answered in this same turn — no await, no runtime call.
      window.parent.postMessage({
        v: 1, type: "result", requestId: event.data.requestId, ok: true,
        value: draftProvider ? draftProvider() : null,
      }, "*");
      return;
    }
    if (isDraftDelivery(event.data)) {
      carriedDraft = event.data.value;
      draftDelivered = true;
      for (const listener of draftListeners.splice(0)) listener(event.data.value);
      return;
    }
    const parsedTheme = parseTheme(event.data);
    if (parsedTheme) {
      theme = parsedTheme;
      applyTheme(parsedTheme);
      themeListener?.(parsedTheme);
      return;
    }
    if (!isRecord(event.data) || event.data.v !== 1 || event.data.type !== "result") return;
    const { requestId, ok } = event.data;
    if (typeof requestId !== "number" || typeof ok !== "boolean") return;
    settle({
      ok,
      requestId,
      id: typeof event.data.id === "number" ? event.data.id : undefined,
      message: typeof event.data.message === "string" ? event.data.message : undefined,
    });
  });

  function request(message: Record<string, unknown>): Promise<BridgeResult> {
    const requestId = nextRequest++;
    return new Promise((resolve) => {
      pending.set(requestId, resolve);
      window.parent.postMessage({ v: 1, ...message, requestId }, "*");
    });
  }

  const bridge: SurfaceBridge = {
    get item() {
      return item;
    },
    get theme() {
      return theme;
    },
    onItem(listener) {
      itemListener = listener;
      if (item) listener(item);
    },
    get menu() {
      return menu;
    },
    onMenu(listener) {
      menuListener = listener;
      if (menu) listener();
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
    onTheme(listener) {
      themeListener = listener;
      if (theme) listener(theme);
    },
    save(dataURL, title) {
      return request({ type: "save", image: { dataURL, title } });
    },
    copy(dataURL) {
      return request({ type: "copy", image: { dataURL } });
    },
    close() {
      window.parent.postMessage({ v: 1, type: "close" }, "*");
    },
  };

  window.parent.postMessage({ v: 1, type: "ready" }, "*");
  return bridge;
}
