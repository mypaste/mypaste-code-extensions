/**
 * The translation page (protocol v3, surface role "open").
 *
 * The host hands over one text entry. The page keeps its paragraph rhythm: the
 * original stays in place and each paragraph gains its translation directly
 * underneath, so the two can be read side by side. Opening the page translates
 * it: once the entry and the saved service are both in hand the first
 * paragraphs start, and the rest queue as they scroll into view. At most three
 * requests run at once through this package's own runtime.
 *
 * Opening with an entry lands in 预览: one immersive column, a line of source
 * and its translation beneath it, pair after pair. 「编辑」 splits the window
 * into 原文 on the left and 译文 on the right; 「预览」 draws whatever was typed
 * there and returns to the immersive read.
 *
 * The same document is the package's first-level menu (D-1234), and that menu
 * is what `Cmd+2` opens (D-1232): from the dock the chord brings the selected
 * entry along, so the package's own window comes up with it in 预览; opened
 * from settings it has no entry and starts in 编辑 with the reader's own text.
 *
 * Every word of the original is clickable. A click asks the runtime for a
 * dictionary card — phonetic, part of speech, common senses — and shows it next
 * to the word. Nothing the host sends is ever inserted as HTML.
 *
 * The margin the measured column leaves over carries the entry's key words: a
 * random batch of its strongest words with the dictionary's reading, so the
 * space beside the text explains the text instead of sitting empty.
 */

import { connectSurface, type InvokeResult } from "./bridge";
import {
  WORD_WRAP_LIMIT,
  cardText,
  glossaryTerms,
  isTarget,
  keywordCandidates,
  lookupable,
  parseParagraph,
  parseSettingsAnswer,
  parseWord,
  partLabel,
  splitBlocks,
  targetLabel,
  tokenize,
  type Block,
  type ProviderInfo,
  type WordCard,
  type WordPhonetic,
} from "./text";

const PLUGIN_ID = "com.mypaste.translate";
const COMMANDS = {
  paragraph: "translate.paragraph",
  word: "translate.word",
  settings: "translate.settings",
} as const;

const CONCURRENCY = 3;
const CARD_CACHE_LIMIT = 200;
/** The glossary's batch, and how many lookups it may run at once. */
const GLOSSARY_SIZE = 7;
const GLOSSARY_CONCURRENCY = 2;

type BlockStatus = "idle" | "loading" | "done" | "error";

interface ReadingBlock {
  index: number;
  source: Block;
  node: HTMLElement;
  translation: HTMLParagraphElement;
  status: BlockStatus;
  error: string;
}

interface PageState {
  blocks: ReadingBlock[];
  queue: ReadingBlock[];
  active: number;
  translating: boolean;
  /** Bumped whenever queued answers stop applying (new item, new service). */
  epoch: number;
  provider: string;
  model: string;
  providers: ProviderInfo[];
  target: string;
  targetTouched: boolean;
  detectedSource: string;
  detectedTarget: string;
  openTerm: string;
  anchor: DOMRect | null;
  currentCard: WordCard | null;
  cards: Map<string, WordCard>;
  cache: Map<string, string>;
}

const state: PageState = {
  blocks: [],
  queue: [],
  active: 0,
  translating: false,
  epoch: 0,
  provider: "bilibili",
  model: "",
  providers: [],
  target: "auto",
  targetTouched: false,
  detectedSource: "",
  detectedTarget: "",
  openTerm: "",
  anchor: null,
  currentCard: null,
  cards: new Map(),
  cache: new Map(),
};

const bridge = connectSurface();

function one<T extends Element>(selector: string): T {
  const found = document.querySelector<T>(selector);
  if (found === null) throw new Error(`页面缺少 ${selector}`);
  return found;
}

const docTitle = one<HTMLHeadingElement>("#doc-title");
const blocksHost = one<HTMLDivElement>("#blocks");
const glossary = one<HTMLElement>("#glossary");
const glossaryList = one<HTMLDivElement>("#glossary-list");
const glossaryMore = one<HTMLButtonElement>("#glossary-more");
const emptyState = one<HTMLDivElement>("#empty");
const progress = one<HTMLSpanElement>("#progress");
const sourceHint = one<HTMLSpanElement>("#source-hint");
const sourceInput = one<HTMLTextAreaElement>("#source-input");
const sourceCount = one<HTMLElement>("#source-count");
const viewButton = one<HTMLButtonElement>("#view-button");
const translateButton = one<HTMLButtonElement>("#translate-button");
const copyButton = one<HTMLButtonElement>("#copy-button");
const providerSelect = one<HTMLSelectElement>("#provider-select");
const providerField = one<HTMLElement>("#provider-field");
const modelSelect = one<HTMLSelectElement>("#model-select");
const modelField = one<HTMLElement>("#model-field");
const targetSelect = one<HTMLSelectElement>("#target-select");
const docClose = one<HTMLButtonElement>("#doc-close");
const reader = one<HTMLElement>("#reader");

const card = one<HTMLElement>("#word-card");
const cardTerm = one<HTMLHeadingElement>("#card-term");
const cardPhonetics = one<HTMLDivElement>("#card-phonetics");
const cardMain = one<HTMLParagraphElement>("#card-main");
const cardEntries = one<HTMLDivElement>("#card-entries");
const cardSource = one<HTMLSpanElement>("#card-source");
const cardSpeak = one<HTMLButtonElement>("#card-speak");
const cardCopy = one<HTMLButtonElement>("#card-copy");
const cardClose = one<HTMLButtonElement>("#card-close");

const blockByNode = new Map<Element, ReadingBlock>();
let activeWord: HTMLElement | null = null;
/** True once the host mounted this page as a menu page (D-1234). */
let menuMode = false;
/** 预览 is the immersive read; 编辑 gives 原文 its own editable pane. */
let pageView: "preview" | "edit" = "preview";
/** The text the drawn blocks were built from; the band may hold newer text. */
let renderedSource = "";
/** Bumped whenever the glossary's rows stop applying (new text, new batch). */
let glossaryEpoch = 0;
/** The batch on show, and the text it was drawn from: 编辑 and back keeps it. */
let glossaryBatch: string[] = [];
let glossaryText = "";

const LANGUAGE_LABELS: Record<string, string> = {
  auto: "自动",
  zh: "中文",
  "zh-cn": "简体中文",
  "zh-tw": "繁體中文",
  en: "英语",
  ja: "日语",
  ko: "韩语",
  fr: "法语",
  de: "德语",
  es: "西班牙语",
  pt: "葡萄牙语",
  ru: "俄语",
  it: "意大利语",
  ar: "阿拉伯语",
  nl: "荷兰语",
  th: "泰语",
  vi: "越南语",
};

/** languageLabel speaks the reader's language, falling back to the code. */
function languageLabel(code: string): string {
  if (code === "") return "";
  const key = code.toLowerCase();
  const base = key.split("-")[0] ?? key;
  return LANGUAGE_LABELS[key] ?? LANGUAGE_LABELS[base] ?? code;
}

function currentProvider(): ProviderInfo | null {
  return state.providers.find((info) => info.id === state.provider) ?? null;
}

function providerName(): string {
  return currentProvider()?.name ?? "翻译服务";
}

function cacheKey(target: string, text: string): string {
  return `${state.provider}\u0000${state.model}\u0000${target}\u0000${text}`;
}

function refreshHint(): void {
  // D-1185: a compatible service the reader has not filled in yet says so
  // before the first click, instead of failing one paragraph at a time.
  const note = currentProvider()?.note ?? "";
  if (note !== "") {
    sourceHint.textContent = note;
    return;
  }
  if (state.detectedSource !== "") {
    const target = state.detectedTarget !== ""
      ? state.detectedTarget
      : state.target === "auto" ? "zh-CN" : state.target;
    sourceHint.textContent =
      `${languageLabel(state.detectedSource)} → ${languageLabel(target)}` +
      ` · 译文来自 ${providerName()}`;
    return;
  }
  // D-1176: DeepSeek's key is the host's. The page cannot read it, so it names
  // the one place that can change it before the first refusal.
  sourceHint.textContent = state.provider === "deepseek"
    ? "DeepSeek 的 API 密钥由宿主保存在 设置 › 扩展 › 翻译对照 · 原文只按段发送"
    : "原文会分段发往所选的翻译服务，结果只留在本页 · Esc 退出";
}

function setProgress(text: string): void {
  progress.textContent = text;
}

/** True while the 编辑 pane holds text the reading column has not drawn yet. */
function sourcePending(): boolean {
  return pageView === "edit" && sourceInput.value.trim() !== "" &&
    sourceInput.value !== renderedSource;
}

function refreshProgress(): void {
  copyButton.disabled = !state.blocks.some((block) => block.status === "done");
  const total = state.blocks.length;
  if (total === 0) {
    setProgress("");
    return;
  }
  let done = 0;
  let failed = 0;
  for (const block of state.blocks) {
    if (block.status === "done") done += 1;
    else if (block.status === "error") failed += 1;
  }
  if (state.translating) {
    setProgress(`正在翻译 ${done}/${total} 段`);
    return;
  }
  if (done === total) {
    setProgress(`全文 ${total} 段已译完`);
    return;
  }
  if (failed > 0) {
    setProgress(`已译 ${done}/${total} 段 · ${failed} 段未译出`);
    return;
  }
  setProgress(done > 0 ? `已译 ${done}/${total} 段 · 已停止` : "");
}

function refreshButton(): void {
  const total = state.blocks.length;
  const pending = sourcePending();
  translateButton.disabled = total === 0 && !pending;
  if (state.translating) {
    translateButton.textContent = "停止";
    translateButton.classList.add("is-running");
    return;
  }
  translateButton.classList.remove("is-running");
  if (pending) {
    translateButton.textContent = "翻译";
    return;
  }
  if (total > 0 && state.blocks.every((block) => block.status === "done")) {
    translateButton.textContent = "重译";
    return;
  }
  const started = state.blocks.some(
    (block) => block.status === "done" || block.status === "error",
  );
  translateButton.textContent = started ? "继续" : "翻译";
}

function refreshControls(): void {
  refreshHint();
  refreshProgress();
  refreshButton();
}

function setTranslation(block: ReadingBlock, text: string): void {
  block.translation.className = "translation";
  block.translation.textContent = text;
  block.translation.hidden = false;
}

function setPending(block: ReadingBlock): void {
  block.translation.className = "translation pending";
  block.translation.textContent = "翻译中…";
  block.translation.hidden = false;
}

function setFailure(block: ReadingBlock, message: string): void {
  block.translation.className = "translation failed";
  block.translation.replaceChildren();
  block.translation.append(document.createTextNode(message));
  const retry = document.createElement("button");
  retry.type = "button";
  retry.className = "retry";
  retry.dataset.retry = String(block.index);
  retry.textContent = "重试";
  block.translation.append(retry);
  block.translation.hidden = false;
}

function clearTranslation(block: ReadingBlock): void {
  block.translation.className = "translation";
  block.translation.replaceChildren();
  block.translation.hidden = true;
}

/**
 * settleIfDone ends the run once every paragraph has an answer. Paragraphs
 * that never entered the viewport stay idle, so a long entry keeps waiting for
 * the reader's scroll instead of being declared finished.
 */
function settleIfDone(): void {
  if (!state.translating) return;
  if (state.active > 0 || state.queue.length > 0) return;
  if (state.blocks.some((block) => block.status === "idle" || block.status === "loading")) {
    return;
  }
  state.translating = false;
}

function pump(): void {
  while (state.active < CONCURRENCY && state.queue.length > 0) {
    const block = state.queue.shift();
    if (block === undefined) break;
    state.active += 1;
    void translateBlock(block).finally(() => {
      state.active -= 1;
      pump();
      settleIfDone();
      refreshProgress();
      refreshButton();
    });
  }
  refreshProgress();
}

function enqueue(block: ReadingBlock, force = false): void {
  if (block.status !== "idle") return;
  if (!state.translating && !force) return;
  const key = cacheKey(state.target, block.source.text);
  const cached = state.cache.get(key);
  if (cached !== undefined) {
    block.status = "done";
    setTranslation(block, cached);
    refreshProgress();
    refreshButton();
    return;
  }
  if (state.queue.includes(block)) return;
  block.status = "loading";
  setPending(block);
  state.queue.push(block);
  pump();
}

async function translateBlock(block: ReadingBlock): Promise<void> {
  const epoch = state.epoch;
  const target = state.target;
  const provider = state.provider;
  const model = state.model;
  let answer: InvokeResult;
  try {
    answer = await bridge.invoke(
      PLUGIN_ID,
      COMMANDS.paragraph,
      JSON.stringify({
        text: block.source.text,
        provider,
        model,
        target,
      }),
    );
  } catch (error) {
    answer = {
      ok: false,
      message: error instanceof Error ? error.message : "翻译失败",
    };
  }
  if (epoch !== state.epoch) {
    // The item or the direction changed while the answer was in flight. The
    // reset already put this block back to idle; drop the stale answer.
    if (block.status === "loading") {
      block.status = "idle";
      clearTranslation(block);
    }
    return;
  }
  if (!answer.ok) {
    block.status = "error";
    block.error = answer.message ?? "翻译失败";
    setFailure(block, block.error);
    return;
  }
  const parsed = parseParagraph(answer.output);
  if (parsed === null) {
    block.status = "error";
    block.error = "译文无法解析";
    setFailure(block, block.error);
    return;
  }
  state.cache.set(cacheKey(target, block.source.text), parsed.translation);
  block.status = "done";
  block.error = "";
  setTranslation(block, parsed.translation);
  if (state.detectedSource === "" && parsed.source !== "") {
    state.detectedSource = parsed.source;
    state.detectedTarget = parsed.target;
    refreshHint();
  }
}

/** queueAroundViewport starts the paragraphs the reader can already see. */
function queueAroundViewport(): void {
  const view = reader.getBoundingClientRect();
  for (const block of state.blocks) {
    const rect = block.node.getBoundingClientRect();
    const near = rect.bottom >= view.top - 600 && rect.top <= view.bottom + 600;
    if (near) enqueue(block);
  }
}

function startTranslating(): void {
  if (state.blocks.length === 0) return;
  state.translating = true;
  for (const block of state.blocks) {
    if (block.status === "error") {
      block.status = "idle";
      block.error = "";
      clearTranslation(block);
    }
  }
  refreshButton();
  queueAroundViewport();
  settleIfDone();
  refreshControls();
}

// autoPending is armed by every item and spent once the saved service is
// known: opening the page is the whole gesture. A stop by hand is final for
// that item, and a new item arms it again.
let autoPending = false;
let settingsReady = false;

function maybeAutoStart(): void {
  if (!autoPending || !settingsReady) return;
  autoPending = false;
  if (state.blocks.length === 0 || state.translating) return;
  startTranslating();
}

function stopTranslating(): void {
  state.translating = false;
  state.queue = [];
  refreshButton();
  refreshProgress();
}

function resetBlocks(): void {
  state.epoch += 1;
  state.queue = [];
  for (const block of state.blocks) {
    block.status = "idle";
    block.error = "";
    clearTranslation(block);
  }
}

const observer = new IntersectionObserver(
  (entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      const block = blockByNode.get(entry.target);
      if (block === undefined) continue;
      enqueue(block);
    }
  },
  { root: reader, rootMargin: "600px 0px 0px 0px" },
);

/** setDocTitle names the entry, or the page when the menu mount has none. */
function setDocTitle(name: string): void {
  const title = name.trim();
  docTitle.textContent = title !== "" ? title : "翻译对照";
  document.title = title !== "" ? `${title} — 翻译对照` : "翻译对照";
}

/** The entry's name, or "" when the page is its own document. */
function currentTitle(): string {
  const text = docTitle.textContent ?? "";
  return text === "翻译对照" ? "" : text;
}

/**
 * applyView switches between 预览 and 编辑. Entering 编辑 fills the pane from
 * the text the column was built from; leaving it draws whatever was typed
 * there and translates it, so the two views never disagree.
 */
function applyView(view: "preview" | "edit"): void {
  const carry = view === "preview" && sourcePending();
  pageView = view;
  document.body.dataset.view = view;
  viewButton.textContent = view === "edit" ? "预览" : "编辑";
  viewButton.title = view === "edit" ? "回到沉浸式预览" : "编辑原文，左右对照";
  if (view === "edit") {
    if (sourceInput.value.trim() === "" && renderedSource !== "") {
      sourceInput.value = renderedSource;
    }
    updateSourceCount();
    sourceInput.focus();
  } else {
    sourceInput.blur();
    if (carry) renderText(sourceInput.value, currentTitle(), true);
  }
  // The margin belongs to 预览; entering 编辑 closes it, and a preview that
  // did not just draw its text redraws the batch from what it already has.
  if (!carry) refreshGlossary();
  // The empty state's copy names what the view is for; keep it in step.
  if (!emptyState.hidden) showEmpty();
  refreshControls();
}

function showEmpty(): void {
  emptyState.replaceChildren();
  const strong = document.createElement("strong");
  const detail = document.createElement("span");
  if (pageView === "edit") {
    strong.textContent = "译文会出现在这里";
    detail.textContent =
      "在左边粘贴或输入原文，点「翻译」或按 ⌘↩；也可以从剪切坞按 Cmd+2 带条目打开预览。";
  } else {
    strong.textContent = "这条条目没有可翻译的文字";
    detail.textContent =
      "翻译对照只打开文本条目；图片或文件条目不会出现在这里。点「编辑」可以自己粘贴一段原文。";
  }
  emptyState.append(strong, detail);
  emptyState.hidden = false;
}

function renderBlocks(blocks: Block[]): void {
  observer.disconnect();
  blockByNode.clear();
  blocksHost.replaceChildren();
  state.blocks = [];
  for (const [index, source] of blocks.entries()) {
    const node = document.createElement("article");
    node.className = "block";
    node.dataset.index = String(index);
    const sourceLine = document.createElement("p");
    sourceLine.className = "source";
    if (source.text.length > WORD_WRAP_LIMIT) {
      sourceLine.textContent = source.text;
    } else {
      for (const span of tokenize(source.text)) {
        if (!span.word) {
          sourceLine.append(document.createTextNode(span.text));
          continue;
        }
        const word = document.createElement("span");
        word.className = "word";
        word.dataset.word = span.text;
        word.textContent = span.text;
        sourceLine.append(word);
      }
    }
    const translation = document.createElement("p");
    translation.className = "translation";
    translation.hidden = true;
    node.append(sourceLine, translation);
    blocksHost.append(node);
    const block: ReadingBlock = {
      index,
      source,
      node,
      translation,
      status: "idle",
      error: "",
    };
    state.blocks.push(block);
    blockByNode.set(node, block);
    observer.observe(node);
  }
}

/**
 * renderText draws one text into the reading column. `auto` is the opening
 * gesture: an entry that arrived on its own (surface or dock chord) starts
 * translating at once, while text the reader just typed waits for the click.
 */
function renderText(text: string, title: string, auto: boolean): void {
  closeCard();
  setDocTitle(title);

  state.epoch += 1;
  state.cache.clear();
  state.cards.clear();
  state.queue = [];
  state.translating = false;
  state.detectedSource = "";
  state.detectedTarget = "";
  renderedSource = text;

  autoPending = auto;
  const blocks = splitBlocks(text);
  if (blocks.length === 0) {
    observer.disconnect();
    blockByNode.clear();
    blocksHost.replaceChildren();
    state.blocks = [];
    showEmpty();
  } else {
    emptyState.hidden = true;
    renderBlocks(blocks);
  }
  refreshControls();
  reader.scrollTop = 0;
  maybeAutoStart();
  refreshGlossary();
}

function toggleTranslation(): void {
  if (state.translating) {
    stopTranslating();
    return;
  }
  // The menu band may hold text the column has not drawn yet; one click draws
  // it and starts, so the button means the same thing in both mounts.
  if (sourcePending()) {
    renderText(sourceInput.value, currentTitle(), true);
    return;
  }
  if (state.blocks.length === 0) return;
  if (state.blocks.every((block) => block.status === "done")) {
    state.cache.clear();
    resetBlocks();
  }
  startTranslating();
}

function persistSettings(): void {
  void bridge.invoke(
    PLUGIN_ID,
    COMMANDS.settings,
    JSON.stringify({
      op: "write",
      settings: {
        provider: state.provider,
        target: state.target,
        model: state.model,
      },
    }),
  );
}

/** resetForService drops every drawn translation after a direction change. */
function resetForService(): void {
  state.detectedSource = "";
  state.detectedTarget = "";
  const touched = state.blocks.some((block) => block.status !== "idle");
  resetBlocks();
  refreshControls();
  refreshHint();
  // The page translates itself on open, so a new service or direction keeps
  // going instead of leaving the same text blank until another click.
  if (state.translating || touched) {
    startTranslating();
  }
  if (state.openTerm !== "") {
    closeCard();
  }
  // The margin's readings follow the direction too: a new target means the
  // rows are drawn again (from the cache when this direction already has it).
  if (!glossary.hidden) refreshGlossary();
}

function changeTarget(value: string): void {
  if (!isTarget(value) || value === state.target) return;
  const info = currentProvider();
  if (info !== null && !info.targets.includes(value)) return;
  state.target = value;
  state.targetTouched = true;
  resetForService();
  persistSettings();
}

function changeService(value: string): void {
  const info = state.providers.find((provider) => provider.id === value);
  if (info === undefined || info.id === state.provider) return;
  state.provider = info.id;
  state.model = info.defaultModel;
  state.targetTouched = true;
  if (!info.targets.includes(state.target)) {
    state.target = "auto";
  }
  buildModelOptions();
  buildTargetOptions();
  resetForService();
  persistSettings();
}

function changeModel(value: string): void {
  const info = currentProvider();
  if (info === null || value === state.model) return;
  if (!info.models.some((model) => model.id === value)) return;
  state.model = value;
  state.targetTouched = true;
  resetForService();
  persistSettings();
}

async function loadSettings(): Promise<void> {
  try {
    await readSettings();
  } finally {
    // Even a refused read leaves the page usable with its defaults.
    settingsReady = true;
    maybeAutoStart();
  }
}

async function readSettings(): Promise<void> {
  const answer = await bridge.invoke(
    PLUGIN_ID,
    COMMANDS.settings,
    JSON.stringify({ op: "read" }),
  );
  if (!answer.ok) return;
  const parsed = parseSettingsAnswer(answer.output);
  if (parsed === null || parsed.providers.length === 0) return;
  state.providers = parsed.providers;
  if (state.targetTouched) {
    buildProviderOptions();
    buildModelOptions();
    buildTargetOptions();
    providerField.hidden = false;
    return;
  }
  const info = state.providers.find((provider) => provider.id === parsed.settings.provider)
    ?? state.providers[0];
  if (info === undefined) return;
  state.provider = info.id;
  state.model = info.models.some((model) => model.id === parsed.settings.model)
    ? parsed.settings.model
    : info.defaultModel;
  state.target = info.targets.includes(parsed.settings.target)
    ? parsed.settings.target
    : "auto";
  buildProviderOptions();
  buildModelOptions();
  buildTargetOptions();
  providerField.hidden = false;
  state.detectedSource = "";
  state.detectedTarget = "";
  if (state.blocks.some((block) => block.status !== "idle")) {
    resetBlocks();
  }
  refreshControls();
  refreshHint();
  if (state.translating) queueAroundViewport();
}

function buildProviderOptions(): void {
  providerSelect.replaceChildren();
  for (const info of state.providers) {
    const option = document.createElement("option");
    option.value = info.id;
    option.textContent = info.name;
    providerSelect.append(option);
  }
  providerSelect.value = state.provider;
}

function buildModelOptions(): void {
  const info = currentProvider();
  const models = info?.models ?? [];
  modelSelect.replaceChildren();
  for (const model of models) {
    const option = document.createElement("option");
    option.value = model.id;
    option.textContent = model.name;
    modelSelect.append(option);
  }
  modelField.hidden = models.length === 0;
  if (models.length === 0) {
    state.model = "";
    return;
  }
  if (!models.some((model) => model.id === state.model)) {
    state.model = info?.defaultModel ?? models[0]?.id ?? "";
  }
  modelSelect.value = state.model;
}

function buildTargetOptions(): void {
  const info = currentProvider();
  const targets = info?.targets ?? ["auto"];
  targetSelect.replaceChildren();
  for (const code of targets) {
    const option = document.createElement("option");
    option.value = code;
    option.textContent = targetLabel(code);
    targetSelect.append(option);
  }
  targetSelect.value = state.target;
}

function placeCard(anchor: DOMRect): void {
  card.hidden = false;
  card.style.visibility = "hidden";
  const width = card.offsetWidth;
  const height = card.offsetHeight;
  card.style.visibility = "";
  const margin = 12;
  const left = Math.min(
    Math.max(margin, anchor.left),
    Math.max(margin, window.innerWidth - width - margin),
  );
  let top = anchor.bottom + 8;
  if (top + height > window.innerHeight - margin) {
    top = anchor.top - height - 8;
  }
  top = Math.max(margin, Math.min(top, window.innerHeight - height - margin));
  card.style.left = `${Math.round(left)}px`;
  card.style.top = `${Math.round(top)}px`;
}

/** The accent a labelled phonetic is spoken in. */
function phoneticLanguage(word: WordCard, phonetic: WordPhonetic): string {
  if (phonetic.label === "英") return "en-GB";
  if (phonetic.label === "美") return "en-US";
  return termLanguage(word.term);
}

/** termLanguage guesses a voice for a term from the script it is written in. */
function termLanguage(term: string): string {
  if (/[\u3040-\u30ff]/.test(term)) return "ja-JP";
  if (/[\u3400-\u9fff]/.test(term)) return "zh-CN";
  if (/[\uac00-\ud7af]/.test(term)) return "ko-KR";
  return "en-US";
}

let speakingSource: HTMLElement | null = null;
let speakingTimer = 0;

/** speak reads text aloud with the system voice; no network is involved. */
function speak(text: string, lang: string, source: HTMLElement | null): void {
  if (text.trim() === "" || typeof window.speechSynthesis === "undefined") return;
  window.speechSynthesis.cancel();
  window.clearTimeout(speakingTimer);
  if (speakingSource !== null) speakingSource.classList.remove("is-speaking");
  const utterance = new SpeechSynthesisUtterance(text);
  utterance.lang = lang;
  const voices = window.speechSynthesis.getVoices();
  const voice = voices.find((item) => item.lang === lang)
    ?? voices.find((item) => item.lang.split("-")[0] === lang.split("-")[0]);
  if (voice !== undefined) utterance.voice = voice;
  if (lang.startsWith("en")) utterance.rate = 0.9;
  const done = (): void => {
    window.clearTimeout(speakingTimer);
    if (speakingSource !== null) speakingSource.classList.remove("is-speaking");
    speakingSource = null;
  };
  utterance.addEventListener("end", done);
  utterance.addEventListener("error", done);
  if (source !== null) {
    source.classList.add("is-speaking");
    speakingSource = source;
    // A voice that never reports "end" must not leave the mark stuck.
    speakingTimer = window.setTimeout(done, 5000);
  }
  window.speechSynthesis.speak(utterance);
}

/** stopSpeaking ends the current utterance and clears its mark. */
function stopSpeaking(): void {
  if (typeof window.speechSynthesis === "undefined") return;
  window.speechSynthesis.cancel();
  window.clearTimeout(speakingTimer);
  if (speakingSource !== null) {
    speakingSource.classList.remove("is-speaking");
    speakingSource = null;
  }
}

function showCardLoading(term: string): void {
  cardTerm.textContent = term;
  cardPhonetics.replaceChildren();
  cardPhonetics.hidden = true;
  cardSpeak.disabled = false;
  cardMain.className = "card-main pending";
  cardMain.textContent = "正在查询释义…";
  cardMain.hidden = false;
  cardEntries.replaceChildren();
  cardSource.textContent = "";
  cardCopy.disabled = true;
  state.currentCard = null;
}

function showCardFailure(message: string): void {
  cardMain.className = "card-main failed";
  cardMain.textContent = message;
  cardMain.hidden = false;
  cardEntries.replaceChildren();
  cardSource.textContent = "";
  cardCopy.disabled = true;
  state.currentCard = null;
  if (state.anchor !== null) placeCard(state.anchor);
}

/** renderPhonetics draws each pronunciation as its own speak button. */
function renderPhonetics(word: WordCard): void {
  cardPhonetics.replaceChildren();
  for (const phonetic of word.phonetics) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "phonetic";
    button.title = phonetic.label === "" ? "朗读" : `朗读（${phonetic.label}）`;
    if (phonetic.label !== "") {
      const label = document.createElement("span");
      label.className = "phonetic-label";
      label.textContent = phonetic.label;
      button.append(label);
    }
    const value = document.createElement("span");
    value.className = "phonetic-value";
    value.textContent = `/${phonetic.value}/`;
    button.append(value);
    button.addEventListener("click", () => {
      speak(word.term, phoneticLanguage(word, phonetic), button);
    });
    cardPhonetics.append(button);
  }
  if (word.phonetics.length === 0 && word.translit !== "") {
    const translit = document.createElement("span");
    translit.className = "translit";
    translit.textContent = word.translit;
    cardPhonetics.append(translit);
  }
  cardPhonetics.hidden = cardPhonetics.childElementCount === 0;
}

function renderCard(word: WordCard): void {
  state.currentCard = word;
  cardTerm.textContent = word.term;
  renderPhonetics(word);
  cardMain.className = "card-main";
  cardMain.textContent = word.translation;
  cardMain.hidden = word.translation === "";

  cardEntries.replaceChildren();
  for (const entry of word.entries) {
    const group = document.createElement("div");
    group.className = "entry";
    const part = document.createElement("span");
    part.className = "part";
    part.textContent = partLabel(entry.part);
    group.append(part);
    const body = document.createElement("div");
    body.className = "entry-body";
    if (entry.terms.length > 0) {
      const terms = document.createElement("span");
      terms.className = "terms";
      terms.textContent = entry.terms.join(" · ");
      body.append(terms);
    }
    if (entry.senses.length > 0) {
      const list = document.createElement("ul");
      list.className = "senses";
      for (const sense of entry.senses) {
        const item = document.createElement("li");
        item.append(document.createTextNode(sense.word));
        if (sense.reverse.length > 0) {
          const reverse = document.createElement("span");
          reverse.className = "reverse";
          reverse.textContent = ` · ${sense.reverse.join(" / ")}`;
          item.append(reverse);
        }
        list.append(item);
      }
      body.append(list);
    }
    group.append(body);
    cardEntries.append(group);
  }

  const source = languageLabel(word.source);
  const service = providerName();
  const origin = [word.dictionary, source, service].filter((item) => item !== "");
  cardSource.textContent = origin.join(" · ");
  cardCopy.disabled = false;
  cardCopy.textContent = "复制释义";
  if (state.anchor !== null) placeCard(state.anchor);
}

function rememberCard(key: string, word: WordCard): void {
  if (state.cards.size >= CARD_CACHE_LIMIT) {
    const oldest = state.cards.keys().next();
    if (!oldest.done) state.cards.delete(oldest.value);
  }
  state.cards.set(key, word);
}

/** One headword's answer, or the runtime's reason it has none. */
type WordAnswer = { word: WordCard } | { error: string };

/**
 * fetchWord asks the runtime for one headword and keeps the answer for the
 * reader's next look. The word card shows the runtime's own message when the
 * lookup fails; the glossary drops the row quietly and keeps reading.
 */
async function fetchWord(term: string): Promise<WordAnswer> {
  const key = cacheKey(state.target, term);
  const cached = state.cards.get(key);
  if (cached !== undefined) return { word: cached };
  const answer = await bridge.invoke(
    PLUGIN_ID,
    COMMANDS.word,
    JSON.stringify({
      word: term,
      provider: state.provider,
      model: state.model,
      target: state.target,
    }),
  );
  if (!answer.ok) return { error: answer.message ?? "查询失败" };
  const word = parseWord(answer.output);
  if (word === null) return { error: "查到的释义无法解析" };
  rememberCard(key, word);
  return { word };
}

async function lookupWord(term: string): Promise<void> {
  const target = state.target;
  const provider = state.provider;
  const model = state.model;
  const answer = await fetchWord(term);
  if (state.openTerm !== term || target !== state.target ||
    provider !== state.provider || model !== state.model) return;
  if ("error" in answer) {
    showCardFailure(answer.error);
    return;
  }
  renderCard(answer.word);
  if (state.detectedSource === "" && answer.word.source !== "") {
    state.detectedSource = answer.word.source;
    state.detectedTarget = answer.word.target;
    refreshHint();
  }
}

function openWord(span: HTMLElement): void {
  const term = span.dataset.word ?? "";
  if (!lookupable(term)) return;
  if (activeWord !== null) delete activeWord.dataset.active;
  activeWord = span;
  span.dataset.active = "true";
  state.openTerm = term;
  const anchor = span.getBoundingClientRect();
  state.anchor = anchor;
  showCardLoading(term);
  placeCard(anchor);
  const cached = state.cards.get(cacheKey(state.target, term));
  if (cached !== undefined) {
    renderCard(cached);
    return;
  }
  void lookupWord(term);
}

function closeCard(): void {
  stopSpeaking();
  card.hidden = true;
  state.openTerm = "";
  state.anchor = null;
  state.currentCard = null;
  if (activeWord !== null) {
    delete activeWord.dataset.active;
    activeWord = null;
  }
}

/**
 * refreshGlossary draws the key-word batch in the margin beside the column.
 * The batch is a random draw among the entry's strongest words, so 换一批
 * shows another side of the same text; an entry whose words the dictionary
 * cannot take (Chinese, or nothing but stop words) leaves the margin quiet.
 */
function refreshGlossary(force = false): void {
  glossaryEpoch += 1;
  const epoch = glossaryEpoch;
  if (renderedSource.trim() === "") {
    glossary.hidden = true;
    glossaryBatch = [];
    glossaryText = "";
    return;
  }
  // 编辑 closes the margin but keeps its batch: coming back to 预览 shows the
  // same words instead of drawing a new lot.
  if (pageView !== "preview") {
    glossary.hidden = true;
    return;
  }
  const reuse = !force && glossaryText === renderedSource && glossaryBatch.length > 0;
  const terms = reuse ? glossaryBatch : glossaryTerms(renderedSource, GLOSSARY_SIZE);
  glossaryText = renderedSource;
  glossaryBatch = terms;
  if (terms.length < 3) {
    glossary.hidden = true;
    return;
  }
  glossary.hidden = false;
  glossaryMore.hidden = keywordCandidates(renderedSource).length <= GLOSSARY_SIZE;
  glossaryList.replaceChildren();
  const rows: Array<{ term: string; node: HTMLButtonElement }> = [];
  for (const term of terms) {
    const node = document.createElement("button");
    node.type = "button";
    node.className = "glossary-row";
    node.dataset.state = "pending";
    const head = document.createElement("span");
    head.className = "glossary-row-head";
    const name = document.createElement("span");
    name.className = "glossary-term";
    name.textContent = term;
    const phonetic = document.createElement("span");
    phonetic.className = "glossary-phonetic";
    head.append(name, phonetic);
    const meaning = document.createElement("span");
    meaning.className = "glossary-meaning";
    meaning.textContent = "查询中…";
    node.append(head, meaning);
    node.addEventListener("click", () => openGlossaryWord(node, term));
    glossaryList.append(node);
    rows.push({ term, node });
  }
  void fillGlossary(rows, epoch);
}

/** fillGlossary fetches the batch, two lookups at a time, in drawn order. */
async function fillGlossary(
  rows: Array<{ term: string; node: HTMLButtonElement }>,
  epoch: number,
): Promise<void> {
  let next = 0;
  const worker = async (): Promise<void> => {
    for (;;) {
      const row = rows[next];
      next += 1;
      if (row === undefined) return;
      const answer = await fetchWord(row.term);
      if (epoch !== glossaryEpoch) return;
      drawGlossaryRow(row.node, answer);
    }
  };
  const workers = Math.min(GLOSSARY_CONCURRENCY, rows.length);
  await Promise.all(Array.from({ length: workers }, worker));
}

function drawGlossaryRow(node: HTMLButtonElement, answer: WordAnswer): void {
  const phonetic = node.querySelector<HTMLElement>(".glossary-phonetic");
  const meaning = node.querySelector<HTMLElement>(".glossary-meaning");
  if (phonetic === null || meaning === null) return;
  if ("error" in answer) {
    node.dataset.state = "failed";
    meaning.textContent = "词典未收录";
    node.title = answer.error;
    return;
  }
  const word = answer.word;
  node.dataset.state = "done";
  const reading = word.phonetics[0]?.value ?? word.translit;
  phonetic.textContent = reading === "" ? "" : `/${reading}/`;
  const senses = word.translation !== ""
    ? word.translation
    : word.entries.flatMap((entry) => entry.terms).slice(0, 3).join(" · ");
  meaning.textContent = senses === "" ? "—" : senses;
  node.title = word.dictionary === "" ? word.term : `${word.term} · ${word.dictionary}`;
}

/** openGlossaryWord opens the same card the text opens, anchored to its row. */
function openGlossaryWord(node: HTMLElement, term: string): void {
  if (activeWord !== null) {
    delete activeWord.dataset.active;
    activeWord = null;
  }
  state.openTerm = term;
  state.anchor = node.getBoundingClientRect();
  showCardLoading(term);
  placeCard(state.anchor);
  const cached = state.cards.get(cacheKey(state.target, term));
  if (cached !== undefined) {
    renderCard(cached);
    return;
  }
  void lookupWord(term);
}

function updateSourceCount(): void {
  const count = [...sourceInput.value.replace(/\s/g, "")].length;
  sourceCount.textContent = `${count} 字`;
}

/**
 * copyTranslation writes the bilingual pairs, original then translation, one
 * paragraph apart. A menu page's copy is also its only record (D-1234); the
 * host names it after the menu.
 */
function copyTranslation(): void {
  const parts: string[] = [];
  for (const block of state.blocks) {
    if (block.status !== "done") continue;
    parts.push(`${block.source.text}\n${block.translation.textContent ?? ""}`);
  }
  if (parts.length === 0) return;
  void bridge.copy(parts.join("\n\n")).then((result) => {
    copyButton.textContent = result.ok ? "已复制" : "复制失败";
    window.setTimeout(() => {
      copyButton.textContent = "复制译文";
    }, 1400);
  });
}

translateButton.addEventListener("click", toggleTranslation);
copyButton.addEventListener("click", copyTranslation);
viewButton.addEventListener("click", () => {
  applyView(pageView === "edit" ? "preview" : "edit");
});

glossaryMore.addEventListener("click", () => {
  refreshGlossary(true);
});

sourceInput.addEventListener("input", () => {
  updateSourceCount();
  refreshButton();
});

// ⌘↩ / Ctrl+↩ is the band's own "start"; Enter alone keeps the reader's line.
sourceInput.addEventListener("keydown", (event) => {
  if (event.key !== "Enter" || !(event.metaKey || event.ctrlKey)) return;
  event.preventDefault();
  if (!state.translating) toggleTranslation();
});

targetSelect.addEventListener("change", () => {
  changeTarget(targetSelect.value);
});

providerSelect.addEventListener("change", () => {
  changeService(providerSelect.value);
});

modelSelect.addEventListener("change", () => {
  changeModel(modelSelect.value);
});

docClose.addEventListener("click", () => {
  bridge.close();
});

cardClose.addEventListener("click", closeCard);

cardSpeak.addEventListener("click", () => {
  const word = state.currentCard;
  const term = word?.term ?? state.openTerm;
  if (term === "") return;
  const phonetic = word?.phonetics[0];
  const lang = word !== null && phonetic !== undefined
    ? phoneticLanguage(word, phonetic)
    : termLanguage(term);
  speak(term, lang, cardSpeak);
});

cardCopy.addEventListener("click", () => {
  const word = state.currentCard;
  if (word === null) return;
  void bridge.copy(cardText(word)).then((result) => {
    cardCopy.textContent = result.ok ? "已复制" : "复制失败";
    window.setTimeout(() => {
      cardCopy.textContent = "复制释义";
    }, 1400);
  });
});

blocksHost.addEventListener("click", (event) => {
  const target = event.target;
  if (!(target instanceof Element)) return;
  const retry = target.closest("[data-retry]");
  if (retry instanceof HTMLElement) {
    const index = Number(retry.dataset.retry ?? "");
    const block = state.blocks[index];
    if (block !== undefined) {
      block.status = "idle";
      block.error = "";
      clearTranslation(block);
      enqueue(block, true);
      refreshControls();
    }
    return;
  }
  const word = target.closest(".word");
  if (word instanceof HTMLElement) openWord(word);
});

document.addEventListener("pointerdown", (event) => {
  if (card.hidden) return;
  const target = event.target;
  if (!(target instanceof Element)) return;
  if (card.contains(target)) return;
  if (target.closest(".word") !== null) return;
  closeCard();
});

// Escape walks out one level at a time: the band's focus, the card, then the
// page itself. A focused select keeps its own Escape (the browser closes its
// menu).
document.addEventListener("keydown", (event) => {
  if (event.key !== "Escape" || event.defaultPrevented) return;
  if (document.activeElement instanceof HTMLSelectElement) {
    document.activeElement.blur();
    return;
  }
  if (document.activeElement === sourceInput) {
    sourceInput.blur();
    return;
  }
  event.preventDefault();
  if (!card.hidden) {
    closeCard();
    return;
  }
  stopSpeaking();
  bridge.close();
});

window.addEventListener("pagehide", stopSpeaking);

buildTargetOptions();
applyView("preview");

// The menu notice comes before an item; it names the mount and gives the
// reader their own text to work from. The dock chord's item follows at once.
bridge.onMenu(() => {
  menuMode = true;
  document.body.dataset.mode = "menu";
  setDocTitle("");
  applyView("edit");
  showEmpty();
  refreshControls();
});

bridge.onItem(({ item }) => {
  if (menuMode) {
    sourceInput.value = item.text;
    updateSourceCount();
  }
  renderText(item.text, item.title, true);
  // An entry that arrived on its own opens the immersive read (Cmd+2).
  if (pageView !== "preview") applyView("preview");
});

void loadSettings();
