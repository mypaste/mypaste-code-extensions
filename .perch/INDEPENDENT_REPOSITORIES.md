# Independent MyPaste extension repositories

This is a one-time local publisher. It copies the tracked files of each
independent unit from the original monorepo into fresh repositories, commits
them, and creates matching public repositories under the `mypaste` GitHub
organization. It does not modify the monorepo.

- One repository per directory under `plugins/` (25 packages).
- One repository for `servers/mypaste-relay`.
- One repository for the published marketplace feed in `dist/`.

GitHub repository names are the plugin IDs, `mypaste-relay`, and
`mypaste-extensions-catalog`. Run with `--create-remotes` only after the local
repositories and commits have been reviewed.
