"""Contract tests for com.mypaste.hoppscotch.

The manifest, the page and the Go runtime are three descriptions of one
protocol: the page builds a JSON call, the runtime answers it, and the host
carries the lines in between. Nothing at build time compares them, so these
tests pin every place where a rename on one side would leave the other
silently broken — plus the local-only promise the package makes in its name.
"""

from __future__ import annotations

import importlib.util
import json
import re
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.hoppscotch"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
PAGE = (PACKAGE / "panel.html").read_text(encoding="utf-8")
MAIN = (PACKAGE / "src" / "cmd" / "mypaste-hoppscotch" / "main.go").read_text(
    encoding="utf-8")
API_GO = (PACKAGE / "src" / "internal" / "api" / "api.go").read_text(
    encoding="utf-8")
STATE_GO = (PACKAGE / "src" / "internal" / "state" / "state.go").read_text(
    encoding="utf-8")
HOOK_GO = (PACKAGE / "src" / "internal" / "hook" / "client.go").read_text(
    encoding="utf-8")
WS_GO = (PACKAGE / "src" / "internal" / "ws" / "ws.go").read_text(
    encoding="utf-8")
GO_MOD = (PACKAGE / "src" / "go.mod").read_text(encoding="utf-8")

ALL_GO = "\n".join([MAIN, API_GO, STATE_GO, HOOK_GO, WS_GO])


def load_build():
    sys.path.insert(0, str(ROOT / "scripts"))
    spec = importlib.util.spec_from_file_location(
        "build_official", ROOT / "scripts" / "build-official.py")
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def declared_menus() -> list[tuple[Path, dict]]:
    """Every menu any package in this repository declares, with its source."""
    menus = []
    for path in sorted((ROOT / "plugins").glob("*/mypaste.plugin.json")):
        manifest = json.loads(path.read_text(encoding="utf-8"))
        for menu in manifest.get("menus", []):
            menus.append((path, menu))
    return menus


class ManifestTests(unittest.TestCase):
    def test_one_menu_one_internal_command(self) -> None:
        self.assertEqual(MANIFEST["id"], "com.mypaste.hoppscotch")
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        self.assertIn("本地", MANIFEST["name"])
        # The runtime owns the network and the one saved document; nothing
        # else. entity.read is the host's requirement for any menu page that
        # hands text to its runtime (runtime.go refuses pipe input without
        # it), not a capability this package uses: hook.client calls only
        # storage.plugin.
        self.assertEqual(MANIFEST["capabilities"],
                         ["entity.read", "storage.plugin"])
        runtime = MANIFEST["runtime"]
        self.assertEqual(runtime["protocolVersion"], 2)
        self.assertEqual(runtime["mode"], "command")
        self.assertEqual(runtime["entrypoint"], "hoppscotch")

        menus = MANIFEST["menus"]
        self.assertEqual(len(menus), 1)
        self.assertEqual(menus[0]["id"], "hoppscotch.panel")
        self.assertEqual(menus[0]["title"], "Hoppscotch")
        self.assertEqual(menus[0]["entry"], "panel.html")
        self.assertEqual(menus[0]["order"], 55)
        self.assertEqual(menus[0]["icon"], "server")
        self.assertTrue((PACKAGE / menus[0]["entry"]).is_file())

        commands = MANIFEST["commands"]
        self.assertEqual(len(commands), 1)
        command = commands[0]
        self.assertEqual(command["id"], "hoppscotch.call")
        # One send may wait on a slow endpoint; the host only raises the
        # budget for a command that declares it.
        self.assertTrue(command["longRunning"])
        self.assertEqual(command["capabilities"], MANIFEST["capabilities"])
        # An internal command must not become a card action or palette entry.
        self.assertNotIn("placement", command)

    def test_the_menu_shortcut_is_its_own_chord(self) -> None:
        menu = MANIFEST["menus"][0]
        shortcut = menu["shortcut"]
        self.assertRegex(shortcut, r"^(?:Cmd|Ctrl|Alt|Shift)\+(?:Cmd|Ctrl|Alt|Shift)\+")
        others = [(path, other) for path, other in declared_menus()
                  if other.get("id") != menu["id"]]
        for path, other in others:
            self.assertNotEqual(other.get("shortcut"), shortcut,
                                f"{path} already registers {shortcut}")
            self.assertNotEqual(other.get("order"), menu["order"],
                                f"{path} already uses menu order {menu['order']}")

    def test_the_manifest_states_no_server(self) -> None:
        # Local-only is a property of the package, not a line in a README:
        # no endpoint, account or cloud host may be named anywhere in the
        # manifest or the page.
        text = json.dumps(MANIFEST, ensure_ascii=False) + PAGE
        self.assertNotIn("hoppscotch.io", text)
        self.assertNotIn("hoppscotch.com", text)
        self.assertNotIn("cloud", text.lower())
        self.assertNotIn("telemetry", text.lower())

    def test_version_agrees_with_the_runtime(self) -> None:
        version = re.search(r'const Version = "([^"]+)"', MAIN)
        self.assertIsNotNone(version)
        self.assertEqual(version.group(1), MANIFEST["version"])

    def test_the_official_spec_names_the_same_entrypoint(self) -> None:
        build = load_build()
        spec = build.OFFICIAL["com.mypaste.hoppscotch"]
        self.assertEqual(spec["entrypoint"], MANIFEST["runtime"]["entrypoint"])
        self.assertTrue((ROOT / spec["module"]).is_dir())
        self.assertEqual(spec["assets"], {"panel.html": "panel.html"})
        goarch = sorted(target["goarch"] for target in spec["targets"])
        self.assertEqual(goarch, ["amd64", "arm64"])
        for target in spec["targets"]:
            self.assertEqual(target["goos"], "darwin")
        self.assertEqual(spec["package"], "./cmd/mypaste-hoppscotch")


class PageTests(unittest.TestCase):
    def test_the_page_is_one_document_inside_the_host_cap(self) -> None:
        self.assertLess(len(PAGE.encode("utf-8")), 256 * 1024)
        self.assertNotIn("<link", PAGE)
        self.assertNotIn("<script src=", PAGE)
        self.assertNotIn("document.write", PAGE)
        self.assertNotIn("eval(", PAGE)

    def test_page_talks_only_through_the_host_bridge(self) -> None:
        # "WebSocket" may appear as a word in copy and in generated snippets;
        # constructing one would be a second network path, so the page never
        # calls the constructor or the global.
        for forbidden in ("fetch(", "XMLHttpRequest", "new WebSocket(",
                          "window.WebSocket", "localStorage", "sessionStorage",
                          "indexedDB", "navigator.clipboard"):
            self.assertNotIn(forbidden, PAGE, forbidden)
        # Exactly one ready announcement, after every listener exists.
        self.assertEqual(PAGE.count('type: "ready"'), 1)
        self.assertIn('var PLUGIN_ID = "com.mypaste.hoppscotch";', PAGE)
        self.assertIn('var COMMAND_ID = "hoppscotch.call";', PAGE)
        self.assertIn('pluginId: PLUGIN_ID, commandId: COMMAND_ID', PAGE)
        # The page's own Escape closes its layers; leaving the settings
        # window stays the host's decision (D-1107).
        self.assertNotIn('type: "close"', PAGE)

    def test_the_pages_actions_are_the_runtimes_cases(self) -> None:
        asked = set(re.findall(r'action:\s*"([a-z]+)"', PAGE))
        served = set(re.findall(r'case "([a-z]+)":', MAIN))
        self.assertEqual(asked, {"send", "ws", "load", "save"})
        self.assertEqual(asked, served)

    def test_the_two_sides_use_the_same_field_names(self) -> None:
        # Request shape: api.Request's tags are what the page writes.
        for field in ("method", "url", "headers", "body", "timeoutMs"):
            self.assertIn(f'json:"{field}', API_GO)
        self.assertIn("method: current.method", PAGE)
        self.assertIn("url: url,", PAGE)
        self.assertIn("timeoutMs: 30000", PAGE)
        # Header rows are name/value/enabled on both sides.
        self.assertIn('"name"', API_GO)
        self.assertIn("name: name, value:", PAGE)
        # Answer shape: ok, response, state, error are read by name.
        for field in ("OK", "Response", "State", "Error"):
            self.assertIn(field, MAIN)
        for field in ("answer.ok", "answer.response", "answer.state", "answer.error"):
            self.assertIn(field, PAGE)

    def test_page_takes_its_appearance_from_the_host(self) -> None:
        self.assertIn('message.type === "theme"', PAGE)
        self.assertIn('root.style.setProperty("--" + name, tokens[name])', PAGE)
        self.assertIn('root.style.removeProperty("--" + name)', PAGE)
        self.assertIn('setAttribute("data-scheme"', PAGE)
        # It never picks its own scheme: the attribute comes from the host
        # message, and the page has no theme listener of its own.
        self.assertNotIn("prefers-color-scheme", PAGE)

    def test_the_page_uses_the_radius_ladder_and_no_decoration(self) -> None:
        values = [value.strip() for value in
                  re.findall(r"border-radius:\s*([^;]+);", PAGE)]
        self.assertTrue(values)
        allowed = re.compile(r"^(?:50%|var\(--radius-(?:xs|sm|md|lg|pill)\))$")
        for value in values:
            self.assertRegex(value, allowed)
        self.assertNotIn("gradient", PAGE)

    def test_absolute_urls_load_nothing(self) -> None:
        urls = set(re.findall(r"""https?://[^\s"'<>)]+""", PAGE))
        # One example in the URL field's placeholder; nothing is requested.
        self.assertEqual(urls, {"https://api.example.com/users"})

    def test_the_page_keeps_what_it_saves_small(self) -> None:
        self.assertIn("var MAX_BODY = 256 * 1024;", PAGE)
        self.assertIn("var STATE_BUDGET = 256 * 1024;", PAGE)
        # The runtime refuses a document over 512 KiB; the page stays under
        # half so escaping cannot push a save over it.
        budget = int(re.search(r"STATE_BUDGET = (\d+) \* 1024", PAGE).group(1))
        limit = int(re.search(r"MaxBytes\s+= (\d+) << 10", STATE_GO).group(1))
        self.assertLessEqual(budget * 1024, (limit << 10) // 2)
        self.assertIn("state.history.slice(0, 100)", PAGE)

    def test_the_page_composes_auth_headers_in_one_place(self) -> None:
        self.assertIn('"Bearer " + token', PAGE)
        self.assertIn('"Basic " + base64(', PAGE)
        # An explicit Authorization header is replaced by the auth tab, not
        # sent twice. The same test elsewhere in the page only redacts the
        # value for a generated document, so it is not a second composer.
        start = PAGE.index("function composeHeaders(request)")
        end = PAGE.index("function buildOutgoing", start)
        self.assertEqual(
            PAGE[start:end].count('name.toLowerCase() === "authorization"'), 1)

    def test_a_saved_response_stays_attached_and_bounded(self) -> None:
        # Examples live on the saved request beside history, so a reload keeps
        # them and the runtime's one document stays under budget.
        self.assertIn("var EXAMPLE_BODY = 16 * 1024;", PAGE)
        self.assertIn("var MAX_EXAMPLES = 3;", PAGE)
        self.assertIn("request.examples = normalizeExamples(raw.examples);", PAGE)
        self.assertIn("first.request.examples = first.request.examples.filter(", PAGE)
        for node in ("example-pick", "save-example", "example-delete"):
            self.assertIn(f'id="{node}"', PAGE)
        # The example is cut on bytes, never mid-character.
        self.assertIn('new TextDecoder("utf-8", { fatal: false })', PAGE)

    def test_the_tree_reorders_by_drag(self) -> None:
        # Dragging is a view of the model: a collection, a folder and a request
        # each end as one splice on the collection's own lists, never as a
        # second order kept in the DOM.
        for function in ("startTreeDrag(event)", "moveTreeDrag(event)",
                         "treeDropAt(x, y)", "applyTreeDrop(drag, target)",
                         "moveRequest(request, from, to, folderId, anchorId, after)",
                         "moveFolder(folder, from, to, anchorId, after)",
                         "moveCollection(collection, anchorId, after)"):
            self.assertIn(f"function {function}", PAGE)
        # A folder carries its requests when it changes collection.
        self.assertIn("to.requests = to.requests.concat(carried);", PAGE)
        # A drop redraws and saves, and the release's click never reaches the row.
        self.assertIn("renderCollections();\n    scheduleSave();", PAGE)
        self.assertIn(
            'document.addEventListener("click", swallowTreeClick, true);', PAGE)
        # A filtered tree draws a subset, so it does not drag.
        self.assertIn('if (railFilter.trim() !== "") return;', PAGE)
        # The rows say what they are, so a drop needs no lookup by text.
        for kind in ('row.dataset.kind = "collection";',
                     'row.dataset.kind = "folder";',
                     'row.dataset.kind = "request";'):
            self.assertIn(kind, PAGE)
        self.assertIn(".tree-row.is-dragging { opacity: 0.4; }", PAGE)
        self.assertIn(".tree-row.drop-into { background: var(--accent-tint); }", PAGE)
        for edge in ("drop-before", "drop-after"):
            self.assertIn(f".tree-row.{edge}::after", PAGE)
        # The pointer owns the drag; the page never opens a native one.
        self.assertNotIn("draggable=", PAGE)
        self.assertNotIn("dragstart", PAGE)

    def test_one_control_opens_or_folds_the_whole_tree(self) -> None:
        # The control reads the tree's own state: any folded node and it offers
        # 展开, a fully open tree and it offers 收起. A filtered tree is drawn
        # open, so the control waits while the search has text.
        self.assertIn('id="collection-fold"', PAGE)
        for function in ("treeHasCollapsed()", "toggleTreeAll()", "paintTreeAll()"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn('button.textContent = folded ? "展开" : "收起";', PAGE)
        self.assertIn('button.title = folded ? "展开全部集合与文件夹"', PAGE)
        self.assertIn(
            'button.disabled = state.collections.length === 0 || '
            'railFilter.trim() !== "";', PAGE)
        self.assertIn('$("collection-fold").addEventListener("click", toggleTreeAll);', PAGE)
        # A single fold by hand moves the label too, not just a full render.
        for folded in ('collapsed[collection.id] = '
                       'group.classList.contains("is-collapsed");',
                       'collapsed[folder.id] = group.classList.contains("is-collapsed");',
                       'collapsed[id] = group.classList.contains("is-collapsed");'):
            self.assertIn(folded + "\n      paintTreeAll();", PAGE)
        # Expanding forgets every fold, including ids of deleted nodes.
        self.assertIn("collapsed = {};", PAGE)

    def test_the_tree_opens_folded(self) -> None:
        # The rail first answers which collections exist, so a loaded
        # workspace starts with every collection and folder folded, and the
        # reader opens what they are working in.
        self.assertIn("function foldWholeTree()", PAGE)
        self.assertIn("var loaded = normalizeState(answer.state);", PAGE)
        self.assertIn("state = loaded;\n          foldWholeTree();", PAGE)
        self.assertIn("if (treeHasCollapsed()) collapsed = {};\n    else foldWholeTree();", PAGE)
        self.assertIn("collapsed[collection.id] = true;", PAGE)
        self.assertIn("collapsed[folder.id] = true;", PAGE)
        # Content the reader just created is opened for them instead.
        self.assertIn("collapsed[collection.id] = false;\n    if (folderId) collapsed[folderId] = false;", PAGE)

    def test_a_batch_of_rows_moves_to_a_chosen_collection(self) -> None:
        # Requests, folders and whole collections can be picked together and
        # moved in one go: the batch lives in one map, a strip counts it, and
        # a single move rewrites the model the same way a drag does.
        for function in ("pickTreeRow(event)", "togglePick(id)", "extendPicks(id)",
                         "pickedItems()", "movePicked(destination)",
                         "mergeCollection(collection, destination)",
                         "openMoveDialog()", "confirmMove()", "treeCheck(id)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("var picked = {};", PAGE)
        self.assertIn('id="rail-pick"', PAGE)
        self.assertIn('$("rail-pick-count").textContent = "已选 " + count + " 项";', PAGE)
        # Command-click, Shift-click and the row's own check all pick.
        self.assertIn("if (event.metaKey || event.ctrlKey) {", PAGE)
        self.assertIn("if (event.shiftKey && pickAnchor) {", PAGE)
        self.assertIn('$("collections").addEventListener("click", pickTreeRow, true);', PAGE)
        # A batch drags as one and lands in the collection under the pointer.
        self.assertIn("multi: picked[row.dataset.id] && pickedCount() > 1 ?", PAGE)
        self.assertIn("if (drag.multi) return applyMultiDrop(drag, target);", PAGE)
        self.assertIn("function applyMultiDrop(drag, target)", PAGE)
        # A picked collection has nowhere to nest, so it merges into the
        # destination after a confirmation that says the shell goes away.
        self.assertIn('askConfirm("并入集合",', PAGE)
        self.assertIn("会并入目标集合并消失", PAGE)
        # The header keeps pointing at the open request after it travels.
        self.assertIn("function refreshSource()", PAGE)
        self.assertIn("refreshSource();\n    collapsed[destination.id] = false;", PAGE)
        # The destination is named in a dialog, not guessed from a drop.
        self.assertIn('id="dialog-move"', PAGE)
        self.assertIn('"dialog-import", "dialog-move"]', PAGE)
        self.assertIn('$("move-confirm").addEventListener("click", confirmMove);', PAGE)
        # A batch says how many rows it carries, not one row's name.
        self.assertIn("if (treeDrag && treeDrag.multi) return treeDrag.multi.length + \" 项\";", PAGE)

    def test_the_page_writes_a_markdown_document(self) -> None:
        # Documents are generated from the same request shape the send button
        # uses and are never stored; an Authorization value stays out of the
        # text because a document is usually handed to someone else.
        for function in ("openSheet(mode)", "paintDocScopes()", "paintDoc()",
                         "buildDoc(scope)", "collectionDoc(collection, level)",
                         "docRequestBody(request)", "docFence(body)"):
            self.assertIn(f"function {function}", PAGE)
        for node in ("generate-doc", "doc-scope", "sheet-snippet",
                     "sheet-note", "sheet-copy"):
            self.assertIn(f'id="{node}"', PAGE)
        # Three scopes: the request being edited, one collection, everything.
        self.assertIn('{ value: "request", label: "当前请求" }', PAGE)
        self.assertIn('value: "collection:" + collection.id', PAGE)
        self.assertIn('{ value: "workspace", label: "整个工作区" }', PAGE)
        self.assertIn(
            'var value = row.name.toLowerCase() === "authorization" ? "••••" : row.value;',
            PAGE)
        self.assertIn("值不写入文档", PAGE)
        # The document is capped like every other text the page hands out.
        self.assertIn("truncateBytes(doc, 128 * 1024)", PAGE)
        self.assertIn('<section class="sheet" id="sheet" hidden', PAGE)

    def test_the_document_opens_drawn_and_keeps_its_source(self) -> None:
        # A reader gets the document drawn; the Markdown stays one tab away
        # because it is the text 「复制 Markdown」 hands over. Both views are
        # built from the same string, so they cannot drift apart.
        for function in ("paintDocView()", "markdownHtml(source)",
                         "markdownInline(text)", "splitTableRow(row)",
                         "escapeHtml(value)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn('id="sheet-doc"', PAGE)
        self.assertIn('data-docview="preview"', PAGE)
        self.assertIn('data-docview="source"', PAGE)
        self.assertIn('$("sheet-doc").innerHTML = markdownHtml($("sheet-snippet").textContent);',
                      PAGE)
        self.assertIn('copyText($("sheet-snippet").textContent);', PAGE)

    def test_the_markdown_preview_escapes_before_it_adds_a_tag(self) -> None:
        # A request name, a header value or a body reaches the drawn document
        # from the user's own workspace; each is escaped before the renderer
        # adds any markup around it.
        self.assertIn("var escaped = escapeHtml(text).replace(", PAGE)
        self.assertIn('escapeHtml(code.join("\\n"))', PAGE)
        # Only http(s) links become anchors; nothing else is treated as one.
        self.assertIn("\\[([^\\]]+)\\]\\((https?:\\/\\/[^)\\s]+)\\)", PAGE)

    def test_a_long_document_value_wraps_instead_of_widening_the_pane(self) -> None:
        # Cookies, tokens and URLs are long single tokens: inside the drawn
        # document they wrap in their own column and never push the page
        # sideways.
        start = PAGE.index(".doc-preview {")
        block = PAGE[start:PAGE.index("}", start)]
        self.assertIn("overflow: auto;", block)
        self.assertIn("overflow-wrap: break-word;", block)
        self.assertIn("table-layout: fixed;", PAGE)
        pre = PAGE.index(".doc-preview pre {")
        self.assertIn("white-space: pre-wrap;", PAGE[pre:PAGE.index("}", pre)])

    def test_the_response_actions_sit_on_the_tabs_they_act_on(self) -> None:
        # 复制响应 / 保存响应 / 展开 act on the body, so they sit at the end of
        # the tab strip that owns it, not up in the status line where they read
        # as page-level actions far from the text they copy.
        start = PAGE.index('<div class="response-bar">')
        block = PAGE[start:PAGE.index('<div class="response-body">', start)]
        for node in ("copy-response", "save-example", "response-expand"):
            self.assertIn(f'id="{node}"', block)
        head = PAGE[PAGE.index('<header class="response-head">'):start]
        self.assertNotIn('id="copy-response"', head)
        self.assertNotIn('id="response-expand"', head)
        # Below 560px the actions drop to their own row instead of squeezing
        # the tabs out of the strip.
        self.assertIn(".response-bar { flex-wrap: wrap; }", PAGE)

    def test_a_key_value_table_draws_its_own_edges(self) -> None:
        # 参数 / 请求头 / 表单 / 环境变量 are tables: one square hairline frame,
        # a header strip, a rule between rows and a rule between the columns.
        self.assertIn('el("div", "kv-table")', PAGE)
        table = PAGE.index(".kv-table {")
        block = PAGE[table:PAGE.index("}", table)]
        self.assertIn("border: 1px solid var(--line);", block)
        self.assertNotIn("border-radius", block)
        head = PAGE.index(".kv-head {")
        self.assertIn("border-bottom: 1px solid var(--line);",
                      PAGE[head:PAGE.index("}", head)])
        # The header and the rows draw the one column rule in the same place.
        self.assertIn(".kv-head span + span { border-left: 1px solid var(--line); }", PAGE)
        self.assertIn('el("span", "", "键")', PAGE)
        self.assertIn('el("span", "", "值")', PAGE)
        self.assertIn('el("div", "kv-cell")', PAGE)
        self.assertIn(".kv-cell + .kv-cell { border-left: 1px solid var(--line); }", PAGE)
        # The frame does not eat the focus ring: the focused cell draws the
        # accent inside its own edges, so neighbouring cells keep their rule.
        self.assertIn(".kv-row input[type=\"text\"]:focus { background: var(--surface-raised); box-shadow: inset 0 0 0 1.5px var(--accent); }", PAGE)
        tabs = PAGE.index(".tabs {")
        self.assertIn("border-bottom: 1px solid var(--line);",
                      PAGE[tabs:PAGE.index("}", tabs)])
        # The tab pairs inside another header do not own that edge.
        self.assertIn(".sheet-views, .code-tabs { border-bottom: 0; }", PAGE)

    def test_a_table_grows_from_its_blank_row(self) -> None:
        # Bruno's way: the list always ends with a blank row, and the first
        # keystroke turns it into a row and leaves a new blank one behind. No
        # add button, no empty-state row, no second way to add a row.
        self.assertIn('el("div", "kv-row is-draft")', PAGE)
        self.assertIn("function enterToDraft(input)", PAGE)
        self.assertIn("draftKey.focus();", PAGE)
        self.assertIn("list.push({ key: draftState.key, value: draftState.value, enabled: true });", PAGE)
        self.assertIn("function renderKVInto(container, list, options)", PAGE)
        for gone in ('"add-row"', '"kv-empty"', "添加参数", "添加请求头", "env-var-add"):
            self.assertNotIn(gone, PAGE)
        # Enter in a row hands off to the draft, the way a table takes a new line.
        self.assertIn("function enterToDraft(input)", PAGE)
        # The env dialog shares the one renderer instead of drawing its own table.
        self.assertIn("renderKVInto(box, env.vars, {", PAGE)
        self.assertIn("checkable: false,", PAGE)

    def test_a_form_body_is_a_field_table(self) -> None:
        # POST form bodies (表单 / 表单编码) are edited as the same key/value
        # table and composed at send time; the textarea only holds the other
        # body types.
        self.assertIn('var FORM_TYPES = ["multipart/form-data", "application/x-www-form-urlencoded"];', PAGE)
        self.assertIn("function isFormBody(type)", PAGE)
        self.assertIn("function composeBody()", PAGE)
        self.assertIn("function paintBody()", PAGE)
        # The mode strip switches between the table and the textarea.
        for mode in ("application/json", "multipart/form-data",
                     "application/x-www-form-urlencoded", "text/plain", "application/xml"):
            self.assertIn(f'data-body-mode="{mode}"', PAGE)
        self.assertIn('id="body-fields"', PAGE)
        self.assertIn('$("body-fields").hidden = !form;', PAGE)
        self.assertIn('$("body-text").hidden = form;', PAGE)
        self.assertNotIn('id="content-type"', PAGE)
        # urlencoded escapes key and value; multipart writes one text/plain
        # part per field under a fresh boundary and owns the Content-Type.
        self.assertIn('encodeURIComponent(substitute(row.key)) + "=" +', PAGE)
        self.assertIn("var boundary = \"----MyPasteForm\" + uid();", PAGE)
        self.assertIn("'Content-Disposition: form-data; name=\"' +", PAGE)
        self.assertIn('contentType: "multipart/form-data; boundary=" + boundary', PAGE)
        self.assertIn("var composed = composeBody();", PAGE)
        self.assertIn("headers.push({ name: \"Content-Type\", value: composed.contentType, enabled: true });", PAGE)
        # A form body survives saving, snapshotting and the byte counter.
        self.assertEqual(PAGE.count("bodyFields: clone(current.bodyFields),"), 2)
        self.assertIn("request.bodyFields = normalizeRows(raw.bodyFields);", PAGE)
        self.assertIn("var size = byteLength(composeBody().body);", PAGE)

    def test_a_long_response_line_wraps_instead_of_scrolling_sideways(self) -> None:
        # A token, a URL or a base64 run in the body wraps inside the pane; the
        # response never grows a sideways scrollbar.
        text = PAGE.index(".code-text {")
        block = PAGE[text:PAGE.index("}", text)]
        self.assertIn("white-space: pre-wrap;", block)
        self.assertIn("overflow-wrap: anywhere;", block)
        code = PAGE.index(".code {")
        self.assertIn("overflow-x: hidden;", PAGE[code:PAGE.index("}", code)])

    def test_the_rail_search_focus_is_one_hairline(self) -> None:
        # The field already sits on its own surface; a tinted ring around it
        # reads as a filled rounded slab over the tree below, so focus is the
        # hairline turning accent and nothing else.
        start = PAGE.index(".rail-search:focus-within {")
        end = PAGE.index("}", start)
        block = PAGE[start:end]
        self.assertIn("border-color: var(--accent);", block)
        self.assertNotIn("box-shadow", block)
        self.assertIn(
            '.rail-search input[type="text"]:focus { box-shadow: none; }', PAGE)

    def test_import_reads_postman_collections_in_the_page(self) -> None:
        # The file never leaves the page: the picker hands it to File.text(),
        # and the parser maps Postman's shapes onto this plugin's model.
        self.assertIn("function parsePostman(source)", PAGE)
        self.assertIn("function toPostmanRequest(item, folderId, inheritedAuth, notes)", PAGE)
        self.assertIn("file.text().then(function (value)", PAGE)
        self.assertIn("params.push({", PAGE)
        self.assertIn("result.contentType = \"application/x-www-form-urlencoded\";", PAGE)
        self.assertIn("truncateBytes(result.text, MAX_BODY)", PAGE)
        # urlencoded and formdata arrive as a field table; only file rows are
        # dropped, and the form body owns its Content-Type.
        self.assertIn("result.fields = postmanFields(raw.urlencoded);", PAGE)
        self.assertIn("result.fields = postmanFields(raw.formdata.filter(function (row) {", PAGE)
        self.assertIn('note(notes, "form-data 里的文件字段没有导入，本扩展只发送文本字段。");', PAGE)
        self.assertIn("bodyFields: body.fields,", PAGE)
        self.assertIn("headers = headers.filter(function (row) {", PAGE)
        for node in ("collection-import", "dialog-import", "import-file", "import-confirm"):
            self.assertIn(f'id="{node}"', PAGE)

    def test_import_also_reads_a_curl_command(self) -> None:
        # A pasted curl loads the editor; the shell words are read in the page
        # so the command never leaves it.
        for function in ("looksLikeCurl(value)", "shellTokens(value)",
                         "parseCurl(source)", "runCurlImport(source)",
                         "applyCurlImport(parsed)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("if (looksLikeCurl(source)) {", PAGE)
        self.assertIn('accept=".json,.sh,.txt,application/json,text/plain"', PAGE)
        for flag in ('case "-X":', 'case "--header":', 'case "-d":',
                     'case "--data-raw":', 'case "--data-urlencode":',
                     'case "-u":', 'case "-G":', 'case "-I":', 'case "--json":'):
            self.assertIn(flag, PAGE)

    def test_the_whole_workspace_exports_and_restores(self) -> None:
        # 导出 copies one marked document — every collection, example,
        # environment and send — and 导入 reads it back by ID, so a restored
        # workspace never loses what it already had and a second restore adds
        # nothing.
        self.assertIn('id="collection-export"', PAGE)
        self.assertIn('$("collection-export").addEventListener("click", exportWorkspace);', PAGE)
        self.assertIn('var BACKUP_FORMAT = "mypaste.hoppscotch.workspace";', PAGE)
        self.assertIn("var COPY_LIMIT = 1 << 20;", PAGE)
        for function in ("workspaceBackup()", "exportWorkspace()",
                         "backupWorkspaceOf(value)", "restoreWorkspace(raw)",
                         "runBackupRestore(raw)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("format: BACKUP_FORMAT,", PAGE)
        self.assertIn("exportedAt: new Date().toISOString(),", PAGE)
        self.assertIn("workspace: body", PAGE)
        # A copy of the stored document restores too, and nothing that a
        # Postman collection would carry is mistaken for one.
        self.assertIn('!(\"info\" in value) && !(\"item\" in value)', PAGE)
        # The merge keys on IDs and keeps the page's own caps.
        self.assertIn("return current.id === collection.id;", PAGE)
        self.assertIn("return current.id === environment.id;", PAGE)
        self.assertIn("state.history.sort(", PAGE)
        self.assertIn("state.history.slice(0, 100)", PAGE)
        self.assertIn("state.collections.length >= 200", PAGE)
        self.assertIn("state.environments.length >= 50", PAGE)
        self.assertIn("trimForStorage();\n    renderEnvironmentSelect();", PAGE)
        self.assertIn("var backup = backupWorkspaceOf(candidate);", PAGE)
        self.assertIn("工作区备份", PAGE)

    def test_a_slow_load_never_drops_a_local_change(self) -> None:
        # The workspace comes from a separate runtime process, so the answer
        # can arrive after the reader has already made something. Nothing is
        # written before that answer — it would store the blank page over the
        # workspace — and what did get made is merged, not replaced.
        self.assertIn("var loadPending = true;", PAGE)
        self.assertIn("var stateTouched = false;", PAGE)
        self.assertIn("if (loadPending) return;", PAGE)
        self.assertIn("if (loadPending) { stateTouched = true; return; }", PAGE)
        self.assertIn("function mergeWorkspaceState(incoming)", PAGE)
        self.assertIn("mergeWorkspaceState(loaded);", PAGE)
        self.assertIn("if (stateTouched) scheduleSave();", PAGE)
        # The arriving collections stay folded, like the rest of a workspace.
        self.assertIn("collapsed[collection.id] = true;", PAGE)

    def test_the_document_close_never_sits_inside_the_script(self) -> None:
        # The host mounts a menu page by inserting its own sheet and lane
        # script before the first "</body>" of the source. A raw close inside
        # the page's script would take that insertion — and the host script's
        # own "</script>" — into the middle of the script, ending it early:
        # the rest of the page then renders as text and every binding after
        # that point never runs. The preview builder's closing tags are
        # escaped for that reason, so the one raw "</body>" is the document's.
        self.assertEqual(PAGE.count("</body>"), 1)
        self.assertGreater(PAGE.rfind("</body>"), PAGE.rfind("</script>"))
        self.assertIn('+ "<\\/body><\\/html>"', PAGE)
        self.assertNotIn("</body></html>", PAGE)

    def test_the_page_generates_the_request_as_code(self) -> None:
        # Postman's code action: the shape the send button would use, written
        # for five languages. Generation never runs anything.
        self.assertIn("function generateSnippet(shape, language)", PAGE)
        self.assertIn("function openSheet(mode)", PAGE)
        self.assertIn(
            'current.method === "WS" ? buildSession() : buildOutgoing()', PAGE)
        for language in ("curl", "python", "go", "node", "php"):
            self.assertIn(f'data-clang="{language}"', PAGE)
            self.assertIn(f'case "{language}":', PAGE)
        for builder in ("codeCurl", "codePython", "codeGo", "codeNode",
                        "codePhp", "codeCurlSession", "codePythonSession",
                        "codeGoSession", "codeNodeSession", "codePhpSession"):
            self.assertIn(f"function {builder}(", PAGE)
        self.assertIn('id="generate-code"', PAGE)
        self.assertIn('"dialog-import", "dialog-move"]', PAGE)
        # A session's snippets say what the one-shot session does.
        self.assertIn("等收集窗口结束后关闭", PAGE)

    def test_code_and_documents_open_on_the_page(self) -> None:
        # The sheet takes the workspace rather than covering it: one page, one
        # focus, and 返回 or Escape gives the editor back.
        self.assertNotIn('id="dialog-code"', PAGE)
        self.assertNotIn('id="dialog-doc"', PAGE)
        self.assertIn(".workspace.is-sheet > :not(.sheet) { display: none; }", PAGE)
        for function in ("openSheet(mode)", "paintSheet()", "closeSheet()",
                         "setWorkspaceView(view)", "paintCode()"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn('data-sheet="code"', PAGE)
        self.assertIn('data-sheet="doc"', PAGE)
        self.assertIn('$("sheet").hidden = view !== "sheet";', PAGE)
        self.assertIn('$("sheet-back").addEventListener("click", closeSheet);', PAGE)
        self.assertIn('$("sheet-copy").textContent = isDoc ? "复制 Markdown" : "复制代码";', PAGE)
        self.assertIn('classList.contains("is-sheet")', PAGE)

    def test_a_response_can_be_previewed(self) -> None:
        # A page renders in a sandbox with no scripts and no network; an image
        # comes from the runtime's base64; JSON becomes a bounded tree.
        self.assertIn('data-rtab="preview"', PAGE)
        self.assertIn('id="response-preview"', PAGE)
        self.assertIn('$("response-preview").hidden = name !== "preview";', PAGE)
        for function in ("renderPreview(resp)", "previewDocument(body)",
                         "jsonPreview(value)", "parseJsonBody(body)",
                         "isJsonType(type)", "jsonLeaf(key, value)"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("function appendJson(box, value, key, depth, rows)", PAGE)
        self.assertIn('frame.setAttribute("sandbox", "");', PAGE)
        self.assertIn("Content-Security-Policy", PAGE)
        self.assertIn("img-src data:", PAGE)
        self.assertIn('image.src = "data:" + resp.contentType + ";base64," + resp.bodyBase64;', PAGE)
        self.assertIn("var JSON_ROW_CAP = 600;", PAGE)
        # The bytes for an image preview are the runtime's, read under a budget
        # that still fits the host's one-megabyte answer line.
        self.assertIn('json:"bodyBase64,omitempty"', API_GO)
        self.assertIn("MaxPreviewBytes = 384 << 10", API_GO)
        self.assertIn("preview = base64.StdEncoding.EncodeToString(data)", API_GO)

    def test_a_failed_request_says_what_happened(self) -> None:
        # A failure is a report: code, sentence, the request it was about and
        # what to check. It copies as text for an issue.
        self.assertIn('id="response-failure"', PAGE)
        for node in ("failure-code", "failure-title", "failure-message",
                     "failure-rows", "failure-hint", "failure-copy"):
            self.assertIn(f'id="{node}"', PAGE)
        for code in ("network", "timeout", "request", "storage", "runtime"):
            self.assertIn(f"{code}: {{", PAGE)
        for function in ("paintFailure(failure)", "addFailureRow(list, label, value)",
                         "environmentName(id)", "failureReport()"):
            self.assertIn(f"function {function}", PAGE)
        self.assertIn("lastAttempt = {", PAGE)
        self.assertIn('addFailureRow(row, "地址"', PAGE)
        self.assertIn('$("failure-copy").addEventListener("click"', PAGE)
        # The old one-sentence failure path is gone.
        self.assertNotIn('$("response-note").textContent = (failure && failure.message)', PAGE)

    def test_the_page_fits_a_narrow_window(self) -> None:
        # Below 760px the rail is a drawer over the pane; the bars wrap and
        # tabs scroll instead of pushing the page sideways.
        self.assertIn("@media (max-width: 760px)", PAGE)
        self.assertIn(".app.is-drawer .rail { transform: none; }", PAGE)
        self.assertIn('id="rail-toggle"', PAGE)
        self.assertIn('id="rail-scrim"', PAGE)
        self.assertIn('$("rail-toggle").addEventListener("click"', PAGE)
        self.assertIn("window.innerWidth > 760", PAGE)
        self.assertIn(".request-bar { flex-wrap: wrap;", PAGE)
        self.assertIn(".tabs { overflow-x: auto; }", PAGE)
        # The response takes the whole workspace on request, from the same
        # one-column arrangement the sheet uses.
        self.assertIn('id="response-expand"', PAGE)
        self.assertIn(".workspace.is-response > :not(.response) { display: none; }", PAGE)
        self.assertIn('workspace.classList.toggle("is-response", view === "response");', PAGE)

    def test_a_websocket_request_is_one_session(self) -> None:
        self.assertIn('"OPTIONS", "WS"]', PAGE)
        self.assertIn("var HOLD_CHOICES = [1000, 3000, 10000];", PAGE)
        for node in ("messages-text", "ws-hold", "response-frames"):
            self.assertIn(f'id="{node}"', PAGE)
        self.assertIn("sendSession();", PAGE)
        self.assertIn('action: "ws", session', PAGE)
        self.assertIn('json:"session,omitempty"', MAIN)
        for field in ("messages", "holdMs"):
            self.assertIn(f'json:"{field}', WS_GO)

    def test_a_dialog_lifts_off_the_page_without_a_scrim(self) -> None:
        # The overlay is a transparent hit target; the dialog separates itself
        # with a raised surface and a shadow, so the workbench stays readable
        # behind it. No hairline frames it: the page keeps its edges quiet.
        block = re.search(r"\.overlay \{(.*?)\}", PAGE, re.S)
        self.assertIsNotNone(block)
        self.assertNotIn("background", block.group(1))
        dialog = re.search(r"\n  \.dialog \{(.*?)\}", PAGE, re.S)
        self.assertIsNotNone(dialog)
        self.assertNotIn("border:", dialog.group(1))
        self.assertIn("box-shadow", dialog.group(1))
        self.assertIn("background: var(--surface-raised);", dialog.group(1))
        # A question stacked on a dialog has to read higher than it.
        self.assertIn("#side-overlay .dialog", PAGE)

    def test_one_control_height_and_two_button_kinds(self) -> None:
        # Every text field and framed button shares --control-h; the quiet
        # button is the only other kind, so a toolbar cannot invent a size.
        self.assertIn("--control-h: 30px;", PAGE)
        self.assertNotIn("height: 36px;", PAGE)
        # No second height survives for the rail header either: the section's
        # text actions are the same 30px row as the buttons below them.
        self.assertNotIn("height: 22px;", PAGE)
        self.assertNotIn("ghost small", PAGE)
        self.assertNotIn("link-button", PAGE)
        self.assertIn("height: var(--control-h);", PAGE)
        # Per-collection counts are gone; the section keeps its own total.
        self.assertNotIn("tree-count", PAGE)
        self.assertIn('id="collection-total"', PAGE)


class RuntimeTests(unittest.TestCase):
    def test_go_module_and_floor(self) -> None:
        self.assertIn("module github.com/", GO_MOD)
        self.assertIn("go 1.27.1", GO_MOD)

    def test_the_runtime_enforces_the_command_and_storage_key(self) -> None:
        self.assertIn('commandCall = "hoppscotch.call"', MAIN)
        self.assertIn('storageKey  = "workspace.json"', MAIN)
        self.assertIn("requested.CommandID != commandCall", MAIN)
        self.assertIn('requested.Method != "invoke"', MAIN)

    def test_the_runtime_calls_only_private_storage(self) -> None:
        services = set(re.findall(r'c\.Call\(ctx, "([a-z.]+)"', HOOK_GO))
        self.assertEqual(services, {"storage.plugin"})

    def test_the_runtime_bounds_the_network(self) -> None:
        # Only the two URL schemes exist; a file or ssh URL is refused
        # before any dial happens.
        self.assertIn('!= "http"', API_GO)
        self.assertIn('!= "https"', API_GO)
        for limit in ("MaxResponseBytes", "MaxRequestBytes", "MaxHeaders",
                      "MaxHeaderBytes", "MaxURLBytes", "MaxResponseHeaderBytes",
                      "DefaultTimeout", "MaxTimeout", "maxRedirects"):
            self.assertIn(limit, API_GO)
        self.assertIn("CheckRedirect", API_GO)
        # A body that is actually machine bytes — NUL, invalid UTF-8 or a
        # control-heavy text — is reported, never sent to the page.
        self.assertIn("func isBinary", API_GO)
        self.assertIn("utf8.Valid", API_GO)

    def test_the_runtime_bounds_a_websocket_session(self) -> None:
        # One session is bounded on every axis that grows: messages sent,
        # frames kept, text per frame and the whole transcript.
        for limit in ("MaxMessages", "MaxMessageBytes", "MaxSendBytes",
                      "MaxFrameBytes", "MaxFrames", "MaxFrameText",
                      "MaxTranscriptBytes", "MaxHeaders", "MaxHeaderBytes",
                      "MaxURLBytes", "DefaultHoldMs", "MinHoldMs", "MaxHoldMs",
                      "DefaultTimeout", "MaxTimeout"):
            self.assertIn(limit, WS_GO)
        # Only ws and wss are dialled; the scheme gate runs before a socket.
        self.assertIn('target.Scheme != "ws"', WS_GO)
        self.assertIn('target.Scheme != "wss"', WS_GO)
        # The client masks what it sends and refuses a masked server frame
        # (RFC 6455 §5.1), and answers ping/close instead of dropping them.
        self.assertIn("func readFrame(", WS_GO)
        self.assertIn("func writeFrame(", WS_GO)
        self.assertIn("Sec-WebSocket-Key", WS_GO)
        # A session reaches the page through the ws package's own type.
        self.assertIn("*ws.Request", MAIN)
        self.assertIn("*ws.Session", MAIN)

    def test_the_runtime_writes_no_log(self) -> None:
        # No URL, header or body may reach a log; the only writes are the
        # protocol lines the host reads.
        self.assertNotIn('"log"', ALL_GO)
        self.assertNotIn("fmt.Print", ALL_GO)
        self.assertNotIn("log.Print", ALL_GO)
        self.assertIn("os.Stdout", MAIN)

    def test_state_validation_bounds_the_document(self) -> None:
        self.assertIn("MaxBytes", STATE_GO)
        self.assertIn("MaxItems", STATE_GO)
        self.assertIn("func Validate(", STATE_GO)
        # The three lists are the whole document shape.
        for key in ('"collections"', '"history"', '"environments"'):
            self.assertIn(key, STATE_GO)


class PackageTests(unittest.TestCase):
    def test_the_archive_carries_the_binaries_and_the_page(self) -> None:
        build = load_build()
        spec = build.OFFICIAL["com.mypaste.hoppscotch"]
        with tempfile.TemporaryDirectory() as raw:
            staging = Path(raw)
            manifest = build.stage_package(
                "com.mypaste.hoppscotch", spec, staging)
            self.assertEqual(manifest["version"], MANIFEST["version"])
            names = sorted(
                str(path.relative_to(staging))
                for path in staging.rglob("*") if path.is_file())
        expected = ["bin/darwin/amd64/" + spec["entrypoint"],
                    "bin/darwin/arm64/" + spec["entrypoint"],
                    "mypaste.plugin.json",
                    "panel.html"]
        self.assertEqual(names, expected)
        self.assertFalse(any(name.endswith(".go") for name in names))


if __name__ == "__main__":
    unittest.main()
