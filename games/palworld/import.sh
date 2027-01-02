#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

CONFIG="$OUT/Config/LinuxServer/GameUserSettings.ini"

# world_id <GameUserSettings.ini>: prints the ID of the world that the server loads.
world_id() { sed -n 's/^DedicatedServerName=\([0-9A-Za-z_-]*\).*/\1/p' "$1" | head -n 1; }

if [ -f "$CONFIG" ]; then
    id="$(world_id "$CONFIG")"
    if [ -n "$id" ] && [ -f "$OUT/SaveGames/0/$id/Level.sav" ]; then exit 0; fi
fi

# The game keeps older copies of a world in its own folder.
find . -type f -name Level.sav ! -path '*/backup/world/*' >"$OUT.list"
[ -s "$OUT.list" ] || die "No Palworld world found: its folder contains Level.sav."
if [ "$(wc -l <"$OUT.list")" -gt 1 ]; then
    find . -type f -name GameUserSettings.ini >"$OUT.configs"
    while IFS= read -r file; do
        id="$(world_id "$file")"
        [ -z "$id" ] || grep "/$id/Level.sav\$" "$OUT.list" || true
    done <"$OUT.configs" | sort -u >"$OUT.active"
    [ "$(wc -l <"$OUT.active")" -eq 1 ] || die "Several worlds found, send the folder of only one."
    mv "$OUT.active" "$OUT.list"
fi

world="$(dirname "$(cat "$OUT.list")")"
id="$(basename "$world")"
# The folder may have been renamed, or its content sent without it.
if [ "${#id}" -ne 32 ] || [ -n "$(echo "$id" | tr -d 0-9A-Fa-f)" ]; then
    id="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n' | tr a-f A-F)"
fi

rm -rf "$OUT/SaveGames" "$OUT/Config"
mkdir -p "$OUT/SaveGames/0" "$(dirname "$CONFIG")"
cp -a "$world" "$OUT/SaveGames/0/$id"
# Comes from a world hosted on a PC, and would replace the settings and passwords of the server.
rm -f "$OUT/SaveGames/0/$id/WorldOption.sav"
# Without this, the server would create a new world.
printf '[/Script/Pal.PalGameLocalSettings]\nDedicatedServerName=%s\n' "$id" >"$CONFIG"

if [ -e "$world/Players/00000000000000000000000000000001.sav" ]; then
    echo "This world was hosted on a PC: its host will start with a new character, see games/palworld/README.md." >&2
fi
