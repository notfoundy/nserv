#!/bin/sh
# Run by "nserv save import", see import_archive in cli/lib/backup.sh: the current folder holds the received
# files, and OUT the ones already in the layout of backup-paths. Puts the others there.
set -eu

# The web interface only shows the lines that start with this sign.
die() { echo "✗ $*" >&2; exit 1; }

saves="$OUT/persistentdata/Saves"

# The settings of another server, with its passwords.
remove_settings() { find "$saves" -type f -name ServerHostSettings.json -exec rm -f {} +; }

# VR_SAVE_NAME in compose.yml.
for file in "$saves"/v*/world/AutoSave_*; do
    if [ -e "$file" ]; then remove_settings; exit 0; fi
done

find . -name 'AutoSave_*' | sed 's|/[^/]*$||' | sort -u >"$OUT.list"
[ -s "$OUT.list" ] || die "No V Rising world found: its folder contains files such as AutoSave_1.save.gz."
[ "$(wc -l <"$OUT.list")" -eq 1 ] || die "Several worlds found, send the folder of only one."
world="$(cat "$OUT.list")"

# The version of the save format, which the game needs to find the world.
version="$(basename "$(dirname "$world")")"
case "$version" in
    v[0-9] | v[0-9][0-9]) ;;
    *) version=v4 ;;
esac

rm -rf "$saves"
mkdir -p "$saves/$version"
cp -a "$world" "$saves/$version/world"
remove_settings
