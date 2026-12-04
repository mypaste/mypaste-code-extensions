#!/bin/sh
# Publish the marketplace feed from dist/ to mypaste/mypaste-extensions-catalog.
#
# MyPaste reads that repository's index.json over raw.githubusercontent.com, so
# it is a deployment copy of dist/, never a source: this script copies the
# current archives, their checksums, index.json and dist/archive/ into the feed
# checkout, commits and pushes. Historical versions already in the feed stay.
#
#   sh scripts/publish-catalog.sh
#   MYPASTE_FEED_DIR=~/src/mypaste-extensions-catalog sh scripts/publish-catalog.sh
#
# The feed checkout defaults to a sibling of this repository and is cloned on
# first use.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
REPO=${MYPASTE_FEED_REPO:-https://github.com/mypaste/mypaste-extensions-catalog.git}
DIR=${MYPASTE_FEED_DIR:-$ROOT/../mypaste-extensions-catalog}

fail() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

[ -d "$ROOT/dist" ] || fail "no dist/ to publish"
[ -f "$ROOT/dist/index.json" ] || fail "no dist/index.json to publish"

if [ -d "$DIR/.git" ]; then
  git -C "$DIR" pull --quiet --ff-only ||
    fail "$DIR has local commits; push or reset it first"
else
  git clone --depth 1 "$REPO" "$DIR"
fi

# Current feed files only. dist/archive/ mirrors the feed's archive/.
cp "$ROOT"/dist/index.json "$ROOT"/dist/*.mypaste-plugin \
  "$ROOT"/dist/*.sha256 "$DIR"/
mkdir -p "$DIR/archive"
cp "$ROOT"/dist/archive/* "$DIR/archive"/

git -C "$DIR" add -A
if git -C "$DIR" diff --cached --quiet; then
  printf 'feed is up to date at %s\n' "$(git -C "$DIR" rev-parse --short HEAD)"
  exit 0
fi

git -C "$DIR" commit --quiet \
  -m "Publish the feed from ${MYPASTE_SOURCE:-$(git -C "$ROOT" rev-parse --short HEAD)}"
git -C "$DIR" push --quiet
printf 'published %s from %s\n' \
  "$(git -C "$DIR" rev-parse --short HEAD)" "$(git -C "$ROOT" rev-parse --short HEAD)"
