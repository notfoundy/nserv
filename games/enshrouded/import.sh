#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

# The only world that a dedicated server loads. On a PC, each world has another ID.
WORLD=3ad85aea

saves="$OUT/server/savegame"
if [ -e "$saves/$WORLD" ] || [ -e "$saves/$WORLD-index" ]; then exit 0; fi

# <ID>, <ID>-1, <ID>-index, <ID>_info...
hex='[0-9a-f]'
id="$hex$hex$hex$hex$hex$hex$hex$hex"
find . -type f \( -name "$id" -o -name "${id}[-_]*" \) >"$OUT.list"
[ -s "$OUT.list" ] || die "No Enshrouded world found: its files have names such as $WORLD and $WORLD-index."

worlds="$(sed 's|.*/||; s|^\(........\).*|\1|' "$OUT.list" | sort -u)"
# shellcheck disable=SC2086
[ "$(echo "$worlds" | wc -l)" -eq 1 ] || die "Several worlds found, send the files of only one:" $worlds
[ "$(sed 's|/[^/]*$||' "$OUT.list" | sort -u | wc -l)" -eq 1 ] ||
    die "The world $worlds is in several folders, send only one."

rm -rf "$saves"
mkdir -p "$saves"
while IFS= read -r file; do
    name="$(basename "$file")"
    cp -p "$file" "$saves/$WORLD${name#"$worlds"}"
done <"$OUT.list"
