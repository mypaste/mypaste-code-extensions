r"""The SQL workspace page (protocol v3).

The page's own engine is exercised by test_sql_engine.py; this file runs the
built `src/main.ts` under Node against a minimal DOM stub to pin the layout's
contract:

- a menu mount (D-1234) draws the start state in the empty pane, says the page's
  name once and leaves the status bar quiet;
- an entry keeps the document's identity in the one band and fills the status
  bar with its size and caret;
- a statement that is its own title is named by the statement — its verb and
  the relation it works on — while a title the reader gave is kept;
- the findings rail exists only when it has something to report, so a clean
  document hands the whole width to the editor and a syntax error opens the
  rail (and closing the error closes it again);
- the invitation in the empty pane belongs to an empty buffer and goes away
  with the first character;
- the shipped page fits the host's 1 MiB surface ceiling (D-1236) and carries
  the one-band layout: no second toolbar row, size and caret in the footer.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.sql"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")

# The host reads a surface document with its own fixed ceiling (D-1236).
HOST_SURFACE_BYTES = 1024 * 1024

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

class ElementStub {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.listeners = new Map();
    this.text = "";
    this.hidden = false;
    this.disabled = false;
    this.value = "";
    this.selectionStart = 0;
    this.selectionEnd = 0;
    this.className = "";
    this.dataset = {};
    this.attrs = {};
    this.style = {};
    this.focused = false;
    this.classes = new Set();
    this.classList = {
      add: (name) => this.classes.add(name),
      remove: (name) => this.classes.delete(name),
      toggle: (name, force) => {
        if (force === undefined ? !this.classes.has(name) : force) this.classes.add(name);
        else this.classes.delete(name);
      },
    };
  }
  get textContent() {
    return this.text + this.children.map((child) => child.textContent ?? "").join("");
  }
  set textContent(value) { this.text = String(value); this.children = []; }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.text = ""; this.children = nodes; }
  addEventListener(type, listener) {
    const list = this.listeners.get(type) ?? [];
    list.push(listener);
    this.listeners.set(type, list);
  }
  dispatch(type, event = {}) {
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }
  setAttribute(name, value) { this.attrs[name] = value; }
  removeAttribute(name) { delete this.attrs[name]; }
  focus() { this.focused = true; }
  setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; }
  click() { this.dispatch("click", {}); }
}

// The page reads the gutter rows through HTMLCollection.item, as a browser
// exposes them; the stub keeps rows in a plain array.
Object.defineProperty(Array.prototype, "item", {
  value: function item(index) { return this[index] ?? null; },
});

const IDS = ["doc-title", "dialect", "width", "counts", "gutter", "gutter-inner",
             "highlight", "editor", "status", "finding", "position",
             "problem-count", "problem-empty", "problem-list", "problem-note",
             "workspace", "problems", "idle", "idle-title", "idle-hint",
             "format", "compress", "copy", "wrap-toggle", "close"];
const PAGE = path.join(process.argv[2], "page.mjs");

function boot() {
  const elements = new Map(IDS.map((id) => [id, new ElementStub("stub")]));
  const posted = [];
  const listeners = [];
  const keys = [];
  const parent = { postMessage: (message) => posted.push(message) };
  globalThis.parent = parent;
  globalThis.document = {
    title: "",
    documentElement: { dataset: {}, style: { setProperty() {} } },
    body: { dataset: {} },
    addEventListener(type, listener) {
      if (type === "keydown") keys.push(listener);
    },
    querySelector(selector) {
      assert.ok(selector.startsWith("#"), `unexpected selector ${selector}`);
      return elements.get(selector.slice(1)) ?? null;
    },
    createElement: (tag) => new ElementStub(tag),
    createTextNode: (text) => ({ textContent: text }),
    createDocumentFragment: () => new ElementStub("#fragment"),
  };
  globalThis.window = {
    addEventListener(type, listener) {
      if (type === "message") listeners.push(listener);
    },
    setTimeout: (callback, delay) => setTimeout(callback, delay),
  };
  globalThis.matchMedia = () => ({ matches: false });
  return {
    elements,
    posted,
    emit(data) {
      for (const listener of listeners) listener({ source: parent, data });
    },
    menu() { this.emit({ v: 1, type: "menu" }); },
    deliver(item) { this.emit({ v: 1, type: "item", item: { kind: "text", ...item } }); },
    askDraft(requestId) { this.emit({ v: 1, type: "draft", requestId }); },
    deliverDraft(value) { this.emit({ v: 1, type: "draft", value }); },
    text(id) { return elements.get(id).textContent; },
    element(id) { return elements.get(id); },
    type(value) {
      const editor = elements.get("editor");
      editor.value = value;
      editor.dispatch("input", {});
    },
  };
}

let boots = 0;
async function open() {
  const page = boot();
  boots += 1;
  await import(`${pathToFileURL(PAGE).href}?case=${boots}`);
  assert.deepEqual(page.posted[0], { v: 1, type: "ready" });
  return page;
}

async function until(check, what) {
  const start = Date.now();
  while (!check()) {
    if (Date.now() - start > 20000) throw new Error(`timeout waiting for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

/** Waits for the page's own debounced grammar check (220ms) to have run. */
async function settle() {
  await new Promise((resolve) => setTimeout(resolve, 400));
}

// A menu mount: the start state names the way in, the identity is not repeated
// (the host tab already names the page), and the rail is not drawn at all.
{
  const page = await open();
  page.menu();
  await until(() => document.body.dataset.mode === "menu", "menu mount");
  assert.equal(page.text("idle-title"), "粘贴或输入 SQL");
  assert.ok(page.text("idle-hint").includes("记成一条新记录"));
  assert.equal(page.element("idle").hidden, false);
  assert.equal(page.element("problems").hidden, true);
  assert.equal(page.element("workspace").dataset.rail, "closed");
  assert.equal(page.text("status"), "");
  assert.equal(page.text("doc-title"), "SQL");
  assert.equal(page.element("counts").textContent, "1 行 · 0 字符");
  assert.equal(page.element("editor").focused, true);
}

// The first character takes the invitation away; a clean document leaves the
// rail closed and the status bar reports size, caret and "no problems".
{
  const page = await open();
  page.menu();
  page.type("select 1");
  await settle();
  assert.equal(page.element("idle").hidden, true);
  assert.equal(page.element("counts").textContent, "1 行 · 8 字符");
  assert.equal(page.element("finding").textContent, "没有语法问题");
  assert.equal(page.element("problems").hidden, true);
  assert.equal(page.element("workspace").dataset.rail, "closed");
}

// A syntax error opens the rail with one row; the status bar does not repeat
// the message, and fixing the statement closes the rail again.
{
  const page = await open();
  page.menu();
  page.type("select from where ((;");
  await until(() => page.element("problems").hidden === false, "the findings rail");
  assert.equal(page.element("workspace").dataset.rail, "open");
  assert.equal(page.text("problem-count"), "1");
  assert.equal(page.element("problem-list").children.length, 1);
  assert.equal(page.element("problem-empty").hidden, true);
  assert.equal(page.element("finding").textContent, "");

  page.type("select id from users");
  await until(() => page.element("problems").hidden === true, "the rail to close");
  assert.equal(page.element("workspace").dataset.rail, "closed");
  assert.equal(page.element("finding").textContent, "没有语法问题");
}

// An entry keeps its title in the band, fills the editor and reads clean; an
// empty entry explains itself in the pane instead of the status bar.
{
  const page = await open();
  page.deliver({ title: "users.sql", text: "select id from users" });
  await until(() => page.text("doc-title") === "users.sql", "the item");
  await until(() => page.element("finding").textContent === "没有语法问题", "the check");
  assert.equal(document.title, "users.sql · SQL");
  assert.equal(page.element("idle").hidden, true);
  assert.equal(page.element("problems").hidden, true);

  const blank = await open();
  blank.deliver({ title: "blank.sql", text: "  " });
  await until(() => blank.text("idle-title") === "这条条目是空的", "the empty entry");
  assert.equal(blank.element("idle").hidden, false);
  assert.equal(blank.text("finding"), "");
}

// A statement whose title is only the statement echoed back is named by the
// statement: the band carries the verb and the relation, not a wall of
// truncated SQL. A title the reader gave stays as it is.
{
  const page = await open();
  const sql = "select SQL_BIG_RESULT `date` as `alias_date` from `data_market_deep_player` where `date` >= '20261207' group by `dl_channel_id`";
  page.deliver({ title: sql.slice(0, 60), text: sql });
  await until(() => page.text("doc-title") === "SELECT · data_market_deep_player", "the named statement");
  assert.equal(document.title, "SELECT · data_market_deep_player · SQL");
  const named = await open();
  named.deliver({ title: "留存报表", text: sql });
  await until(() => named.text("doc-title") === "留存报表", "the reader's title");
  assert.equal(document.title, "留存报表 · SQL");
}
// D-1252: an idle page carries nothing, and the answer leaves synchronously
// in the channel's standard result — no await, no runtime call.
{
  const page = await open();
  page.menu();
  page.posted.length = 0;
  page.askDraft(41);
  assert.deepEqual(page.posted, [
    { v: 1, type: "result", requestId: 41, ok: true, value: null },
  ]);
}

// The reader's own state crosses: the SQL text and the dialect they picked.
{
  const page = await open();
  page.menu();
  page.type("select id from users");
  page.element("dialect").value = "postgresql";
  page.posted.length = 0;
  page.askDraft(42);
  assert.deepEqual(page.posted.at(-1), {
    v: 1, type: "result", requestId: 42, ok: true,
    value: { v: 1, text: "select id from users", dialect: "postgresql" },
  });
}

// A well-shaped draft is painted into the new window, and asking again from
// there carries the same state.
{
  const page = await open();
  page.menu();
  page.deliverDraft({ v: 1, text: "select count(*) from t", dialect: "mysql" });
  assert.equal(page.element("editor").value, "select count(*) from t");
  assert.equal(page.element("dialect").value, "mysql");
  assert.equal(page.element("idle").hidden, true);
  assert.ok(page.element("counts").textContent.startsWith("1 行 · "));
  page.posted.length = 0;
  page.askDraft(43);
  assert.deepEqual(page.posted.at(-1).value, {
    v: 1, text: "select count(*) from t", dialect: "mysql",
  });
}

// A malformed draft leaves the page exactly as it was: every field is checked
// before anything is painted.
for (const bad of [
  null, "draft", 42, [],
  { v: 2, text: "select 1", dialect: "ansi" },
  { v: 1, text: 7, dialect: "ansi" },
  { v: 1, text: "select 1", dialect: 7 },
  { v: 1, text: "select 1", dialect: "not-a-dialect" },
  { v: 1, text: "x".repeat(200001), dialect: "ansi" },
]) {
  const page = await open();
  page.menu();
  page.type("select keep");
  page.element("dialect").value = "mysql";
  await settle();
  page.deliverDraft(bad);
  assert.equal(page.element("editor").value, "select keep");
  assert.equal(page.element("dialect").value, "mysql");
  assert.equal(page.element("idle").hidden, true);
}

console.log("sql surface page: ok");
"""


@unittest.skipUnless(NODE and ESBUILD.is_file(), "node and esbuild are required")
class SQLSurfacePageTest(unittest.TestCase):
    def test_page_keeps_one_band_and_opens_the_rail_only_for_findings(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            page = Path(directory) / "page.mjs"
            subprocess.run(
                [str(ESBUILD), str(PACKAGE / "src" / "main.ts"),
                 "--bundle", "--format=esm", "--outfile={}".format(page)],
                check=True, capture_output=True, text=True,
            )
            runner = Path(directory) / "runner.mjs"
            runner.write_text(RUNNER, encoding="utf-8")
            done = subprocess.run(
                [NODE, str(runner), directory],
                capture_output=True, text=True, timeout=120,
            )
            self.assertEqual(done.returncode, 0, done.stderr)
            self.assertIn("sql surface page: ok", done.stdout)

    def test_built_page_carries_the_one_band_layout(self) -> None:
        subprocess.run(
            [NODE, "scripts/build-surfaces.mjs", "--package", "com.mypaste.sql"],
            cwd=ROOT, check=True, capture_output=True, text=True,
        )
        page = PACKAGE / "preview.html"
        size = page.stat().st_size
        self.assertLessEqual(size, HOST_SURFACE_BYTES)
        text = page.read_text(encoding="utf-8")
        self.assertNotIn("<!--bundle-->", text)
        self.assertNotIn("<script src", text)
        self.assertNotIn('class="toolbar"', text)
        self.assertIn('class="doc-options"', text)
        self.assertIn('id="idle"', text)
        self.assertIn('id="problems" aria-label="语法问题" hidden', text)
        # Size, caret and the finding share the footer.
        footer = text.index('<footer class="statusbar">')
        self.assertGreater(text.index('id="counts"'), footer)
        self.assertGreater(text.index('id="position"'), footer)
        self.assertLess(text.index('id="counts"'), text.index("</footer>"))
        # The detach contract (D-1252) is in the shipped bytes: the page reads
        # an ask and a delivery, and answers through the channel's result.
        self.assertIn('"draft"', text)
        self.assertIn('"result"', text)

    def test_manifest_version_is_bumped_for_the_detach_contract(self) -> None:
        self.assertEqual(MANIFEST["version"], "5.4.0")
        self.assertRegex(MANIFEST["version"], r"^\d+\.\d+\.\d+$")


def declared_shortcuts() -> list[tuple[Path, str]]:
    """Every chord a package claims, whichever entry claims it."""
    rows = []
    for path in sorted(ROOT.glob("plugins/*/mypaste.plugin.json")):
        manifest = json.loads(path.read_text(encoding="utf-8"))
        surface = manifest.get("surface") or {}
        if surface.get("shortcut"):
            rows.append((path, surface["shortcut"]))
        for menu in manifest.get("menus") or []:
            if menu.get("shortcut"):
                rows.append((path, menu["shortcut"]))
    return rows


class SQLManifestShortcutTest(unittest.TestCase):
    """The page can be reached with one chord for the current entry (D-1215).

    The package ships menus, so its surface chord is system-wide: the shell
    registers it and the dock opens the page for the card under the eye. The
    field is a default the reader may rebind, so the test pins the declaration,
    not a preference.
    """

    def test_the_surface_shortcut_opens_the_current_item(self) -> None:
        surface = MANIFEST["surface"]
        # The default is named in the package description, so the two move
        # together; the system grammar needs two modifiers.
        self.assertEqual(surface["shortcut"], "Ctrl+Alt+S")
        self.assertRegex(
            surface["shortcut"],
            r"^(?:Cmd|Ctrl|Alt|Shift)\+(?:Cmd|Ctrl|Alt|Shift)\+",
        )
        self.assertIn(surface["shortcut"], MANIFEST["description"])

    def test_no_other_entry_claims_the_chord(self) -> None:
        chord = MANIFEST["surface"]["shortcut"]
        for path, declared in declared_shortcuts():
            if path == PACKAGE / "mypaste.plugin.json":
                continue
            self.assertNotEqual(declared, chord, f"{path} already registers {chord}")
        # A menu's chord is registered together with the surface's, so they
        # must differ inside one package too.
        for menu in MANIFEST.get("menus") or []:
            self.assertNotEqual(menu.get("shortcut"), chord, menu["id"])


if __name__ == "__main__":
    unittest.main()
