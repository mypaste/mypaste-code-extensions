"""Contract tests for com.mypaste.hosts.

The page, the manifest and the Go runtime are three descriptions of the same
protocol, and nothing at build time compares them. These tests pin the places
where they have to agree, so a rename on one side cannot leave the other
silently broken.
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
PACKAGE = ROOT / "plugins" / "com.mypaste.hosts"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
PAGE = (PACKAGE / "panel.html").read_text(encoding="utf-8")
MAIN = (PACKAGE / "src" / "cmd" / "mypaste-hosts" / "main.go").read_text(
    encoding="utf-8")
ENTRY_GO = (PACKAGE / "src" / "internal" / "hostsfile" / "hostsfile.go").read_text(
    encoding="utf-8")
MANAGER_GO = (PACKAGE / "src" / "internal" / "manager" / "manager.go").read_text(
    encoding="utf-8")


def load_build():
    sys.path.insert(0, str(ROOT / "scripts"))
    spec = importlib.util.spec_from_file_location(
        "build_official", ROOT / "scripts" / "build-official.py")
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module


def json_tags(source: str, struct: str) -> dict[str, str]:
    """Map Go field name -> json name for one struct body."""
    body = re.search(r"type " + struct + r" struct \{(.*?)\n\}", source, re.S)
    assert body, struct
    tags = {}
    for line in body.group(1).splitlines():
        match = re.match(r"\s*(\w+)\s+[^`]+`json:\"([^\",]+)", line)
        if match:
            tags[match.group(1)] = match.group(2)
    return tags


class ManifestTests(unittest.TestCase):
    def test_one_menu_one_command_and_its_capabilities(self) -> None:
        self.assertEqual(MANIFEST["id"], "com.mypaste.hosts")
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        # `storage.plugin` is the only host service the runtime ever calls.
        # `entity.read` is declared because the menu page hands its request to
        # the command as pipe text, and the host refuses pipe input without it
        # (PLUGINS.md §5.2); no entity service is ever used.
        self.assertEqual(
            MANIFEST["capabilities"], ["entity.read", "storage.plugin"])
        menus = MANIFEST["menus"]
        self.assertEqual(len(menus), 1)
        self.assertEqual(menus[0]["entry"], "panel.html")
        self.assertEqual(menus[0]["order"], 53)
        # The system-wide chord the host registers for this menu (D-1147 in the
        # app repository): it opens the settings window on the Hosts page.
        self.assertEqual(menus[0]["shortcut"], "Ctrl+Alt+H")
        self.assertTrue((PACKAGE / menus[0]["entry"]).is_file())
        commands = MANIFEST["commands"]
        self.assertEqual(len(commands), 1)
        command = commands[0]
        self.assertEqual(command["id"], "hosts.request")
        # An internal command: the menu page invokes it, nothing puts it in
        # the palette, a card or a trigger.
        self.assertNotIn("placement", command)
        self.assertEqual(command["output"], ["text"])
        # A write waits on a person reading an administrator prompt, which is
        # far longer than the default invoke budget.
        self.assertIs(command["longRunning"], True)
        self.assertEqual(command["capabilities"], MANIFEST["capabilities"])

    def test_the_manifest_and_the_runtime_agree_on_the_version(self) -> None:
        version = re.search(r'const Version = "([^"]+)"', MAIN)
        self.assertIsNotNone(version)
        self.assertEqual(version.group(1), MANIFEST["version"])


class PageTests(unittest.TestCase):
    def test_the_page_speaks_the_menu_protocol_only(self) -> None:
        self.assertIn('type: "ready"', PAGE)
        self.assertIn('"com.mypaste.hosts"', PAGE)
        self.assertIn(MANIFEST["commands"][0]["id"], PAGE)
        # The menu frame is sandboxed with allow-scripts alone: a dialog, a
        # storage write or a request of its own would throw or, worse, work.
        for forbidden in ("window.confirm", "window.alert", "window.prompt",
                          "localStorage", "sessionStorage", "XMLHttpRequest",
                          "fetch("):
            self.assertNotIn(forbidden, PAGE)
        self.assertNotIn("<script src=", PAGE)
        self.assertNotIn("<link", PAGE)
        # The only absolute URLs are SVG and HTML namespaces, which load
        # nothing.
        urls = set(re.findall(r"https?://[^\s\"')]+", PAGE))
        self.assertLessEqual(urls, {
            "http://www.w3.org/2000/svg",
        }, urls)

    def test_the_page_follows_the_theme_the_host_sends(self) -> None:
        self.assertIn('data-scheme="light"', PAGE)
        self.assertIn('message.scheme === "dark"', PAGE)
        # The host's values land under their own names (D-1043): the page keeps
        # every token as `--mp-<name>` and prefers it over its own palette, so
        # the host's base stylesheet and the page read the same record.
        self.assertIn('root.style.setProperty("--mp-" + name', PAGE)
        self.assertIn("var(--mp-surface-solid,", PAGE)
        self.assertIn("var(--surface-solid)", PAGE)

    def test_the_status_line_sits_on_the_page_ground(self) -> None:
        # The working sheet is the page's one raised surface, so a full-bleed
        # band under it would read as a second card. The statusbar is a quiet
        # footer on the paper instead: no fill, no rule, just the counts.
        blocks = re.findall(r"\n  \.statusbar \{(.*?)\n  \}", PAGE, re.S)
        status = next((block for block in blocks if "min-height: 28px" in block), None)
        self.assertIsNotNone(status)
        self.assertIn("background: transparent;", status)
        self.assertNotIn("border-top", status)

    def test_the_toolbar_tools_stay_flat(self) -> None:
        # The band reads like the JSON editor's: a tool draws no box of its
        # own until the pointer or the focus arrives, the accent action is the
        # row's only filled control, and the two controls need no divider.
        tools = re.search(r"\n  \.doc-tool,\n  \.doc-primary \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(tools)
        self.assertIn("border: 1px solid transparent;", tools.group(1))
        self.assertIn("background: transparent;", tools.group(1))
        self.assertNotIn("doc-sep", PAGE)
        pane_tool = re.search(r"\n  \.pane-tool \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(pane_tool)
        self.assertIn("border: 1px solid transparent;", pane_tool.group(1))
        self.assertIn("background: transparent;", pane_tool.group(1))
        # The filter is a quiet well, not a third boxed edge in the pane head.
        search = re.search(r"\n  \.search \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(search)
        self.assertIn("border: 1px solid transparent;", search.group(1))
        self.assertIn(
            "background: color-mix(in oklab, var(--ink) 5%, transparent);",
            search.group(1))

    def test_corners_come_from_the_radius_scale(self) -> None:
        values = set(re.findall(r"border-radius:\s*([^;]+);", PAGE))
        self.assertTrue(values)
        for value in values:
            self.assertRegex(
                value.strip(), r"^(50%|var\(--radius-(xs|sm|md|lg|xl|pill)\))$",
                "hard-coded corner: " + value)
        self.assertNotIn("gradient", PAGE)

    def test_the_page_asks_for_exactly_the_actions_the_runtime_serves(self) -> None:
        asked = set(re.findall(r'action:\s*"([a-z]+)"', PAGE))
        served = set(re.findall(r'case "([a-z]+)":', MAIN))
        self.assertEqual(asked, served)

    def test_the_sidebar_lists_groups_and_manages_them(self) -> None:
        # The rail is part of the page's contract with itself: these ids are
        # what the group rows and the inline editor are wired to.
        for element in ("groups", "group-add", "group-editor", "group-name",
                        "group-error", "group-cancel", "group-save",
                        "group-total"):
            self.assertIn('id="' + element + '"', PAGE)
        self.assertIn('class="rail"', PAGE)
        self.assertIn('class="shell"', PAGE)
        # A row's count and its actions share one fixed slot, so revealing an
        # action never moves the group name; the two fixed views sit above a
        # hairline before the file's own headings.
        self.assertIn('slot.className = "group-slot"', PAGE)
        self.assertIn('separator.className = "rail-sep"', PAGE)
        self.assertIn('.rail-sep {', PAGE)
        self.assertIn("position: absolute;", PAGE)
        # The rail is read, not skimmed: one step above the list's 12px and at
        # medium weight, so neither script's fallback (Avenir Next for Latin,
        # PingFang for Chinese) shouts over the other, and selection is the
        # accent colour with its tint and bar rather than a heavier face.
        group = re.search(r"\n  \.group-main \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(group)
        self.assertIn("font-size: 13px;", group.group(1))
        self.assertIn("font-weight: 500;", group.group(1))
        self.assertNotIn("letter-spacing", group.group(1))
        count = re.search(r"\n  \.group-count \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(count)
        self.assertIn("font-size: 11px;", count.group(1))
        self.assertNotIn('.group-row[data-kind="all"]', PAGE)
        selected = re.search(
            r'\.group-row\[data-selected="true"\] \.group-main \{(.*?)\n  \}',
            PAGE, re.S)
        self.assertIsNotNone(selected)
        self.assertIn("color: var(--accent);", selected.group(1))
        self.assertNotIn("font-weight", selected.group(1))
        # Every edit the rail can make travels with the request that writes;
        # a group change left behind would render in the preview and never in
        # the file.
        self.assertIn("groups: groupEdits", PAGE)
        self.assertIn("var groupEdits = []", PAGE)
        self.assertIn("groupEdits = []", PAGE)
        # Deleting a group is destructive and goes through the page's own
        # confirmation bar, never window.confirm.
        self.assertIn("confirmNotice(", PAGE)

    def test_a_file_opens_on_the_whole_frame(self) -> None:
        # The write preview and a stored version are one view, and it covers
        # the frame: a file longer than the screen scrolls the screen rather
        # than a box cut out of it (D-1122). Every stored version can be
        # looked at before it is restored, and a restore is still a write
        # that waits for an armed second click.
        for element in ("file-view", "file-eyebrow", "file-title", "file-close",
                        "file-text", "file-meta", "file-dismiss",
                        "backup-choices", "backup-restore", "preview-open"):
            self.assertIn('id="' + element + '"', PAGE)
        self.assertIn('class="file-view"', PAGE)
        self.assertIn("function openFileView(mode)", PAGE)
        self.assertIn("function closeFileView()", PAGE)
        self.assertIn('openFileView("preview")', PAGE)
        self.assertIn('openFileView("backup")', PAGE)
        # The chips and the restore action belong to a stored version only.
        self.assertIn("els.backupChoices.hidden = !backup", PAGE)
        self.assertIn("els.backupRestore.hidden = !backup", PAGE)
        self.assertIn('action: "backup"', PAGE)
        self.assertIn("backupKey: key", PAGE)
        self.assertIn("restoreArmed = true", PAGE)
        self.assertIn('els.backupRestore.textContent = "确认恢复"', PAGE)
        # Both render through the same numbered code block, built with
        # textContent so nothing from the file is markup.
        self.assertIn("function renderCode(target, text)", PAGE)
        self.assertIn("body.textContent = line", PAGE)
        self.assertIn('row.dataset.kind = line === ""', PAGE)
        self.assertIn("function sizeLabel(bytes)", PAGE)
        self.assertIn("function whenShort(iso)", PAGE)
        tags = json_tags(MANAGER_GO, "BackupView")
        self.assertEqual(sorted(tags.values()),
                         ["at", "key", "lines", "size", "text"])
        for field in tags.values():
            self.assertIn(field, PAGE, "the page ignores backup." + field)
        # The runtime keeps its own cap on what one version may show.
        self.assertIn("MaxBackupPreviewBytes", MANAGER_GO)

    def test_the_list_card_is_the_scroll_surface(self) -> None:
        # The frame stays put and the list card scrolls in place: the header,
        # the search row, the rail and the footer never leave the screen. A
        # stored version still opens on the whole frame and scrolls as one
        # document. The narrow fallback stacks the page and lets the document
        # scroll again, because there is no column to give the card.
        page = re.search(r"\n  \.page \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(page)
        self.assertIn("height: 100%;", page.group(1))
        self.assertIn("grid-template-rows: auto auto minmax(0, 1fr) auto;",
                      page.group(1))
        self.assertIn("overflow: hidden;", page.group(1))
        # The document band, the notice, the two panes and the statusbar: the
        # bar owns the last row so it never leaves the frame.
        self.assertIn(".statusbar { grid-row: 4; }", PAGE)
        shell = re.search(r"\n  \.shell \{\n(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(shell)
        self.assertIn("grid-template-columns: 208px minmax(0, 1fr);",
                      shell.group(1))
        self.assertIn("min-height: 0;", shell.group(1))
        # The content column owns the page's one raised sheet: the editor and
        # the list share its frame, so the page reads as one working surface.
        sheet = re.search(r"\n  \.content \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(sheet)
        self.assertIn("border: 1px solid var(--line);", sheet.group(1))
        self.assertIn("border-radius: var(--radius-md);", sheet.group(1))
        self.assertIn("background: var(--surface-raised);", sheet.group(1))
        pane = re.search(r"\n  \.list-pane \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(pane)
        self.assertIn("grid-template-rows: auto auto minmax(0, 1fr) auto;",
                      pane.group(1))
        self.assertIn("min-height: 0;", pane.group(1))
        self.assertIn("overflow: hidden;", pane.group(1))
        # The pane is the sheet's body, not a second card on top of it.
        self.assertNotIn("background:", pane.group(1))
        self.assertNotIn("border-radius:", pane.group(1))
        listing = re.search(r"\n  \.list \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(listing)
        self.assertIn("min-height: 0;", listing.group(1))
        self.assertIn("overflow-y: auto;", listing.group(1))
        self.assertIn("overscroll-behavior: contain;", listing.group(1))
        self.assertNotIn("max-height", listing.group(1))
        # The rail is navigation on the paper, not a second card: it scrolls
        # its own group list and paints no surface of its own.
        rail = re.search(r"\n  \.rail \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(rail)
        self.assertIn("overflow: hidden;", rail.group(1))
        self.assertIn("min-height: 0;", rail.group(1))
        self.assertNotIn("background:", rail.group(1))
        self.assertNotIn("border-radius:", rail.group(1))
        groups = re.search(r"\n  \.groups \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(groups)
        self.assertIn("overflow-y: auto;", groups.group(1))
        self.assertIn("overscroll-behavior: contain;", groups.group(1))
        code = re.search(r"\n  \.code \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(code)
        self.assertIn("min-height: 0;", code.group(1))
        self.assertIn("overflow-y: auto;", code.group(1))
        self.assertNotIn("max-height", code.group(1))
        view = re.search(r"\n  \.file-view \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(view)
        self.assertIn("position: fixed;", view.group(1))
        self.assertIn("inset: 0;", view.group(1))
        # Named rows keep the file in the row that grows even while the
        # backup chips are hidden for a preview.
        self.assertIn('grid-template-areas: "head" "choices" "file" "foot"',
                      PAGE)
        self.assertIn("grid-area: file;", PAGE)
        self.assertNotIn("max-height: 300px", PAGE)
        # A window too narrow for two columns stacks the page and lets the
        # document scroll again, so the statusbar drops to the end of it.
        narrow = re.search(r"@media \(max-width: 720px\) \{(.*?)\n  \}",
                           PAGE, re.S)
        self.assertIsNotNone(narrow)
        self.assertIn("body { overflow: auto; }", narrow.group(1))
        self.assertIn("min-height: 100%;", narrow.group(1))
        self.assertIn("overflow: visible;", narrow.group(1))
        # The list page fits the default 1000 x 760 settings window: its own
        # rhythm still keeps the rows compact. The host owns the horizontal
        # gutter, so the shell and the band add no side padding.
        self.assertIn("padding: 8px 0 10px;", PAGE)
        self.assertIn("padding: 8px 12px;", PAGE)
        head = re.search(r"\n  \.doc-head \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(head)
        self.assertIn("padding: 0 0 0 2px;", head.group(1))

    def test_the_header_and_the_list_describe_the_file(self) -> None:
        # The line under the title carries the tallies, so the footer can keep
        # the path, the write mode and the backup.
        self.assertIn('id="meta" class="doc-meta"', PAGE)
        self.assertIn("function renderMeta()", PAGE)
        self.assertIn("renderMeta();", PAGE)
        self.assertIn('parts.join(" · ")', PAGE)
        # The list is the file in its own order: one sheet of rows, one hairline
        # between neighbours and no group headings that could repeat a group
        # whose entries sit apart in the file. The address holds a fixed column
        # so the file reads downwards, and a remark sits under the names. A row
        # names its group only while every group is on screen.
        self.assertNotIn(".row + .row { border-top:", PAGE)
        separator = re.search(r"\n  \.row \+ \.row::before \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(separator)
        self.assertIn("background: var(--line);", separator.group(1))
        self.assertIn("left: 12px;", separator.group(1))
        self.assertIn("right: 12px;", separator.group(1))
        self.assertIn(
            ".row:hover { background: color-mix(in oklab, var(--ink) 4%, transparent); }",
            PAGE)
        ip = re.search(r"\n  \.ip \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(ip)
        self.assertIn("flex: 0 0 108px;", ip.group(1))
        comment = re.search(r"\n  \.comment \{(.*?)\n  \}", PAGE, re.S)
        self.assertIsNotNone(comment)
        self.assertIn("margin: 1px 0 0 118px;", comment.group(1))
        self.assertNotIn('className = "section"', PAGE)
        self.assertIn("var tagGroups = selected === null", PAGE)
        self.assertIn("row(entries.indexOf(entry), entry, tagGroups)", PAGE)
        self.assertIn('tag.className = "group-tag"', PAGE)

    def test_the_page_fills_the_frame(self) -> None:
        # The host hands the page the whole band; WebKit paints nothing of its
        # own below a document that stops short, so the root paints the
        # surface and the page owns the scroll (the white-band failure).
        self.assertIn("html {\n    height: 100%;\n    background: var(--surface-solid);",
                      PAGE)
        self.assertIn("body {\n    height: 100%;", PAGE)
        self.assertIn("overflow-y: auto;", PAGE)


class WireTests(unittest.TestCase):
    def test_the_page_and_the_parser_agree_on_an_entry(self) -> None:
        # The page builds entry objects and the runtime unmarshals them; a
        # renamed field would arrive as zero and quietly disable every row.
        self.assertIn("id: entry.id || \"\"", PAGE)
        self.assertIn("ip: entry.ip || \"\"", PAGE)
        self.assertIn("names: (entry.names || []).slice()", PAGE)
        self.assertIn("comment: entry.comment || \"\"", PAGE)
        self.assertIn("enabled: entry.enabled !== false", PAGE)
        self.assertIn("group: entry.group || \"\"", PAGE)
        self.assertIn('id: "", ip: ip, names: names, comment: comment, '
                      'enabled: true, group: group', PAGE)
        tags = json_tags(ENTRY_GO, "Entry")
        self.assertEqual(sorted(tags.values()),
                         ["comment", "enabled", "group", "id", "ip", "names"])

    def test_the_page_and_the_runtime_agree_on_a_group_change(self) -> None:
        # The page builds these records literally and the runtime decodes them
        # by tag; a renamed key would arrive as an empty name and the request
        # would be refused in the middle of a group edit.
        self.assertIn('kind: "rename", from: from, to: name', PAGE)
        self.assertIn('kind: "remove", group: name', PAGE)
        self.assertEqual(set(re.findall(r'kind:\s*"([a-z]+)"', PAGE)),
                         {"rename", "remove"})
        self.assertIn('GroupRename = "rename"', ENTRY_GO)
        self.assertIn('GroupRemove = "remove"', ENTRY_GO)
        self.assertEqual(json_tags(ENTRY_GO, "GroupOp"),
                         {"Kind": "kind", "From": "from", "To": "to",
                          "Group": "group"})
        self.assertEqual(json_tags(MAIN, "request")["Groups"], "groups")
        # The same limit on both sides: the page refuses what the renderer
        # would refuse, so a long name never costs a failed write.
        self.assertIn("MaxGroupBytes = 120", ENTRY_GO)
        self.assertIn("name.length > 120", PAGE)

    def test_the_page_reads_the_snapshot_fields_the_runtime_sends(self) -> None:
        tags = json_tags(MANAGER_GO, "Snapshot")
        for field in ("path", "digest", "entries", "groups", "otherLines",
                      "needsRepair", "needsAuthorization", "backups",
                      "backupError", "written", "changed"):
            self.assertIn(field, tags.values())
            self.assertIn(field, PAGE, "the page ignores snapshot." + field)
        backup = json_tags(MANAGER_GO, "Backup")
        self.assertEqual(sorted(backup.values()), ["at", "key", "size"])
        for field in ("key", "at"):
            self.assertIn(field, PAGE)

    def test_a_trailing_comment_is_offered_for_repair(self) -> None:
        # macOS reads the words after a "#" on an enabled line as names, so the
        # runtime moves a note to its own line; the page has to know a save is
        # worth making even when the person changed nothing.
        self.assertIn("snapshot.needsRepair > 0", PAGE)
        self.assertIn('parts.push(snapshot.needsRepair + " 条行尾注释待修复")', PAGE)
        self.assertIn("NeedsRepair:", MANAGER_GO)
        self.assertIn("document.Repairs()", MANAGER_GO)
        self.assertIn("# note: ", ENTRY_GO)
        self.assertNotIn('rendered += "  # " + entry.Comment', ENTRY_GO)

    def test_every_failure_code_the_page_names_is_real(self) -> None:
        # A typo'd code would fall through to the generic notice and hide the
        # one recovery the page knows how to offer.
        named = set(re.findall(r'error\.code === "(\w+)"', PAGE))
        self.assertLessEqual({"stale", "cancelled", "invalid"}, named)
        codes = set(re.findall(r'Code\w+\s+= "(\w+)"', MANAGER_GO))
        self.assertLessEqual(named, codes, named - codes)


class ArchiveTests(unittest.TestCase):
    def test_the_archive_ships_the_page_and_one_binary_per_platform(self) -> None:
        build = load_build()
        spec = build.OFFICIAL["com.mypaste.hosts"]
        self.assertEqual(spec["module"], "plugins/com.mypaste.hosts/src")
        self.assertEqual(spec["assets"], {"panel.html": "panel.html"})
        with tempfile.TemporaryDirectory(prefix="hosts-stage-") as temp:
            staging = Path(temp) / "com.mypaste.hosts"
            staging.mkdir()
            manifest = build.stage_package("com.mypaste.hosts", spec, staging)
            self.assertEqual(manifest["version"], MANIFEST["version"])
            names = sorted(
                str(path.relative_to(staging))
                for path in staging.rglob("*") if path.is_file())
        expected = ["bin/darwin/amd64/" + spec["entrypoint"],
                    "bin/darwin/arm64/" + spec["entrypoint"],
                    "mypaste.plugin.json",
                    "panel.html"]
        self.assertEqual(names, expected)
        # The source tree never ships: the binary is the only implementation
        # of the grammar the archive carries.
        self.assertFalse(any(name.startswith("src/") for name in names))
        self.assertFalse(any(name.endswith(".go") for name in names))


if __name__ == "__main__":
    unittest.main()
