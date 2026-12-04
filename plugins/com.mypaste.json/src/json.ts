/** The JSON value shapes every page module works with. */

import { readJsonp, type JsonpCall } from "./jsonp";

export type JsonValue =
  | null
  | boolean
  | number
  | string
  | JsonValue[]
  | { [key: string]: JsonValue };

export function isJsonObject(value: unknown): value is { [key: string]: JsonValue } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/**
 * The JSON inside a document, with the padding around it read once (JSONP).
 * `text` is what every parser, formatter and linter sees; `offset` locates it
 * in the source so a diagnostic can still point at the reader's own text.
 */
export interface JsonDocument {
  text: string;
  offset: number;
  jsonp: JsonpCall | null;
}

/** Splits a JSON or JSONP document into the JSON it carries and its place. */
export function readJsonDocument(source: string): JsonDocument {
  const call = readJsonp(source);
  if (call === null) return { text: source, offset: 0, jsonp: null };
  return { text: source.slice(call.start, call.end), offset: call.start, jsonp: call };
}

/** Parses JSON, keeping the caller's error for its own message. */
export function parseJson(source: string): JsonValue {
  return JSON.parse(readJsonDocument(source).text) as JsonValue;
}
