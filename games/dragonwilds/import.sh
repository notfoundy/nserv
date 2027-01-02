#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

[ ! -e "$OUT/RSDragonwilds" ] || exit 0

saves="$OUT/RSDragonwilds/Saved/SaveGames"
find . -type f -name '*.sav' >"$OUT.list"
[ -s "$OUT.list" ] || die "No .sav file found."
mkdir -p "$saves"
while IFS= read -r file; do
    [ ! -e "$saves/$(basename "$file")" ] || die "Several files are named $(basename "$file"): send only one world."
    cp -p "$file" "$saves/"
done <"$OUT.list"
