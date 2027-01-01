#!/usr/bin/env bash
# Tests the saves and backups with a fake docker. Usage: tests/saves_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

APP="$TMP/app"
DATA="$APP/data/demo"
BACKUPS="$APP/backups/demo"
mkdir -p "$APP/games/demo" "$TMP/bin" "$TMP/state"
cp -R "$REPO/nserv" "$REPO/lib" "$APP/"
printf 'services:\n  demo:\n    image: example/demo:latest\n' >"$APP/games/demo/compose.yml"
printf '# comment\ngame/worlds\ngame/world id\n' >"$APP/games/demo/backup-paths"
touch "$APP/games/demo/.env"

export STATE="$TMP/state" PATH="$TMP/bin:$PATH" GAME_ENGINE=docker START_CHECK_SECONDS=1

# "run" executes the real script in the data folder. "running" exists while the game runs,
# "broken-world" holds the content of a world that crashes the game.
cat >"$TMP/bin/docker" <<'SH'
#!/bin/sh
echo "$*" >>"$STATE/calls"
case "$*" in
    "compose version" | "image inspect"*) ;;
    *" down") rm "$STATE/running" ;;
    *" up --detach") touch "$STATE/running" ;;
    *" ps --all --quiet") echo container ;;
    *" logs --tail 30") ;;
    "ps --format"*) [ ! -e "$STATE/running" ] || echo game-demo ;;
    "inspect"*)
        if [ -e "$STATE/broken-world" ] && cmp -s "$STATE/broken-world" "$DATA/game/worlds/world"; then
            echo "restarting 1"
        else
            echo "running 0"
        fi
        ;;
    "run "*)
        [ ! -e "$STATE/run-fails" ] || exit 1
        while [ "$1" != sh ]; do
            if [ "$1" = --volume ]; then cd "${2%:/data:*}" || exit 1; fi
            shift
        done
        exec "$@"
        ;;
    *) echo "unexpected: $*" >&2; exit 1 ;;
esac
SH
chmod +x "$TMP/bin/docker"
export DATA

nserv() { "$APP/nserv" "$@" >"$TMP/out" 2>"$TMP/err"; }

fail() {
    echo "FAIL: $*" >&2
    cat "$TMP/out" "$TMP/err" >&2
    exit 1
}

refused() { if nserv "$@"; then fail "should be refused: $*"; fi; }

# write_world <content>: what the game does when people play.
write_world() {
    mkdir -p "$DATA/game/worlds"
    echo "$1" >"$DATA/game/worlds/world"
}

world_is() { [[ "$(cat "$DATA/game/worlds/world" 2>/dev/null)" == "$1" ]] || fail "expected world: $1"; }
active_is() { nserv save list demo; grep -qx "\* $1" "$TMP/out" || fail "expected active save: $1"; }
count() { find "$1" -name '*.tar.gz' | wc -l; }

# A backup made before named saves, with the configuration.
mkdir -p "$DATA/game"
echo "password" >"$DATA/game/config"
write_world old
mkdir -p "$BACKUPS"
tar -czf "$BACKUPS/20260101-050000.tar.gz" -C "$DATA" game

nserv save list || fail "list"
[[ -f "$BACKUPS/main/20260101-050000.tar.gz" ]] || fail "the old backup was not moved to main"
active_is main

nserv save export demo main 20260101-050000.tar.gz || fail "export of an old backup"
if grep -q config < <(tar -tzf "$TMP/out"); then fail "the configuration was exported"; fi

# A new save is empty, and the configuration does not move.
write_world main-1
echo id-main >"$DATA/game/world id"
touch "$STATE/running"
nserv save new demo coop || fail "new"
active_is coop
[[ -e "$STATE/running" ]] || fail "the game was not restarted"
[[ ! -e "$DATA/game/worlds" && ! -e "$DATA/game/world id" ]] || fail "the new save is not empty"
[[ "$(cat "$DATA/game/config")" == password ]] || fail "the configuration was lost"
refused save new demo coop
refused save new demo main

# Each save comes back as it was, without leftovers from the other one.
write_world coop-1
nserv save use demo main || fail "use main"
world_is main-1
[[ "$(cat "$DATA/game/world id")" == id-main ]] || fail "the second path was not restored"
nserv save use demo coop || fail "use coop"
world_is coop-1
[[ ! -e "$DATA/game/world id" ]] || fail "two saves were mixed"

# A stopped game stays stopped.
rm "$STATE/running"
nserv save use demo main || fail "use while stopped"
[[ ! -e "$STATE/running" ]] || fail "the game was started"
touch "$STATE/running"

# A save that crashes the game is rolled back.
echo coop-1 >"$STATE/broken-world"
refused save use demo coop
world_is main-1
active_is main
[[ -e "$STATE/running" ]] || fail "the game was not restarted after the rollback"
rm "$STATE/broken-world"

# Without a backup, nothing is replaced.
touch "$STATE/run-fails"
refused save use demo coop
rm "$STATE/run-fails"
world_is main-1
active_is main

# Export and import.
write_world main-2
nserv save export demo || fail "export"
cp "$TMP/out" "$TMP/main.tar.gz"
nserv save import demo copy <"$TMP/main.tar.gz" || fail "import from stdin"
nserv save import demo copy2 "$TMP/main.tar.gz" || fail "import from a file"
refused save import demo copy "$TMP/main.tar.gz"
world_is main-2
active_is main
write_world main-3
nserv save use demo copy || fail "use an imported save"
world_is main-2

# Bad archives.
echo junk >"$TMP/junk"
refused save import demo bad "$TMP/junk"
head -c 60 "$TMP/main.tar.gz" >"$TMP/cut.tar.gz"
refused save import demo bad "$TMP/cut.tar.gz"
mkdir -p "$TMP/links/game/worlds" "$TMP/other/elsewhere"
ln -s /etc "$TMP/links/game/worlds/etc"
tar -czf "$TMP/links.tar.gz" -C "$TMP/links" game
refused save import demo bad "$TMP/links.tar.gz"
tar -czf "$TMP/other.tar.gz" -C "$TMP/other" elsewhere
refused save import demo bad "$TMP/other.tar.gz"
if compgen -G "$BACKUPS/bad*" >/dev/null || compgen -G "$BACKUPS/.import*" >/dev/null; then
    fail "a refused import left files behind"
fi

# Names.
refused save new demo ../evil
refused save import demo .hidden "$TMP/main.tar.gz"
refused save use demo unknown
refused save export demo main ../copy/x.tar.gz

# Restore acts on the active save only.
nserv save use demo main || fail "back to main"
world_is main-3
refused restore demo 20260101-050000.tar.gz </dev/null
world_is main-3
nserv restore demo 20260101-050000.tar.gz --yes || fail "restore"
world_is old
[[ "$(cat "$DATA/game/config")" == password ]] || fail "restore touched the configuration"
compgen -G "$BACKUPS/main/pre-restore-*.tar.gz" >/dev/null || fail "no pre-restore backup"
nserv save use demo copy || fail "use after a restore"
nserv save use demo main || fail "back to the restored save"
world_is old

# Rotation: per save, and never the last backup.
for day in 1 2 3 4 5 6 7 8 9; do
    cp "$TMP/main.tar.gz" "$BACKUPS/main/2026020$day-050000.tar.gz"
done
before="$(count "$BACKUPS/copy")"
nserv backup demo || fail "backup"
[[ "$(find "$BACKUPS/main" -name '[0-9]*.tar.gz' | wc -l)" -eq 7 ]] || fail "rotation"
[[ "$(count "$BACKUPS/copy")" -eq "$before" ]] || fail "the rotation touched another save"
BACKUP_KEEP=0 nserv backup demo || fail "backup without rotation"
[[ "$(find "$BACKUPS/main" -name '[0-9]*.tar.gz' | wc -l)" -eq 1 ]] || fail "the last backup was deleted"

nserv save list --json || fail "list --json"
python3 - "$TMP/out" <<'PY' || fail "unexpected JSON"
import json, sys
game, = json.load(open(sys.argv[1]))["games"]
saves = {s["name"]: s for s in game["saves"]}
assert game["name"] == "demo" and set(saves) == {"main", "coop", "copy", "copy2"}
assert [n for n, s in saves.items() if s["active"]] == ["main"]
backup = saves["copy2"]["backups"][0]
assert backup["file"].endswith(".tar.gz") and backup["bytes"] > 0 and backup["time"] > 0
PY

refused save delete demo main --yes
refused save delete demo copy </dev/null
nserv save delete demo copy --yes || fail "delete"
[[ ! -e "$BACKUPS/copy" ]] || fail "the save was not deleted"

echo "nserv save: all tests passed"
