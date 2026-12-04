"""A surface page must contain every element its script looks up.

The defect this guards against shipped twice (0.20.2): `src/main.ts` ran
`one("[data-action=close]")` at module top level while the markup only had
`id="doc-close"`. The lookup threw before `onItem(render)` was registered, so
the document stayed on its static placeholder with no visible error: the bridge
had already said `ready`, the host had already sent the item, and nothing
listened. A missing element is a startup failure, not a missing feature, so the
build output is checked rather than trusted.

Only the selector forms the documents actually use are understood: `#id`,
`[attr]`, `[attr=value]`, a `.class` and a bare tag name. A class selector may
name a row the script paints itself, so its test is whether the document either
carries the class in markup or assigns it (`className = "…"`); anything else
fails the test instead of being skipped, so a new shape has to be taught here
deliberately.
"""

from __future__ import annotations

from html.parser import HTMLParser
import json
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parent.parent
PLUGINS = ROOT / "plugins"

# `one("#x")` is the packages' helper; `querySelector` calls use the same
# literal forms. `querySelector<T>(selector)` with a variable is not a literal
# and is not what this test is about.
ONE_CALL = re.compile(r"""\bone(?:<[^>]*>)?\(\s*"([^"]+)"\s*\)""")
QUERY_CALL = re.compile(r"""\bquerySelector(?!All)(?:<[^>]*>)?\(\s*"([^"]+)"\s*[,)]""")
QUERY_ALL_CALL = re.compile(r"""\bquerySelectorAll(?:<[^>]*>)?\(\s*"([^"]+)"\s*[,)]""")

ID_SELECTOR = re.compile(r"^#([A-Za-z_][\w-]*)$")
ATTR_SELECTOR = re.compile(
    r"""^\[\s*([A-Za-z_:][\w:.-]*)\s*(?:=\s*(?:"([^"]*)"|'([^']*)'|([^\]\s]+))\s*)?\]$"""
)
CLASS_SELECTOR = re.compile(r"^\.([A-Za-z_][\w-]*)$")
TAG_SELECTOR = re.compile(r"^[A-Za-z][A-Za-z0-9-]*$")


class Element:
    def __init__(self, tag: str, attrs: dict[str, str | None]) -> None:
        self.tag = tag
        self.attrs = attrs


class ElementCollector(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.elements: list[Element] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        self.elements.append(Element(tag, dict(attrs)))

    handle_startendtag = handle_starttag


def selectors_in(script: str) -> list[str]:
    found = ONE_CALL.findall(script)
    found += QUERY_CALL.findall(script)
    found += QUERY_ALL_CALL.findall(script)
    # Keep the document's own reading order; one repeated lookup is one fact.
    return list(dict.fromkeys(found))


def elements_in(document: str) -> list[Element]:
    collector = ElementCollector()
    collector.feed(document)
    collector.close()
    return collector.elements


def matches(selector: str, elements: list[Element], document: str = "") -> bool:
    by_id = ID_SELECTOR.match(selector)
    if by_id:
        return any(element.attrs.get("id") == by_id.group(1) for element in elements)
    by_attr = ATTR_SELECTOR.match(selector)
    if by_attr:
        name = by_attr.group(1).lower()
        value = next(
            (part for part in by_attr.groups()[1:] if part is not None), None)
        if value is None:
            return any(name in element.attrs for element in elements)
        return any(element.attrs.get(name) == value for element in elements)
    by_class = CLASS_SELECTOR.match(selector)
    if by_class:
        name = by_class.group(1)
        if any(name in (element.attrs.get("class") or "").split()
               for element in elements):
            return True
        # Rows the script builds carry their class only in the code that
        # creates them; the document is still the one that paints them.
        return re.search(
            rf'className\s*=\s*"[^"]*\b{re.escape(name)}\b', document) is not None
    if TAG_SELECTOR.match(selector):
        return any(element.tag == selector.lower() for element in elements)
    raise ValueError(
        f"selector {selector!r} is not one of #id, .class, [attr], "
        "[attr=value] or a tag name")


class SurfaceDocumentTests(unittest.TestCase):
    def test_code_edit_has_no_command_button_row(self) -> None:
        # D-1069 follow-up: composition lives in two labelled dropdowns (语言
        # and 格式化) behind their own toggles, not a footer of capability
        # buttons and not an icon 功能区 panel. A footer of capability buttons
        # was the old shape and must not return; the ambiguous 操作 menu and the
        # 高亮 picker are gone too.
        package = PLUGINS / "com.mypaste.code-edit"
        for document in (package / "src" / "preview.html", package / "preview.html"):
            text = document.read_text(encoding="utf-8")
            self.assertNotIn("doc-commands", text, document)
            self.assertNotIn('id="doc-actions"', text, document)
            self.assertNotIn('id="doc-highlight"', text, document)
            self.assertNotIn('id="doc-format"', text, document)
            self.assertIn('id="doc-language-toggle"', text, document)
            self.assertIn('id="doc-language-menu"', text, document)
            self.assertIn('id="doc-format-toggle"', text, document)
            self.assertIn('id="doc-format-menu"', text, document)
            self.assertEqual(
                len(re.findall(r'<button[^>]*data-action="', text)), 2, document)

    def surface_packages(self) -> list[Path]:
        return sorted(
            path for path in PLUGINS.iterdir()
            if (path / "src" / "main.ts").is_file()
            and (path / "src" / "preview.html").is_file()
        )

    def test_every_selector_a_surface_queries_exists_in_its_document(self) -> None:
        packages = self.surface_packages()
        # Six documents ship today; fewer means discovery broke, not that the
        # rule stopped applying.
        self.assertGreaterEqual(len(packages), 6)
        for package in packages:
            with self.subTest(package=package.name):
                script = (package / "src" / "main.ts").read_text(encoding="utf-8")
                selectors = selectors_in(script)
                self.assertTrue(selectors, f"{package.name} 没有可检查的选择器")
                built = package / "preview.html"
                self.assertTrue(
                    built.is_file(),
                    f"{package.name} 缺少构建产物 preview.html，请先运行 "
                    "node scripts/build-surfaces.mjs --all",
                )
                document = built.read_text(encoding="utf-8")
                self.assertNotIn(
                    "<!--bundle-->", document,
                    f"{package.name} 的 preview.html 是未注入脚本的模板")
                # The placeholder is replaced with the bundle itself, not with a
                # script element: the template owns the `<script>` tags around
                # it. A template that forgot them ships the JavaScript as body
                # text and the page never runs.
                self.assertIn(
                    "<script", document,
                    f"{package.name} 的 preview.html 没有脚本元素，"
                    "模板里的 <!--bundle--> 需要包在 <script> 里")
                elements = elements_in(document)
                missing = [
                    selector for selector in selectors
                    if not matches(selector, elements, document)
                ]
                self.assertEqual(
                    missing, [],
                    f"{package.name} 的 preview.html 缺少脚本查询的元素："
                    + "、".join(missing),
                )

    def test_page_chrome_surfaces_draw_their_own_close(self) -> None:
        # The three editing surfaces own their whole card (D-1097): the
        # manifest declares `chrome: "page"`, the host hides its header and
        # footer, and each page carries the one close control in its tab strip,
        # wired to the bridge's close request.
        for plugin_id in (
            "com.mypaste.diff-view",
            "com.mypaste.code-edit",
            "com.mypaste.json",
        ):
            with self.subTest(package=plugin_id):
                package = PLUGINS / plugin_id
                manifest = json.loads(
                    (package / "mypaste.plugin.json").read_text(encoding="utf-8"))
                self.assertEqual(manifest["surface"].get("chrome"), "page")
                elements = elements_in(
                    (package / "preview.html").read_text(encoding="utf-8"))
                self.assertTrue(
                    matches("#doc-close", elements),
                    f"{plugin_id} 的页面没有画自己的关闭按钮",
                )
                self.assertFalse(
                    matches("[data-action=close]", elements),
                    f"{plugin_id} 画了第二个关闭按钮；关闭由页面负责",
                )
                script = (package / "src" / "main.ts").read_text(encoding="utf-8")
                self.assertIn(
                    "#doc-close", selectors_in(script),
                    f"{plugin_id} 的脚本没有接上自己的关闭按钮",
                )
                self.assertIn("bridge.close()", script)

    def test_bridges_mirror_host_tokens_as_mp_variables(self) -> None:
        # The full-surface documents consume the host's resolved tokens; only
        # the export card keeps a palette of its own.
        for plugin_id in (
            "com.mypaste.diff-view",
            "com.mypaste.code-edit",
            "com.mypaste.image-edit",
        ):
            bridge = PLUGINS / plugin_id / "src" / "bridge.ts"
            with self.subTest(package=plugin_id):
                self.assertTrue(bridge.is_file(), plugin_id)
                script = bridge.read_text(encoding="utf-8")
                self.assertIn('setProperty(`--mp-${name}`', script)
                self.assertIn("data.tokens", script)
                self.assertIn('typeof value === "string"', script)

    def test_image_edit_paints_by_the_host_theme(self) -> None:
        # The editor draws a whole surface inside the host card, so it follows
        # the appearance chosen in MyPaste: the scheme arrives on `data-scheme`
        # and every colour prefers the host's `--mp-*` value. Its own warm
        # palette is the fallback for an older host, not a second theme, so no
        # `prefers-color-scheme` rule may repaint it.
        page = (PLUGINS / "com.mypaste.image-edit" / "src" / "preview.html").read_text(
            encoding="utf-8")
        self.assertIn(':root[data-scheme="dark"]', page)
        self.assertNotIn("@media (prefers-color-scheme", page)
        for token in ("surface-solid", "surface-raised", "ink", "ink-soft",
                      "line", "accent", "accent-ink", "code-surface"):
            with self.subTest(token=token):
                self.assertIn(f"var(--mp-{token},", page)
        # Corners come from the one ladder (host D-1099); a literal pixel
        # radius is not one of its values.
        radii = re.findall(r"border-radius:\s*([^;}]+)", page)
        allowed = {
            "50%", "var(--radius-xs)", "var(--radius-sm)",
            "var(--radius-md)", "var(--radius-lg)", "var(--radius-pill)",
        }
        self.assertTrue(all(value.strip() in allowed for value in radii), radii)
        for token in ("--radius-xs: 4px", "--radius-sm: 6px",
                      "--radius-md: 10px", "--radius-lg: 14px",
                      "--radius-pill: 999px"):
            self.assertIn(token, page)


if __name__ == "__main__":
    unittest.main()
