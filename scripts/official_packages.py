"""The official (compiled or surface-only) extension packages.

This module is the one owner of the official package list. Both packaging
pipelines read it: scripts/build-official.py builds and archives exactly these,
and scripts/package.py skips them, because their capability model and runtime
shape are outside the run-script allowlist it validates.

A binary package's spec names the Go module that builds the entrypoint and
the asset files copied into the archive beside the manifest, plus either one
platform (`goos`/`goarch`, the host's first shipping platform; see the README)
or a `targets` list: a multi-target package ships one binary per platform
under `bin/<goos>-<goarch>/<entrypoint>` (`.exe` appended on windows), and the
host resolves the entrypoint through that layout (D-1057 in the host
repository). A binary package may also carry `surface: True` and its page
(protocol v3's UI package with a runtime of its own).

A surface-only package's spec is `{"surface": True}`: the archive holds the
manifest and the one page `surface.entry` names, and no process runs at all.
A settings-window menu package with no runtime of its own is
`{"menus": True}`: the archive holds the manifest and the pages that
`menus[].entry` names, copied verbatim. A menu package may also name a
`surface` and share the same hand-written page with it; when the package has
no `src/preview.html`, `build-official.py` stages `surface.entry` verbatim
instead of calling the surface bundler. Either shape's `assets` may be a list
(copied at the same relative path) or a mapping from source path to archive
path (private files that should not ship under `src/`).
"""

OFFICIAL = {
    "com.mypaste.sync": {
        # A settings-window menu package with a runtime of its own: the page
        # invokes sync.request, and an interval trigger runs sync.auto. Both
        # binaries ship in the same archive; the host resolves one by GOOS and
        # GOARCH (D-1057). The page is a hand-written asset, not a built
        # surface.
        "module": "plugins/com.mypaste.sync/src",
        "entrypoint": "sync",
        "package": "./cmd/mypaste-sync",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        "assets": {"panel.html": "panel.html"},
    },
    "com.mypaste.hosts": {
        # A settings-window menu package with a runtime of its own, like sync:
        # the page invokes hosts.request, and every read, parse and render of
        # /etc/hosts happens in the binary. The previous file goes to the
        # extension's private storage before a write; the one capability is
        # storage.plugin.
        "module": "plugins/com.mypaste.hosts/src",
        "entrypoint": "hosts",
        "package": "./cmd/mypaste-hosts",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        "assets": {"panel.html": "panel.html"},
    },
    "com.mypaste.music": {
        # A settings-window menu package with a runtime of its own: the page
        # invokes music.request, and every search, chart, stream address, lyric
        # and YesPlayMusic plugin call happens in the binary through the host's
        # network proxies. The page is a hand-written asset, not a built
        # surface. It moved home from mypaste/com.mypaste.music in 1.9.3.
        "module": "plugins/com.mypaste.music/src",
        "entrypoint": "music",
        "package": "./cmd/mypaste-music",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        "menus": True,
    },
    "com.mypaste.colors": {
        # A settings-window menu package with a runtime of its own: the page
        # invokes colors.request for the day's palette and its shades, and
        # favourites live behind storage.plugin. Moved home from
        # mypaste/com.mypaste.colors in 1.2.2.
        "module": "plugins/com.mypaste.colors/src",
        "entrypoint": "colors",
        "package": "./cmd/mypaste-colors",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        "menus": True,
    },
    "com.mypaste.url-tool": {
        # A settings-window menu page with no runtime: every conversion runs in
        # the page. The page is bundled from src/panel.html and src/main.ts by
        # the package's own scripts/build.mjs and committed at the package
        # root, because the surface bundler only owns surface templates.
        # Moved home from mypaste/com.mypaste.url-tool in 1.0.1.
        "menus": True,
    },
    "com.mypaste.hoppscotch": {
        # A settings-window menu package with a runtime of its own: the page is
        # the request builder and the workspace, and the binary is the only
        # thing that dials a URL and the only thing that touches the saved
        # document. It declares longRunning because one send may wait on a slow
        # endpoint; the page caps a send at the API's own timeout.
        "module": "plugins/com.mypaste.hoppscotch/src",
        "entrypoint": "hoppscotch",
        "package": "./cmd/mypaste-hoppscotch",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        "assets": {"panel.html": "panel.html"},
    },
    "com.mypaste.mail": {
        # A settings-window menu package with a runtime of its own: the page is
        # the reading surface and the binary is the only thing that speaks IMAP
        # over TLS to the provider. Passwords never cross the page bridge — they
        # live in storage.plugin and only the runtime reads them, one process
        # per call. Read-only in this version: no send, delete or move.
        "module": "plugins/com.mypaste.mail/src",
        "entrypoint": "mail",
        "package": "./cmd/mypaste-mail",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
        # One settings-window menu page: the entry the manifest names ships
        # verbatim, and the window draws both reading and the accounts view.
        "menus": True,
    },
    "com.mypaste.code-edit": {
        # A UI package with a runtime of its own: the page plus the Go
        # formatter that runs in process. Only this package's surface can
        # reach these internal commands.
        "surface": True,
        "module": "plugins/com.mypaste.code-edit/src",
        "entrypoint": "code-edit",
        "package": "./cmd/mypaste-code-edit",
        "assets": {
            "src/engines/js_format.mjs": "engines/js_format.mjs",
            "src/engines/prettier.mjs": "engines/prettier.mjs",
        },
        # The pinned Prettier runtime (standalone plus the postcss and yaml
        # plugins) is copied from node_modules at build time, never hand-copied
        # into src/.
        "prettier": "engines/prettier",
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.calculator": {
        # A scratch sheet that runs as both a surface and a settings menu page
        # (host D-1234): the page evaluates every row in the document, and
        # copying or saving still goes through the host. No process runs and
        # nothing leaves the machine.
        "surface": True,
    },
    "com.mypaste.code-card": {
        "surface": True,
    },
    "com.mypaste.data-settings": {
        # A settings-window menu page with no runtime: the page reaches the
        # host only through the settings.data service, and every file choice,
        # check and write stays on the host side. The page is the one the host
        # embeds, byte for byte, so installing it from the marketplace keeps
        # the package first-party.
        "menus": True,
    },
    "com.mypaste.data-stats": {
        # A settings-window menu page with no runtime: the page draws the
        # dashboard and reaches the host only through stats.read, which returns
        # aggregate counts and the host's form labels. Item bodies, titles and
        # paths never enter the page (host D-1121).
        "menus": True,
    },
    "com.mypaste.diff-view": {
        "surface": True,
    },
    "com.mypaste.extract": {
        # A settings-window menu page and a preview surface sharing one
        # hand-written document, and a Go runtime that owns every rule: the
        # page, the dock preview and the card action all scan through
        # extract.scan, and the reader's templates live in the package's
        # private storage. Nothing here opens the network.
        # `build-official.py` copies the page verbatim because the package has
        # no src/preview.html.
        "menus": True,
        "surface": True,
        "module": "plugins/com.mypaste.extract/src",
        "entrypoint": "extract",
        "package": "./cmd/mypaste-extract",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.logs": {
        # A settings-window menu page with no runtime: the page reaches the
        # host only through the four closed logs methods, and the host keeps
        # the instrumentation. Installing and enabling this package is what
        # turns recording on (host D-1121).
        "menus": True,
    },
    "com.mypaste.image-edit": {
        # A UI package with a runtime of its own: the page ships with the Go
        # helper that asks the host for OCR text (and boxes) and writes to the
        # clipboard. Region OCR and local redaction are reachable only from
        # this package's surface.
        "surface": True,
        "module": "plugins/com.mypaste.image-edit/src",
        "entrypoint": "image-edit",
        "package": "./cmd/mypaste-image-edit",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.link-mime": {
        # A headless link capability with no placement: it answers on the
        # `link` form only when another surface invokes it through the
        # registry, so the host never shows it on its own. The type table is
        # embedded in the binary, and the process only reads URL text.
        "module": "plugins/com.mypaste.link-mime/src",
        "entrypoint": "link-mime",
        "package": "./cmd/mypaste-link-mime",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.link-inspector": {
        # A surface-only package: the page reaches the detector through the
        # host's registry and invoke, and has no runtime of its own.
        "surface": True,
    },
    "com.mypaste.json": {
        # A surface-only package: Prettier's standalone build and the babel /
        # estree plugins are bundled into the page itself, so no process runs
        # and nothing else ships. The host reads surface documents up to 1 MiB
        # (D-1091), which the built page fits inside.
        "surface": True,
    },
    "com.mypaste.timestamp": {
        "surface": True,
    },
    "com.mypaste.boards": {
        "script": True,
    },
    "com.mypaste.saved-searches": {
        "script": True,
    },
    "com.mypaste.backup-scheduler": {
        "script": True,
    },
    "com.mypaste.history-cleanup": {
        # The host's palette projects these trigger commands by their
        # history.cleanup capability and palette placement (host D-1094).
        "script": True,
    },
    "com.mypaste.httpstat": {
        # A UI package with a runtime of its own (like code-edit): the page
        # ships with the Go probe binary, and the internal `probe` command is
        # reachable only from this package's surface. The binary owns the
        # request and the timing; the page has no network policy of its own.
        "surface": True,
        "module": "plugins/com.mypaste.httpstat/src",
        "entrypoint": "httpstat",
        "package": "./cmd/mypaste-httpstat",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.response-inspector": {
        # A UI package with a runtime of its own (like httpstat): the page
        # ships with the Go runtime, and the internal `inspect` command is
        # reachable only from this package's surface. The host's
        # `network.inspect` service owns the destination policy, the request
        # and the certificate reading; the page and this binary open no socket.
        "surface": True,
        "module": "plugins/com.mypaste.response-inspector/src",
        "entrypoint": "response-inspector",
        "package": "./cmd/mypaste-response-inspector",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.translate": {
        # A UI package with a Go runtime (like response-inspector): the page
        # holds the reading layout and the word card, and the runtime is the
        # only thing that talks to translate.googleapis.com. The host's
        # `network.outbound` proxy owns the destination policy; the source
        # paragraphs are the only bytes sent, and no result is stored.
        "surface": True,
        "module": "plugins/com.mypaste.translate/src",
        "entrypoint": "translate",
        "package": "./cmd/mypaste-translate",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    "com.mypaste.ocr": {
        # A settings-window menu package with a resident runtime of its own:
        # the page draws the capture and invokes ocr.request for recognition,
        # pixel sampling and translation. Screenshots and OCR come from the
        # host's closed services (host D-1320); translation leaves the machine
        # only through the host's network proxy to the one declared host. The
        # page ships verbatim beside the binary.
        "menus": True,
        "module": "plugins/com.mypaste.ocr/src",
        "entrypoint": "ocr",
        "package": "./cmd/mypaste-ocr",
        "targets": [
            {"goos": "darwin", "goarch": "arm64"},
            {"goos": "darwin", "goarch": "amd64"},
        ],
    },
    "com.mypaste.ferry": {
        "module": "plugins/com.mypaste.ferry/src",
        "entrypoint": "ferry",
        "package": "./cmd/mypaste-ferry",
        "assets": [],
        "goos": "darwin",
        "goarch": "arm64",
    },
    # The SQL workspace is a surface-only package: its scanner, diagnostics,
    # formatter and compressor live in the page, so no process runs and the
    # archive carries one HTML document.
    "com.mypaste.sql": {
        "surface": True,
    },
}
