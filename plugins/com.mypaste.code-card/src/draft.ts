/**
 * D-1252: the working state a detach carries.
 *
 * The reader owns the text in the card, the title and the style options in the
 * settings popout. Those — and nothing else — cross the host: the item a
 * surface may have been opened on, the host theme, stored settings and secrets
 * never enter a draft. `readDraft` is the one gate on applying one, because the
 * host relays the value without interpreting it; a malformed draft is ignored
 * and the page keeps what it had.
 */

import {
  CARD_SOURCE_LIMIT,
  CODE_CARD_THEMES,
  DEFAULT_CODE_CARD_OPTIONS,
  MAX_FONT_SIZE,
  MAX_LINE_HEIGHT,
  MAX_PADDING,
  MIN_FONT_SIZE,
  MIN_LINE_HEIGHT,
  MIN_PADDING,
  type CodeCardOptions,
  type CodeCardTheme,
  type CodeWindowStyle,
} from "./card";
import { isCodeLanguage } from "./tokenize";

/** What crosses a detach; `v` keeps a future shape from being read as this one. */
export interface CodeCardDraft {
  v: 1;
  text: string;
  title: string;
  options: CodeCardOptions;
}

const THEMES: readonly CodeCardTheme[] = CODE_CARD_THEMES.map((choice) => choice.id);
const WINDOW_STYLES: readonly CodeWindowStyle[] = ["mac", "windows", "none"];
const BACKGROUND_HEX = /^#[0-9a-f]{6}$/i;
/** Title travels with the code; it shares the card's own source ceiling. */
const MAX_TITLE_LENGTH = CARD_SOURCE_LIMIT;

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** An enumerated option outside the page's set falls back to the default. */
function choice<T extends string>(
  value: unknown,
  offered: readonly T[],
  fallback: T,
): T {
  return typeof value === "string" && (offered as readonly string[]).includes(value)
    ? (value as T)
    : fallback;
}

/** A number is accepted only inside the range its slider actually offers. */
function numberIn(value: unknown, min: number, max: number): number | null {
  if (typeof value !== "number" || !Number.isFinite(value)) return null;
  if (value < min || value > max) return null;
  return value;
}

function readOptions(value: unknown): CodeCardOptions | null {
  if (!isRecord(value)) return null;
  const defaults = DEFAULT_CODE_CARD_OPTIONS;

  const fontSize = numberIn(value.fontSize, MIN_FONT_SIZE, MAX_FONT_SIZE);
  const lineHeight = numberIn(value.lineHeight, MIN_LINE_HEIGHT, MAX_LINE_HEIGHT);
  const paddingX = numberIn(value.paddingX, MIN_PADDING, MAX_PADDING);
  const paddingY = numberIn(value.paddingY, MIN_PADDING, MAX_PADDING);
  const shadowOffset = numberIn(value.shadowOffset, 0, 100);
  const shadowBlur = numberIn(value.shadowBlur, 0, 100);
  if (
    fontSize === null || lineHeight === null || paddingX === null ||
    paddingY === null || shadowOffset === null || shadowBlur === null
  ) {
    return null;
  }
  // Booleans are exact: a string or a number here means the value is not one
  // the page wrote, not a preference to guess at.
  if (
    typeof value.lineNumbers !== "boolean" || typeof value.wrap !== "boolean" ||
    typeof value.autoWidth !== "boolean" || typeof value.shadow !== "boolean"
  ) {
    return null;
  }
  if (value.scale !== 1 && value.scale !== 2) return null;

  // The background picker offers "host", "transparent" and any hex colour; a
  // value outside that set becomes the default rather than an unverified CSS
  // colour.
  const background =
    typeof value.background === "string" &&
      (value.background === "host" || value.background === "transparent" ||
        BACKGROUND_HEX.test(value.background))
      ? value.background.toLowerCase()
      : defaults.background;

  const language =
    value.language === "auto" ||
      (typeof value.language === "string" && isCodeLanguage(value.language))
      ? (value.language as CodeCardOptions["language"])
      : defaults.language;

  return {
    theme: choice(value.theme, THEMES, defaults.theme),
    language,
    windowStyle: choice(value.windowStyle, WINDOW_STYLES, defaults.windowStyle),
    lineNumbers: value.lineNumbers,
    fontSize,
    lineHeight,
    paddingX,
    paddingY,
    shadow: value.shadow,
    shadowOffset,
    shadowBlur,
    background,
    autoWidth: value.autoWidth,
    wrap: value.wrap,
    scale: value.scale,
  };
}

/**
 * readDraft turns a delivered value into the page's state, or null when it is
 * not a draft this page wrote. Null leaves the page untouched: wrong envelope,
 * wrong field types, out-of-range numbers and oversized strings are refused
 * rather than repaired.
 */
export function readDraft(value: unknown): CodeCardDraft | null {
  if (!isRecord(value) || value.v !== 1) return null;
  const { text, title } = value;
  if (typeof text !== "string" || text.length > CARD_SOURCE_LIMIT) return null;
  if (typeof title !== "string" || title.length > MAX_TITLE_LENGTH) return null;
  const options = readOptions(value.options);
  if (!options) return null;
  return { v: 1, text, title, options };
}
