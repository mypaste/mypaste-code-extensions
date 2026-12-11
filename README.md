# MyPaste Code Extensions

English · [简体中文](README.zh-CN.md)

Independent code formatting and sync extensions for
[MyPaste](https://github.com/zhanghuid/mypaste-go).

This repository is intentionally separate from the MyPaste app. Extensions are
local `.mypaste-plugin` packages that a user installs explicitly and grants
capabilities to one manifest digest at a time. Nothing here auto-updates,
auto-runs, downloads code at runtime, or writes the clipboard directly.

## Repository layout

| Path | What lives there |
| --- | --- |
| `plugins/` | Installable packages, one directory per plugin ID. |
| `sources/` | Companion plugins another runtime loads, not MyPaste packages: `ypm-plugin-luoxue` is the YesPlayMusic plugin the music extension installs by URL. |
| `servers/` | Server components with their own Go module; `mypaste-relay` is the ferry relay. |
| `dist/` | The marketplace feed source: `index.json`, the current archive and checksum per package, and `dist/archive/` for retired ones. |
| `scripts/` | Build, packaging and publishing, each rule with one owner. |
| `tests/` | Python suite over the packages, the feed and the pages. |

Source of truth is the private working repository; `mypaste/mypaste-code-extensions`
is its public mirror, and a release publishes to both in that order.

## Packages

Every package speaks MyPaste plugin protocol v3. v3 has two roles:

- **Surface** — has UI. It ships one page and draws its own interface, reaching
  the host only through the surface bridge. A surface runs no process unless
  its manifest also declares a `runtime` — code-edit does, for its built-in
  formatting.
- **Capability** — no UI, only commands. The host shows the commands that
  declare a placement, and surfaces reach the rest through the registry.

Every manifest also declares `kind` (`"ui"` or `"command"`), naming the role
the package was built for. The packaging scripts reject a manifest whose `kind`
disagrees with its shape, and the feed (`dist/index.json`) carries the field.

This repository holds:

- **Script capability packages** (`plugins/mypaste.*`) — run-script extensions
  packaged by `scripts/package.py` from plain source; see the language table
  below.
- **Binary capability packages** (`plugins/com.mypaste.ferry`,
  `plugins/com.mypaste.link-mime`) — compiled Go programs built by
  `scripts/build-official.py`.
- **Settings-page packages** (`plugins/com.mypaste.sync`,
  `plugins/com.mypaste.hosts`, `plugins/com.mypaste.data-settings`,
  `plugins/com.mypaste.data-stats`, `plugins/com.mypaste.extract`,
  `plugins/com.mypaste.hoppscotch`, `plugins/com.mypaste.mail`,
  `plugins/com.mypaste.music`, `plugins/com.mypaste.colors`) — a
  `panel.html` written as `src/panel.html` and shipped minified (the host
  reads a menu page under 256 KiB), plus a compiled Go runtime for sync,
  hosts, extract, hoppscotch, mail, music and colors; built by
  `scripts/build-official.py` after `scripts/build-surfaces.mjs`.
  `plugins/com.mypaste.url-tool` is the same shape without a runtime, and its
  page is bundled from `src/panel.html` and `src/main.ts` by the package's own
  `scripts/build.mjs` and committed.
- **Run-script bridge packages** (`plugins/com.mypaste.boards`,
  `plugins/com.mypaste.saved-searches`, `plugins/com.mypaste.backup-scheduler`)
  — a manifest and a shell entrypoint that forwards one closed host call; the
  host owns the data, dialogs and every write. Built by
  `scripts/build-official.py` (`"script": True`) and shipped verbatim.
- **Surface packages** (`plugins/com.mypaste.calculator`,
  `plugins/com.mypaste.code-card`, `plugins/com.mypaste.code-edit`,
  `plugins/com.mypaste.diff-view`, `plugins/com.mypaste.httpstat`,
  `plugins/com.mypaste.image-edit`, `plugins/com.mypaste.json`,
  `plugins/com.mypaste.sql`, `plugins/com.mypaste.timestamp`,
  `plugins/com.mypaste.translate`,
  `plugins/com.mypaste.link-inspector`,
  `plugins/com.mypaste.response-inspector`) — a page of their own; code-edit,
  httpstat, response-inspector and translate also ship a runtime with internal
  commands, calculator, json and sql bundle their engines into the page,
  link-inspector calls the link detector through the registry and renders what
  it finds; see "Surface packages" below.
- **Official packages** (`plugins/com.mypaste.*`) — the binaries and surfaces
  above, built by `scripts/build-official.py`; see "Official packages" below.
  `scripts/official_packages.py` is the single owner of the list;
  `scripts/package.py` never packages or validates them.

### Script capability packages

Each language has one formatting package:

| Language | Formatting |
| --- | --- |
| PHP | `mypaste.format-php` |
| JSON | `mypaste.format-json` |
| JavaScript | `mypaste.format-javascript` |
| TypeScript | `mypaste.format-typescript` |
| HTML | `mypaste.format-html` |
| Python | `mypaste.format-python` |
| Go | `mypaste.format-go` |
| Rust | `mypaste.format-rust` |

Each requests only `entity.read`. Formatting answers with text and never writes
the clipboard. It cannot read history, use files, reach the network, or spawn
arbitrary commands. It declares no `placement`, so the host never shows it
directly: a surface integrates it through the registry, and a language is the
package's own internal concept — the host never infers one. Syntax highlighting
is no longer a capability package: the code-edit, code-card and SQL surfaces
render it with their own tokenizers (see "Surface packages").

## Manifest version 3

Every manifest is `"manifestVersion": 3`, and every command declares the entity
forms it acts on:

```json
"commands": [{
  "id": "format",
  "title": "格式化 JSON",
  "forms": ["text"],
  "output": ["text"],
  "capabilities": ["entity.read"]
}]
```

`forms` uses the host's entity tree: `text` (`plain`, `rich`), `link`, `color`,
`media` (`image`, `audio`, `video`) and `file` (`document`, `archive`,
`folder`, `other`). A declaration matches its whole subtree, so `text` covers
plain and rich text.

`output` names what the command produces; the host uses it to decide whether
the result can be saved or copied. It defaults to `forms`.

`capabilities` on a command names the services that one command needs. The host
checks it before handing the command the entity, and a surface invocation
passes its buffer as pipe input — so every formatter repeats `entity.read`
here. It narrows the package grant and never widens it.

`placement` names where the host itself shows the command:

| placement | where it appears |
| --- | --- |
| `palette` | the Cmd+K command palette |
| `card-action` | the card/preview action row for the current entity |
| `trigger` | a background trigger (host D-1024), no interface |

A command may omit `placement`: it is then a **pure capability**, which the
host never shows and only surfaces reach through the registry (0/1/N, keyed by
entity type alone).

`kind` is `"ui"` for a package that ships a `surface` and `"command"`
otherwise. A manifest may omit it — the host derives it from the shape — but
when present it must agree. A `ui` package may additionally declare a
`runtime` and internal commands with no `placement`; the runtime speaks the v2
line protocol, and only that package's own surface can see or invoke those
commands.

Capabilities use the host's closed service list and should ask for the least
one that does the job: `entity.read`, `entity.save`, `copy`, `clipboard.write`,
`entry.payload`, `secret.read`, `network.outbound`, `network.managed`,
`storage.plugin`, `companion.read`, `backup.schedule`, `boards.control`,
`saved-searches.control`, `backup.sync`, `data.read`, `asset.read`,
`settings.data`. `surface.network` is the one official-only page grant: it
widens that package's own surface document so it can load the content it
renders (myPaste D-1100). `network.inspect` is an official-only host service:
the host fetches one public HTTPS address the user typed and answers with its
status, response headers, redirect chain and certificate summary (myPaste
D-1131). `network.managed` is declared beside `network.outbound`: one request
may name its own destinations, checked per call (32 at most), while the host
stays the only proxy (myPaste D-1297).

A command the host drives declares a closed `role` on a `trigger` command:
`board-membership`, `board-create`, `board-update`, `board-delete`,
`board-export`, `saved-search-create`, `saved-search-update`,
`saved-search-delete` or `backup-run`, with the capability that role requires.
The host resolves these by role, never by command ID (myPaste D-1096), so a
command may be renamed without breaking its bridge.

`scripts/package.py` rejects a package whose commands omit or misuse these
fields, or whose manifest still names v2 vocabulary (`surface: "editor"`,
`appliesTo`, `global`, `menus`, `workbench`, `languages`), so an unreadable
declaration fails the build instead of shipping.

## Surface packages

`com.mypaste.calculator`, `com.mypaste.code-card`, `com.mypaste.code-edit`,
`com.mypaste.diff-view`, `com.mypaste.httpstat`, `com.mypaste.image-edit`,
`com.mypaste.json`, `com.mypaste.timestamp`, `com.mypaste.link-inspector`,
`com.mypaste.translate` and `com.mypaste.response-inspector` ship a page of
their own. Code-edit additionally ships a runtime and internal commands for its
built-in formatting (3.3.0); httpstat ships a Go runtime that makes the one
request it times (see "HTTP timing" below). Json
(3.3.1) is surface-only: Prettier's standalone build plus the babel and estree
plugins are bundled into the page, so it formats, converts and filters in the
document with no Node and no runtime. Its workbench is two columns: the entry as
it arrived sits read-only on the left, and every result (beautify on open,
minify, escape, XML, TypeScript, a filter result, a paste conversion) lands in
the right pane, so the original is never rewritten and never covered by its own
result. Calculator (1.1.0) is surface-only too: the entry seeds a scratch sheet,
every row is evaluated in order in the document (see "Calculator" below), and
copying or saving the sheet still goes through the host. The same document is
also a settings-menu page and a ⌘K launcher row: opened from there it starts
blank, a copy records the result as a new entry, and saving is not offered
because the menu channel answers no save.
Link-inspector is surface-only too: it invokes `com.mypaste.link-mime`
through the registry and then renders the link with the element its MIME calls
for (see "Link type" below).
Httpstat (1.0.0) is the other way round: its page ships with a Go runtime, and
the runtime makes the request the page times, so the phases the browser hides
across origins stay measurable (see "HTTP timing" below).
Response-inspector (1.0.0) also ships a Go runtime, but the one request belongs
to the host: a sandboxed page cannot read a foreign response's headers and has
no API for any certificate, so the runtime asks the host through
`network.inspect`, which enforces the SSRF rules once for every caller (see
"Response headers and certificate" below).
Translate (1.0.0) is a page with a runtime too: the page owns the bilingual
layout and the word card, and the runtime sends source paragraphs — nothing
else — to translate.googleapis.com through the host's `network.outbound` proxy
(see "Translation" below).
The host reads a surface document up to 1 MiB (D-1091 in the host repository),
which every built page fits. The others run no process:

```json
"surface": {
  "entry": "preview.html",
  "forms": ["text"],
  "role": "open",
  "chrome": "page"
}
```

`forms` names the entities the surface adapts, and `role` is one of:

- `open` — the target of "open this entity" (a double-click on a card when this
  surface is the chosen default). Code-card (6.3.0), calculator, code-edit,
  diff-view, httpstat, image-edit, json, timestamp, link-inspector, translate
  and response-inspector declare it.
- `preview` — drawn into the dock's card preview. No package declares it today:
  code-card drew it until 6.0.0 and now opens as a page of its own.

`chrome` is optional, and only an `open` surface may set `"page"`: the page
draws the whole card, so the host hides its own header and footer and the page
closes through the bridge's `close` request. Omitting it keeps the host card
(`"host"`). Code-card (6.3.0), code-edit (3.7.2), diff-view (3.2.2), httpstat
(1.0.1), json (3.3.1), link-inspector (1.0.1), timestamp (1.1.0), translate
(1.0.0) and response-inspector (1.0.2) declare `"page"`; image-edit keeps the
host card.

### Calculator

`com.mypaste.calculator` (1.1.0) opens a text entry as a calculation scratch
sheet. It is surface-only: `src/evaluate.ts` is the whole engine, bundled into
`preview.html` beside `src/main.ts`, so no process, no network and no other
entry are involved.

The page has two mounts (host D-1234). A text entry opens it with the sheet
already written; the settings-window menu and the dock's `Ctrl+Alt+K` open the
same document with an empty sheet, so a calculation can start without a record
first. The menu channel has no save, so the save button is not drawn there: a
copy is what turns a menu sheet into a new entry, and the status line says so.

Every line is evaluated against one scope, in order:

- a blank line, or a line starting with `#` or `//`, is a note; an inline `#`
  or `//` starts a comment;
- `name = expression` defines a variable, and later rows may use it (`单价 = 12.5`,
  `单价 * 3`); names may be Chinese and are case-sensitive; built-in names
  cannot be assigned;
- `ans` is the previous row's value, so a sheet reads like a running total;
- a failing row keeps its message on its own row: it defines no name and does
  not stop the rows below it.

The syntax is `+ - * / ^` (`**` and `× ÷ −` work too), parentheses, implicit
multiplication (`2(3+4)`, `2pi`), `%` and `°`. A trailing `%` is one hundredth;
on the right of `+` or `-` it is that share of the left side, the way a pocket
calculator reads it (`200 + 10%` is 220). A trailing `°` converts degrees to
radians (`sin(90°)` is 1). Functions: `abs sqrt cbrt sign floor ceil trunc round
min max hypot pow mod log ln log2 exp sin cos tan asin acos atan atan2`;
constants: `pi` (`π`), `e`, `tau`.

Results are shown grouped (`1,234,567`) and copied plain (`1234567`), and a
value outside `1e-6`–`1e15` switches to exponential form. Enter adds a row,
↑/↓ move between rows, Backspace on an empty row removes it, ⌘B adds a note row,
⌘⏎ carries the current result into the next row, ⌘C copies the focused row's
result (when nothing is selected), ⌘S saves and ⌘R clears. Clicking a result
copies it.

Copying and saving go through the bridge — the host owns the clipboard and the
database — and the page asks to save the whole sheet as one new text entry titled
计算稿纸. The sheet itself lives in the open document, like a real piece of
scratch paper: the sandboxed page has no storage of its own, so it is not
restored when the card is closed (save first to keep it).

### Link type

`com.mypaste.link-inspector` and `com.mypaste.link-mime` are the two halves of
one feature, and show the composition path of v3: the detector is a binary
package with no `placement`, so the host lists it to no menu and calls it only
when another surface asks. The inspector opens a `link` entry, asks the
registry which capabilities adapt links, finds the detector's `{pluginId,
commandId}` pair in that answer, and invokes it with the link text. It never
composes the id itself; a missing or disabled detector is a visible state on
the page, not a failed call.

The detector infers the MIME type offline, from what the URL itself says, in
this order: a `data:` URL's own media type, the scheme (`mailto:` →
`message/rfc822`, `magnet:` → `application/x-bittorrent`), the path extension
(`.png` → `image/png`, `.docx` → the OOXML wordprocessing type), a known host
only when no extension was recognized, a filename hint in the query
(`?filename=…`, `?format=…`), and finally the page default for `http(s)` or
`application/octet-stream` for `file:`. Types, hosts, schemes and their labels
live in one data file (`src/internal/linkmime/mime-types.json`), embedded into
the binary; the Go code owns precedence and the result document. It does not
fetch the link: `network.outbound` only reaches declared hosts, and a guess
from the URL is what can honestly be offered without one. The result carries
`confidence` and an `evidence` list, and the page renders those words through
its own lookup tables — a changed or newer document is refused whole rather
than half-painted.

Once the type is known the inspector renders it. It declares the host's
official-only `surface.network` capability (host D-1100), which widens this one
surface document's policy — no other page, menu or plugin path changes — so the
page can load the link itself. Images, video and audio go to the browser's own
`<img>`, `<video>` and `<audio>` elements, `data:` content is decoded locally
and never touches the network, and JSON, XML, HTML, CSV and other text is
fetched, formatted and painted as text: JSON is indented when it parses, HTML
is shown as source and never executed, and every document is capped at 200,000
characters. A PDF or an archive has no in-page renderer, a cross-origin JSON
endpoint may refuse the read (CORS), and an unreachable host may time out;
each of those replaces the stage with a card that names the attempt and the
reason, plus a retry and a copy-link action. Before choosing any of those
renderers the page asks the server what it is about to send: one `HEAD` reads
`Content-Type`, and when the header names a different type — an extensionless
path the detector could only call a web page, for example — the measured type
wins and the link is rendered as what it actually is. The preview header shows
the measured type beside the renderer, so a disagreement between the guess and
the server stays visible; a server that refuses `HEAD` or blocks the
cross-origin read leaves the detection in place. The detector still never
fetches anything: the two halves stay separate, and only the page that was
asked to show a link does.

### HTTP timing

`com.mypaste.httpstat` (1.0.1) opens a link entry as a timing report: one GET,
then the phases of that request drawn as a waterfall, listed as a table and
kept as response headers. The diagram is the terminal's, made a component: each
span's name and duration sit above its stretch of the bar, and the cumulative
marks (解析完成 / 握手完成 / 开始响应 / 总计) hang underneath on dashed guides at
the boundary each one closes, so a phase's end can be read without adding the
numbers up. A fresh report draws itself in: each span grows into its place on
the bar, and each mark drops in as the bar reaches its boundary; a resize
redraws without replaying it, and a reduced-motion preference skips the
reveal. It is the runtime shape, like code-edit: the page
owns the whole card, and the measurement happens in the package's Go binary,
reached through the package's internal `probe` command, which has no
`placement` and is reachable only from this surface (D-1084).

The request is made by the runtime because the browser cannot answer the
question: Resource Timing hides DNS, connect and TLS for a cross-origin
response without `Timing-Allow-Origin`, so a page-side `fetch` would time only
its own queueing. Go's `net/http/httptrace` reports every hop instead, and the
report carries `dns`, `connect`, `tls`, `server`, `transfer` and `total` plus
the cumulative `namelookup`, `pretransfer` and `starttransfer` marks — the same
clock curl prints. Redirects are not followed (`CheckRedirect` returns
`ErrUseLastResponse`): the timings belong to the address that was asked, and a
3xx shows its own status and `Location`. Bodies are drained up to 8 MiB so the
transfer figure is a real one, the whole request is bounded by 8 seconds (less
than the host's 10-second budget for a non-first-party invocation), keep-alives
and automatic compression are off so the numbers are not flattered by a warm
connection, and the body itself is never kept or shown.

The page never loads a subresource and declares no `surface.network`, so it
keeps the host's closed policy; the Go process is the only thing that opens a
socket, and it opens exactly one, to the address in the entry. What the page
draws comes back as JSON through the command's `output`: the URL may be edited
and re-timed, and copying the report goes through the host's clipboard service
like every other surface.

### Response headers and certificate

`com.mypaste.response-inspector` (1.0.2) opens a link entry as an inspection
report: the status the server really returned, every response header, the
redirect chain, and the TLS version, cipher suite and certificate chain. The
top row reads as tiles — status, protocol, duration, header count, redirect
count, TLS version — the final address sits under them when a redirect moved
it, the headers are a ruled table, and each certificate is a card with its
common name, role, validity window, key and SHA-256 fingerprint.

The page cannot produce this itself: CORS exposes only a handful of safe
response headers to a cross-origin `fetch`, and no browser API reports a
certificate. Unlike httpstat, the runtime does not own the socket either — the
question is about what a server sends, not how long it took, so the host makes
the one request through `network.inspect` (myPaste D-1137, D-1169) and the
runtime's internal `inspect` command, which has no `placement` and is reachable
only from this surface, forwards the address it was given. The host accepts one
`https://` address, resolves it and pins the address it dials (so a second DNS
answer cannot redirect it), dials the port the address names, reaches the
person's own network — loopback, private, link-local and carrier-grade NAT —
as well as public hosts, revalidates every redirect hop, reads no body, keeps
at most 32 KiB of headers and stops after 8 seconds.

A certificate that fails verification is part of the answer, not an error: the
host completes the handshake, verifies the chain against the system roots and
the presented intermediates itself, and returns the host's own reason beside
`verified: false`, so an expired or self-signed certificate is still described
with a "verification failed" badge. The page never loads a subresource and
declares no `surface.network`; every inspected value is written with
`textContent`, and copying the report goes through the host's clipboard service
like every other surface.

### Translation

`com.mypaste.translate` (1.0.0) opens a text entry as a bilingual reading page:
the original keeps its own paragraph rhythm, and every paragraph is followed by
its translation with the paragraph spacing intact, so the two languages read
side by side while the page still looks like the text it came from. Translation
is off until asked for: the page first shows only the original, one click starts
it, and the status line says that paragraphs go to Google Translate and that
results stay in this page. Translations live in memory and vanish with the page;
the only thing kept is the target language.

A paragraph is queued when it scrolls into view, at most three requests run at
once, and each translation lands under its own paragraph, so reading never waits
for the whole entry. The default direction is "auto": Chinese is rendered into
English and everything else into Simplified Chinese; the dropdown also offers
Traditional Chinese, English, Japanese, Korean, French, German, Spanish,
Portuguese, Russian and Italian. Changing the direction clears the finished
paragraphs and queues them again; a failed paragraph does not stop its
neighbours and offers a retry of its own. Every word is clickable: the card opens
next to it with the phonetic (or transliteration), part of speech, common senses
and reverse translations, and its copy button writes through the host's
clipboard service. Clicking outside the card or pressing Esc closes only the
card.

It is the same runtime shape as httpstat: the page invokes this package's own
`translate.paragraph`, `translate.word` and `translate.settings` commands for
translations, lookups and the one reading preference. None of them has a
`placement`, so only this package's surface can reach them (D-1084). The network
belongs to the host: the manifest declares one destination,
`translate.googleapis.com`, and the runtime goes through `network.outbound`, so
the page declares no `surface.network` and holds no address or header policy.
Only source paragraphs are sent; translations and lookups are never written back
to the entry or into the database.

### Code card

Code-card draws the entry on a canvas and exports one PNG; nothing is fetched
and the page holds no host binding. 6.0.0 makes the page the card: it declares
`"role": "open"` with `"chrome": "page"`, so the host paints no header and no
bottom action row, and the page draws its own close control (a square X at the
far right) and answers Escape — one Escape closes an open popup first, the next
asks the bridge to close. The workbench is Carbon's editor (carbon.now.sh) from
5.0.0: a 40 px toolbar with the theme and language dropdowns, settings and
copy, the export split button and the close control; a centred stage that
carries the card inside its export padding; and a 316 px settings popout — the
background strip (the host's ground, transparent and Carbon's eight colours)
with a hex field under it, over a 窗口 / 编辑器 rail. Background is chosen in
that popout only; 5.0.0's second toolbar swatch repeated the same ten choices
and is gone. The card keeps Carbon's metrics: a 48 px window band, 16 / 18 /
18 px inner padding, a 133 % line box and a 20 px / 68 px shadow, with the
corners taken from the host's ladder. 4.0.0's host-following palette is still
the default: "跟随宿主" reads the host's own code surface and syntax tokens, so
the exported image matches the editor the reader is looking at, and seven
stored palettes (three light, four dark) remain for a deliberate look. The rail
selects a macOS, Windows or headless window, line numbers, 11–20 px type,
100–200 % line height, 16–128 px padding per axis, shadow offset and blur, auto
or fixed width and a transparent or hex background; the export is 1× or 2×.

6.0.0 also fixes how the text itself reaches the card. The line splitter used to
drop every token's kind while wrapping, so the renderer painted each card in
one colour; the kind now survives, and the palette colour of that kind is what
reaches the canvas. A wide character (CJK, fullwidth, emoji) takes two cells
when the line is measured and drawn, so a Chinese run no longer overlaps the
text that follows it or wraps late. Each entry is read on its own terms: the
language picker returns to detection when a new item arrives, instead of
scanning it with the language chosen for the previous one. And a one-line
source is re-indented for the drawing — JSON through its own parser, HTML and
CSS through a conservative brace-and-tag re-indenter that refuses unbalanced
markup and raw-text elements (`script`, `style`, `pre`, `textarea`) rather
than repairing them; a source that already has line breaks is the author's
layout and is drawn exactly as it arrived, and JavaScript, TypeScript, Go, Rust,
PHP, SQL and the whitespace-sensitive languages are never re-nested. The
document is one page and one bundled script: no runtime, no network, no font
download. Not taken from Carbon: SVG export (the card is measured and drawn
once on a canvas), image or gradient backgrounds (a file input would add a
second data path), downloaded fonts and a hundred-language pack (each language
here is a small keyword table the page owns).

6.1.0 sizes the window from the glyphs it paints. Auto width used to multiply
the character count by a fixed 0.602 em advance, so a card was wider than its
code whenever the resolved font was narrower than that and the right padding
could shrink when it was wider; the layout now takes the canvas's own
`measureText` per token and draws each token forward by that same measurement, so
the card is the text plus its 16 / 18 px padding, and a very short source keeps
only the 96 px floor the window's own controls need. The toolbar follows the
same rule: a picker is as wide as its widest option instead of a fixed 216 / 168
px box, so its label no longer sits in a band of empty chrome, and choosing an
option no longer leaves the browser's 2 px accent ring inside the 40 px control
— a focused picker shows a raised surface and a lit glyph, one indicator and no
border.

6.2.0 wraps a long line instead of widening the page. The workbench lays the
card out to the width the stage actually reports, so the text breaks where the
pane ends — at a space when the line has one, mid-word only when a word is
longer than the whole line — and the surface never grows a horizontal
scrollbar; the Editor rail's 自动换行 switch turns it off for a card that should
keep one wide line. The content is editable in the same release: the pencil in
the toolbar opens a pane above the card, every keystroke redraws the export, Tab
indents by two spaces and Escape closes the pane rather than the surface. What
is typed belongs to this invocation — it is never written back to the entry, so
closing leaves the history as it was.

6.3.0 makes the card itself the editor. A click puts the caret where it landed —
the layout records where each drawn line begins in the source, so a click on a
wrapped line still finds the right character — and the card becomes the same
card with a transparent textarea over its own token-coloured text, so nothing
shifts and no second pane opens; Tab indents two spaces, Escape or a click
beside the card puts the canvas back. The toolbar's pencil enters the same
place, and the width still follows what is typed.

The host serves the page to a sandboxed frame and mediates reading this
invocation's item, saving text or an image as a new history entry, copying text
or an image, and closing. Nothing else reaches it — no host binding, no asset
path, no other item. A surface that compares against a neighbour declares the
`companion.read` capability and asks for it; the host chooses the adjacent
item and never gives the page a way to browse history.

v3 removed the host workbench: there is no buffer exchange, no host-drawn
editor toolbar and no host-drawn document action row (host D-1065, D-1068).
Each page draws its own controls. Code-edit's page, for example, draws a
GitHub-style editor chrome: an editable title tab, a toolbar with two dropdowns
(语言 and 格式化) plus copy and save icons, a line-number gutter and a status
bar. Diff-view reuses that chrome for its own actions: the language badge plus
copy and save. Json keeps the same band but flattens it into one row of icons —
beautify, minify, escape as string, XML, TypeScript and copy — and ends the row
with the 保留转义 chip, which decides whether the right pane reads `\uXXXX` and
`\/` as characters or re-derives them in the escaped spelling; its expression
field sits in the original pane's
head. The 格式化 dropdown
turns the registry into a flat menu, and the 语言
dropdown picks the tokenizer and the built-in operations. The menu always
carries the editor's own built-in operations for
the detected language — Go, JavaScript, TypeScript, Python, Rust, PHP, HTML,
CSS, JSON, YAML, SQL and Shell, plus SQL compression — invoked through this
package's runtime under ids such as `format.go` and `compress.sql`, so
formatting works with no other package installed (Go, Rust, PHP, Python, HTML
and Shell still use the matching tool when the machine has it). Every operation
appears as a
document action and a selection action, grouped 格式化 / 压缩 (an unknown
capability id falls into 其它); keyword casing is
a 本地 action that needs no runtime. A formatting capability from another
package joins the menu as an extra row annotated with its source, but an
operation the built-ins already own for that language is never duplicated: the
built-in wins. A command that declares a placement is the host's card action
and never becomes a row here. When nothing applies — plain text has no
formatter — the menu says that in one line instead of blaming a missing
package. Syntax highlighting is this page's own tokenizer for all twelve
languages — the same one the card preview uses — so it never depends on an
installed package. A
selection action slices the buffer, invokes the same whole-text command on that
slice and splices the answer back, so a capability never needs to know about
selections. Actions that do not currently apply (a selection action with no
selection, keyword casing in
a language without keywords) stay in the menu disabled rather than
disappearing. Today the host fills an omitted
output from `forms`, so a token command also arrives as text; code-edit still
filters the protocol's fixed `highlight` id out of the format list (a
`highlight` command returns render tokens, not text) and treats `format` /
`compress` as text until the wire carries declaredness.

- `{v: 1, type: "registry", requestId, forms}` → `{v: 1, type: "result",
  requestId, ok, commands: [{pluginId, commandId, title, description?,
  output?}]}` — the capability commands that adapt those entity forms.
- `{v: 1, type: "invoke", requestId, pluginId, commandId, text}` → `{v: 1,
  type: "result", requestId, ok, output?, diagnostics?, render?}` — runs one
  command against the current buffer. Formatting consumes `output`; `render`,
  when the host forwards it, carries bounded `{text, kind}` tokens that this
  page leaves unused because its own tokenizer is the only highlighter.

Text save and copy cross the bridge as exact-key messages
(`{v: 1, type: "save", requestId, text, title}` and
`{v: 1, type: "copy", requestId, text}`); the host validates the text again —
1 MiB, UTF-8, no control characters — and reports the result back per
`requestId`. Saving writes a new history item; it never replaces the original.

The host answers the page's `{v: 1, type: "ready"}` with the `item` and then
`{v: 1, type: "theme", scheme: "light" | "dark", tokens: {"surface": "…"}}`
(host D-1042, D-1043). That scheme is the one MyPaste resolved from its own
appearance setting, which the sandboxed frame's `prefers-color-scheme` cannot
see, so a page paints by `:root[data-scheme]` and uses the media query only as
the value shown before the message arrives. `tokens` carries the values that
scheme resolved to — colours and the two font stacks — keyed by the host's own
CSS custom property names without `--`. Each page mirrors every value as
`--mp-<name>` and prefers it in CSS, keeping its own palette as the fallback
for an older host. The host resends the whole pair when the reader changes the
appearance or theme while the page is open.

The comparison page edits in place: one click anywhere in either pane — its
text, its gutter, its head, or the space below the last line — opens that side's
editor, with the caret under the pointer when the click lands on a rendered
line and at the side's end otherwise; a drag that selects text stays a
selection. While typing, only the other column is repainted, at most every
150 ms (backing off further when a repaint of a long text is itself slow), so
the editor never waits for the diff. Both panes are a two-column grid; each
side owns its own line numbers.

Closing belongs to whichever side draws the card. Under the default host
chrome MyPaste draws one close control and a page must not draw a second; the
page-chrome surfaces draw their own close control (a square X at the end of
their own toolbar or tab strip) and ask the bridge to close. Escape asks the
bridge too, but
first leaves the page's own mode: an open dropdown, or the comparison's editing
pane. The pages carry the host's corner ladder (host D-1099) as their own
`--radius-*` tokens: controls are 6px, cards, menus and list groups 10px,
floating sheets 14px, and an indicator is a capsule. A page never writes a
pixel radius; `50%` stays for shapes whose meaning is round, such as a status
dot. Code areas that fill the card stay square inside the host's rounded frame.

Sources:

```
plugins/com.mypaste.calculator/  the scratch sheet (its own expression engine;
                                 one row per line, variables, notes; copy and
                                 save go through the host; the same page is a
                                 settings menu; no runtime)
plugins/com.mypaste.code-card/
  mypaste.plugin.json
  src/main.ts          entry, controls, status line
  src/bridge.ts        the host bridge, as the page sees it
  src/card.ts          palettes, layout and canvas drawing
  src/tokenize.ts      the card's own tokenizer and language table
  src/format.ts        single-line re-indent for JSON, HTML and CSS
  src/preview.html     markup, styles and the <!--bundle--> placeholder
  preview.html         GENERATED: the page the archive ships

plugins/com.mypaste.code-edit/   the editor (its own tokenizer, language
                                 table and bridge; an editable title tab plus
                                 语言 and 格式化 dropdowns, the latter driven
                                 by the registry; cmd/ is its runtime and
                                 engines/ the formatting scripts it ships)
plugins/com.mypaste.diff-view/   the comparison page (its own diff engine and
                                 language table; reads a companion)
plugins/com.mypaste.httpstat/
  mypaste.plugin.json
  src/main.ts          entry, controls, the page's rendering
  src/bridge.ts        the host bridge, as the page sees it
  src/report.ts        report parsing, phases, marks and the copy text
  src/preview.html     markup, styles and the <!--bundle--> placeholder
  src/cmd/mypaste-httpstat/main.go  the runtime: one request line in, JSON out
  src/internal/probe/probe.go       the traced GET and the report it builds
  preview.html         GENERATED: the page the archive ships

plugins/com.mypaste.translate/
  mypaste.plugin.json
  src/main.ts          the bilingual layout, the per-paragraph queue, the word card
  src/bridge.ts        the host bridge, as the page sees it
  src/text.ts          paragraph splitting, tokenizing and answer parsing
  src/preview.html     markup, styles and the <!--bundle--> placeholder
  src/cmd/mypaste-translate/main.go  the runtime: internal commands, one preference
  src/internal/host/client.go        the host line protocol (outbound / storage)
  src/internal/provider/provider.go  request building, chunking, answer parsing
  preview.html         GENERATED: the page the archive ships

plugins/com.mypaste.image-edit/  the image editor (canvas tools of its own:
                                 pen, rect, arrow, mosaic, text, picker;
                                 stroke, curve, corner, spacing and shadow
                                 controls on a two-row toolbar)
plugins/com.mypaste.json/        the JSON editor page (Prettier bundled into
                                 the document, its own XML / YAML / TypeScript
                                 converters and expression evaluator; no
                                 runtime, copy-only)
plugins/com.mypaste.link-inspector/ the link type page (opens a link, looks the
                                 detector up in the registry, paints its
                                 document, renders the link; no runtime,
                                 copy-only, loads remote content)
plugins/com.mypaste.link-mime/   the link detector (Go, no placement: infers a
                                 MIME type from the URL text only; the type
                                 table and host list are one embedded JSON
                                 file)
plugins/com.mypaste.response-inspector/
  mypaste.plugin.json
  src/main.ts          entry, controls, tiles, header table and cert cards
  src/bridge.ts        the host bridge, as the page sees it
  src/report.ts        report parsing, validity and the copy text
  src/preview.html     markup, styles and the <!--bundle--> placeholder
  src/cmd/mypaste-response-inspector/main.go  the runtime: forwards the address
  preview.html         GENERATED: the page the archive ships

plugins/com.mypaste.timestamp/   the timestamp page (its own parser and
                                 formatters; one document mounts as the surface
                                 and as the settings menu page; copy-only)
```

Build every page with `bun run build:surfaces` (esbuild bundles `src/main.ts`
into the complete document). `scripts/build-official.py` runs the same build
into the staging directory, so an archive never contains stale output.

## Official packages

`com.mypaste.ferry` — the cross-device sync extension — ships from this
repository as a compiled binary instead of a run script. Its Go source lives
in `plugins/com.mypaste.ferry/src/` (own `go.mod`); the archive contains only
the manifest and the built `ferry` binary, never the source tree. The relay
service it talks to lives in `servers/mypaste-relay/` (own `go.mod`); it is a
standalone HTTPS server, not a plugin package, and is deployed separately.
Ferry needs capabilities outside the run-script allowlist (`entry.payload`,
`network.outbound` with configured hosts, `storage.plugin`, triggers); MyPaste
lists them in the install confirmation, and the single enable switch is the
whole permission decision (D-1039 in the host repository). There is no
signature or trusted tier to obtain.

`com.mypaste.link-mime` is the smallest binary package: a command runtime that
reads one `{type, text}` invocation, decodes the URL and exits, declaring only
`entity.read` and running on the host's first shipping platform. Its `detect`
command has no `placement`, so no menu lists it; `com.mypaste.link-inspector`
is the surface-only package that calls it through the registry. The type table
is embedded in the binary, so the archive is the manifest and one executable.

`com.mypaste.httpstat` is a UI package with a runtime, like code-edit: the
archive holds the manifest, the bundled page and the `httpstat` binary. The
manifest declares `entity.read` and `clipboard.write` and nothing else — the
request is the point of the package, so the binary owns it, while the host's
services own the entry and the clipboard. The runtime validates the one
command it serves (`probe`), reads the address from the invocation's `text`,
and writes the report as JSON into `output`.

`com.mypaste.response-inspector` is the same shape with the request moved into
the host: the archive holds the manifest, the bundled page and the
`response-inspector` binary, and the manifest declares `entity.read`,
`clipboard.write` and the official-only `network.inspect`. The runtime serves
one command (`inspect`) and its whole job is to normalize the address in the
invocation's `text` (`http://` and a bare host become `https://`), ask the host
once, and write what the host answered into `output`. It never dials, so the
SSRF rules and the certificate verdict keep one owner in the host, and a
refused address is a readable error instead of a different kind of empty page.

`com.mypaste.sync` — the S3 snapshot extension — is a UI package with a
runtime of its own: its settings-window menu (`sync.panel`, order 50) is a
hand-written `panel.html`, and every action runs in the compiled `sync`
runtime. The runtime reads history and assets through the host's read-only
`data.read` / `asset.read`, assembles the same `.mypaste-backup` archive the
host exports, encrypts it as `MYPaste-Sync/1` (PBKDF2-HMAC-SHA256, 210000
iterations, 16-byte salt, AES-256-GCM with the header as AAD), signs
ListObjectsV2 / PutObject / ranged GetObject with SigV4, and performs every
transfer through the host's `backup.sync` service. Credentials, salt and
passphrase live only in the package's private `storage.plugin` directory
(0600) and never reach the page or the log. An interval trigger checks the
saved schedule every 15 minutes; failures back off from 15 minutes up to 24
hours. Both darwin binaries ship under `bin/<goos>/<goarch>/` (host D-1057),
and the archive is the host's `.mypaste-backup` format unchanged, so either
side can restore the other. The page takes the host's surface tokens and radius
ladder — the system appearance for its first frame, the host's `theme` answer
from then on — draws its fields and its action row in the host's form system
(D-1098: 30px controls, 11px labels, no outlines), and reflows from two columns
to one when the menu window narrows. Go source lives in
`plugins/com.mypaste.sync/src/`
(own `go.mod`).

`com.mypaste.hosts` — the hosts tab of the settings window — is a menu package
with a runtime of its own. `hosts.panel` (order 53) is a hand-written
`panel.html` that never touches the file: it sends the entry list it is showing
to the internal `hosts.request` command, and the compiled `hosts` binary reads,
parses and renders `/etc/hosts`. Lines it does not model — comments, `##`
separators, a hostname line another tool wrote — keep their exact bytes, groups
are the comment headings already in the file, and a disabled entry is the
commented-out form of the same line, so a write never reflows someone else's
work: an unchanged entry is emitted as its original text. The page's left rail
lists those headings with their counts; renaming a group rewrites its heading
comment in place, deleting one removes the heading together with the group's
entries, and a new group starts by adding the entry that creates it. Both
changes travel with the request as ordered group changes, so the preview and
the write show the same file. Before writing, the
current file goes into the package's private `storage.plugin` storage (the
newest five are kept); a write whose base digest no longer matches is refused
instead of overwriting a file that changed underneath the page, and "restore"
writes a stored version back while backing up the version it replaces. Each
stored version can be opened and read in the page first: the file view lists
them as chips, loads one at a time through the runtime (which refuses a key it
did not list), and restores only from a second, armed click. The write preview
and a stored version are one view over the whole frame, so the file reads line
by line with its comments quiet, and a file longer than the screen scrolls the
screen instead of a box cut out of it. On the list page the frame stays put:
the header, the search row, the rail and the footer hold their places, and the
list card is the one thing that scrolls, so a long file never moves the rest of
the panel. Writing
tries the person's own permissions first; when the file is root-owned, one
`osascript` administrator prompt copies a staged file into place, and the file
is read back before the write is reported. It declares `storage.plugin` for
those backups and `entity.read` because the page hands its request to the
command as pipe text, which the host only accepts from a command declaring it;
the runtime never calls an entity service — no network, no clipboard, no
history. Go source lives in `plugins/com.mypaste.hosts/src/` (own `go.mod`).

`com.mypaste.hoppscotch` — the Hoppscotch tab of the settings window — is a
menu package with a runtime of its own: a local-only reading of Hoppscotch's
request workbench. The menu frame is sandboxed and the host keeps every
network exchange in Go, so the page builds the request — method, URL and query
rows, header rows, body with a content type, Bearer or Basic auth, and
`{{name}}` variables from the chosen environment — and hands it to the
internal `hoppscotch.call` command. The compiled `hoppscotch` binary performs
the exchange with Go's own HTTP client: only `http` and `https`, at most ten
redirects, a 30-second limit per send, and status, headers, duration, size and
at most 256 KiB of body back to the page; a binary body is reported, never
rendered, except an image, which comes back as base64 under a 384 KiB budget so
the page can show it — small enough that the whole answer still fits the host's
1 MiB line. A `multipart/form-data` or `application/x-www-form-urlencoded` body
is a field table like the query and header tables, and a row can be turned into
a file row that carries a path (`/…` or `~/…`): the runtime opens the file and
writes the part, so a file's bytes never cross the page bridge — 32 MiB per
form and per file, 200 fields. The whole workspace — collections, the last 100 sends, environments
and which one is active — is one JSON document in the package's private
`storage.plugin` storage, validated by the runtime before it is written. The
package also declares `entity.read` because the host refuses text pipe input
from a menu page without it; the runtime calls only `storage.plugin` and never
reads host entities. The history keeps the unexpanded request, so an environment's values are never
copied into a second place, and no URL, header or body is logged. Nothing is
proxied and no Hoppscotch Cloud, account, workspace or sync feature exists in
the package. `hoppscotch.panel` (order 55) is the panel — written in
`src/panel.html`, shipped minified as `panel.html`; it
reads the host's surface tokens and radius ladder, so it takes the app's light
or dark appearance and palette, and lays the workspace out as a
Hoppscotch-style tree: collections and their folders fold in place,
requests carry a coloured method, the open request is marked with the accent,
and the rail's search narrows collections and history together; focus on that
search is its hairline turning accent and nothing more, so no ring or tinted slab
is laid over the tree. Collections,
folders and requests drag by pointer: dropping on the upper or lower half of a
row sorts before or after it, dropping on a folder or collection moves the node
inside, a folder carries its requests with it, and Escape cancels the drag. A
filtered tree does not drag, so nothing lands out of view. A 收起 / 展开 control
in the section header folds or opens every collection and folder in one press;
it reads the tree's own state — one folded node and it offers 展开, a fully open
tree and it offers 收起 — and waits while the search has text, because a filtered
tree is always drawn open. A workspace opens folded: the first frame lists its
collections, and content the reader creates or drops into is opened for them.
Rows can be picked before they move — ⌘-click adds a row, Shift-click takes the
range on screen, and the check in a row's action strip does the same without a
modifier. Picking is what makes a list move whole: drag any picked row and the
batch follows, landing at the root of the collection under the pointer, or press
移动… and name the destination in a dialog. Folders travel with their requests;
a picked collection has no level to nest at, so it merges into the destination
after a confirmation that says its own name will not come back. A response can be
kept as an example on the request it came from — up to three per request, each
body cut at 16 KiB — and the response head switches between the live answer and
a saved example. A collection can be imported from Postman Collection v2/v2.1:
the file is read in the page, nested folders flatten to `parent / child`,
Bearer, Basic, urlencoded bodies and query rows land in this package's model,
while form-data, collection variables and descriptions are left behind with a
note in the result. The same dialog accepts a pasted `curl` command: the page
tokenizes the shell words, reads the method, URL, headers, `-u`, `-d` /
`--data-urlencode`, `-G` and `--json`, and loads the result into the editor —
with a note for every flag it had to leave behind — so it can then be saved
into a collection.

The whole workspace leaves and comes back through the same dialog. An 导出
action copies one JSON document — marked `mypaste.hoppscotch.workspace`, with
every collection, its folders, requests and saved examples, every environment
and the last 100 sends — to the clipboard, since a menu page cannot write a
file; the toast names the counts and the size. 导入 reads that document back,
wrapped or bare, and merges it by ID: nothing already in the workspace is
replaced or removed, importing the same backup twice adds nothing, and a
restored environment becomes active only when none is chosen. A backup stays
under the page's own save budget, and if it ever grew past the host's 1 MiB
copy line the oldest sends would be left out with a note rather than breaking
the copy.

`WS` is a method of its own: the runtime opens one WebSocket session (RFC 6455,
`ws` or `wss`, a hand-rolled client over the standard library), sends the
request's messages in order with a short gap between them, listens for a
collection window the page offers (1, 3 or 10 seconds), then closes and returns
the whole transcript — status and handshake headers, each frame with direction,
kind, time and size, the close code, byte counts and an honest truncation note.
It is deliberately one-shot: the command runtime carries one answer line per
call, so there is no live stream. One session is bounded at 50 messages of
64 KiB each, 256 KiB sent in total, 200 frames and 128 KiB of transcript text,
with a 60-second ceiling. A code action opens the same request as cURL,
Python, Go, Node.js or PHP; a session's snippets use websocket-client,
gorilla/websocket, `ws` and Ratchet, and cURL gets the handshake it can actually
perform. Snippets are generated in the page from the same shape the send button
uses. A 文档 action writes that shape as Markdown instead of code: the scope
picker offers the open request, one collection or the whole workspace, with the
open request including unsaved edits and the other two reading saved requests.
A collection becomes a heading with its request, folder and environment counts;
its folders nest one level down and its requests one below that. Each request
gets a section with method and URL, query rows and request headers as tables, a
line naming the auth type with its value left out (`Authorization` reads
`••••`), the WebSocket messages with the collection window, the body in a fence
tagged by content type, and up to three saved responses. `{{name}}` variables are
substituted from the active environment, and a document longer than 128 KiB is
cut with a note at the end. Neither lands in a dialog: code and document take
over the workspace as an inline sheet — tabs switch between 代码 and 文档, the
language or scope picker stays in the sheet's head, one 复制 button copies the
text, and 返回 or Escape gives the editor back with the request still open. The
response does the same: a 响应体 / 响应头 / 预览 row of tabs, and an expand
control that lets the answer take the whole workspace and folds back to the
editor with 收起. The response body is also copied as plain text, and a
document pastes into any Markdown editor or wiki. Code is drawn coloured in
all three places — the response body (from its content type or its opening
character), the generated snippets (from their tab) and a document's fenced
blocks (from the fence's label) — from one token table covering comments, keys,
strings, numbers, keywords, literals, variables, tags and attributes, with a
palette for each appearance; a body over 120 KiB stays plain. The drawn
document reads like a rendered README: the first two heading levels carry a
rule, quotes stand on a left rule, tables have bordered cells and a tinted
header, and code sits on the code paper with its own hairline. `预览` renders the answer
rather than its bytes: an HTML page in a sandboxed frame with a policy that
allows no scripts and no network, an image from the runtime's base64, and JSON
as a tree that unfolds a level at a time under a row cap. A binary answer that
is not an image, or a body over the preview budget, says so instead of showing
an empty frame. A send that fails is a report, not a sentence: the response
pane names the runtime's error code, keeps the message as text, and lists the
time, method, address, environment and elapsed time it was about with a hint on
what to check — network, timeout, request building, storage or the runtime — and
one button copies the whole thing for an issue. The rail shows one total for the section instead of a count per
collection, every control and button shares one 30px height, framed buttons
commit and quiet text buttons only move around the panel. The layout is
responsive: under 760px the rail becomes a drawer over the editor, opened by a
toggle in the work head and closed by its scrim, Escape or picking a request;
the request bar wraps, the headers and tabs scroll sideways instead of pushing
the page wide, and at 560px the work actions and response actions take a full
row. Go source lives in
`plugins/com.mypaste.hoppscotch/src/` (own `go.mod`).

`com.mypaste.mail` — one menu page in the settings window, `来信` (order 56,
`Ctrl+Alt+M`) — is a menu package with a runtime of
its own: a read-first three-pane surface (shelves, the list, the letter) over an
inbox the person connects once, with account management as a second view of the
same window and 概览 as a destination in the rail. The single `menus` entry
leaves the rest of the settings title band to the host, and accounts get no tab
of their own: the settings sheet's
「管理」, the empty-inbox 「添加邮箱」 and the switcher's 「管理邮箱账户…」 all
open the same account view; back or Escape returns to the inbox and reads the
list again. That view owns the account list (test, reauthorize, edit, remove) and
the form, so the reading view's settings sheet does not grow with the add/edit
form. The page opens no socket; it asks the internal `mail.call` command for
the saved accounts and preferences (`load`), the newest page of the inbox
(`sync`), one body (`message`), read flags in batches (`mark`), the mailbox
folders (`folders`), a move between folders (`move`) and the local marks
(`local.save`); the accounts view saves, removes and tests an account
(`account.save`, `account.remove`, `account.test`) and runs the browser sign-in
(`auth.begin`, `auth.finish`). The compiled `mail` binary is the only thing that
speaks IMAP: TLS on 993 to Gmail, QQ, 163, Outlook, iCloud or a custom server,
`BODY.PEEK` for both the header fields and the text, so the read flag only
moves when someone acts: opening an unread letter flips its row, its badge and
the 待读 count on the click (the default preference "mark read on
open"), a letter that is already cached gets its own batched
`UID STORE +FLAGS.SILENT`, and a refusal puts the flag back; U toggles it back.
A shelf keeps the rows it showed for the whole visit: reading, starring or
snoozing a letter changes the counts above at once, but no row leaves the list
— and the row clicked keeps its place, highlighted — until Escape closes the
letter or another shelf takes over. The password — an app password or the provider's authorization code — is
written once into the package's private `storage.plugin` document and never
leaves it: the page sends the value it has just typed and receives an account
view that says no more than `hasPassword`, and `account.test` re-uses the
stored secret while editing, so that field can stay empty. QQ, 163, iCloud and
a custom server log in that way only; Gmail and Outlook may instead sign in
through the browser. `auth.begin` opens the provider's consent page, the
runtime answers the single redirect on a loopback port (`127.0.0.1` for Google,
`localhost` for Microsoft), checks the `state` it issued, exchanges the code
with PKCE S256 and logs in with `AUTHENTICATE XOAUTH2`, so no password is
typed or stored. The refresh token sits in the same private document as a
password would, an access token is refreshed shortly before it expires, and
the page learns only `auth` (`oauth` or `password`) and `authorized`. A sign-in
that succeeds, whether the redirect came back on the loopback port or from the
address pasted into the form, closes the form and leaves a standing line above
the accounts naming the address that is now signed in — the row itself reads
浏览器登录 · 已授权 — so the answer does not depend on a toast that has already
faded. A sign-in that fails keeps the form open with the runtime's message and
the pasted address still in the field, ready for another try. The two
client IDs are public configuration, not secrets: `oauth.config.json` carries
the package's own registrations (the Gmail one ships in the archive, the
Outlook one is added the same way) and one account may paste its own. Where a
provider's token endpoint still asks for a client secret at exchange time —
Google's does for desktop clients registered after March 2025 — the shipped
registration carries that too; it rides in the archive like gcloud's does, and
PKCE with the loopback redirect stays what actually protects the exchange. Google's `https://mail.google.com/` scope needs
a verified app — while an app sits in Testing its refresh tokens last seven
days, so the account has to sign in again weekly until verification. The shelves are
全部 / 待读 / 稍后 / 标星; 稍后 and 标星 are local marks in `local.json`
keyed by account and UID, not server folders, so a shelf never moves mail on
the server. 全部 is the open mailbox's whole loaded window — the view the page
opens in — and carries no badge: its size is already the band's sync note, and
a search reports its own rows. The rail opens with a labeled 全部邮箱 group:
概览, then the two cross-mailbox views — 今天已读, which covers every mailbox
there is, one being enough, and, with
two or more mailboxes, 全部未读: one list of every mailbox's unread letters,
each row naming the mailbox it came from. The shelves follow under their own
收件箱 label, and the account switcher sits in the rail's foot, apart from
both groups.

Search stays out of the way until it is asked for: the title band carries a
search icon left of the refresh button, and clicking it — or pressing `/` —
opens a field there. With an account open, that field starts on the current
mailbox, and the picker inside it widens the search to 全部邮箱 or another
account; a single mailbox gets no picker. A search opened from 概览 starts on
全部邮箱. Escape, or moving focus away while the field is empty, folds it back
to the icon; a query on screen keeps it open. The rail's foot stays the account
switcher alone, so browsing one mailbox never changes what a search covers.
A query first paints the hits
the cached windows already hold — from every covered mailbox, each row naming
the one it came from — and asks the runtime once typing pauses: it runs
`UID SEARCH CHARSET UTF-8 TEXT` in each covered mailbox over the same IMAP
connection a sync uses, keeps the newest fifty hits per mailbox and at most two
hundred in all, and fetches a short preview for each. A mailbox that cannot be
asked keeps its cached hits and its failure is named above the list; an answer
to a query that has already been retyped is dropped. Opening a hit from another
mailbox makes that mailbox the open one and reads the letter; Escape empties the
box and the list returns to the mailbox it was covering.

Entering the view paints the cached rows at once, then syncs every mailbox it
covers in turn over the same channel an open mailbox uses, with the progress
in the band; a mailbox that fails keeps the rows it last contributed and the
view names it. R repeats the sync. Reading stays in that scope: a row opens where it
stands instead of switching the page to 待读, and a row from another mailbox
makes that mailbox the open one and reads that letter by its own id at once —
the reader waits for the letter, not for the mailbox's whole window — so one
click fills it and the selected account and its own data never part. The read
row
keeps its place as the highlighted current row, loses its unread marks, and
the counts drop; Escape closes the letter first, and a second Escape leaves
the view. ⌘- or Ctrl-clicking a row picks it, ⇧-click takes the range from
the last picked row, ⌘A picks the whole list and X picks the open row; a bar
above the list reports the count and offers read, unread, star, snooze and
move, and a right-click on any row opens the same choices. A move is one
`MOVE` when the server has it, otherwise `COPY` followed by a `UID EXPUNGE` of
exactly the moved UIDs so nothing else flagged `\Deleted` is swept; a server
with neither is refused. Folder names come from `LIST` and are decoded from
modified UTF-7, and the special folders sort first.
今天已读 is the only view that records a time, and the only one that merges
every mailbox by design. IMAP carries no read timestamp — a letter is either
`\Seen` or not — so the page keeps `readAt` in the same `local.json`: one
millisecond stamp per account and UID. It is written when a letter becomes read
here (opening it with 「打开即已读」, U, or a batch 已读) and when a sync finds the
server's flag on a letter this machine still had as unread — for the open
mailbox, or for any mailbox a merged refresh fetches, because the window the
page held before the answer is what makes the change visible. It is deleted
when the letter goes back to unread (U, a batch 未读, or a sync that reports
another device's change). A letter first loaded as already read gets no stamp:
the view answers what was read today, not what happened to be old mail inside
the window. "Today" is the machine's local calendar day; the document is pruned
to that day on every save, so it cannot grow into a history, and it holds only
the stamp, never a body, subject or preview.

Because the filter is a local mark, the runtime cannot answer this view by
itself. A `windows` action hands the page every mailbox's whole cached window —
read letters included — from the same `cache.json` a sync writes, over the same
command channel; it opens no connection, and it is a separate action only
because its answer is larger than the unread one. Entering 今天已读 paints those
windows at once and then refreshes every mailbox in turn, exactly as 全部未读
does, so a letter read on another device appears with the moment this machine
saw it. Rows merge all mailboxes, are ordered by read time newest first, show
the clock they were read at, name their mailbox and open in it; marking a
letter unread again leaves the list at once. The view lists the loaded windows,
so mail older than them is not fetched just to fill a day; removing a mailbox
clears its stamps in the runtime, and the page drops its window when the
account list reloads.

概览 (Overview) is a destination in the reading page's rail, in the group that
opens it (labeled 全部邮箱) with the cross-mailbox views and ahead of 全部未读 —
not a shelf, since it
counts windows instead of filtering one, and not a second settings tab. It
counts only what the runtime already
holds — the cached window of every mailbox — and never fetches on its own:
entering it reads `load` for the accounts and window size and `windows` for the
cached letters, and R does the same, so no number costs a connection.
The page says so beneath the charts: the figures describe the loaded windows,
which grow as a list is scrolled or a fetch lands, not the server's mailbox.
The 收件箱 figure is the exception: it is the inbox size each mailbox's last
select reported — the number the list band already shows — and a mailbox this
machine has never fetched falls back to its window. It opens on 全部邮箱; the
按邮箱 block lists every mailbox with its inbox, unread and today's arrivals,
and clicking a row narrows every figure and the heading to that mailbox, while
a 全部邮箱 chip in the block's head brings them all back. Four tiles give the
inbox, unread, arrivals today and arrivals in the last seven days; two SVG
rings split read/unread and notice/ordinary; a CSS bar chart stacks 30 days of
arrivals by ordinary and notice; the window's three most frequent senders
merge by address, with the total sender count beside the heading; a
weekday-by-3-hour heatmap covers eight weeks. The charts are plain CSS and
SVG, with no chart library.
通知 remains a per-letter classification — named in the reader's eyebrow and
counted by 概览 — but it is not a shelf; the 全部 row is the open mailbox's
whole loaded window and shows no badge (its size is already the band's sync
note).
J K move, Enter opens, U toggles read, F stars, S snoozes an hour, until
09:00 the next morning or a week, `/` filters the loaded page by sender,
subject and preview, R fetches again, and Escape closes the sheet. The
automatic-fetch preference (自动收取) is off or every 5, 15, 30 or 60 minutes —
15 by default — and it ticks only while the panel is visible and idle: a
hidden page, an open settings sheet, a field being typed into or a fetch still
running all skip that tick, and a refresh never redraws the letter being read,
so its scroll and selection stay put. A fetch is incremental: the list window
(sender, subject, date, size, read flag and snippet) is kept per account in
`cache.json` inside the private directory, and the next fetch asks the server
which UIDs still exist, downloads only what is above the window's top, refreshes
the read flag of the entries it keeps and drops the ones that vanished; a full
page is fetched again when the server's UIDVALIDITY changes, when the window is
short of a page or when the per-page limit is raised. A burst is fetched whole:
when more mail lands between two fetches than the window holds, every fresh
message up to 100 is downloaded so none is jumped over, and the window keeps
every unread one even past the configured count until it is read. Only a burst
wider than 100 leaves older messages on the server, and the page says how many
(`skipped`) instead of hiding them. Reaching the bottom of the list asks for
one more page of older letters (`older`): the runtime pages below the window's
lowest UID, appends it to the same window up to 200 messages, and the list's
foot says whether the next page is loading, the mailbox has nothing older, or
the fetch failed and can be retried. The depth the person scrolled to is kept
in `cache.json` as `extra`, so the next fetch keeps at least that much instead
of shrinking the list back. A letter's body is cached as well: the first open
fetches it once and the runtime keeps a copy under `bodies/` in the private
directory, so opening the same letter again — later in the session, or after a
restart — answers `cached` without a connection. The term is a setting
(正文缓存): off, 7, 30, 90 or 365 days, 30 by default. Turning it off deletes
every copy and lowering it trims expired ones on the next save; removing a
mailbox deletes that mailbox's copies. A copy is served only while the
mailbox's UIDVALIDITY still matches the one it was read in, so a server that
reissues UIDs refetches instead of showing another letter; the cache keeps at
most 600 letters or 32 MiB, the oldest deleted first, inside the package's
private quota. ⌘P (changeable in the
preferences, Backspace turns it off) lists every mailbox in the panel; ↑↓ or
J K choose, Enter, Tab or a digit switches, Escape cancels. The letter's toolbar
carries a 翻译 button (T) and translation is asked for one letter at a time:
opened, every block of the letter keeps its own line and gains a quieter
translation underneath, and the original travels through the host's
`network.outbound` proxy block by block — a letter nobody asked about is never
sent anywhere. Five services are built in: three keyless ones — Google Translate
(`translate.googleapis.com`), MyMemory (`api.mymemory.translated.net`) and
Bilibili's Index-Translate (`index-translate.bilibili.com`, Chinese, English and
Japanese only, streamed as server-sent events) — and two the reader names, any
OpenAI-compatible service (`{address}/v1/chat/completions`) and any
Anthropic-compatible one (`{address}/v1/messages`). The path is the reader's
too: a gateway that serves the family under its own prefix (or a deployment
named in the path) takes it from the 请求路径 setting, and an empty value means
the family's own path. The address stays an origin because the host compares
the request's origin with the declared destination and never its path (D-1185,
D-1189). The settings sheet picks the
preferred one (翻译服务); when it fails — rate limited, unreachable or answering
garbage — Google or MyMemory is tried in the same request, so a bad day at one
service does not take translation away, and a service that cannot take the
target direction (Index-Translate outside zh/en/ja) is skipped rather than asked.
A compatible service's address is a `configuredHosts` setting and its key is a
`secret` setting tied to that address: the host saves the key and adds it to the
one destination, so neither the runtime nor the page ever holds it (D-1031,
D-1185). The translation is drawn only and never stored, closing the
button removes the lines at once, and redrawing the same letter never asks
twice. The letter
keeps its own layout: the runtime reads the HTML part into paragraphs,
headings, list items, quotes, code blocks and pictures, and each stretch of
text carries only look flags such as bold, italic and a link address — styles
and scripts never cross the bridge. A letter's pictures do. A carried picture
is encoded from the type its part declares — the browser is the decoder, and
it draws nothing it cannot — and arrives as a `data:` URI that shares the
letter's answer budget, so a picture the answer has no room for is named by its
alt text instead. A remote picture is drawn from its `http(s)` address by the
page itself: the package declares `surface.network`, the host widens this one
menu page's policy to `img-src data: http: https:`, and the reader keeps only
an `http(s)` address — any other scheme, `javascript:` or `file:` among them,
falls back to the alt text. The page draws those blocks with its own type,
and clicking a link in the body copies its address. A letter that carries its
own layout instead is drawn as its own document in a sandboxed frame; in the
light appearance that document borrows the reader's paper, so a letter with no
background of its own reads as part of the page rather than a white slab laid
over it, while the dark appearance keeps it on light paper as a mail client
does and redraws it when the appearance changes. Links also become a list
under the body, and an attachment is a chip with its name and size whose bytes
are never fetched; the one thing a letter can make the page fetch is a remote
picture, loaded as an `<img>` when its letter is opened. A picture that arrives
no larger than a mark in both directions — a bullet, a rule, a tracking pixel,
often shipped with a lazy-load placeholder as its alt — is drawn as the mark it
is, with no card and no caption; and a picture the page cannot fetch says so in
place of the sender's alt, since the page, not the runtime, does the loading.
The version cannot send, delete or draft — moving a letter between folders and
turning its read flag over are the only writes — and keeps no body on disk: a
letter is fetched each time it is opened, the list cache holds only the fields
a row draws, and the account documents, preferences and star and snooze marks
are otherwise what stays. The second
capability, `entity.read`, is what the host requires before a menu page may
hand text to a command; the runtime calls only `storage.plugin`.
`tests/test_mail.py` pins the manifest, the page and the runtime to one
command id, one set of action names and one version, and pins the credential
promise to the structs: no password or token field crosses the page bridge.

`com.mypaste.music` — the music tab (order 60, also in the ⌘K launcher) — is a
menu package with a runtime of its own. `music.panel` is a hand-written
`panel.html`; every search, chart, playable address, lyric and favourite is
resolved by the compiled `music` binary, which reaches NetEase, QQ Music,
Kuwo and the GD Studio aggregator only through the host's network proxies and
the hosts its manifest declares. A search the platform answers with nothing is
retried once through the aggregator, and a platform that cannot resolve a
playable address is rescued the same way: the row the aggregator returns is
adopted, so the cover, lyric and queue follow what is playing. A YesPlayMusic
plugin is a play source too: the page inspects a GitHub repository, lists the
destinations the plugin will visit, and runs its `search` / `stream` /
`lyrics` exports in the extension's own QuickJS runtime; the plugin reaches
only the destinations it declares for that one call, through
`network.managed`. Saved preferences, favourites, searches and installed
plugins live in the package's private `storage.plugin` directory. The binary
embeds QuickJS, so each platform build is about 33 MB stripped and the archive
about 43 MB: raise 设置 › 扩展 › 插件包上限 to 64 MB before installing it.

`com.mypaste.colors` — the palette tab (order 56, Ctrl+Alt+C) — is a menu
package with a runtime: the page invokes the internal `colors.request` command
for the day's palette or for a shade scale built from one colour, and
favourites live behind `storage.plugin`. The page is hand-written and ships
verbatim.

`com.mypaste.url-tool` — the URL tools tab (order 68, dock chord Ctrl+Alt+U,
also in the launcher) — runs no process: URL, Base64 and JWT inspection and
the HTML / Unicode / JSON transforms all happen in the page, and copying goes
through the host's `clipboard.write`. Its page is bundled from
`src/panel.html` and `src/main.ts` by the package's own `scripts/build.mjs`
and committed at the package root; `tests/test_url_tool.py` rebuilds it and
refuses a stale copy.

`com.mypaste.data-settings` — the data tab of the settings window — is a menu
page with no runtime at all: the archive holds the manifest and the
hand-written `panel.html` that `data.panel` (order 51) names. The page reaches
the host only through `settings.data`; picking files, inspecting archives and
every write stay on the host side. The page bytes are the ones the app embeds,
so installing this package from the marketplace leaves it first-party.

`com.mypaste.data-stats` — the statistics tab of the settings window — is also
a menu page with no runtime: `stats.panel` (order 52) names a hand-written
`panel.html` that draws the KPI row, the 30-day stacked chart, the form donut,
the weekday/hour heatmap and the source bars. It declares only `stats.read`,
so the host computes every aggregate from its own SQLite connection and sends
counts plus its form labels; item bodies, titles, asset bytes and paths never
enter the page (host D-1121). The page takes the host's surface tokens and its
first frame follows the system appearance until the host's `theme` answer
arrives, and its refresh control is the host's quiet 30px button rather than an
outlined one of its own.

`com.mypaste.extract` — the recognition tab of the settings window (2.0.2) —
is a UI package whose rules live in its own Go runtime. `extract.panel`
(order 54) names a hand-written `panel.html`; the page asks `extract.scan`
for every highlight and `extract.templates` to read or save the reader's own
templates, and it holds no matcher of its own. The same document is the
package's preview surface (`surface.role: "preview"`, forms `text` and
`link`), so the extension also appears in the dock's preview picker: the page
hides its paste half and reads the host's `item` text instead. Since host
2026.1124.02 the panel shortcut 「扩展预览条目」 (⌘⇧E by default, rebindable and
unbindable in 快捷键) hands the selected card to this preview in one step: when
this package is the only preview surface claiming the entry, the sheet opens
on it directly, and a picker appears only when several claim it. The third
command, `extract.keyinfo`, is the card action 「提取关键信息」: it scans the
entry with the stored templates and asks the host to copy a `名称：值`
summary through the runtime's `copy` effect. Ten built-in rules in six groups
— phone, email, shipping address, identity number, bank card, URL, IPv4,
date, amount and verification code — and the reader's templates (up to 20,
each with up to 12 regular-expression fields) highlight the text and list
each unique value with its count; a code must sit beside its keyword and be
4–8 digits, so a phone number after 验证码 is not a code. The runtime
validates what a shape alone cannot: the identity checksum and birth date,
the Luhn check on cards, real calendar days and IPv4 octets, so a long number
or an impossible date is not presented as a hit. Address recognition asks for
the shape shipping addresses share (an optional province / city / district
chain, a street word and a house number) and is deliberately a hint, not a
geocoder. No network is opened; a value reaches the clipboard only through
the host's `copy` path, and templates stay in the package's private storage,
removed with the package. The page follows the host rather than carrying a
look of its own: it sends `{v: 1, type: "ready"}`, takes the menu channel's
`theme` answer (scheme plus the host's colour and font tokens) as its palette,
and keeps no derived token of its own where the host sends one. Its controls
are the host's form metrics (D-1098: 30px fields, buttons and actions, 11px
labels), so a row of actions reads as one family. It also fills whatever frame
the host gives it — the settings menu canvas and the dock stage are both the
host's to size — so its panes scroll inside themselves and the page only
scrolls when the window is shorter than the workspace needs or too narrow for
its two columns, where the panes stack and the page scrolls rather than clipping
the last one.

`com.mypaste.sql` — the SQL toolkit extension (5.3.0) — is surface-only: the
archive is its manifest and one `preview.html`, and no process runs. The
manifest's `match` is also an eligibility gate (`minScore: 3`): the package is
offered only when the body starts with a SQL statement word and scores one
clause or statement phrase, so ordinary prose never sees it in the picker.
The surface also declares the package's default chord (`Ctrl+Alt+S`): pressed
anywhere, it opens the dock and hands the card under the eye to this page, and
设置 › 快捷键 lists the row so the reader can rebind or clear it.
The page opens for a `text` entry and owns the whole workspace. Its scanner
paints seven dialects (ANSI, PostgreSQL, MySQL, SQLite, SQL Server, Oracle
PL/SQL and BigQuery); parsing and layout come from sqlriver, a zero-dependency
parser and formatter that implements Simon Holywell's SQL Style Guide, bundled
into the page (MIT, see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)).
Three of the picker's dialects have no grammar profile of their own and are
laid out with the ANSI or PostgreSQL profile, while each keeps its own
highlighting vocabulary. The one band above the code paper chooses the dialect
and the target line width (80, 100 or 120 columns), and carries the actions;
beautifying upper-cases keywords, right-aligns
clauses into the guide's river and breaks a line at its commas when it no
longer fits. A findings rail beside the editor lists what the grammar
rejected, each row jumping to its token; an unparseable statement keeps its
exact text while its neighbours are still formatted, and a statement family the
grammar does not model is counted as "kept as written" rather than reported as
an error. Compression removes comments and folds whitespace onto one line
while preserving string literals, quoted identifiers and `/*+ */` optimizer
hints. Long lines wrap inside the pane by default; the band's wrap toggle
turns that off for horizontal scrolling. The page never executes SQL, never
opens a network connection and never writes the entry; copying is a host
request through `clipboard.write`, and the engine (`src/dialect.ts`,
`tokenize.ts`, `engine.ts`, `compress.ts`) is bundled into the page by
`scripts/build-surfaces.mjs`. The archive holds no binary and no `go.mod`.

`com.mypaste.code-edit` is a combined official package: `kind` is `"ui"`,
it ships its page and a compiled runtime, and it declares internal formatting
commands with no `placement` and `output: ["text"]`. Protocol v3 exposes those
commands only to the package's own surface; they never appear in the command
palette or another surface's registry. The runtime speaks the same newline
JSON protocol as a v2 process on stdin/stdout. Formatting runs inside the
compiled binary: Go uses `go/format`, JSON `encoding/json`, SQL its own
`internal/sqlkit` package, CSS a brace-aware re-indenter, and the remaining
languages a whitespace normalizer that never re-nests indentation. No gofmt,
rustfmt, php, python3, tidy, shfmt or Prettier CLI is looked up on the machine,
so every command works on a machine with no formatter installed. When Node
happens to exist, the runtime may use the archive's own helper scripts instead:
the reviewed `js_format.mjs` and a pinned Prettier 3.6.2 standalone build for
CSS and YAML (`engines/prettier/`, MIT, see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)); without Node the in-process
engines answer. Request text travels on stdin, never through a shell, and the
runtime reads nothing outside its own directory. Every engine is built from
this package's source: `internal/sqlkit` is the editor's SQL scanner,
diagnostics and layout, and no `replace` or import reaches another extension.
The SQL workspace does not compile it either: its page carries its own
TypeScript scanner and layout, because extensions share no code.

`com.mypaste.json` is surface-only (3.7.0): the archive is its manifest and one
`preview.html`, and no process runs. Its `surface.match` is also an eligibility
gate (`minScore: 2`): the editor is offered only for a body that starts with
`{` or `[`, so plain prose, CSV and other text clips no longer see it in the
picker or as the double-click default. The page holds the entry on the left and
every result on the right, and both panes are the same surface: editable, with
line numbers and syntax colour. Long lines wrap inside the pane by default
(the head's 自动换行 chip turns wrapping off and brings back horizontal
scrolling; a wrapped line is numbered once and its continuation rows stay
blank, so the gutter still names the line). The right pane previews the left
one: editing
the entry re-derives the chosen result after a short pause, and a hand edit on
the right makes it its own document until an action is chosen again. Both panes
lint what they hold at the position of the problem — the wrong token is
squiggled, its line number is marked, and the message sits under the pane —
while an entry that does not parse keeps the last good preview. Prettier's
standalone build with the
babel and estree plugins is bundled into
it, so beautifying never leaves the document and needs no Node. Prettier keeps
whatever escapes the source spelled, so the page shapes them itself: `\uXXXX`
and `\/` read as characters, and the 保留转义 chip re-derives the right pane in
the escaped spelling instead. The host reads
surface documents up to 1 MiB (D-1091 in the host repository), which the built
page fits. Pasting URL parameters, XML or YAML, minify, fold, escape, JSON→XML and
JSON→TypeScript all write that result pane, and
the filter box in the left pane's head evaluates a small JavaScript subset
(member access,
indexing, array methods, comparisons, a leading-dot shorthand) against the
entry. The page holds no database or file access and makes no network
request; copying is a `copy` bridge message the host performs.

Supply chain: Prettier 3.6.2 is the only third-party library in this package
(it was already pinned and vendored for code-edit; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)). The XML reader/writer, the
YAML subset reader, the TypeScript interface generator and the expression
evaluator are written here rather than pulled in, because each is small, the
page cannot use `eval` under its CSP, and a parser library would add a larger
review surface than the code it replaces. The evaluator has its own tokenizer
and parser, allows only named array and string methods, refuses
`__proto__`/`constructor`-style keys, and stops after a fixed step budget.

Build the official packages locally:

```sh
python3 scripts/build-official.py
python3 scripts/build-official.py --only com.mypaste.ferry
```

To build, test and publish in one step, use `sh scripts/release.sh`
(see [Release](#release)).

The build is deterministic — fixed Go flags, fixed zip timestamps, one entry
per package — so the same source produces the same archive and the same
SHA-256 for review. The feed carries that digest; it does not carry a
signature, and MyPaste ignores one if an older feed still has it.

Official binaries are built for macOS arm64 (`CGO_ENABLED=0`, `-trimpath`),
matching the app's first shipping platform; packages that declare a
`targets` list build every listed platform the same way. Additional targets
are added to `scripts/official_packages.py` when the app ships them.

## Build

Requirements: Bun 1.2+ and Python 3.11+ for the packaging scripts; Go 1.27+
for the official packages.

```sh
bun install                                                # esbuild + tsc
bun run test                                               # Python suite
bun run typecheck                                          # every package's TS
bun run build:surfaces                                     # every surface page
node plugins/com.mypaste.url-tool/scripts/build.mjs        # url-tool's bundled menu page
bun run build                                              # script packages
python3 scripts/build-official.py                          # official packages
sh scripts/release.sh                                      # build, test, publish
```

`dist/` will contain one ZIP-root `.mypaste-plugin` per package. The archive
root must be `mypaste.plugin.json` plus the entry script, or — for a surface
package — the manifest plus the one page `surface.entry` names.

## Release

There is no signing key: installation is the trust decision, and MyPaste
grants the capabilities listed in the install confirmation until the extension
is disabled (D-1039 in the host repository). Publishing is one command:

```sh
sh scripts/release.sh
```

It builds the official packages, runs `bun run test` against the feed, folds
`dist/` into the current commit, fast-forwards `main`, and pushes it to
`origin` (the private working repository). The same commit then goes to the
`public` remote, `mypaste/mypaste-code-extensions`. Add `--no-push` to stop
before publishing either. The marketplace feed MyPaste reads is still
`https://raw.githubusercontent.com/mypaste/mypaste-extensions-catalog/main/index.json`,
published from `dist/` with `sh scripts/publish-catalog.sh`, which merges only
the named packages into the feed index and never downgrades an entry.

The script refuses to start unless the work tree is clean on a branch that
descends from `main`. It stops at the first failure, so a failing test leaves
the rebuilt `dist/` in the tree but commits and pushes nothing. Commit the
package, page and manifest changes first: the script amends the current
commit, so it becomes the release commit. A surface package still needs the
host's install confirmation before it can run, exactly like every other
package.

## Install locally

1. Open MyPaste Go -> Preferences -> Extensions -> Third-party.
2. Choose either:
   - "Import entire folder..." and select the repository root. MyPaste
     recursively discovers the packages in `dist/` and installs each one.
   - "Install / update plugin..." and select one `.mypaste-plugin` file.
3. Refresh the list, grant only the capability each package declares, then use
   the command from the clipboard command palette.
4. For syntax highlighting, open a code item in the code-edit or code-card
   surface; each renders it with its own tokenizer.

Folder import accepts nested package folders, skips hidden directories,
`node_modules` and `.git`, ignores symbolic links, and reports each package
separately. A partial failure does not roll back packages that were already
installed successfully.

## Formatter dependencies

Standalone formatting capability packages (`mypaste.format-*`) use tools already
installed by the user and return a visible, actionable error when a dependency
is missing. Current adapters:

- JSON: Python standard library `json`
- JavaScript / TypeScript / HTML: `node` with local, reviewed formatter code
- PHP: `php` (syntax-aware token formatting, no network install)
- Python: `python3` with local formatter module
- Go: `gofmt`
- Rust: `rustfmt`

The combined `com.mypaste.code-edit` package does not depend on any of these:
its formatting is compiled into its own runtime, and Node only enables the
optional helpers shipped inside its archive (see above). All formatters read a
single JSON request from stdin and return plain text. They never execute the
code being formatted. Before publishing a new version, run the language
fixtures and the archive validator.

## Security model

- Highlighting returns tokens; it never returns HTML.
- MyPaste validates entity forms and token-kind allowlists, token count and
  total bytes again at the host boundary.
- Formatting failures preserve the original text; partial output is rejected.
- No script package in this repository requests network, file, or process
  capabilities. The official sync package does request `network.outbound`
  (HTTPS, configured hosts) and `storage.plugin`; MyPaste shows both in the
  install dialog.
- The response inspector is the one package whose destination comes from the
  user: it asks for `network.inspect`, which only the host executes, only over
  HTTPS to an address it resolved and checked — public hosts and the person's
  own network alike — and it answers with headers and a certificate summary,
  never the body (host D-1137, D-1169).
- The app's plugin capability list is a grant ceiling, not an operating-system
  sandbox.

The committed `dist/` directory is the feed source; the marketplace publishes
it to `mypaste/mypaste-extensions-catalog`:

```text
dist/
  index.json
  mypaste.format-go-3.0.0.mypaste-plugin
  mypaste.format-go-3.0.0.mypaste-plugin.sha256
  archive/            # retired packages, outside index.json
  ...
```

`index.json` is generated deterministically: `scripts/package.py` writes the
script-package entries and carries official entries over, and
`scripts/build-official.py` writes (or refreshes) the official entries.
Each entry lists the package's ID, display name, version, kind, description,
archive file name, SHA-256 and runtime protocol, and every entry carries the
sources of its own package as `repository`
(`https://github.com/mypaste/<plugin-id>`, derived and validated by
`scripts/index_metadata.py`) so the marketplace detail page can link back to the
sources. The feed carries no signature (D-1039). `repository` lives in the
index only, never in a package manifest: a host validates manifests strictly,
so a manifest field an older host does not know would make the whole package
invalid there. For the same reason hosts ignore index fields they do not
know — an older MyPaste simply does not show the repository link.

| Field | Required | Meaning |
| --- | --- | --- |
| `id` | yes | Plugin ID the host installs under. |
| `name` | yes | Display name. |
| `version` | yes | Package version. |
| `kind` | yes | `ui` or `command`, matching the package's shape. |
| `description` | yes | One-line description. |
| `fileName` | yes | Archive name inside `dist/`. |
| `sha256` | yes | Digest of the archive the host verifies before installing. |
| `runtimeProtocol` | yes | Runtime protocol the package speaks (`2`, or `0` for a package with no runtime). |
| `repository` | no | Project address, HTTPS, shown on the marketplace detail page. The host opens it only after resolving the address from its own copy of this index, keyed by plugin ID — the page never supplies a URL. |

The app fetches only
`https://raw.githubusercontent.com/zhanghuid/mypaste-code-extensions/main/dist/index.json`,
then resolves packages inside that fixed directory; it never accepts a URL or
filesystem path from the page. Commit `dist/` after every package change and
publish it with the annotated repository tag.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) and
[../mypaste-go/docs/PLUGINS.md](../mypaste-go/docs/PLUGINS.md).

## License

MIT. See [LICENSE](LICENSE). Individual toolchain dependencies remain under
their own licenses; the standalone formatter adapters call locally installed
tools and do not redistribute them, while the only redistributed dependency is
the pinned Prettier build inside code-edit and bundled into the json page,
noted above.
