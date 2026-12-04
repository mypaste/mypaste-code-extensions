#!/bin/sh
# Publish the marketplace feed from dist/ to mypaste/mypaste-extensions-catalog.
#
# MyPaste reads that repository's index.json over raw.githubusercontent.com, so
# it is a deployment copy of dist/, never a source. This script publishes the
# named packages — every package in dist/index.json when none is named — by
# copying their current archive and checksum and merging only their entries
# into the feed index. Every other entry in the feed is left exactly as it is,
# so a package this checkout did not build is never downgraded, and an entry
# the feed already carries at the same or a newer version is left alone too.
# Historical versions already in the feed stay.
#
#   sh scripts/publish-catalog.sh com.mypaste.music
#   sh scripts/publish-catalog.sh                  # every package in dist/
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

# Current archives and checksums for the named packages only.
for id in "$@"; do
  found=""
  for file in "$ROOT"/dist/"$id"-*.mypaste-plugin; do
    [ -f "$file" ] || continue
    found=1
    cp "$file" "$DIR"/
    cp "$file".sha256 "$DIR"/
  done
  [ -n "$found" ] || fail "dist/ has no archive for $id"
done

# Retired packages: dist/archive/ mirrors the feed's archive/.
mkdir -p "$DIR/archive"
for file in "$ROOT"/dist/archive/*; do
  [ -e "$file" ] || continue
  cp "$file" "$DIR/archive"/
done

# Merge the index entries: only the named ids (or all of dist/) are replaced,
# and never by an older version than the feed already carries.
python3 -I - "$ROOT/dist/index.json" "$DIR/index.json" "$@" <<'PY'
import json
import sys

dist_path, feed_path, *named = sys.argv[1:]
with open(dist_path, encoding="utf-8") as handle:
    dist = json.load(handle)
with open(feed_path, encoding="utf-8") as handle:
    feed = json.load(handle)

def version(text):
    parts = []
    for piece in str(text).split("."):
        parts.append(int(piece) if piece.isdigit() else piece)
    return parts

wanted = set(named) if named else {entry["id"] for entry in dist["packages"]}
if not wanted:
    sys.exit("error: dist/index.json lists no packages")
feed_ids = {entry["id"] for entry in feed["packages"]}
dist_ids = {entry["id"] for entry in dist["packages"]}
missing = sorted(wanted - dist_ids)
if missing:
    sys.exit(f"error: dist/index.json has no entry for {', '.join(missing)}")

replaced = []
for entry in feed["packages"]:
    if entry["id"] not in wanted:
        continue
    current = next(item for item in dist["packages"] if item["id"] == entry["id"])
    if version(current["version"]) < version(entry["version"]):
        print(f"skipped {entry['id']}: the feed has {entry['version']}, "
              f"dist has {current['version']}")
        continue
    entry.clear()
    entry.update(current)
    replaced.append(entry["id"])

added = []
for entry in dist["packages"]:
    if entry["id"] in feed_ids or entry["id"] not in wanted:
        continue
    feed["packages"].append(entry)
    added.append(entry["id"])

feed["generated"] = dist.get("generated", feed.get("generated"))
with open(feed_path, "w", encoding="utf-8") as handle:
    json.dump(feed, handle, ensure_ascii=False, indent=2)
    handle.write("\n")

print(f"replaced {len(replaced)}, added {len(added)}, "
      f"untouched {len(feed['packages']) - len(replaced) - len(added)}")
PY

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
