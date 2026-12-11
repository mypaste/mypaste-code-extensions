"""Contract tests for com.mypaste.mail.

The manifest, the page and the Go runtime are three descriptions of one
protocol, and nothing at build time compares them. These tests pin the places
where they have to agree — the command id, the action names, the version — and
the promises the package makes about credentials: a password or a browser
grant lives in the package's private storage, never in an answer the page can
read.
"""

from __future__ import annotations

import hashlib
import importlib.util
import json
import re
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.mail"
MANIFEST = json.loads((PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))
# The package has one settings-window page: 来信 reads, manages accounts and
# carries 概览 in its rail, all in one document. The promises below hold across
# that page and the code it shares.
PAGES = ("panel.html",)
SOURCES = {
    name: (PACKAGE / "src" / name).read_text(encoding="utf-8") for name in PAGES
}
SHARED_BRIDGE = (PACKAGE / "src" / "shared" / "page_bridge.js").read_text(
    encoding="utf-8")
SOURCE = "\n".join([*SOURCES.values(), SHARED_BRIDGE])
# The shipped pages: one style and one script block minified, with every
# source digest in the header so a stale build is caught.
BUILT_PAGES = {
    name: (PACKAGE / name).read_text(encoding="utf-8") for name in PAGES
}
BUILT_PAGE = BUILT_PAGES["panel.html"]
MAIN = (PACKAGE / "src" / "cmd" / "mypaste-mail" / "main.go").read_text(
    encoding="utf-8")
STORE_GO = (PACKAGE / "src" / "internal" / "store" / "store.go").read_text(
    encoding="utf-8")
IMAP_GO = (PACKAGE / "src" / "internal" / "imap" / "client.go").read_text(
    encoding="utf-8")
GO_MOD = (PACKAGE / "src" / "go.mod").read_text(encoding="utf-8")

ACTIONS = {
    "load", "account.save", "account.remove", "account.test", "auth.begin",
    "auth.finish", "prefs.save", "local.save", "sync", "older", "message",
    "mark", "folders", "move", "translate", "unread", "windows", "search",
}


def load_official() -> dict:
    sys.path.insert(0, str(ROOT / "scripts"))
    spec = importlib.util.spec_from_file_location(
        "official_packages", ROOT / "scripts" / "official_packages.py")
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    return module.OFFICIAL


class ManifestTests(unittest.TestCase):
    def test_two_menu_pages_and_one_command(self) -> None:
        self.assertEqual(MANIFEST["id"], "com.mypaste.mail")
        self.assertEqual(MANIFEST["manifestVersion"], 3)
        self.assertEqual(MANIFEST["kind"], "ui")
        # The translation rides on the host proxy, so the package declares the
        # network capability with exactly the one host it talks to. The panel
        # also asks for surface.network: a letter's remote picture is loaded by
        # the page itself, which needs img-src outside data:.
        self.assertEqual(MANIFEST["capabilities"],
                         ["entity.read", "storage.plugin", "network.outbound",
                          "surface.network"])
        # One settings-window entry: 来信 reads and manages accounts as views
        # of one document, and 概览 is a destination inside its rail.
        self.assertEqual(MANIFEST["menus"], [{
            "id": "mail.panel",
            "title": "来信",
            "entry": "panel.html",
            "order": 56,
            "shortcut": "Ctrl+Alt+M",
            # The page also opens from the ⌘K launcher, so the menu opts in.
            "launcher": True,
        }])
        command = MANIFEST["commands"][0]
        self.assertEqual(len(MANIFEST["commands"]), 1)
        self.assertEqual(command["id"], "mail.call")
        self.assertEqual(command["output"], ["text"])
        # A fetch waits on the provider's IMAP server, far longer than the
        # default invoke budget.
        self.assertIs(command["longRunning"], True)
        # The command reads, stores and fetches; drawing pictures is the
        # page's own business, so the command does not ask for surface.network.
        self.assertEqual(command["capabilities"],
                         ["entity.read", "storage.plugin", "network.outbound"])
        self.assertEqual(MANIFEST["runtime"], {
            "protocolVersion": 2,
            "mode": "command",
            "entrypoint": "mail",
            "networkHosts": ["translate.googleapis.com",
                             "api.mymemory.translated.net",
                             "index-translate.bilibili.com"],
            "configuredHosts": ["openaiurl", "claudeurl"],
        })

    def test_the_menu_page_ships_and_fits_the_host_cap(self) -> None:
        for menu in MANIFEST["menus"]:
            entry = PACKAGE / menu["entry"]
            self.assertTrue(entry.is_file(), menu["entry"])
            self.assertLess(entry.stat().st_size, 256 * 1024, menu["entry"])

    def test_the_description_fits_the_marketplace_feed(self) -> None:
        description = MANIFEST["description"]
        self.assertTrue(description.strip())
        self.assertLessEqual(len(description), 280)
        # The feed puts the description on one line.
        self.assertNotIn("\n", description)

    def test_the_manifest_the_runtime_and_the_page_agree_on_the_version(self) -> None:
        version = re.search(r'const Version = "([^"]+)"', MAIN)
        self.assertIsNotNone(version)
        self.assertEqual(version.group(1), MANIFEST["version"])
        self.assertIn(f'version: "{MANIFEST["version"]}"', SOURCE)

    def test_the_page_and_the_runtime_name_the_same_actions(self) -> None:
        asked = set(re.findall(r'ask\("([a-z.]+)"', SOURCE))
        served = set(re.findall(r'case "([a-z.]+)":', MAIN))
        self.assertEqual(asked, ACTIONS)
        self.assertEqual(served, ACTIONS)
        self.assertIn('PLUGIN_ID = "%s"' % MANIFEST["id"], SOURCE)
        self.assertIn('COMMAND_ID = "%s"' % MANIFEST["commands"][0]["id"], SOURCE)
        self.assertIn('commandRequest = "%s"' % MANIFEST["commands"][0]["id"], MAIN)

    def test_the_official_spec_builds_the_runtime_and_the_page(self) -> None:
        spec = load_official()[MANIFEST["id"]]
        self.assertEqual(spec["entrypoint"], MANIFEST["runtime"]["entrypoint"])
        module = ROOT / spec["module"]
        self.assertTrue((module / "go.mod").is_file())
        self.assertTrue((module / "cmd" / "mypaste-mail" / "main.go").is_file())
        self.assertEqual(spec["package"], "./cmd/mypaste-mail")
        # Both menu entries are copied from the manifest's own list.
        self.assertIs(spec["menus"], True)
        self.assertEqual(
            spec["targets"],
            [{"goos": "darwin", "goarch": "arm64"},
             {"goos": "darwin", "goarch": "amd64"}],
        )
        for menu in MANIFEST["menus"]:
            self.assertTrue((PACKAGE / menu["entry"]).is_file(), menu["entry"])


class CredentialTests(unittest.TestCase):
    def test_the_page_never_receives_a_saved_password(self) -> None:
        body = re.search(r"type View struct \{(.*?)\n\}", STORE_GO, re.S)
        self.assertIsNotNone(body)
        self.assertNotIn('json:"password', body.group(1))
        self.assertIsNone(re.search(r"^\tPassword\s", body.group(1), re.M))
        self.assertIn('hasPassword', body.group(1))
        # The page may send the value the person typed; it never reads one
        # back out of an account object.
        for read in ("entry.password", "account.password", "view.password",
                     "state.password"):
            self.assertNotIn(read, SOURCE)
        self.assertNotIn("localStorage", SOURCE)
        self.assertNotIn("sessionStorage", SOURCE)

    def test_the_runtime_keeps_the_password_in_its_own_document(self) -> None:
        account = re.search(r"type Account struct \{(.*?)\n\}", STORE_GO, re.S)
        self.assertIsNotNone(account)
        self.assertIn('json:"password,omitempty"', account.group(1))
        self.assertIn('accountsKey    = "accounts.json"', MAIN)
        # storage.plugin is the only host service the runtime reaches.
        self.assertNotIn("network.outbound", MAIN)
        self.assertNotIn("entity.read", MAIN)

    def test_the_page_never_receives_a_browser_grant(self) -> None:
        view = re.search(r"type View struct \{(.*?)\n\}", STORE_GO, re.S)
        self.assertIsNotNone(view)
        for field in ("refreshToken", "accessToken", "clientId"):
            self.assertNotIn(field, view.group(1))
        # The page sends the client ID it was given and reads back only the
        # words "oauth" and "authorized".
        for read in ("entry.refreshToken", "entry.accessToken", "account.refreshToken",
                     "account.accessToken", "view.refreshToken", "view.accessToken"):
            self.assertNotIn(read, SOURCE)
        self.assertIn("authorized", view.group(1))
        self.assertIn('json:"refreshToken,omitempty"', STORE_GO)

    def test_the_browser_login_is_a_loopback_pkce_flow(self) -> None:
        oauth_go = (PACKAGE / "src" / "internal" / "oauth" / "oauth.go").read_text(
            encoding="utf-8")
        self.assertIn('"code_challenge_method", "S256"', oauth_go)
        self.assertIn('"127.0.0.1"', oauth_go)
        self.assertIn("net.Listen", oauth_go)
        # No password is involved in the browser path: IMAP gets a bearer token.
        self.assertIn("AUTHENTICATE XOAUTH2", IMAP_GO)
        self.assertIn("AuthenticateXOAUTH2", MAIN)
        self.assertIn('case "auth.begin"', MAIN)

    def test_the_package_ships_public_registrations(self) -> None:
        # Each entry is an app registration: a client ID plus, where the
        # provider's token endpoint still asks for one at exchange time, the
        # client secret. Both ship in the archive as public configuration —
        # gcloud distributes the same pair — so what protects the exchange is
        # PKCE plus the loopback redirect, not either value being hidden. What
        # may never appear here is a secret meant to stay private (a signing
        # key, a personal token, a password).
        config = json.loads(
            (PACKAGE / "src" / "internal" / "oauth" / "oauth.config.json").read_text(
                encoding="utf-8"))
        self.assertEqual(set(config), {"gmail", "outlook"})
        for provider, registration in config.items():
            self.assertEqual(set(registration), {"clientId", "clientSecret"},
                             provider)
            client_id = registration["clientId"]
            if client_id:
                self.assertRegex(client_id, r"^[A-Za-z0-9._-]{20,}$", provider)
            if registration["clientSecret"]:
                self.assertLess(len(registration["clientSecret"]), 200, provider)
        if config["gmail"]["clientId"]:
            self.assertTrue(
                config["gmail"]["clientId"].endswith(
                    ".apps.googleusercontent.com"),
                "a Google client ID ends in .apps.googleusercontent.com")

    def test_fetching_a_body_never_marks_it_seen(self) -> None:
        # BODY.PEEK leaves the \Seen flag alone; only the explicit store does.
        self.assertIn("BODY.PEEK[TEXT]", IMAP_GO)
        self.assertIn("BODY.PEEK[HEADER.FIELDS", IMAP_GO)
        self.assertNotIn("BODY[TEXT]", IMAP_GO)
        self.assertIn("FLAGS.SILENT", IMAP_GO)


class PageTests(unittest.TestCase):
    def test_the_page_speaks_the_menu_protocol_only(self) -> None:
        self.assertIn('type: "ready"', SOURCE)
        for forbidden in ("window.confirm", "window.alert", "window.prompt",
                          "localStorage", "sessionStorage", "XMLHttpRequest",
                          "fetch("):
            self.assertNotIn(forbidden, SOURCE)
        self.assertNotIn("<script src=", SOURCE)
        self.assertNotIn("<link", SOURCE)
        # Nothing loads from the network: mail is drawn as text, and the only
        # absolute address is the SVG namespace.
        self.assertNotIn("<img", SOURCE)
        urls = set(re.findall(r"https?://[^\s\"')]+", SOURCE))
        self.assertLessEqual(urls, {"http://www.w3.org/2000/svg"}, urls)

    def test_the_page_follows_the_theme_the_host_sends(self) -> None:
        self.assertIn('data-scheme="light"', SOURCE)
        self.assertIn('message.scheme === "dark"', SOURCE)
        self.assertIn('root.style.setProperty("--" + name', SOURCE)
        self.assertIn("var(--surface-solid)", SOURCE)
        # The fallback palette paints the first frame in both appearances.
        self.assertIn('--surface-solid: ', SOURCE)
        self.assertIn('[data-scheme="dark"]', SOURCE)

    def test_the_page_offers_the_browser_sign_in(self) -> None:
        for marker in ("用浏览器登录", "改用授权码", "在浏览器里完成登录",
                       "复制登录链接", "重新授权"):
            self.assertIn(marker, SOURCE)
        self.assertIn('ask("auth.begin"', SOURCE)
        # Gmail and Outlook are the two providers the runtime may open a browser
        # for, and the page says so in the same table.
        self.assertEqual(
            set(re.findall(
                r'(\w+): \{\s*label: "[^"]+", host: "[^"]+", web: true', SOURCE)),
            {"gmail", "outlook"})

    def test_scrolling_loads_older_letters_and_the_foot_says_so(self) -> None:
        # The list pulls the next page of older letters when its foot comes
        # into view, and the foot is where the outcome is written: loading,
        # the end of the mailbox, or a failure that can be retried.
        panel = SOURCES["panel.html"]
        for marker in ('ask("older"', "maybeLoadOlder", "loadOlder",
                       'item.id = "list-foot"', "正在载入更早的信件…", "到底了",
                       "继续往下滚动，读更早的信件",
                       'els.list.addEventListener("scroll", maybeLoadOlder)'):
            self.assertIn(marker, panel)
        self.assertIn('case "older":', MAIN)
        self.assertIn('AtEnd bool `json:"atEnd,omitempty"`', MAIN)

    def test_accounts_are_a_page_of_the_reading_window(self) -> None:
        # The account list and the add/edit form are a view of the reading
        # page: the window switches between reading and accounts, and the
        # settings title band keeps a single mail entry. The form lives behind
        # its own view, so the reading view does not grow with every field.
        panel = SOURCES["panel.html"]
        for marker in ('id="view-accounts"', "accountsView", 'ask("account.save"',
                       'ask("account.remove"', 'ask("account.test"',
                       'ask("auth.begin"', 'ask("auth.finish"',
                       'id="acc-address"', 'id="acc-callback"', "openForm(",
                       "renderList", "PROVIDERS", "邮箱账户", "管理邮箱账户"):
            self.assertIn(marker, panel)
        # There is no accounts page: the manifest has one entry, the reading
        # page, and accounts stay a view of it.
        self.assertEqual([menu["entry"] for menu in MANIFEST["menus"]],
                         ["panel.html"])
        self.assertFalse((PACKAGE / "accounts.html").exists())
        self.assertFalse((PACKAGE / "src" / "accounts.html").exists())

    def test_a_pasted_address_finishes_the_login(self) -> None:
        # A login the loopback port never saw — a proxy swallowed the redirect,
        # or the consent page outlived the call — finishes from the address the
        # browser stopped on. The row is part of the login, not a fallback
        # discovered later, so it is shown while the login runs.
        for marker in ("登录回调地址", "完成登录", 'id="acc-callback"',
                       'id="acc-finish"', 'ask("auth.finish"',
                       "finishBrowserLogin", "showCallbackRow(true)"):
            self.assertIn(marker, SOURCE)
        # The placeholder shows the shape without posing as an absolute address,
        # so the page still names no URL but its own SVG namespace.
        self.assertNotIn("127.0.0.1:…/?", SOURCE)

    def test_a_finished_login_says_what_happened(self) -> None:
        # The person has just come back from another window: a two-second
        # toast is not enough to answer "did it work?". The accounts page
        # keeps an outcome line that outlives the toast and the form, the
        # account row carries the grant as 已授权, and a failed finish stays in
        # the form with the runtime's message and the button back.
        for marker in ('id="acc-note"', "function note(", 'note("已用浏览器登录',
                       'entry.authorized ? " · 已授权" : ""', "toastError(error)",
                       'els.finish.textContent = "完成登录"'):
            self.assertIn(marker, SOURCE)
        finished = re.search(
            r"function finishBrowserLogin\(\) \{(.*?)\n    \}", SOURCE, re.S)
        self.assertIsNotNone(finished)
        body = finished.group(1)
        self.assertIn('els.finish.textContent = "正在完成登录…"', body)
        self.assertIn("closeForm();", body)
        self.assertIn('note("已用浏览器登录', body)
        self.assertIn("showError(error.message);", body)
        # Opening another form clears the previous verdict.
        opened = re.search(
            r"function openForm\(mode, entry\) \{(.*?)\n    \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn('note("");', opened.group(1))

    def test_the_debug_report_carries_no_letter_or_login(self) -> None:
        for marker in ('id="debug-panel"', 'id="debug-open"', "renderDebug",
                       "unhandledrejection", 'getElementById("mypaste-host-style")',
                       "event.shiftKey"):
            self.assertIn(marker, SOURCE)
        start = SOURCE.rindex("---- debug ---")
        block = SOURCE[start:SOURCE.index("---- boot ---")]
        # The report is built from names, counts and the page's own sentences:
        # it must never read a letter, an account or the pasted login address.
        for forbidden in ("setupCallback", "state.message(", "state.message.",
                          "state.accounts", "letterBody", "els.letter"):
            self.assertNotIn(forbidden, block)

    def test_corners_come_from_the_radius_scale(self) -> None:
        values = set(re.findall(r"border-radius:\s*([^;]+);", SOURCE))
        self.assertTrue(values)
        for value in values:
            self.assertIn(value, {
                "50%", "var(--radius-xs)", "var(--radius-sm)",
                "var(--radius-md)", "var(--radius-lg)", "var(--radius-pill)",
            }, value)
        # D-1122: surface layers are flat tokens, never a decorative gradient.
        self.assertNotIn("gradient", SOURCE)

    def test_a_letter_with_its_own_layout_is_a_sandboxed_document(self) -> None:
        # A newsletter's tables are drawn as the document the sender wrote,
        # but in a frame of its own: no same-origin access, no forms, no
        # popups, no navigation of the pane. The only two things that frame
        # may say are how tall it is and that a link was clicked, and the page
        # checks the sender before it uses either.
        self.assertIn('frame.className = "mail-doc"', SOURCE)
        self.assertIn('frame.setAttribute("sandbox", "allow-scripts")', SOURCE)
        self.assertNotIn("allow-same-origin", SOURCE)
        self.assertIn("frame.srcdoc = paperDocument(html)", SOURCE)
        self.assertIn("event.source !== frame.contentWindow", SOURCE)
        self.assertIn('message.m === "mail-height"', SOURCE)
        self.assertIn('message.m === "mail-link"', SOURCE)
        self.assertIn("if (body.html && !isTranslated())", SOURCE)
        self.assertNotIn("innerHTML", SOURCE)

    def test_a_document_borrows_the_readers_paper(self) -> None:
        # A letter with no background of its own should read as part of the
        # page, not as a white slab laid over it: the light appearance makes
        # the frame's paper transparent, while an inline background the
        # letter wrote still wins. The dark appearance keeps the document's
        # own light paper, and a new appearance redraws an open document.
        self.assertIn("function paperDocument(html)", SOURCE)
        self.assertIn('html,body{background:transparent}', SOURCE)
        self.assertIn('html.indexOf("/style>")', SOURCE)
        self.assertIn('dataset.scheme === "dark") return html', SOURCE)
        self.assertIn('[data-scheme="dark"] .letter-body .mail-doc', SOURCE)
        self.assertIn("background: transparent;", SOURCE)
        self.assertIn('els.letterBody.querySelector(".mail-doc")', SOURCE)
        start = SOURCE.index("function paperDocument(")
        end = SOURCE.index("function drawDocument(")
        # The frame is never built with a literal end tag: the host splices its
        # own style before the document's first body end tag.
        self.assertNotIn("</head>", SOURCE[start:end])

    def test_the_reading_pane_draws_blocks_without_markup(self) -> None:
        # A rich body arrives as blocks of runs, so the page never interprets
        # mail HTML: there is no sink for markup, and every stretch of text
        # goes in through textContent.
        self.assertIn("function drawBody(", SOURCE)
        self.assertIn("body.blocks", SOURCE)
        self.assertNotIn("innerHTML", SOURCE)
        self.assertNotIn("insertAdjacentHTML", SOURCE)
        for marker in ("mail-heading", "mail-list", "mail-quote", "mail-pre",
                       "mail-link"):
            self.assertIn(marker, SOURCE)

    def test_a_letter_picture_is_drawn_from_data_or_an_address(self) -> None:
        # The page draws a carried picture from the data: URI its part's
        # declared type named, and a remote one from the http(s) address the
        # reader kept. The address is never built by the page: any other
        # scheme falls back to the alt text, so nothing else can reach src.
        picture = re.search(
            r"function pictureNode\(body, block\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(picture)
        body = picture.group(1)
        self.assertIn('uri = block.source || ""', body)
        self.assertIn('uri.indexOf("data:image/") !== 0', body)
        self.assertIn('uri.indexOf("http") !== 0', body)
        self.assertIn('picture.setAttribute("src", uri)', body)
        self.assertIn('block.kind === "image"', SOURCE)
        self.assertIn("mail-figure", SOURCE)
        # A bullet or tracking pixel the letter ships as an image is drawn as
        # the mark it is, not as a picture card captioned with the sender's
        # placeholder text. The size is read from the picture once it arrives.
        self.assertIn("picture.naturalWidth > MARK_PX", body)
        self.assertIn('figure.classList.add("mail-mark")', body)
        self.assertIn("var MARK_PX = 16;", SOURCE)
        self.assertIn(".mail-figure.mail-mark", SOURCE)
        # A remote picture the page cannot fetch must say so on the page.
        self.assertIn('figure.classList.add("mail-failed")', body)
        self.assertIn("图片未能加载", body)

    def test_a_sender_mark_leads_the_line_it_introduces(self) -> None:
        # A newsletter draws its bullets as small pictures and its sub-headings
        # as bold paragraphs. The reader has no markup to go by, so both are
        # read from the blocks: a mark that sits alone between paragraphs moves
        # into the next one and the line hangs from it, a paragraph set
        # entirely in bold is a sub-heading, and a line that is only a link is
        # the sender's call to action.
        self.assertIn("function joinMark(figure)", SOURCE)
        self.assertIn("function joinMarks(container)", SOURCE)
        self.assertIn('figure.classList.add("mail-bullet")', SOURCE)
        self.assertIn('next.classList.add("mail-bullet-line")', SOURCE)
        self.assertIn("joinMarks(container)", SOURCE)
        self.assertIn("function isStrong(block)", SOURCE)
        self.assertIn("function isAction(block)", SOURCE)
        self.assertIn('element.classList.add("mail-action")', SOURCE)
        self.assertIn('element.classList.add("mail-strong")', SOURCE)
        for rule in (".mail-bullet-line", ".mail-strong", ".mail-action",
                     ".mail-figure.mail-pixel"):
            self.assertIn(rule, SOURCE)
        # A mark is drawn at the size it was sent: the picture card's
        # max-width would collapse it against the figure that holds it.
        mark = re.search(
            r"\.letter-body \.mail-figure\.mail-mark img \{([^}]*)\}", SOURCE)
        self.assertIsNotNone(mark)
        self.assertIn("max-width: none", mark.group(1))

    def test_opening_a_letter_refreshes_the_unread_count(self) -> None:
        opened = re.search(r"function openMessage\(uid\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        body = opened.group(1)
        # Reading by opening moves the row, the shelf badge and the open
        # letter's badge with the click, before the runtime answers.
        self.assertIn("setRowsSeen([uid], true)", body)
        self.assertIn("state.prefs.markSeen", body)
        # A cached letter is still unread on the server: it needs its own mark,
        # and a refusal puts the row back.
        self.assertIn("cacheGet(uid)", body)
        self.assertIn('ask("mark"', body)
        self.assertIn("setRowsSeen([uid], false)", body)

    def test_the_count_follows_the_flags_without_a_round_trip(self) -> None:
        # setRowsSeen is the one place a flag reaches the screen: it flips the
        # row, the cached letter and the open letter, then redraws the shelves
        # (来信 / 待读 / 通知 counts) and the list in the same pass. A failure is
        # undone by calling it with the old flag.
        marked = re.search(r"function setRowsSeen\(uids, seen\) \{(.*?)\n  \}",
                           SOURCE, re.S)
        self.assertIsNotNone(marked)
        body = marked.group(1)
        for marker in ("row.seen = seen", "cached.seen = seen",
                       "state.message.seen = seen", "renderShelves()",
                       "renderList()", "els.letterBadge.classList"):
            self.assertIn(marker, body)
        self.assertIn("var changed = false", body)
        # A failed store rolls back only what it changed, and says why.
        self.assertIn("if (changed) setRowsSeen(uids, !seen);", SOURCE)
        failed = SOURCE.index("if (changed) setRowsSeen(uids, !seen);")
        self.assertIn("toastError(error);", SOURCE[failed:failed + 200])

    def test_a_shelf_keeps_its_rows_while_letters_are_read(self) -> None:
        # Marking a letter read takes it out of 待读's count at once, but the
        # row keeps its place for the rest of the shelf visit: dropping it
        # would shift every row below — including the clicked one — under the
        # pointer and read as "jumped to the first row".
        held = re.search(r"function holdShelf\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(held)
        self.assertIn("state.shelfHeld = {};", held.group(1))
        self.assertIn("extendShelf();", held.group(1))
        extended = re.search(r"function extendShelf\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(extended)
        self.assertIn("matchesShelf(message, state.shelf)", extended.group(1))
        self.assertIn("state.shelfHeld[message.uid] = true;", extended.group(1))
        filtered = re.search(r"function items\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(filtered)
        body = filtered.group(1)
        self.assertIn("state.shelfHeld[message.uid] === true", body)
        self.assertIn("|| matchesShelf(message, state.shelf)", body)
        # Entering a shelf takes its snapshot before choosing the first row.
        shelf_click = re.search(
            r"state\.shelf = shelf\.id;(.*?)var first = items\(\)\[0\];",
            SOURCE, re.S)
        self.assertIsNotNone(shelf_click)
        self.assertIn("holdShelf();", shelf_click.group(1))
        # A fetch only adds rows; it never withdraws one already on screen.
        self.assertEqual(SOURCE.count("extendShelf();"), 3)
        # Closing the letter ends the visit's protection in one redraw.
        cleared = re.search(r"function clearReader\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(cleared)
        self.assertIn("holdShelf();", cleared.group(1))
        # Switching accounts starts from an empty shelf.
        switched = re.search(
            r"function selectAccount\(nextId\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(switched)
        self.assertIn("state.shelfHeld = {};", switched.group(1))
        # Nothing advances the reader on its own: a flag change is not a
        # reason to jump to another letter.
        self.assertNotIn("advanceIfHidden", SOURCE)
        # The row's unread dot is drawn from the flag itself, so the redraw
        # that flips the flag is the one that drops the dot.
        row = re.search(r"function rowNode\(message\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(row)
        self.assertIn("else if (!message.seen)", row.group(1))
        self.assertIn('node("span", "dot")', row.group(1))
        self.assertIn('item.classList.add("unread")', row.group(1))

    def test_today_read_merges_every_mailbox(self) -> None:
        # 今天已读 is a cross-mailbox scope, not a shelf of the open mailbox:
        # a letter read in any mailbox belongs to today's list. It sits beside
        # 全部未读 and, unlike that view, covers one mailbox as well as many.
        shelves = re.search(r"var SHELVES = \[(.*?)\n  \];", SOURCE, re.S)
        self.assertIsNotNone(shelves)
        self.assertNotIn('id: "read"', shelves.group(1))
        self.assertIn('id="today-read"', SOURCE)
        self.assertIn("els.todayRead.addEventListener", SOURCE)
        self.assertIn("els.allUnread.hidden = state.accounts.length < 2;", SOURCE)
        opened = re.search(r"function openTodayRead\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("if (!state.accounts.length) return;", opened.group(1))
        self.assertIn('enterMerged("todayRead")', opened.group(1))
        self.assertIn("loadWindows()", opened.group(1))
        # The rows come from every mailbox's window, filtered by the local
        # read time and ordered by it.
        rows = re.search(r"function todayRows\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(rows)
        body = rows.group(1)
        self.assertIn("state.accounts.forEach", body)
        self.assertIn("state.windows[entry.id]", body)
        self.assertIn("isReadToday(entry.id, message.uid)", body)
        self.assertIn("readAtOf(right.account, right.message.uid)", body)
        self.assertIn("var rows = mergedRows();", SOURCE)
        # A read row shows when it was read here, and the view says so when
        # there is nothing.
        self.assertIn('els.listTitle.textContent = today ? "今天已读" : "全部未读";', SOURCE)
        self.assertIn("readClock(row.account, message.uid)", SOURCE)
        self.assertIn("今天还没有读过信", SOURCE)

    def test_the_overview_is_a_rail_destination(self) -> None:
        # 概览 is not a settings tab and not a shelf: it is a destination in
        # the rail's cross-mailbox group, ahead of 全部未读. The reading page
        # carries it, and the letter's notice classification stays.
        panel = SOURCES["panel.html"]
        shelves = re.search(r"var SHELVES = \[(.*?)\n  \];", panel, re.S)
        self.assertIsNotNone(shelves)
        self.assertNotIn('id: "notice"', shelves.group(1))
        self.assertNotIn('id: "overview"', shelves.group(1))
        match = re.search(
            r"function matchesShelf\(message, shelf\) \{(.*?)\n  \}", panel, re.S)
        self.assertIsNotNone(match)
        self.assertNotIn('"notice"', match.group(1))
        # No second settings tab and no page of its own: 来信 is the only entry.
        self.assertEqual([menu["entry"] for menu in MANIFEST["menus"]],
                         ["panel.html"])
        self.assertFalse((PACKAGE / "overview.html").exists())
        self.assertFalse((PACKAGE / "src" / "overview.html").exists())
        # The 概览 entry sits inside the rail's cross-mailbox group, first.
        scope = re.search(
            r'<div class="rail-scope" id="rail-scope" hidden>(.*?)\n        </div>',
            panel, re.S)
        self.assertIsNotNone(scope)
        block = scope.group(1)
        self.assertIn('id="overview-shelf"', block)
        self.assertIn('id="all-unread"', block)
        self.assertLess(block.index('id="overview-shelf"'),
                        block.index('id="all-unread"'))
        # The global group opens the rail as its own labeled block, ahead of
        # the open mailbox's labeled shelves; the account switcher stays in
        # the foot, apart from both.
        self.assertIn('class="eyebrow rail-label">全部邮箱</p>', block)
        self.assertLess(panel.index('id="rail-scope"'),
                        panel.index('<div id="shelves">'))
        self.assertIn('class="eyebrow rail-label">收件箱</p>', panel)
        self.assertLess(panel.index('<div id="shelves">'),
                        panel.index('class="rail-foot"'))
        self.assertIn("openOverview();", panel)
        self.assertIn('enterMerged("overview")', panel)
        self.assertIn('message.notice ? "来信 · 通知" : "来信"', panel)

    def test_the_loaded_window_has_no_shelf_badge(self) -> None:
        # 全部 is the whole loaded window, not a filter: a badge there would
        # repeat the band's sync note without saying anything new. The other
        # shelves keep their counts, and a search still reports its rows.
        panel = SOURCES["panel.html"]
        self.assertIn('var count = shelf.id === "all" ? 0 : shelfItems(shelf.id).length;',
                      panel)
        self.assertIn('var showCount = state.query.trim() || state.shelf !== "all";',
                      panel)

    def test_a_selected_rail_row_focuses_without_a_second_frame(self) -> None:
        # Selection already owns the wash and the pill. A keyboard focus ring
        # drawn on top of a selected row read as a second selection style in
        # one window but not the other, so the boxed outline is gone. Focus
        # must not paint a ground of its own either: a filled focused row made
        # the 收件箱 items sit on a different color than the 全部邮箱 ones
        # (D-1021, D-1056).
        panel = SOURCES["panel.html"]
        focus = re.search(r"\.shelf:focus-visible \{(.*?)\n  \}", panel, re.S)
        self.assertIsNotNone(focus)
        self.assertIn("outline: none;", focus.group(1))
        self.assertIn("box-shadow: inset 0 0 0 1px", focus.group(1))
        self.assertNotIn("background", focus.group(1))
        self.assertNotIn("outline", focus.group(1).replace("outline: none;", ""))

    def test_both_rail_groups_draw_their_rows_at_one_width(self) -> None:
        # A button is sized by its content, so a row that is not a flex item
        # hugs its label. The 收件箱 rows sat in a plain block and their
        # selected wash stopped short of the rail, while the 全部邮箱 rows —
        # flex items of their group — spanned it. Both groups must stretch,
        # and the narrow layout's horizontal strip must keep them as they are.
        panel = SOURCES["panel.html"]
        column = re.search(r"\.rail-scope, \.rail-group, #shelves \{(.*?)\n  \}",
                           panel, re.S)
        self.assertIsNotNone(column)
        self.assertIn("flex-direction: column;", column.group(1))
        narrow = re.search(r"@media \(max-width: 880px\) \{(.*?)\n  \}", panel, re.S)
        self.assertIsNotNone(narrow)
        strip = re.search(r"#shelves \{(.*?)\}", narrow.group(1), re.S)
        self.assertIsNotNone(strip)
        self.assertIn("flex-direction: row;", strip.group(1))

    def test_the_overview_counts_the_loaded_windows(self) -> None:
        # 概览 answers from data the runtime already holds: every mailbox's
        # cached window. It never fetches a mailbox of its own, and its inbox
        # figure is the size the list band last reported, not the window.
        panel = SOURCES["panel.html"]
        scope = re.search(
            r"function overviewScopeAccounts\(\) \{(.*?)\n  \}", panel, re.S)
        self.assertIsNotNone(scope)
        self.assertIn("state.overviewAccount", scope.group(1))
        entries = re.search(
            r"function overviewEntries\(accounts\) \{(.*?)\n  \}", panel, re.S)
        self.assertIsNotNone(entries)
        self.assertIn("overviewRowsFor(entry.id)", entries.group(1))
        self.assertIn("state.windows[accountId]", panel)
        # It reads the cached windows and the account list; it never syncs.
        # The page does sync elsewhere (opening a letter, refreshing a
        # mailbox), so the rule is checked over the overview code itself.
        overview = panel[panel.index("function overviewScopeAccounts() {"):
                         panel.index("function renderMergedList() {")]
        self.assertIn('ask("windows")', panel)
        self.assertNotIn('ask("sync"', overview)
        # All mailboxes are the default; the 按邮箱 card switches the scope.
        self.assertIn("overviewAccount: \"\",", panel)
        self.assertIn('function setOverviewAccount(accountId) {', panel)
        self.assertIn('var every = node("button", "ov-all", "全部邮箱");', panel)
        self.assertIn('var row = node("button", "ov-account" + (on ? " on" : ""));',
                      panel)
        # The inbox total is the one the last select reported; the rest of
        # the numbers are the window, and the page says so.
        self.assertIn("Total    int           `json:\"total,omitempty\"`", MAIN)
        self.assertIn("收件箱总数取自各邮箱上一次收取", panel)
        self.assertIn("窗口随之增长", panel)
        # Tiles, rings, the 30-day chart, senders, rhythm and the per-mailbox
        # list are all drawn by the page.
        for marker in ("statTile(", "ringBlock(", "daysCard(", "overviewSenders(",
                       "rhythmCard(", "accountsCard("):
            self.assertIn(marker, panel)
        self.assertIn('arc.setAttribute("pathLength", "100")', panel)
        self.assertIn("近 30 天到达", panel)
        self.assertIn("主要发件人", panel)
        self.assertIn("按地址合并 · 共 ", panel)
        self.assertIn("overviewSenders(rows, 3)", panel)
        self.assertIn("function overviewRhythm(rows) {", panel)
        # R re-reads the windows; no reading key acts on a page without rows.
        self.assertIn("refreshOverview();", panel)

    def test_the_first_sync_sees_the_window_it_replaces(self) -> None:
        # A letter another device read since the cached window was written is
        # only a transition against that window. The boot sync therefore waits
        # for it; fetching first would replace the baseline and lose the read
        # until some later refresh, possibly on the next day.
        self.assertIn("loadWindows().then(function () { sync(); });", SOURCE)

    def test_a_read_time_is_written_once_per_transition(self) -> None:
        # noteRead is the one writer: seen stamps the moment, unread takes the
        # stamp away, so a rollback cannot leave a false "read today".
        note = re.search(r"function noteRead\(accountId, uid, seen\) \{(.*?)\n  \}",
                         SOURCE, re.S)
        self.assertIsNotNone(note)
        self.assertIn("state.local.readAt[key] = Date.now();", note.group(1))
        self.assertIn("delete state.local.readAt[key];", note.group(1))
        # setRowsSeen is the one place a flag reaches the screen, so it is also
        # where the transition is observed — from whichever copy of the row
        # the page holds, the merged window included.
        marked = re.search(r"function setRowsSeen\(uids, seen\) \{(.*?)\n  \}",
                           SOURCE, re.S)
        self.assertIsNotNone(marked)
        body = marked.group(1)
        self.assertIn("var known = row ? row.seen : cached ? cached.seen : windowed ? windowed.seen :",
                      body)
        self.assertIn("if (windowed && windowed.seen !== seen) { windowed.seen = seen; changed = true; }",
                      body)
        self.assertIn("known !== null && known !== seen && noteRead(state.accountId, uid, seen)",
                      body)
        self.assertIn("if (readChanged) saveLocal();", body)
        # U, the batch buttons and their failures all pass through that one
        # place.
        self.assertIn("var changed = setRowsSeen([message.uid], seen);", SOURCE)
        self.assertIn("var changed = setRowsSeen(uids, seen);", SOURCE)
        self.assertIn("if (changed) setRowsSeen(uids, !seen);", SOURCE)
        # A row of the merged view that this mailbox's window does not hold is
        # still opened by the same path, and a failed fetch puts it back.
        opened = re.search(r"function openMessage\(uid\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("var mergedRow = row ? null : unreadMessage(accountId, uid);",
                      opened.group(1))
        self.assertIn("if (state.prefs.markSeen && !wasSeen)", opened.group(1))

    def test_a_sync_learns_reads_from_the_window_it_replaces(self) -> None:
        # IMAP has no read timestamp; the moment this machine learns of a
        # flag is the sync that changes it. The window about to be replaced is
        # the only record of what it knew before.
        sync = re.search(r"function sync\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(sync)
        body = sync.group(1)
        self.assertIn("var previous = state.windows[accountId] || state.messages;", body)
        self.assertIn("state.windows[accountId] = state.messages;", body)
        self.assertIn("noteWindowReads(accountId, previous, state.messages)", body)
        compare = re.search(r"function noteWindowReads\(accountId, previous, messages\) \{(.*?)\n  \}",
                            SOURCE, re.S)
        self.assertIsNotNone(compare)
        self.assertIn("before[message.uid] = message.seen;", compare.group(1))
        self.assertIn("noteRead(accountId, message.uid, message.seen)", compare.group(1))
        # A merged refresh runs the same comparison for every mailbox it
        # fetches, so a read made on another device is stamped for that
        # mailbox too.
        refresh = re.search(r"function refreshMerged\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(refresh)
        self.assertIn("noteWindowReads(entry.id, previous, messages)", refresh.group(1))
        self.assertIn("if (noteWindowReads(entry.id, previous, messages)) saveLocal();",
                      refresh.group(1))

    def test_windows_hand_the_page_every_cached_window(self) -> None:
        # 今天已读 filters windows by a local mark, so the page needs the read
        # letters as well as the unread ones. The runtime answers from the
        # same cache and sync channel; it opens no connection.
        self.assertIn('case "windows":', MAIN)
        self.assertIn("func (r *repository) windows(ctx context.Context) (answer, error)", MAIN)
        self.assertIn('Windows []unreadView `json:"windows,omitempty"`', MAIN)
        self.assertIn("cacheViews(accounts, caches, nil)", MAIN)
        # loadWindows keeps only mailboxes that still exist, so a removed
        # account cannot leave rows in today's list.
        loaded = re.search(r"function loadWindows\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(loaded)
        self.assertIn("state.accounts.forEach", loaded.group(1))
        self.assertIn("state.windows = kept;", loaded.group(1))

    def test_the_read_time_is_local_and_kept_to_the_day(self) -> None:
        # "Today" is the local calendar day this machine read the letter in.
        self.assertIn("new Date(at.getFullYear(), at.getMonth(), at.getDate()).getTime()",
                      SOURCE)
        self.assertIn('readAt: value.readAt && typeof value.readAt === "object" ? value.readAt : {}',
                      SOURCE)
        self.assertIn("readAt: {}", SOURCE)
        # Older stamps can never be shown again, so saving prunes them.
        saved = re.search(r"function saveLocal\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(saved)
        self.assertIn("pruneReadAt();", saved.group(1))
        self.assertIn("function pruneReadAt()", SOURCE)
        # The runtime stores and bounds the same map; no second document, no
        # second channel.
        self.assertIn("ReadAt map[string]int64", STORE_GO)
        self.assertIn('json:"readAt"', STORE_GO)
        self.assertIn("len(local.Flagged)+len(local.Snoozed)+len(local.ReadAt)", STORE_GO)
        self.assertIn("已读时间无效", STORE_GO)
        self.assertIn("for key := range local.ReadAt", MAIN)

    def test_a_letter_fetched_after_a_quick_switch_still_updates_its_row(self) -> None:
        # Switching to the next row before the first fetch answers used to
        # drop the first letter's flags with the stale reader token. The answer
        # is cached and applied to its row before the token check decides
        # whether it may also fill the reader.
        opened = re.search(r"function openMessage\(uid\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        body = opened.group(1)
        cached_at = body.index("cachePut(data.message)")
        applied_at = body.index("setRowsSeen([uid], data.message.seen)")
        token_at = body.index("token !== state.loadToken")
        self.assertLess(cached_at, applied_at)
        self.assertLess(applied_at, token_at)

    def test_rows_can_be_picked_and_the_bar_reports_them(self) -> None:
        # ⌘ / Ctrl click toggles one row, ⇧ click takes the range from the last
        # chosen row, ⌘A takes the whole shelf, and Escape lets go. The bar is
        # the only place a batch is fired from.
        for marker in ("function togglePick(uid)", "function pickRange(uid)",
                       "function pickedUids()", "function clearPicked()",
                       "event.metaKey || event.ctrlKey", "event.shiftKey",
                       "state.anchorUid", 'id="pick-bar"', 'id="pick-count"',
                       'id="pick-read"', 'id="pick-unread"', 'id="pick-star"',
                       'id="pick-move"', 'id="pick-clear"', "已选 ",
                       "renderPickBar()"):
            self.assertIn(marker, SOURCE)
        # The pick bar follows the shelf and the query: a pick that scrolls
        # out of the list is dropped rather than acted on unseen.
        pruned = re.search(r"function renderList\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(pruned)
        self.assertIn("state.picked = kept", pruned.group(1))
        # Select-all and the batch keys sit after the picker chord and never
        # while a field has the caret.
        self.assertIn('(event.key === "a" || event.key === "A")', SOURCE)
        self.assertIn('key === "x"', SOURCE)
        self.assertIn("if (pickedUids().length) { clearPicked(); return; }", SOURCE)

    def test_the_batch_actions_are_the_common_ones(self) -> None:
        for marker in ("function markPicked(uids, seen)",
                       "function flagPicked(uids, flagged)",
                       "function snoozePicked(uids)",
                       "function movePicked(uids, folder)",
                       'ask("mark", { id: state.accountId, uids: uids',
                       "toast(seen ? \"已标为已读\" : \"已标为未读\")",
                       'ask("move", { id: state.accountId, uids: uids, folder: folder.name })',
                       "forgetMessages(uids)"):
            self.assertIn(marker, SOURCE)

    def test_the_row_menu_and_the_move_menu(self) -> None:
        # Right-clicking a row that is not picked picks it first, so the menu
        # acts on what was clicked. The folder list is fetched on demand and
        # drawn only if the menu it belongs to is still open.
        for marker in ("function openRowMenu(", "function openActionsMenu(",
                       "function openFolderMenu(", "function loadFolders(",
                       "state.menuToken", "移动到", "标为已读", "标为未读",
                       "取消标星", "放入稍后", "取消选择", "正在读取文件夹…",
                       "文件夹没有读到", "← 返回"):
            self.assertIn(marker, SOURCE)
        self.assertIn('item.addEventListener("contextmenu"', SOURCE)
        self.assertIn('document.addEventListener("mousedown"', SOURCE)
        # A move forgets the letters it moved, which gives the paging room
        # back, and reads the next letter instead of keeping a blank reader.
        self.assertIn("function forgetMessages(uids)", SOURCE)
        self.assertIn("maybeLoadOlder()", SOURCE)

    def test_the_runtime_marks_in_batches_and_moves_letters(self) -> None:
        for marker in ('case "mark":', 'case "folders":', 'case "move":',
                       '`json:"uids,omitempty"`', '`json:"folder,omitempty"`'):
            self.assertIn(marker, MAIN)
        self.assertRegex(MAIN, r"UIDs\s+\[\]uint32")
        self.assertRegex(MAIN, r"Folder\s+string")
        # A move is one MOVE when the server has it, and otherwise COPY plus
        # the flags of exactly the moved letters: a bare EXPUNGE would delete
        # whatever else was flagged \Deleted in the box.
        self.assertIn('c.caps["MOVE"]', IMAP_GO)
        self.assertIn("UID MOVE", IMAP_GO)
        self.assertIn('c.caps["UIDPLUS"]', IMAP_GO)
        # Even the EXPUNGE names the UID set it takes: the only such line in
        # the package is `UID EXPUNGE <set>`, never an unaddressed EXPUNGE.
        self.assertIn('fmt.Sprintf("UID EXPUNGE %s", set)', IMAP_GO)
        self.assertEqual(IMAP_GO.count('"EXPUNGE"'), 1)
        self.assertIn("服务器不支持移动邮件", IMAP_GO)

    def test_the_reader_can_choose_the_automatic_fetch_interval(self) -> None:
        self.assertIn('id="pref-sync"', SOURCE)
        self.assertIn("function scheduleAutoSync(", SOURCE)
        self.assertIn("scheduleAutoSync();", SOURCE)
        # Zero minutes is "only when asked": the timer is never armed.
        self.assertIn("if (!every) return;", SOURCE)

    def test_the_automatic_fetch_waits_for_an_idle_panel(self) -> None:
        # Unattended fetches stay off the hidden panel, the settings sheet and
        # a half-written search, and a refresh that changes nothing leaves the
        # open letter's scroll and selection alone.
        self.assertIn("function quietEnoughToFetch(", SOURCE)
        self.assertIn('document.visibilityState === "hidden"', SOURCE)
        self.assertIn("state.view !== \"mail\"", SOURCE)
        self.assertIn("openLetterKey()", SOURCE)
        self.assertIn('document.addEventListener("visibilitychange"', SOURCE)

    def test_the_page_offers_the_interval_set_the_runtime_accepts(self) -> None:
        store = (PACKAGE / "src" / "internal" / "store" / "store.go").read_text(
            encoding="utf-8")
        declared = re.search(r"var SyncIntervals = \[\]int\{([^}]*)\}", store)
        self.assertIsNotNone(declared)
        self.assertEqual(declared.group(1).replace(" ", ""), "0,5,15,30,60")
        self.assertIn("var SYNC_EVERY = [0, 5, 15, 30, 60];", SOURCE)

    def test_read_bodies_are_cached_for_the_chosen_term(self) -> None:
        # One lifetime set on both sides: the page draws the sheet from it and
        # the runtime refuses anything else.
        store = (PACKAGE / "src" / "internal" / "store" / "store.go").read_text(
            encoding="utf-8")
        declared = re.search(r"var BodyCacheTerms = \[\]int\{([^}]*)\}", store)
        self.assertIsNotNone(declared)
        self.assertEqual(declared.group(1).replace(" ", ""), "0,7,30,90,365")
        self.assertIn('id="pref-body-cache"', SOURCE)
        self.assertIn("var BODY_CACHE = [", SOURCE)
        self.assertIn("savePrefs({ bodyCacheDays:", SOURCE)
        self.assertIn('"bodyCacheDays":    prefs.BodyCacheDays', store)
        main = (PACKAGE / "src" / "cmd" / "mypaste-mail" / "main.go").read_text(
            encoding="utf-8")
        self.assertIn("loadCachedBody(ctx, r.client, account.ID, uid,", main)
        self.assertIn("saveCachedBody(ctx, r.client, account.ID, uid, uidValidity,", main)
        self.assertIn("Cached: true", main)
        # Turning the cache off, lowering the term and removing a mailbox all
        # take the copies with them.
        self.assertIn('if normalized.BodyCacheDays == 0 {', main)
        self.assertIn("purgeBodies(ctx, r.client, \"\")", main)
        self.assertIn("purgeBodies(ctx, r.client, id)", main)
        cache = (PACKAGE / "src" / "cmd" / "mypaste-mail" / "bodycache.go").read_text(
            encoding="utf-8")
        self.assertIn("bodyKeyPattern", cache)
        self.assertIn("entry.Validity != validity", cache)
        self.assertIn("if (data.cached) {", SOURCE)
        # A copy saved before its mark landed must paint the row read at once,
        # not wait for the list the next fetch draws.
        self.assertIn("setRowsSeen([uid], true);", SOURCE)

    def test_a_fetch_downloads_only_what_arrived(self) -> None:
        # The list window lives between fetches, so a sync above it asks the
        # server which UIDs exist and reads headers only for the new ones.
        cache = (PACKAGE / "src" / "internal" / "store" / "cache.go").read_text(
            encoding="utf-8")
        self.assertIn("type Cache struct", cache)
        self.assertIn("UIDValidity", cache)
        self.assertRegex(MAIN, r'cacheKey\s+= "cache\.json"')
        self.assertIn("store.DecodeCaches(", MAIN)
        self.assertIn("store.EncodeCaches(", MAIN)
        self.assertIn("func reconcile(", MAIN)
        self.assertIn("func fillWindow(", MAIN)
        self.assertIn("SearchSince(", IMAP_GO)
        self.assertIn("FetchFlags(", IMAP_GO)
        # The cache is a list, not a mailbox: no body text field may appear.
        message = re.search(r"type Message struct \{(.*?)\n\}", cache, re.S)
        self.assertIsNotNone(message)
        for field in ("Body", "Text", "Raw"):
            self.assertNotIn(f"\t{field} ", message.group(1))

    def test_one_chord_lists_the_mailboxes(self) -> None:
        self.assertIn('id="picker"', SOURCE)
        self.assertIn('id="picker-list"', SOURCE)
        self.assertIn('id="switch-chord"', SOURCE)
        self.assertIn("function chordFromEvent(", SOURCE)
        self.assertIn("function captureChord(", SOURCE)
        self.assertIn("function pickerKeys(", SOURCE)
        self.assertIn("savePrefs({ switchChord:", SOURCE)
        # The page and the runtime must spell the default chord the same way.
        declared = re.search(r'DefaultSwitchChord = "([^"]+)"', STORE_GO)
        self.assertIsNotNone(declared)
        self.assertIn(f'var DEFAULT_CHORD = "{declared.group(1)}";', SOURCE)
        # Clearing the chord is a supported state, not an invalid one.
        self.assertIn('NormalizeChord(prefs.SwitchChord)', STORE_GO)

    def test_the_reader_returns_to_the_last_mailbox(self) -> None:
        # The mailbox last opened is a preference: switching writes it, boot
        # reads it, and it is carried on every prefs.save so a settings change
        # does not erase the memory.
        self.assertIn("function rememberAccount(", SOURCE)
        self.assertIn("rememberAccount(nextId)", SOURCE)
        self.assertIn("ask(\"prefs.save\", { prefs: prefsPayload() })", SOURCE)
        self.assertIn("activeAccount: state.prefs.activeAccount", SOURCE)
        self.assertIn("state.prefs.activeAccount", SOURCE)
        self.assertIn('ActiveAccount string `json:"activeAccount"`', STORE_GO)
        self.assertIn('"activeAccount":    prefs.ActiveAccount', STORE_GO)
        # A value that is not an account id is dropped by the runtime rather
        # than stored and silently mismatched at boot.
        self.assertIn("accountIDPattern.MatchString(prefs.ActiveAccount)", STORE_GO)

    def test_the_unread_view_merges_the_mailbox_windows(self) -> None:
        # The merged unread view is a scope inside the reader, not a second
        # page: the rail grows one entry when there are at least two mailboxes,
        # a row names its mailbox, and the cached rows come from the local
        # windows through one action. Opening it paints those rows and then
        # fetches every mailbox, one after another.
        self.assertIn('id="all-unread"', SOURCE)
        self.assertIn("state.accounts.length < 2", SOURCE)
        self.assertIn('ask("unread")', SOURCE)
        self.assertIn('case "unread":', MAIN)
        self.assertIn("function refreshMerged(", SOURCE)
        self.assertIn("function openMergedMessage(", SOURCE)
        body = re.search(r"func \(r \*repository\) unread\(.*?\n\}", MAIN, re.S)
        self.assertIsNotNone(body)
        # The view is read from the cache and never opens a connection.
        self.assertIn("r.caches(ctx)", body.group(0))
        self.assertIn("cacheViews(accounts, caches", body.group(0))
        self.assertNotIn("connect(", body.group(0))
        # A mailbox with nothing to contribute is left out.
        views = re.search(r"func cacheViews\(.*?\n\}", MAIN, re.S)
        self.assertIsNotNone(views)
        self.assertIn("if len(messages) == 0 {", views.group(0))

    def test_opening_the_unread_view_syncs_the_mailboxes_it_covers(self) -> None:
        # Clicking 全部未读 asks for the latest mail, not only for the cache:
        # the cached rows paint at once, then every mailbox the view covers is
        # fetched in turn over the same sync channel an open mailbox uses.
        # The local read settles first, so a late cache answer cannot
        # overwrite rows a mailbox has already refreshed; leaving before the
        # sync starts calls it off.
        opened = re.search(
            r"function openAllUnread\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        body = opened.group(1)
        self.assertIn('enterMerged("allUnread");', body)
        self.assertEqual(body.count("refreshMerged()"), 1)
        self.assertLess(body.index("loadUnread()"), body.index("refreshMerged()"))
        self.assertRegex(
            body,
            r"loadUnread\(\)\.then\(function \(\) \{\s*"
            r'if \(state\.scope === "allUnread"\) refreshMerged\(\);')
        # The scope is the accounts the merged view covers — all of them, not
        # just the open mailbox — and each is fetched through the one existing
        # sync action, in turn, with the progress the band shows.
        refresh = re.search(
            r"function refreshMerged\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(refresh)
        synced = refresh.group(1)
        self.assertIn("var accounts = state.accounts.slice();", synced)
        self.assertEqual(synced.count('ask("sync", { id: entry.id })'), 1)
        self.assertIn(
            '"正在收取 " + (index + 1) + "/" + accounts.length', synced)
        self.assertIn("state.mergedRefreshing = true;", synced)
        # A failed mailbox keeps the rows it last contributed: only a
        # successful answer replaces them, and the failure is reported while
        # the other mailboxes keep being fetched.
        fetch = synced.split('ask("sync", { id: entry.id })')[1]
        self.assertLess(
            fetch.index("replaceUnreadGroup(entry, messages)"),
            fetch.index(".catch("))
        self.assertIn("failed.push(accountLabel(entry)", fetch)
        self.assertIn("state.mergedError = failed.length === 0", synced)
        self.assertIn("toast(", synced)

    def test_reading_a_merged_row_leaves_the_view_where_it_is(self) -> None:
        # Reading a row of 全部未读 is not a navigation: the merged view stays
        # the current scope and only that row changes. A row of the mailbox
        # already open opens at once; another mailbox's row makes that
        # mailbox the open one and reads the letter by its own id, so one
        # click fills the reader instead of waiting for that mailbox's
        # whole window and flashing the empty view.
        opened = re.search(
            r"function openMergedMessage\(accountId, uid\) \{(.*?)\n  \}",
            SOURCE, re.S)
        self.assertIsNotNone(opened)
        body = opened.group(1)
        self.assertNotIn('state.scope = "account"', body)
        self.assertNotIn('state.shelf = "unread"', body)
        self.assertNotIn("holdShelf", body)
        self.assertIn("selectAccount(accountId);", body)
        self.assertIn("openMessage(uid);", body)
        self.assertNotIn("pendingOpen", body)
        # The row carries the mailbox it was listed under into the click. The
        # same row serves the search list, whose own opener takes the hit.
        self.assertIn("(open || openMergedMessage)(row.account, message.uid)",
                      SOURCE)
        self.assertIn(
            "openMergedMessage(rows[index].account, rows[index].message.uid)",
            SOURCE)

    def test_one_click_reads_a_merged_row_without_the_empty_view(self) -> None:
        # A click in 全部未读 must show the loading state at once and fetch the
        # letter itself. Waiting for the mailbox's sync left the empty
        # "选中一封信" view on screen until the whole window arrived.
        self.assertNotIn("pendingOpen", SOURCE)
        opened = re.search(
            r"function openMergedMessage\(accountId, uid\) \{(.*?)\n  \}",
            SOURCE, re.S)
        self.assertIsNotNone(opened)
        foreign = opened.group(1).split("accountId !== state.accountId")[1]
        self.assertLess(foreign.index("selectAccount(accountId);"),
                        foreign.index("openMessage(uid);"))
        # A mailbox window that does not list the merged letter must not close
        # it; the reader follows the row the person chose.
        synced = re.search(r"function sync\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(synced)
        self.assertIn('if (state.scope === "account") {', synced.group(1))
        self.assertIn("state.readerState = \"idle\";", synced.group(1))

    def test_a_slow_answer_never_paints_another_mailbox(self) -> None:
        # Each fetch is tagged with the mailbox that started it and its answer
        # is dropped once the selection moved. Without that guard a slow sync
        # for 甲 landed under 乙, and the merged row the person clicked opened
        # a letter from the wrong mailbox.
        synced = re.search(r"function sync\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(synced)
        body = synced.group(1)
        self.assertIn("var accountId = state.accountId;", body)
        self.assertIn("var token = ++state.syncToken;", body)
        self.assertEqual(
            body.count("if (token !== state.syncToken || "
                       "accountId !== state.accountId) return;"), 2)
        self.assertIn('state.scope === "account" && state.readerState === "idle"',
                      body)
        switched = re.search(
            r"function selectAccount\(nextId\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(switched)
        self.assertIn("state.syncToken += 1;", switched.group(1))
        self.assertIn("state.loadToken += 1;", switched.group(1))
        self.assertIn("state.syncing = false;", switched.group(1))
        opened = re.search(
            r"function openMessage\(uid\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("var accountId = state.accountId;", opened.group(1))
        # The fetch's answer, the mark that opened an uncached letter and the
        # mark a cached letter still needs are all dropped after a switch: the
        # letter belongs to the mailbox that asked for it.
        self.assertEqual(
            opened.group(1).count(
                "if (accountId !== state.accountId) return;"), 3)

    def test_each_merged_row_is_updated_where_it_is_listed(self) -> None:
        # The merged view keeps its own message objects; reading a letter must
        # reach that copy or its row stays under 全部未读 after the count has
        # dropped. A letter that is already read when the view is built is
        # left out of it too.
        self.assertIn("function unreadMessage(accountId, uid)", SOURCE)
        seen = re.search(
            r"function setRowsSeen\(uids, seen\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(seen)
        self.assertIn("unreadMessage(state.accountId, uid)", seen.group(1))
        loaded = re.search(r"function loadUnread\(\) \{(.*?)\n  \}",
                           SOURCE, re.S)
        self.assertIsNotNone(loaded)
        self.assertIn("unreadMessage(state.accountId, state.message.uid)",
                      loaded.group(1))

    def test_a_read_merged_row_keeps_its_place_and_highlight(self) -> None:
        # Reading a row of 全部未读 must behave like reading one on a shelf:
        # the row keeps its place, loses its unread marks, and stays the
        # highlighted current row. An unread answer rebuilt after a mailbox
        # switch keeps it too, and only the unread rows are counted.
        rows = re.search(r"function unreadRows\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(rows)
        self.assertNotIn("message.seen ||", rows.group(1))
        self.assertIn("laterIn(group.account, message.uid)", rows.group(1))
        self.assertIn("state.mergedHeld", rows.group(1))
        node = re.search(
            r"function mergedRowNode\(row, read, open, selectedKey\) "
            r"\{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(node)
        self.assertIn('message.seen ? "row" : "row unread"', node.group(1))
        self.assertIn('if (!message.seen) side.appendChild(node("span", "dot"))',
                      node.group(1))
        # The click names the row as the current one, and a read during the
        # visit is held so a rebuilt window cannot drop it from under the
        # reader.
        opened = re.search(
            r"function openMergedMessage\(accountId, uid\) \{(.*?)\n  \}",
            SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("state.mergedSelectedKey = mergedKey(accountId, uid)",
                      opened.group(1))
        self.assertIn("function holdUnread(accountId, message)", SOURCE)
        self.assertIn("holdUnread(state.accountId, merged)", SOURCE)
        self.assertIn("state.mergedHeld = {};", SOURCE)
        # Counts follow what is still unread, not the held rows.
        self.assertIn("function unreadCount(rows)", SOURCE)
        self.assertIn("unreadCount(unreadRows())", SOURCE)
        self.assertIn("today ? rows.length : unreadCount(rows)", SOURCE)
        # Escape closes the letter first and only then leaves the view; it
        # never opens (and so reads) a letter on the way out.
        self.assertIn('if (state.readerState !== "idle") { clearReader(); return; }',
                      SOURCE)
        left = re.search(r"function closeMerged\(\) \{(.*?)\n  \}",
                        SOURCE, re.S)
        self.assertIsNotNone(left)
        self.assertNotIn("openMessage(", left.group(1))

    def test_search_covers_every_mailbox_and_asks_the_server(self) -> None:
        # The box used to filter the open mailbox's loaded window, so a letter
        # outside it was never found — the page now paints cached hits from
        # every mailbox and asks the runtime, which runs an IMAP search in
        # each one and keeps the newest hits.
        self.assertIn(
            'if (state.query.trim()) { renderSearchList(); return; }', SOURCE)
        self.assertIn('ask("search", { query: query, scope: state.searchScope })',
                      SOURCE)
        self.assertIn("function localSearchRows(query)", SOURCE)
        self.assertIn("overviewMessages(entry.id)", SOURCE)
        # The box belongs to the window: it sits in the band, and the picker
        # inside it narrows the search to one mailbox without changing what
        # the rail shows. The rail's foot stays the account switcher alone.
        band = re.search(r'<header class="band">(.*?)</header>', SOURCE, re.S)
        self.assertIsNotNone(band)
        self.assertIn('id="search"', band.group(1))
        self.assertIn('id="search-scope"', band.group(1))
        # The box is a visitor: the band shows an icon, the field expands only
        # once it is asked for.
        self.assertIn('id="search-toggle"', band.group(1))
        self.assertIn('<div class="band-search" id="band-search" hidden>',
                      band.group(1))
        self.assertIn("els.searchToggle.addEventListener(\"click\", openSearch)",
                      SOURCE)
        self.assertIn("els.bandSearch.hidden = !state.searchOpen", SOURCE)
        # Opening it under a mailbox starts on that mailbox; the merged and
        # overview views already cover every mailbox.
        scoped = re.search(
            r"function defaultSearchScope\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(scoped)
        self.assertIn('state.scope === "account" && state.accountId',
                      scoped.group(1))
        opened = re.search(r"function openSearch\(\) \{(.*?)\n  \}", SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("state.searchScope = defaultSearchScope();",
                      opened.group(1))
        list_pane = re.search(r'<section class="list-pane">(.*?)</section>',
                              SOURCE, re.S)
        self.assertIsNotNone(list_pane)
        self.assertNotIn('id="search"', list_pane.group(1))
        foot = re.search(r'<div class="rail-foot">(.*?)</div>\s*</nav>', SOURCE, re.S)
        self.assertIsNotNone(foot)
        self.assertIn('id="account-btn"', foot.group(1))
        self.assertNotIn('search', foot.group(1))
        # The picker's own state is sent with the query and filters both the
        # cached hits and the runtime's answer.
        scoped = re.search(r"function localSearchRows\(query\) \{(.*?)\n  \}",
                           SOURCE, re.S)
        self.assertIsNotNone(scoped)
        self.assertIn("entry.id !== state.searchScope", scoped.group(1))
        self.assertIn("group.account !== state.searchScope", SOURCE)
        self.assertIn('els.searchScope.addEventListener("change"', SOURCE)
        found = re.search(
            r"function serverSearchRows\(groups, query\) \{(.*?)\n  \}",
            SOURCE, re.S)
        self.assertIsNotNone(found)
        # A mailbox that could not be asked keeps its cached hits and reports
        # why; its failure never takes the list away.
        self.assertIn("group.error", found.group(1))
        self.assertIn("searchRowsOf(group.account, entry,\n          "
                      "overviewMessages(group.account), query)",
                      found.group(1))
        self.assertIn('case "search":', MAIN)
        self.assertIn("return repo.search(ctx, asked.Query, asked.Scope)", MAIN)
        self.assertIn('"CHARSET UTF-8 TEXT "', IMAP_GO)
        self.assertIn('c.search(ctx, "TEXT "+quoted)', IMAP_GO)
        # Opening a hit from another mailbox makes it the open one and reads
        # the letter by its own id; the search list stays as it was.
        opened = re.search(
            r"function openSearchMessage\(accountId, uid\) \{(.*?)\n  \}",
            SOURCE, re.S)
        self.assertIsNotNone(opened)
        self.assertIn("selectAccount(accountId);", opened.group(1))
        self.assertIn("openMessage(uid);", opened.group(1))
        self.assertNotIn("state.query =", opened.group(1))
        # One answer per keystroke burst: an answer to a query that has since
        # been retyped is dropped rather than painted under the new one.
        self.assertIn("if (stamp !== search.stamp) return;", SOURCE)
        # The search list never asks for older mail from the mailbox window.
        older = re.search(r"function maybeLoadOlder\(\) \{(.*?)\n  \}",
                          SOURCE, re.S)
        self.assertIsNotNone(older)
        self.assertIn("if (state.query.trim()) return;", older.group(1))

    def test_the_translation_is_asked_for_one_letter_at_a_time(self) -> None:
        # Translation rides on the host proxy: the manifest names both hosts,
        # the runtime asks for the preferred service from the preferences and
        # falls back to the other one, and the page keeps every answer in
        # memory only — never in private storage. A letter is translated only
        # when the person presses 翻译 (or T) for that letter; there is no
        # bulk switch anywhere.
        self.assertEqual(MANIFEST["runtime"].get("networkHosts"),
                         ["translate.googleapis.com",
                          "api.mymemory.translated.net",
                          "index-translate.bilibili.com"])
        self.assertIn("network.outbound", MANIFEST["capabilities"])
        self.assertIn("network.outbound", MANIFEST["commands"][0]["capabilities"])
        translate_go = (PACKAGE / "src" / "internal" / "translate" /
                        "translate.go").read_text(encoding="utf-8")
        self.assertIn("translate.googleapis.com", translate_go)
        self.assertIn("api.mymemory.translated.net", translate_go)
        bilibili_go = (PACKAGE / "src" / "internal" / "translate" /
                       "bilibili.go").read_text(encoding="utf-8")
        self.assertIn("index-translate.bilibili.com", bilibili_go)
        gate = re.search(r"func \(r \*repository\) translate\(.*?\n\}", MAIN, re.S)
        self.assertIsNotNone(gate)
        self.assertIn("prefs.TranslateService", gate.group(0))
        self.assertNotIn("prefs.Translate ", gate.group(0))
        self.assertIn("translate.Block(", gate.group(0))
        self.assertNotIn("r.client.Write", gate.group(0))
        # The page draws one quiet line under each block, only while that
        # letter's toolbar switch is on, and offers the service choice in the
        # settings sheet.
        self.assertIn('id="tool-trans"', SOURCE)
        self.assertIn('id="pref-trans-service"', SOURCE)
        self.assertIn("function toggleTranslation(", SOURCE)
        self.assertIn("function isTranslated(", SOURCE)
        self.assertIn("function addTranslation(", SOURCE)
        self.assertIn('node("div", "mail-trans', SOURCE)
        self.assertIn("translateService: state.prefs.translateService", SOURCE)
        # The bulk on-switch of 1.1.9 is gone: no other read of a bare
        # "translate" preference survives in the page.
        self.assertIsNone(re.search(r"prefs\.translate(?!Service)", SOURCE))
        self.assertNotIn('id="pref-translate"', SOURCE)
        # The services the page offers are the ones the runtime accepts.
        services = re.search(r"var TRANS_SERVICES = \[(.*?)\];", SOURCE, re.S)
        self.assertIsNotNone(services)
        offered = re.findall(r'id: "([a-z]+)"', services.group(1))
        declared = re.search(r"var Services = \[\]string\{([^}]*)\}", translate_go)
        self.assertIsNotNone(declared)
        self.assertEqual(offered, re.findall(r'"([a-z]+)"', declared.group(1)))

    def test_the_compat_services_keep_their_keys_in_the_host(self) -> None:
        # A compatible service is one the reader names: its address is a
        # configuredHosts setting, and its key is a secret tied to that key
        # (D-1031, D-1185). The runtime receives only the non-secret settings;
        # the page never sees a key at all.
        self.assertEqual(MANIFEST["runtime"].get("configuredHosts"),
                         ["openaiurl", "claudeurl"])
        settings = {setting["key"]: setting for setting in MANIFEST["settings"]}
        self.assertLessEqual(len(settings), 8)
        for key in ("openaiurl", "claudeurl"):
            self.assertEqual(settings[key]["type"], "string")
            self.assertLessEqual(settings[key]["maxLength"], 256)
        # The request path is the reader's own too, but it is a plain string:
        # only the address is a configured destination, and the host compares
        # the request's origin, never its path (D-1189).
        for key in ("openaipath", "claudepath"):
            self.assertEqual(settings[key]["type"], "string")
            self.assertEqual(settings[key]["default"], "")
            self.assertLessEqual(settings[key]["maxLength"], 256)
            self.assertNotIn(key, MANIFEST["runtime"]["configuredHosts"])
        translate_go = (PACKAGE / "src" / "internal" / "translate" / "compat.go").read_text(
            encoding="utf-8")
        for key in ("openaipath", "claudepath"):
            self.assertIn(key, translate_go)
        self.assertEqual(settings["openaikey"]["type"], "secret")
        self.assertEqual(settings["openaikey"]["host"], "openaiurl")
        self.assertEqual(settings["claudekey"]["type"], "secret")
        self.assertEqual(settings["claudekey"]["host"], "claudeurl")
        self.assertEqual(settings["claudekey"].get("header"), "x-api-key")
        # The runtime only ever reads the address and the model from its
        # settings; neither a secret's key nor its value is named in the code
        # that ships. (The test file names one to prove it is not forwarded.)
        for name in ("src", "cmd"):
            for path in (PACKAGE / name).rglob("*.go"):
                if path.name.endswith("_test.go"):
                    continue
                text = path.read_text(encoding="utf-8")
                self.assertNotIn("openaikey", text, path)
                self.assertNotIn("claudekey", text, path)

    def test_the_shipped_pages_are_the_build_of_the_sources(self) -> None:
        shared = hashlib.sha256(
            (PACKAGE / "src" / "shared" / "page_bridge.js").read_bytes()).hexdigest()
        for name in PAGES:
            built = BUILT_PAGES[name]
            digest = hashlib.sha256((PACKAGE / "src" / name).read_bytes()).hexdigest()
            self.assertIn(f"sha256={digest}", built, name)
            # Both pages include the shared bridge, and its digest is in the
            # header so a page built before the bridge changed is caught.
            self.assertIn("src/shared/page_bridge.js", built, name)
            self.assertIn(f"sha256={shared}", built, name)
            self.assertIn("edit the sources, not this file", built, name)
            self.assertLess(len(built.encode("utf-8")), 256 * 1024,
                            f"{name}: the host reads a menu page under 256 KiB")
            self.assertEqual(built.count("<style>"), 1, name)
            self.assertEqual(built.count("<script>"), 1, name)
        # The minifier must keep the protocol strings the host matches on.
        for marker in ('type:"ready"', '"com.mypaste.mail"', '"mail.call"'):
            for name in PAGES:
                self.assertIn(marker.replace(" ", ""),
                              BUILT_PAGES[name].replace(" ", ""), name)


class DependencyTests(unittest.TestCase):
    def test_the_module_adds_the_html_parser_and_the_text_decoder(self) -> None:
        # x/net/html is the from-spec parser the letter's document is rebuilt
        # from. A hand-written scanner in front of a sanitizer is how mail
        # readers get bypassed; the parser plus an allowlist is the shape the
        # mainstream clients use.
        requires = re.findall(r"^(?:require\s+)?(golang\.org/x/\S+) v", GO_MOD, re.M)
        self.assertEqual(sorted(requires), ["golang.org/x/net", "golang.org/x/text"])
        self.assertIn("go 1.27.1", GO_MOD)
        self.assertIn("CGO_ENABLED", (ROOT / "scripts" / "build-official.py").read_text(
            encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
