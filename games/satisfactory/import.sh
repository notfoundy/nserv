#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

[ ! -e "$OUT/saved/server" ] || exit 0

find . -type f -name '*.sav' >"$OUT.list"
[ -s "$OUT.list" ] || die "No .sav file found."
mkdir -p "$OUT/saved/server"
while IFS= read -r file; do
    [ ! -e "$OUT/saved/server/$(basename "$file")" ] ||
        die "Several files are named $(basename "$file"): send only one folder of saves."
    cp -p "$file" "$OUT/saved/server/"
done <"$OUT.list"

blueprints="$(find . -type d -name blueprints | head -n 1)"
if [ -n "$blueprints" ] && [ ! -e "$OUT/saved/blueprints" ]; then
    cp -a "$blueprints" "$OUT/saved/blueprints"
fi
