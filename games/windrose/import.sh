#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

# start.sh looks for the worlds there.
saves="$OUT/SaveProfiles/Default"
for file in "$saves"/RocksDB*/*/Worlds/*/WorldDescription.json; do
    [ ! -f "$file" ] || exit 0
done

# On a PC, the ID of the player replaces "Default".
find . -type f -path '*/RocksDB*/*/Worlds/*/WorldDescription.json' |
    sed 's|/RocksDB[^/]*/[^/]*/Worlds/.*||' | sort -u >"$OUT.list"
[ -s "$OUT.list" ] || die "No Windrose world found: send the whole RocksDB folder, not only the one of the world."
[ "$(wc -l <"$OUT.list")" -eq 1 ] || die "Several profiles found, send the folder of only one."

rm -rf "$OUT/SaveProfiles"
mkdir -p "$saves"
cp -a "$(cat "$OUT.list")"/RocksDB* "$saves/"
