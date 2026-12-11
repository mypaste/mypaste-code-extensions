/**
 * 图片编辑工作台：裁剪、旋转、翻转与标注都在本文档的 canvas 上完成；
 * 成品只经宿主的桥另存为新条目或复制到剪贴板，原图保持不动。
 *
 * 工具栏按「工具 → 变换 → 视图 → 结果」分组，第二行只显示当前工具会用到
 * 的样式，配色与取色器始终在一起；所有交互都只作用于本文档，没有新增任何
 * 宿主能力。
 */

import { connectSurface } from "./bridge";
import {
  DEFAULT_CUSTOM_COLOR,
  EDITOR_COLORS,
  applyCrop,
  clampZoom,
  emptyHistory,
  exportEditorPNG,
  fitWithin,
  fitZoom,
  initialState,
  newAnnotation,
  newStyle,
  normalizeRect,
  orientSize,
  originalRectToWorking,
  recordHistory,
  redoHistory,
  renderEditor,
  renderSideScale,
  rotateClockwise,
  stepZoom,
  toggleFlip,
  undoHistory,
  workingRectToOriginal,
  workingSize,
  type ImageAnnotation,
  type ImageEditorHistory,
  type ImageEditorState,
  type ImagePoint,
  type ImageRect,
  type ImageStyle,
  type ImageTool,
} from "./editor";
import type { SurfaceCommand } from "./bridge";

const bridge = connectSurface();

function one<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector);
  if (!element) throw new Error(`工作台文档缺少 ${selector}`);
  return element;
}

const surface = one<HTMLElement>("#image-surface");
const idle = one<HTMLElement>("#image-idle");
const canvas = one<HTMLCanvasElement>("#image-canvas");
const scroll = one<HTMLElement>("#image-scroll");
const tools = [...document.querySelectorAll<HTMLButtonElement>("[data-image-tool]")];
const colors = one<HTMLElement>("#image-colors");
const customSwatch = one<HTMLElement>("#image-custom");
const customColorInput = one<HTMLInputElement>("#image-color-custom");
const colorRule = one<HTMLElement>("#image-color-rule");
const sizeInput = one<HTMLInputElement>("#image-size");
const sizeValue = one<HTMLOutputElement>("#image-size-value");
const curveInput = one<HTMLInputElement>("#image-curve");
const curveValue = one<HTMLOutputElement>("#image-curve-value");
const radiusInput = one<HTMLInputElement>("#image-radius");
const radiusValue = one<HTMLOutputElement>("#image-radius-value");
const spacingInput = one<HTMLInputElement>("#image-spacing");
const spacingValue = one<HTMLOutputElement>("#image-spacing-value");
const shadowToggle = one<HTMLButtonElement>("#image-shadow");
const strokeTune = one<HTMLElement>("[data-tune=stroke]");
const curveTune = one<HTMLElement>("[data-tune=curve]");
const radiusTune = one<HTMLElement>("[data-tune=radius]");
const spacingTune = one<HTMLElement>("[data-tune=spacing]");
const output = one<HTMLElement>("#image-output");
const hint = one<HTMLElement>("#image-hint");
const toolTitle = one<HTMLElement>("#image-tool-title");
const status = one<HTMLElement>("#image-status");
const titleInput = one<HTMLInputElement>("#image-title");
const zoomValue = one<HTMLOutputElement>("#image-zoom");
const zoomIn = one<HTMLButtonElement>("#image-zoom-in");
const zoomOut = one<HTMLButtonElement>("#image-zoom-out");
const zoomFit = one<HTMLButtonElement>("#image-zoom-fit");
const cropApply = one<HTMLButtonElement>("#image-crop-apply");
const undoButton = one<HTMLButtonElement>("#image-undo");
const redoButton = one<HTMLButtonElement>("#image-redo");
const saveButton = one<HTMLButtonElement>("[data-action=save]");
const copyButton = one<HTMLButtonElement>("[data-action=copy]");
const textEntry = one<HTMLElement>("#image-text-entry");
const ocrCard = one<HTMLElement>("#image-ocr-card");
const ocrLines = one<HTMLElement>("#image-ocr-lines");
const ocrEmpty = one<HTMLElement>("#image-ocr-empty");
const redactButton = one<HTMLButtonElement>("[data-action=redact]");
const textInput = one<HTMLInputElement>("#image-text-input");

/** The page's tools: the editor's own, plus the runtime-backed region OCR. */
type PageTool = ImageTool | "ocr";

/** What the page's runtime answers; `ok:false` carries a readable sentence. */
interface RuntimeAnswer {
  ok: boolean;
  text?: string;
  lines?: number;
  boxes?: Array<ImageRect & { category: string }>;
  summary?: Record<string, number>;
  error?: { code?: string; message?: string };
}

interface Session {
  image: CanvasImageSource;
  width: number;
  height: number;
  state: ImageEditorState;
  history: ImageEditorHistory;
  tool: PageTool;
  /** The entry this page was opened on; the runtime needs it for ocr.read. */
  entryId: number | null;
  /** This package's own placement-less command, from the registry. */
  request: SurfaceCommand | null;
  style: ImageStyle;
  /** The last colour chosen in the wheel, or the colour a picker landed on. */
  customColor: string;
  dragStart: ImagePoint | null;
  draft: { tool: Exclude<ImageTool, "crop" | "picker">; points: ImagePoint[] } | null;
  cropDraft: ImageRect | null;
  /** True while a picker drag keeps sampling under the pointer. */
  picking: boolean;
  /** "fit" follows the stage; a number is CSS pixels per image pixel. */
  zoom: number | "fit";
}

let session: Session | null = null;
let textPoint: ImagePoint | null = null;
let busy = false;

const TOOL_LABELS: Record<PageTool, string> = {
  crop: "裁剪",
  ocr: "取字",
  pen: "画笔",
  rect: "矩形",
  arrow: "箭头",
  mosaic: "马赛克",
  text: "文字",
  picker: "取色器",
};

const TOOL_HINTS: Record<PageTool, string> = {
  crop: "裁剪：拖出一个区域后点“应用裁剪”。",
  ocr: "取字：框出图上的文字，文字在本机识别，可逐行或整段复制。",
  pen: "画笔：在图片上拖动即可标注。",
  rect: "矩形：拖动出一个矩形范围。",
  arrow: "箭头：从起点拖向终点，弧度滑杆让它弯起来。",
  mosaic: "马赛克：拖动选中的范围会被像素化。",
  text: "文字：点击图片上的位置后输入。",
  picker: "取色器：在图片上点按或拖动，取到的颜色直接用于下一个标注。",
};

/** Single-key tool shortcuts, shown in each button's tooltip. */
const TOOL_KEYS: Record<string, PageTool> = {
  v: "pen",
  p: "pen",
  r: "rect",
  a: "arrow",
  m: "mosaic",
  t: "text",
  c: "crop",
  i: "picker",
  o: "ocr",
};

let viewportFrame = 0;
/**
 * A resize changes what fits: "fit" recomputes against the new stage.
 */
function onViewportResize(): void {
  if (viewportFrame) return;
  viewportFrame = requestAnimationFrame(() => {
    viewportFrame = 0;
    if (session?.zoom === "fit") redraw();
  });
}
window.addEventListener("resize", onViewportResize);
new ResizeObserver(onViewportResize).observe(scroll);

function setStatus(message: string, failed = false): void {
  status.textContent = message;
  status.dataset.tone = failed ? "error" : "info";
}

function loadImage(dataURL: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image();
    image.onload = () => resolve(image);
    image.onerror = () => reject(new Error("图片无法读取"));
    image.src = dataURL;
  });
}

/** Mosaic block size follows the stroke slider, so 粗细 also tunes the grain. */
function mosaicBlock(size: number): number {
  return Math.max(4, Math.round(4 + size * 1.5));
}

function annotationExtras(current: Session): Parameters<typeof newAnnotation>[4] {
  return {
    curve: current.style.curve,
    radius: current.style.radius,
    spacing: current.style.spacing,
    shadow: current.style.shadow,
    block: mosaicBlock(current.style.size),
  };
}

function draftState(current: Session): ImageEditorState {
  if (!current.draft) return current.state;
  const annotation = newAnnotation(
    current.draft.tool,
    current.style.color,
    current.style.size,
    current.draft.points,
    annotationExtras(current),
  );
  return { ...current.state, annotations: [...current.state.annotations, annotation] };
}

/**
 * The fit answers the stage's own padding rather than a copied number: the
 * padding is a fluid token now, and a narrow window gets less of it.
 */
function stagePadding(): { x: number; y: number } {
  const style = getComputedStyle(scroll);
  const read = (value: string): number => Number.parseFloat(value) || 0;
  return {
    x: read(style.paddingLeft) + read(style.paddingRight),
    y: read(style.paddingTop) + read(style.paddingBottom),
  };
}

function fitScale(crop: ImageRect): number {
  const pad = stagePadding();
  return fitZoom(crop.width, crop.height,
    scroll.clientWidth - pad.x, scroll.clientHeight - pad.y);
}

function currentScale(crop: ImageRect): number {
  if (!session) return 1;
  return session.zoom === "fit" ? fitScale(crop) : clampZoom(session.zoom);
}

function updateZoomControls(scale: number): void {
  zoomValue.textContent = `${Math.round(scale * 100)}%`;
  zoomFit.setAttribute("aria-pressed", String(session?.zoom === "fit"));
  zoomOut.disabled = scale <= 0.0501;
  zoomIn.disabled = scale >= 7.9999;
}

function redraw(): void {
  const current = session;
  if (!current) return;
  const { crop } = workingSize(current.state, current.width, current.height);
  const scale = currentScale(crop);
  const renderScale = renderSideScale(scale, crop.width, crop.height);
  renderEditor(canvas, current.image, current.width, current.height, draftState(current), renderScale);

  output.textContent = `${Math.round(crop.width)} × ${Math.round(crop.height)}`;
  updateZoomControls(scale);
  if (current.cropDraft) drawCropDraft(current.cropDraft, crop);
}

/**
 * The crop draft is drawn over the rendered canvas rather than through the
 * engine: it is a temporary selection, not part of the edited image.
 */
function drawCropDraft(draft: ImageRect, crop: ImageRect): void {
  const context = canvas.getContext("2d");
  if (!context) return;
  const ratio = canvas.width / crop.width;
  const x = draft.x * ratio;
  const y = draft.y * ratio;
  const width = draft.width * ratio;
  const height = draft.height * ratio;
  context.save();
  context.fillStyle = "rgba(28,20,14,0.45)";
  context.fillRect(0, 0, canvas.width, y);
  context.fillRect(0, y + height, canvas.width, canvas.height - y - height);
  context.fillRect(0, y, x, height);
  context.fillRect(x + width, y, canvas.width - x - width, height);
  context.strokeStyle = "#f6e7d5";
  context.lineWidth = 1;
  context.strokeRect(x + 0.5, y + 0.5, Math.max(0, width - 1), Math.max(0, height - 1));
  context.strokeStyle = "rgba(246,231,213,0.42)";
  for (let step = 1; step <= 2; step += 1) {
    const gx = x + (width * step) / 3;
    const gy = y + (height * step) / 3;
    context.beginPath();
    context.moveTo(gx + 0.5, y);
    context.lineTo(gx + 0.5, y + height);
    context.moveTo(x, gy + 0.5);
    context.lineTo(x + width, gy + 0.5);
    context.stroke();
  }
  context.fillStyle = "#f6e7d5";
  const handles: Array<[number, number]> = [
    [x, y], [x + width, y], [x, y + height], [x + width, y + height],
  ];
  for (const [hx, hy] of handles) {
    context.fillRect(hx - 3, hy - 3, 6, 6);
  }
  context.restore();
}

/** Pointer position in the working image's own pixels. */
function canvasPoint(event: PointerEvent): ImagePoint {
  const current = session!;
  const oriented = orientSize(current.width, current.height, current.state.rotation);
  const crop = current.state.crop ?? {
    x: 0, y: 0, width: oriented.width, height: oriented.height,
  };
  const rect = canvas.getBoundingClientRect();
  const scale = rect.width / crop.width;
  return {
    x: Math.max(0, Math.min(crop.width, (event.clientX - rect.left) / scale)),
    y: Math.max(0, Math.min(crop.height, (event.clientY - rect.top) / scale)),
  };
}

function syncHistory(): void {
  const history = session?.history;
  undoButton.disabled = !history || history.past.length === 0;
  redoButton.disabled = !history || history.future.length === 0;
}

function commit(next: ImageEditorState, message?: string): void {
  const current = session;
  if (!current) return;
  current.history = recordHistory(current.history, current.state);
  current.state = next;
  current.cropDraft = null;
  cropApply.hidden = true;
  syncHistory();
  redraw();
  if (message) setStatus(message);
}

function stepHistory(direction: -1 | 1): void {
  const current = session;
  if (!current) return;
  const step = direction < 0
    ? undoHistory(current.history, current.state)
    : redoHistory(current.history, current.state);
  if (!step) {
    setStatus(direction < 0 ? "没有可撤销的操作" : "没有可重做的操作", true);
    return;
  }
  current.history = step.history;
  current.state = step.state;
  current.cropDraft = null;
  cropApply.hidden = true;
  syncHistory();
  redraw();
  setStatus(direction < 0 ? "已撤销" : "已重做");
}

function applyZoom(zoom: number | "fit"): void {
  const current = session;
  if (!current) return;
  const before = canvas.getBoundingClientRect();
  const viewport = scroll.getBoundingClientRect();
  const anchorX = before.width > 0
    ? (viewport.left + viewport.width / 2 - before.left) / before.width
    : 0.5;
  const anchorY = before.height > 0
    ? (viewport.top + viewport.height / 2 - before.top) / before.height
    : 0.5;
  const anchored = anchorX >= 0 && anchorX <= 1 && anchorY >= 0 && anchorY <= 1;
  current.zoom = zoom;
  redraw();
  if (!anchored) return;
  const after = canvas.getBoundingClientRect();
  const next = scroll.getBoundingClientRect();
  scroll.scrollLeft += after.left + anchorX * after.width - (next.left + next.width / 2);
  scroll.scrollTop += after.top + anchorY * after.height - (next.top + next.height / 2);
}

function renderTools(): void {
  const current = session;
  if (!current) return;
  for (const button of tools) {
    const active = button.dataset.imageTool === current.tool;
    button.setAttribute("aria-pressed", String(active));
  }
  toolTitle.textContent = TOOL_LABELS[current.tool];
  hint.textContent = TOOL_HINTS[current.tool];
  canvas.dataset.tool = current.tool;

  // Only the controls the current tool reads stay on the bar; the rest would
  // be sliders that move nothing.
  strokeTune.hidden = current.tool === "crop" ||
    current.tool === "picker" || current.tool === "ocr";
  curveTune.hidden = current.tool !== "arrow";
  radiusTune.hidden = current.tool !== "rect";
  spacingTune.hidden = current.tool !== "text";
  shadowToggle.hidden = current.tool !== "text";
  const painted = current.tool === "pen" || current.tool === "rect" ||
    current.tool === "arrow" || current.tool === "text" || current.tool === "picker";
  colors.hidden = !painted;
  colorRule.hidden = !painted;
  syncRuntimeControls();
}

/**
 * Region OCR and redaction need the entry number and this package's runtime
 * command. Without an entry there is nothing to recognize, so both controls
 * are disabled; without the command they stay enabled so a click can explain
 * that the host is too old.
 */
function syncRuntimeControls(): void {
  const current = session;
  const hasEntry = Boolean(current && current.entryId);
  redactButton.disabled = busy || !hasEntry;
  redactButton.title = hasEntry
    ? "本机检测邮箱、手机号、卡号、身份证号与密钥并打码"
    : "这张图片没有条目编号，无法打码";
  for (const button of tools) {
    if (button.dataset.imageTool !== "ocr") continue;
    button.disabled = busy || !hasEntry;
    button.title = hasEntry ? "框选取字（O）" : "这张图片没有条目编号，无法取字";
  }
}

function syncStyleControls(): void {
  const current = session;
  if (!current) return;
  const style = current.style;
  sizeInput.value = String(style.size);
  sizeValue.textContent = String(style.size);
  curveInput.value = String(Math.round(style.curve * 100));
  curveValue.textContent = curveInput.value;
  radiusInput.value = String(Math.round(style.radius));
  radiusValue.textContent = radiusInput.value;
  spacingInput.value = String(Math.round(style.spacing));
  spacingValue.textContent = `${spacingInput.value}%`;
  shadowToggle.setAttribute("aria-pressed", String(style.shadow));
  customColorInput.value = current.customColor;
}

function renderColors(): void {
  const current = session;
  if (!current) return;
  const color = current.style.color.toLowerCase();
  colors.innerHTML = EDITOR_COLORS.map((preset) => `
    <button type="button" class="swatch" data-color="${preset}" style="--swatch:${preset}"
      aria-pressed="${preset.toLowerCase() === color}" aria-label="颜色 ${preset}" title="${preset}"></button>
  `).join("");
  customSwatch.setAttribute(
    "aria-pressed",
    String(current.customColor.toLowerCase() === color),
  );
  customSwatch.style.setProperty("--custom-color", current.customColor);
  customColorInput.value = current.customColor;
}

function rgbToHex(red: number, green: number, blue: number): string {
  const part = (value: number): string =>
    Math.max(0, Math.min(255, Math.round(value))).toString(16).padStart(2, "0");
  return `#${part(red)}${part(green)}${part(blue)}`;
}

/**
 * Samples the rendered canvas at the pointer. Reading the displayed bitmap
 * (rather than the source image) means the picked colour is exactly what the
 * user sees, annotations included.
 */
function pickColor(event: PointerEvent): void {
  const current = session;
  if (!current) return;
  const context = canvas.getContext("2d");
  if (!context) return;
  const rect = canvas.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return;
  const x = Math.floor((event.clientX - rect.left) * (canvas.width / rect.width));
  const y = Math.floor((event.clientY - rect.top) * (canvas.height / rect.height));
  if (x < 0 || y < 0 || x >= canvas.width || y >= canvas.height) return;
  const [red, green, blue] = context.getImageData(x, y, 1, 1).data;
  const hex = rgbToHex(red ?? 0, green ?? 0, blue ?? 0);
  if (hex === current.style.color.toLowerCase()) return;
  current.style.color = hex;
  current.customColor = hex;
  renderColors();
  setStatus(`已取色 ${hex.toUpperCase()}，下一条标注就用它`);
}

function openTextEntry(point: ImagePoint): void {
  textPoint = point;
  textEntry.hidden = false;
  textInput.value = "";
  textInput.focus();
}

function closeTextEntry(): void {
  textPoint = null;
  textEntry.hidden = true;
  textInput.value = "";
}

function commitTextEntry(): void {
  const current = session;
  const text = textInput.value.trim();
  if (!current || !textPoint) return;
  if (!text) {
    setStatus("请先输入文字", true);
    textInput.focus();
    return;
  }
  const point = textPoint;
  closeTextEntry();
  commit(
    {
      ...current.state,
      annotations: [
        ...current.state.annotations,
        newAnnotation("text", current.style.color, current.style.size, [point], {
          text,
          spacing: current.style.spacing,
          shadow: current.style.shadow,
        }),
      ],
    },
    `已添加文字：${text}`,
  );
  canvas.focus();
}

const CATEGORY_NAMES: Array<[string, string]> = [
  ["email", "邮箱"],
  ["phone", "电话"],
  ["card", "卡号"],
  ["id", "身份证"],
  ["credential", "凭据"],
  ["secret", "密钥"],
];

/** The lines of the last OCR answer; the card's buttons index into this. */
let ocrTextLines: string[] = [];

function closeOcrCard(): void {
  ocrCard.hidden = true;
  ocrLines.textContent = "";
  ocrTextLines = [];
}

function showOcrResult(text: string): void {
  const lines = text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line !== "");
  ocrTextLines = lines;
  ocrLines.textContent = "";
  for (const [index, line] of lines.entries()) {
    const item = document.createElement("li");
    const label = document.createElement("span");
    label.textContent = line;
    const copy = document.createElement("button");
    copy.type = "button";
    copy.dataset.ocrCopy = String(index);
    copy.textContent = "复制";
    copy.title = `复制第 ${index + 1} 行`;
    item.append(label, copy);
    ocrLines.append(item);
  }
  ocrEmpty.hidden = lines.length > 0;
  ocrCard.hidden = false;
}

/**
 * An old host answers an unknown service or the old recognition shape with a
 * sentence that never names the fix. The page turns those into the one
 * instruction the user can act on.
 */
function hostMessage(message: string | undefined): string {
  const text = message || "";
  if (/文字识别(方法|参数)无效|未知的宿主服务|不支持的内部命令|unknown|unsupported|does not support|not supported/i.test(text)) {
    return "请更新 MyPaste 后再使用";
  }
  return text || "请更新 MyPaste 后再使用";
}

/**
 * One request to this package's own runtime. The page never touches the
 * clipboard or the image itself in here: the runtime asks the host, and the
 * host records clipboard history.
 */
async function requestRuntime(payload: Record<string, unknown>): Promise<RuntimeAnswer> {
  const current = session;
  if (!current) throw new Error("没有打开的图片");
  if (!current.entryId) throw new Error("这张图片没有条目编号，无法取字或打码");
  if (!current.request) throw new Error("请更新 MyPaste 后再使用");
  const result = await bridge.invoke(current.request, JSON.stringify(payload));
  if (!result.ok) throw new Error(hostMessage(result.message));
  let answer: RuntimeAnswer;
  try {
    answer = JSON.parse(result.output ?? "") as RuntimeAnswer;
  } catch {
    throw new Error("取字服务返回了无法识别的结果");
  }
  if (!answer.ok) throw new Error(answer.error?.message || "操作失败");
  return answer;
}

/** Discovers this package's internal command once per opened image. */
async function loadRequestCommand(target: Session): Promise<void> {
  try {
    const commands = await bridge.list(["image"]);
    const own = commands.find((command) =>
      command.commandId === "image-edit.request" &&
      command.pluginId === "com.mypaste.image-edit");
    target.request = own ?? commands.find(
      (command) => command.commandId === "image-edit.request") ?? null;
  } catch {
    target.request = null;
  }
  if (session === target) syncRuntimeControls();
}

function runOcr(rect: ImageRect): void {
  void run(async () => {
    const current = session!;
    if (rect.width < 6 || rect.height < 6) {
      setStatus("框选范围太小，请重新框选", true);
      return;
    }
    const region = workingRectToOriginal(rect, current.state, current.width, current.height);
    const left = Math.max(0, Math.min(1, region.x));
    const top = Math.max(0, Math.min(1, region.y));
    const right = Math.max(0, Math.min(1, region.x + region.width));
    const bottom = Math.max(0, Math.min(1, region.y + region.height));
    if (right - left < 0.001 || bottom - top < 0.001) {
      setStatus("框选范围太小，请重新框选", true);
      return;
    }
    const answer = await requestRuntime({
      action: "ocr",
      entryId: current.entryId,
      region: {
        x: Number(left.toFixed(6)),
        y: Number(top.toFixed(6)),
        width: Number((right - left).toFixed(6)),
        height: Number((bottom - top).toFixed(6)),
      },
    });
    showOcrResult(answer.text ?? "");
    setStatus(
      ocrTextLines.length > 0
        ? `已识别 ${ocrTextLines.length} 行文字`
        : "这一段没有识别出文字",
      ocrTextLines.length === 0,
    );
  });
}

function redactImage(): void {
  void run(async () => {
    const current = session!;
    const answer = await requestRuntime({ action: "redact", entryId: current.entryId });
    const working = workingSize(current.state, current.width, current.height);
    const additions: ImageAnnotation[] = [];
    for (const box of answer.boxes ?? []) {
      const mapped = originalRectToWorking(box, current.state, current.width, current.height);
      const left = Math.max(0, mapped.x);
      const top = Math.max(0, mapped.y);
      const right = Math.min(working.width, mapped.x + mapped.width);
      const bottom = Math.min(working.height, mapped.y + mapped.height);
      if (right - left < 1 || bottom - top < 1) continue;
      additions.push(newAnnotation("redact", "#000000", 0, [
        { x: left, y: top },
        { x: right, y: bottom },
      ]));
    }
    if (additions.length === 0) {
      setStatus("未发现敏感信息");
      return;
    }
    const summary = answer.summary ?? {};
    const parts = CATEGORY_NAMES
      .filter(([key]) => (summary[key] ?? 0) > 0)
      .map(([key, label]) => `${label} ${summary[key]}`);
    commit(
      {
        ...current.state,
        annotations: [...current.state.annotations, ...additions],
      },
      `已打码 ${additions.length} 处${parts.length > 0 ? `：${parts.join("、")}` : ""}`,
    );
  });
}

ocrCard.addEventListener("click", (event) => {
  const button = (event.target as Element).closest<HTMLButtonElement>("[data-ocr-copy]");
  if (button) {
    const index = Number(button.dataset.ocrCopy);
    const text = ocrTextLines[index];
    if (!text) return;
    void run(async () => {
      await requestRuntime({ action: "copy", entryId: session!.entryId, text });
      setStatus("已复制这行文字");
    });
    return;
  }
  const copyAll = (event.target as Element).closest<HTMLButtonElement>("[data-ocr-copy-all]");
  if (copyAll) {
    const text = ocrTextLines.join("\n");
    if (!text) return;
    void run(async () => {
      await requestRuntime({ action: "copy", entryId: session!.entryId, text });
      setStatus("已复制全部文字");
    });
    return;
  }
  if ((event.target as Element).closest("[data-ocr-close]")) closeOcrCard();
});

function selectTool(tool: PageTool): void {
  const current = session;
  if (!current) return;
  current.tool = tool;
  current.draft = null;
  current.cropDraft = null;
  current.picking = false;
  cropApply.hidden = true;
  if (tool !== "ocr") closeOcrCard();
  renderTools();
  redraw();
  canvas.focus();
}

canvas.addEventListener("pointerdown", (event) => {
  const current = session;
  if (!current) return;
  event.preventDefault();
  canvas.setPointerCapture(event.pointerId);
  if (current.tool === "picker") {
    current.picking = true;
    pickColor(event);
    return;
  }
  const point = canvasPoint(event);
  if (current.tool === "text") {
    openTextEntry(point);
    return;
  }
  current.dragStart = point;
  if (current.tool === "crop" || current.tool === "ocr") {
    current.cropDraft = { x: point.x, y: point.y, width: 0, height: 0 };
  } else {
    current.draft = { tool: current.tool, points: [point] };
  }
  redraw();
});

canvas.addEventListener("pointermove", (event) => {
  const current = session;
  if (!current) return;
  if (current.picking) {
    pickColor(event);
    return;
  }
  if (!current.dragStart) return;
  const point = canvasPoint(event);
  if (current.cropDraft) {
    current.cropDraft = normalizeRect(current.dragStart, point);
  } else if (current.draft) {
    const points = current.draft.points;
    if (current.draft.tool === "pen") {
      const last = points[points.length - 1];
      if (!last || Math.hypot(point.x - last.x, point.y - last.y) >= 1.5) points.push(point);
    } else {
      current.draft.points = [points[0]!, point];
    }
  }
  redraw();
});

canvas.addEventListener("pointerup", (event) => {
  const current = session;
  if (!current) return;
  if (canvas.hasPointerCapture(event.pointerId)) canvas.releasePointerCapture(event.pointerId);
  if (current.picking) {
    current.picking = false;
    return;
  }
  if (!current.dragStart) return;
  current.dragStart = null;
  if (current.cropDraft) {
    const draft = current.cropDraft;
    if (current.tool === "ocr") {
      current.cropDraft = null;
      redraw();
      runOcr(draft);
      return;
    }
    cropApply.hidden = current.tool !== "crop" || draft.width < 16 || draft.height < 16;
    if (!cropApply.hidden) setStatus("点“应用裁剪”完成，或重新拖出范围");
    redraw();
    return;
  }
  const draft = current.draft;
  current.draft = null;
  if (!draft) return;
  const points = draft.points;
  const usable = draft.tool === "pen"
    ? points.length > 0
    : points.length >= 2 && Math.hypot(
      points[1]!.x - points[0]!.x,
      points[1]!.y - points[0]!.y,
    ) >= 4;
  if (!usable) {
    redraw();
    setStatus("拖动距离太短，没有添加标注", true);
    return;
  }
  commit(
    {
      ...current.state,
      annotations: [
        ...current.state.annotations,
        newAnnotation(draft.tool, current.style.color, current.style.size, points,
          annotationExtras(current)),
      ],
    },
    `已添加${TOOL_LABELS[draft.tool]}`,
  );
});

cropApply.addEventListener("click", () => {
  const current = session;
  if (!current || !current.cropDraft) return;
  const oriented = orientSize(current.width, current.height, current.state.rotation);
  const next = applyCrop(current.state, current.cropDraft, oriented.width, oriented.height);
  if (!next) {
    setStatus("裁剪区域太小", true);
    return;
  }
  commit(next, "已裁剪");
});

for (const button of tools) {
  button.addEventListener("click", () => {
    const tool = button.dataset.imageTool as PageTool;
    if (!session) return;
    selectTool(tool);
  });
}

colors.addEventListener("click", (event) => {
  const button = (event.target as Element).closest<HTMLButtonElement>("[data-color]");
  if (!button || !session) return;
  session.style.color = button.dataset.color ?? EDITOR_COLORS[0];
  renderColors();
});

customColorInput.addEventListener("input", () => {
  if (!session) return;
  session.customColor = customColorInput.value;
  session.style.color = customColorInput.value;
  renderColors();
});

sizeInput.addEventListener("input", () => {
  if (!session) return;
  session.style.size = Number(sizeInput.value);
  sizeValue.textContent = sizeInput.value;
});

curveInput.addEventListener("input", () => {
  if (!session) return;
  session.style.curve = Number(curveInput.value) / 100;
  curveValue.textContent = curveInput.value;
});

radiusInput.addEventListener("input", () => {
  if (!session) return;
  session.style.radius = Number(radiusInput.value);
  radiusValue.textContent = radiusInput.value;
});

spacingInput.addEventListener("input", () => {
  if (!session) return;
  session.style.spacing = Number(spacingInput.value);
  spacingValue.textContent = `${spacingInput.value}%`;
});

shadowToggle.addEventListener("click", () => {
  if (!session) return;
  session.style.shadow = !session.style.shadow;
  shadowToggle.setAttribute("aria-pressed", String(session.style.shadow));
});

one<HTMLButtonElement>("#image-rotate").addEventListener("click", () => {
  if (!session) return;
  commit(rotateClockwise(session.state), "已旋转");
});

one<HTMLButtonElement>("#image-flip").addEventListener("click", () => {
  if (!session) return;
  commit(toggleFlip(session.state), "已翻转");
});

one<HTMLButtonElement>("#image-reset").addEventListener("click", () => {
  if (!session) return;
  commit(initialState(), "已重置");
});

undoButton.addEventListener("click", () => stepHistory(-1));
redoButton.addEventListener("click", () => stepHistory(1));

zoomIn.addEventListener("click", () => {
  if (!session) return;
  applyZoom(stepZoom(currentScale(workingSize(session.state, session.width, session.height).crop), 1));
});
zoomOut.addEventListener("click", () => {
  if (!session) return;
  applyZoom(stepZoom(currentScale(workingSize(session.state, session.width, session.height).crop), -1));
});
zoomFit.addEventListener("click", () => applyZoom("fit"));

one<HTMLButtonElement>("#image-text-confirm").addEventListener("click", commitTextEntry);
one<HTMLButtonElement>("#image-text-cancel").addEventListener("click", closeTextEntry);
textInput.addEventListener("keydown", (event) => {
  if (event.key === "Enter") commitTextEntry();
  if (event.key === "Escape") {
    // Without this the same Escape would bubble to the document handler,
    // find the dialog already closed and leave the editor as well.
    event.stopPropagation();
    closeTextEntry();
  }
});

one<HTMLButtonElement>("[data-action=close]").addEventListener("click", () => bridge.close());

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    target.isContentEditable;
}

document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    // The text dialog handles its own Escape and stops the event there.
    if (!textEntry.hidden) return;
    if (!ocrCard.hidden) {
      closeOcrCard();
      return;
    }
    bridge.close();
    return;
  }
  const command = event.metaKey || event.ctrlKey;
  const key = event.key.toLowerCase();
  if (command && key === "z") {
    event.preventDefault();
    stepHistory(event.shiftKey ? 1 : -1);
    return;
  }
  if (command && key === "s") {
    event.preventDefault();
    saveImage();
    return;
  }
  if (command || event.altKey || isTypingTarget(event.target)) return;
  const tool = TOOL_KEYS[key];
  if (tool) {
    event.preventDefault();
    selectTool(tool);
  }
});

function currentTitle(): string {
  return titleInput.value.trim() || "图片编辑";
}

function setActions(enabled: boolean): void {
  saveButton.disabled = !enabled;
  copyButton.disabled = !enabled;
  syncRuntimeControls();
}

async function run(action: () => Promise<void>): Promise<void> {
  if (!session || busy) return;
  busy = true;
  setActions(false);
  try {
    await action();
  } catch (error) {
    setStatus(error instanceof Error ? error.message : "操作失败", true);
  } finally {
    busy = false;
    setActions(true);
  }
}

function saveImage(): void {
  void run(async () => {
    const current = session!;
    const png = exportEditorPNG(current.image, current.width, current.height, current.state);
    const result = await bridge.save(png.dataURL, currentTitle());
    setStatus(
      result.ok ? `已保存为新条目 #${result.id ?? ""}` : (result.message || "保存失败"),
      !result.ok,
    );
  });
}

function copyImage(): void {
  void run(async () => {
    const current = session!;
    const png = exportEditorPNG(current.image, current.width, current.height, current.state);
    const result = await bridge.copy(png.dataURL);
    setStatus(result.ok ? "已复制为图片" : (result.message || "复制失败"), !result.ok);
  });
}

saveButton.addEventListener("click", saveImage);
copyButton.addEventListener("click", copyImage);
redactButton.addEventListener("click", redactImage);

bridge.onItem((item) => {
  if (item.kind !== "image") {
    setActions(false);
    setStatus("图片编辑只接受图片条目", true);
    return;
  }
  void (async () => {
    try {
      // A menu window carries the image too (D-1319): that page mounts as a
      // menu first, so the item flips it to the editor instead of leaving the
      // explanation up. A surface window was never in menu mode.
      delete document.body.dataset.mode;
      surface.hidden = false;
      idle.hidden = true;
      const loaded = await loadImage(item.dataURL);
      const fitted = fitWithin(loaded.naturalWidth, loaded.naturalHeight);
      let source: CanvasImageSource = loaded;
      if (fitted.scale < 1) {
        const buffer = document.createElement("canvas");
        buffer.width = fitted.width;
        buffer.height = fitted.height;
        buffer.getContext("2d")?.drawImage(loaded, 0, 0, fitted.width, fitted.height);
        source = buffer;
      }
      session = {
        image: source,
        width: fitted.width,
        height: fitted.height,
        state: initialState(),
        history: emptyHistory(),
        tool: "pen",
        entryId: typeof item.entryId === "number" ? item.entryId : null,
        request: null,
        style: newStyle(),
        customColor: DEFAULT_CUSTOM_COLOR,
        dragStart: null,
        draft: null,
        cropDraft: null,
        picking: false,
        zoom: "fit",
      };
      const opened = session;
      titleInput.value = item.title;
      cropApply.hidden = true;
      closeTextEntry();
      closeOcrCard();
      syncRuntimeControls();
      if (opened) void loadRequestCommand(opened);
      setStatus("");
      syncStyleControls();
      renderTools();
      renderColors();
      syncHistory();
      setActions(true);
      redraw();
    } catch (error) {
      setActions(false);
      setStatus(error instanceof Error ? error.message : "图片无法读取", true);
    }
  })();
});

// A menu page may start with no entry (D-1234): the editor only works from an
// existing picture, so the page explains where it lives rather than showing a
// canvas it cannot fill. A menu window opened from the chord can carry one
// (D-1319); onItem then flips the page to the editor. The host tab already
// names the page.
bridge.onMenu(() => {
  document.body.dataset.mode = "menu";
  surface.hidden = true;
  idle.hidden = false;
});
