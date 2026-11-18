/**
 * Pure reading helpers for the translation page: how plain text is split into
 * paragraphs, how each paragraph is split into clickable words, and how the
 * runtime's JSON answers are read. Nothing here touches the DOM or the host,
 * so the same functions run in the page and in the page's unit test.
 */

/** One paragraph of the entry, in the order it will be drawn. */
export interface Block {
  text: string;
}

/** One piece of a paragraph: either a lookupable word or the text between. */
export interface WordSpan {
  text: string;
  word: boolean;
}

export interface ParagraphAnswer {
  translation: string;
  source: string;
  target: string;
}

export interface WordSense {
  word: string;
  reverse: string[];
}

export interface WordEntry {
  part: string;
  terms: string[];
  senses: WordSense[];
}

export interface WordCard {
  term: string;
  phonetic: string;
  translit: string;
  translation: string;
  entries: WordEntry[];
  source: string;
  target: string;
}

export interface ReadingSettings {
  target: string;
}

/**
 * The offered directions. The page owns this list; the runtime only checks
 * the shape of the code, so adding a language here is enough.
 */
export const TARGETS: { code: string; label: string }[] = [
  { code: "auto", label: "自动" },
  { code: "zh-CN", label: "简体中文" },
  { code: "zh-TW", label: "繁體中文" },
  { code: "en", label: "English" },
  { code: "ja", label: "日本語" },
  { code: "ko", label: "한국어" },
  { code: "fr", label: "Français" },
  { code: "de", label: "Deutsch" },
  { code: "es", label: "Español" },
  { code: "pt", label: "Português" },
  { code: "ru", label: "Русский" },
  { code: "it", label: "Italiano" },
];

/** The one syntax a language code may take before it reaches the runtime. */
const TARGET_PATTERN = /^[a-z]{2,3}(?:-[A-Za-z]{2,8})?$/;

export function isTarget(value: unknown): value is string {
  return typeof value === "string" &&
    (value === "auto" || TARGET_PATTERN.test(value));
}

/** A block longer than this keeps its text but loses clickable words. */
export const WORD_WRAP_LIMIT = 20000;

/**
 * splitBlocks keeps the entry's own paragraph rhythm. Blank lines are the
 * primary boundary; a text whose lines each hold a paragraph (the shape most
 * copied lists and articles take) falls back to one block per line when no
 * blank line exists.
 */
export function splitBlocks(raw: string): Block[] {
  const text = raw.replace(/\r\n?/g, "\n").trim();
  if (text === "") return [];
  let pieces = text.split(/\n[ \t]*\n+/);
  if (pieces.length === 1 && (text.match(/\n/g) ?? []).length >= 2) {
    pieces = text.split("\n");
  }
  return pieces
    .map((piece) => piece.trim())
    .filter((piece) => piece !== "")
    .map((piece) => ({ text: piece }));
}

type SegmentResult = { segment: string; isWordLike?: boolean };
type SegmenterLike = {
  segment(input: string): Iterable<SegmentResult>;
};

function segmenter(): SegmenterLike | null {
  const intl = Intl as unknown as {
    Segmenter?: new (
      locales?: string | string[],
      options?: { granularity?: "word" },
    ) => SegmenterLike;
  };
  if (typeof intl.Segmenter !== "function") return null;
  try {
    return new intl.Segmenter(undefined, { granularity: "word" });
  } catch {
    return null;
  }
}

const LETTER = /\p{L}/u;
const WORD = /[\p{L}\p{M}\p{N}]+(?:[’'\-][\p{L}\p{M}\p{N}]+)*/gu;
const HAN = /^\p{Script=Han}+$/u;

/** A term is lookupable when it has a letter and is not a wall of text. */
export function lookupable(term: string): boolean {
  return term.length > 0 && term.length <= 48 && LETTER.test(term);
}

/**
 * tokenize splits a paragraph into spans. Words carry the original text and
 * become clickable; everything else stays plain text.
 */
export function tokenize(text: string): WordSpan[] {
  const engine = segmenter();
  if (engine !== null) {
    const spans: WordSpan[] = [];
    for (const part of engine.segment(text)) {
      if (part.segment === "") continue;
      spans.push({
        text: part.segment,
        word: part.isWordLike === true && lookupable(part.segment),
      });
    }
    return spans;
  }
  return tokenizeFallback(text);
}

/**
 * tokenizeFallback is the path for a host without Intl.Segmenter. Han runs are
 * split per character because a run of ideographs is not one word.
 */
export function tokenizeFallback(text: string): WordSpan[] {
  const spans: WordSpan[] = [];
  let at = 0;
  for (const match of text.matchAll(WORD)) {
    const index = match.index ?? 0;
    if (index > at) spans.push({ text: text.slice(at, index), word: false });
    const run = match[0];
    if (HAN.test(run)) {
      for (const character of run) {
        spans.push({ text: character, word: lookupable(character) });
      }
    } else {
      spans.push({ text: run, word: lookupable(run) });
    }
    at = index + run.length;
  }
  if (at < text.length) spans.push({ text: text.slice(at), word: false });
  return spans;
}

function record(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)
    : null;
}

function strings(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is string => typeof item === "string");
}

export function parseParagraph(raw: string | undefined): ParagraphAnswer | null {
  if (typeof raw !== "string" || raw.trim() === "") return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  const body = record(value);
  if (body === null || typeof body.translation !== "string") return null;
  return {
    translation: body.translation,
    source: typeof body.source === "string" ? body.source : "",
    target: typeof body.target === "string" ? body.target : "",
  };
}

export function parseWord(raw: string | undefined): WordCard | null {
  if (typeof raw !== "string" || raw.trim() === "") return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  const body = record(value);
  const word = record(body?.word);
  if (body === null || word === null || typeof word.term !== "string") return null;
  const entries: WordEntry[] = [];
  if (Array.isArray(word.entries)) {
    for (const item of word.entries) {
      const entry = record(item);
      if (entry === null || typeof entry.part !== "string") continue;
      const senses: WordSense[] = [];
      if (Array.isArray(entry.senses)) {
        for (const sense of entry.senses) {
          const value = record(sense);
          if (value === null || typeof value.word !== "string") continue;
          senses.push({ word: value.word, reverse: strings(value.reverse) });
        }
      }
      entries.push({
        part: entry.part,
        terms: strings(entry.terms),
        senses,
      });
    }
  }
  return {
    term: word.term,
    phonetic: typeof word.phonetic === "string" ? word.phonetic : "",
    translit: typeof word.translit === "string" ? word.translit : "",
    translation: typeof word.translation === "string" ? word.translation : "",
    entries,
    source: typeof body.source === "string" ? body.source : "",
    target: typeof body.target === "string" ? body.target : "",
  };
}

export function parseSettings(raw: string | undefined): ReadingSettings | null {
  if (typeof raw !== "string" || raw.trim() === "") return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  const body = record(value);
  if (body === null || !isTarget(body.target)) return null;
  return { target: body.target };
}

const PART_LABELS: Record<string, string> = {
  verb: "动词",
  noun: "名词",
  adjective: "形容词",
  adverb: "副词",
  pronoun: "代词",
  preposition: "介词",
  conjunction: "连词",
  interjection: "感叹词",
  numeral: "数词",
  article: "冠词",
  particle: "助词",
  exclamation: "感叹词",
};

/** partLabel speaks the reader's language; unknown labels pass through. */
export function partLabel(part: string): string {
  return PART_LABELS[part.toLowerCase()] ?? part;
}

/** cardText is what the card's copy button puts on the clipboard. */
export function cardText(card: WordCard): string {
  const lines: string[] = [card.term];
  if (card.phonetic !== "") lines.push(`/${card.phonetic}/`);
  else if (card.translit !== "") lines.push(card.translit);
  if (card.translation !== "") lines.push(card.translation);
  for (const entry of card.entries) {
    if (entry.terms.length > 0) {
      lines.push(`${partLabel(entry.part)}  ${entry.terms.join(" · ")}`);
    }
  }
  return lines.join("\n");
}
