/**
 * JSONP, read as a shape rather than parsed as a language.
 *
 * A JSONP response is one JSON value wrapped in a call — `callback(<json>)`,
 * usually closed with a semicolon, sometimes spread over lines. The wrapper is
 * transport, not data: the page reads the call to find the value, keeps the
 * pasted text as the entry, and works on the inner JSON. The grammar is the
 * narrow one every JSONP producer emits: whitespace, a JavaScript identifier
 * or a dotted path, `(`, the value, `)`, an optional `;`.
 */

export interface JsonpCall {
  /** The callback as written, such as `jQuery321_55` or `app.onLoad`. */
  callback: string;
  /** Offset in the text where the wrapped value starts, just past the `(`. */
  start: number;
  /** Offset just past the wrapped value, at the closing `)`. */
  end: number;
}

const CALL_HEAD = /^\s*([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\s*\(/;

/** Reads the call around a JSONP body, or null when the text is not one. */
export function readJsonp(source: string): JsonpCall | null {
  const head = CALL_HEAD.exec(source);
  if (head === null) return null;
  const start = head[0].length;
  let close = source.length;
  while (close > start && isSpace(source.charAt(close - 1))) close -= 1;
  if (source.charAt(close - 1) === ";") {
    close -= 1;
    while (close > start && isSpace(source.charAt(close - 1))) close -= 1;
  }
  if (close <= start || source.charAt(close - 1) !== ")") return null;
  if (source.slice(start, close - 1).trim() === "") return null;
  return { callback: head[1] ?? "", start, end: close - 1 };
}

function isSpace(character: string): boolean {
  return character === " " || character === "\t" || character === "\n" || character === "\r";
}
