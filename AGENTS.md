# Repository Guidelines

This repository contains independently installable MyPaste code extensions. It
does not contain the MyPaste app or its database. Every package speaks MyPaste
plugin protocol v3 (`docs/PLUGINS.md` in the app repository).

- Each package lives under `plugins/<plugin-id>/` and must have
  `mypaste.plugin.json` directly in that directory. Packages share nothing: a
  package's `src/` is its own code, and no package imports from another.
- Protocol v3 has two roles: **surface** — has UI, ships a page, runs no
  process — and **capability** — no UI, only commands, reached by the host or
  by a surface through the registry. The shapes here are:
  - **run-script capability** — a `run`/`run.sh` speaking the line protocol
    (v3 keeps v2's process protocol), packaged by `scripts/package.py`;
  - **binary capability** — a Go program under `src/`, packaged by
    `scripts/build-official.py`;
  - **surface** — a manifest `surface: {entry, forms, role}` plus one page.
    `role` is `open` (the target of "open this entity") or `preview` (drawn
    into the dock's card preview). A page may also ship a runtime and internal
    commands (code-edit); protocol v3 lets only that package's own surface
    reach them. Json and SQL are surface-only and bundle their engine into the
    page. An optional `shortcut` on the surface gives the package a default
    chord that opens this page for the current entry: system-wide when the
    package also ships menus, dock-local otherwise, and the reader may rebind
    it in 设置 › 快捷键 (host D-1215).
  - **settings-window menu page** — a manifest `menus` entry (or several) plus
    the page each `entry` names, copied verbatim: no surface, no runtime
    (com.mypaste.data-settings, com.mypaste.data-stats).
  - **settings-window menu page with a page source** — the same shape, with
    the page written in `src/panel.html` (one `<style>`, one `<script>`).
    `scripts/build-surfaces.mjs` minifies those two blocks into the shipped
    `panel.html`, because the host reads a menu document under 256 KiB; the
    file is generated, never edited by hand, and its header carries the
    source's sha256 so a stale build is caught (com.mypaste.hoppscotch).
- **Every `ui` package opens from the dock's selected record** (host D-1329).
  A surface package has the entry window; a menu-only package puts
  `panelShortcut` on one menu. Both declare `entity.read`, and the page handles
  the host's `item` message — text `{kind, entryId, title, text}` or image
  `{kind, entryId, title, mime, dataURL}` — instead of opening blank. `entryId`
  is that record's own number: the page may hand it back to its own runtime's
  closed services (ocr.read, asset.read), never read the database itself. New
  packages must satisfy this; `tests/test_packages.py` holds the shrinking
  allowlist of packages that predate the rule.
- Formatting packages are capabilities: only `entity.read`, one `format`
  command with `output: ["text"]` and no `placement`. They must return the
  original input on failure and must never execute user code; the host never
  writes their answer to the clipboard. Syntax highlighting is no longer a
  capability package: the code-edit and code-card surfaces render it with their
  own tokenizers (the SQL workspace is such a surface).
- Every manifest is `manifestVersion: 3`. Every command declares non-empty
  `forms` (a subtree of the host's entity tree: `text`/`plain`/`rich`, `link`,
  `color`, `media`/`image`/`audio`/`video`, `file`/`document`/`archive`/
  `folder`/`other`), optionally `output`, and optionally `placement`
  (`palette`, `card-action`, `trigger`). A command without `placement` is a
  pure capability the registry exposes to surfaces. A command that consumes
  the entity declares `"capabilities": ["entity.read"]` on itself: a surface
  invocation passes its buffer as pipe input, and the host checks the
  command's own list before it does. The field may only narrow the package
  grant, never widen it. Languages are an extension's internal concern: the
  host never infers one, and v3 has no `languages` field. Every `runtime`
  block declares `"protocolVersion": 2` beside `mode` and `entrypoint`: v3
  keeps the v2 process protocol, and the host rejects a package without the
  declaration.
- Capabilities are the closed service list of PLUGINS.md section 6
  (`entity.read`, `entity.save`, `copy`, `clipboard.write`, `entry.payload`,
  `secret.read`, `network.outbound`, `storage.plugin`, `companion.read`,
  `backup.schedule`, `boards.control`, `saved-searches.control`,
  `backup.sync`, `data.read`, `asset.read`, `settings.data`, `stats.read`, and
  `surface.network` (official packages only: it widens that package's own
  surface document, host D-1100; `network.inspect` is official-only too: the
  host fetches one user-entered public HTTPS address and reports headers and
  the certificate summary, host D-1131); ask for the
  least one that does the job. A run-script package that needs one of the
  three control services must also declare the page action it opens
  (`boards` or `saved-searches`) on exactly one palette command. Control
  commands the host drives declare a closed `role` (`board-membership`,
  `board-create`, `board-update`, `board-delete`, `board-export`,
  `saved-search-create`, `saved-search-update`, `saved-search-delete`,
  `backup-run`) on a `trigger` command, with the capability that role needs.
  The host resolves these by role, never by command ID (myPaste D-1096), so a
  command may be renamed without breaking its bridge.
- Official packages (`plugins/com.mypaste.*`, listed in
  `scripts/official_packages.py`) are packaged only by
  `scripts/build-official.py`; `scripts/package.py` skips them and their
  capability model is not bound by the run-script allowlist. Binary packages
  are compiled Go programs with their own `go.mod` under
  `plugins/<plugin-id>/src/`.
- Surface packages keep their sources in `plugins/<plugin-id>/src/`: the page
  template (`preview.html`, markup and styles, exactly one `<!--bundle-->`)
  and the TypeScript it loads. `plugins/<plugin-id>/preview.html` is generated
  by `scripts/build-surfaces.mjs` (esbuild, one IIFE) and is
  what ships; edit the sources, never the generated file. The build refuses a
  page over 1 MiB, which is also the host's surface-document ceiling (D-1091 in
  the app repository); every plugin text that crosses the bridge still stays
  under 256 KiB. A page too large for that ceiling keeps its heavy engine
  beside a runtime instead. A template may be a
  complete document or a fragment the host wraps; the generated entry holds
  the bundled script either way, and it may only talk to the host through the
  fixed bridge in its own `src/bridge.ts`. It has no database, asset,
  preference or filesystem access and must not fetch anything over the
  network, except a package that declares `surface.network` (official only,
  host D-1100): that one may load remote images, media and text, and must
  still explain every failed fetch on the page.
- `servers/mypaste-relay/` is a standalone HTTPS relay service (own `go.mod`),
  not a plugin package; deploy it separately. The ferry↔relay wire protocol
  (`mypaste-relay-v1`) is frozen: changing it is a breaking protocol change
  owned by the relay server, and ferry's copy of the constants in
  `plugins/com.mypaste.ferry/src/internal/relayproto/` changes with it, not
  independently.
- Official binaries target macOS arm64 (`CGO_ENABLED=0`, `-trimpath`), the
  app's first shipping platform. Add a platform only when the app ships it.
- Adding a command target, capability or runtime field means bumping the package
  version and rebuilding `dist/`, because grants bind to the manifest digest:
  existing installs keep working until the user installs the new package.
- Do not add network, file, process, history or secret capabilities to the
  script packages without a new threat model and explicit maintainer review.
- Verify before committing: `bun run build:surfaces`, `bun run check`, and
  (when official packages changed) `go test ./...` under each touched
  `plugins/*/src` or `servers/*` module plus
  `python3 -m unittest discover -s tests`.
- Commit each language family or protocol change separately when practical.
- Commit `dist/` because it is the feed source consumed by MyPaste. It must
  contain only verified packages, their `.sha256` files, and `index.json`;
  retired archives stay under `dist/archive/` with their checksums.
- Do not commit `node_modules/`, credentials, or temporary build files.
- English identifiers and commit subjects; user-facing plugin descriptions may
  be Chinese.

## Repository layout and release line (2026-12-04)

- `origin` is the private working repository
  (`zhanghuid/mypaste-code-extensions`) and the source of truth.
  `public` is its mirror at `mypaste/mypaste-code-extensions`. A release
  pushes `main` to `origin` first, then to `public`; the public mirror never
  carries a commit the private repository does not already have.
- One directory per role: `plugins/<plugin-id>/` for installable packages,
  `sources/<id>/` for companion plugins another runtime loads
  (`ypm-plugin-luoxue` is a YesPlayMusic plugin the music extension installs by
  URL), `servers/<id>/` for server components with their own Go module, and
  `dist/` for the marketplace feed.
- The feed MyPaste reads is still
  `https://raw.githubusercontent.com/mypaste/mypaste-extensions-catalog/main/index.json`.
  `dist/` is its source and `sh scripts/publish-catalog.sh [plugin-id...]`
  publishes it: only the named packages (all of `dist/` when none is named)
  get their archives and index entries replaced, so an entry this checkout
  did not build is never downgraded and a newer feed entry is left alone. The
  per-package `mypaste/<plugin-id>` repositories, `mypaste-relay` and the
  public feed repository are published copies from the 2026-12-04 split, not
  sources; do not edit them by hand.
- A moved repository keeps its module path usable: the relay stays
  `github.com/zhanghuid/mypaste-code-extensions/servers/mypaste-relay`
  here, and a publish to its legacy mirror rewrites the path there.
