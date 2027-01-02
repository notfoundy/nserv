#!/usr/bin/env bash
# Tests the saves with a fake docker and the real nservd. Needs Go. Usage: tests/saves_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
DAEMON=""
trap '[[ -z "$DAEMON" ]] || kill "$DAEMON"; wait; rm -rf "$TMP"' EXIT

APP="$TMP/app"
DATA="$TMP/srv/data/demo"
BACKUPS="$TMP/srv/backups/demo"
export NSERV_INSTALL_DIR="$APP" NSERV_CONFIG_DIR="$TMP/etc" NSERV_DATA_DIR="$TMP/srv/data"
export NSERV_BACKUP_DIR="$TMP/srv/backups" NSERV_STATE_DIR="$TMP/var"
mkdir -p "$APP/games/demo" "$TMP/etc/games" "$TMP/var" "$TMP/bin" "$TMP/state"
cp -R "$REPO/cli/nserv" "$REPO/cli/lib" "$APP/"
printf 'services:\n  demo:\n    image: example/demo:latest\n' >"$APP/games/demo/compose.yml"
printf '# comment\ngame/worlds\ngame/world id\n' >"$APP/games/demo/backup-paths"
printf 'label = "Demo"\n' >"$APP/games/demo/game.toml"
touch "$TMP/etc/games/demo.env" "$APP/games/demo/icon.jpg" "$APP/games/demo/cover.jpg"
mkdir "$APP/bin"
(cd "$REPO/src" && go build -o "$APP/bin/" ./cmd/nserv ./cmd/nservd)

export STATE="$TMP/state" PATH="$TMP/bin:$PATH" GAME_ENGINE=docker START_CHECK_SECONDS=1

# "run" executes the real script in the data folder. "running" exists while the game runs,
# "broken-world" holds the content of a world that crashes the game, "broken-empty" makes an empty one crash.
cat >"$TMP/bin/docker" <<'SH'
#!/bin/sh
echo "$*" >>"$STATE/calls"
case "$*" in
    "compose version" | "image inspect"* | *" config --quiet" | *" pull") ;;
    *" down") rm -f "$STATE/running" ;;
    *" up --detach") touch "$STATE/running" ;;
    "compose "*" ps --all --quiet") echo container ;;
    *" logs --tail 30" | *" logs --follow --tail 100" | *" logs --timestamps --tail all --since 2h") ;;
    "ps --all --quiet --filter "*) [ ! -e "$STATE/running" ] || echo container ;;
    # Asked by nservd.
    'inspect --format {"project"'*)
        echo '{"project":"game-demo","env":[],"status":"running","restarts":0,"pid":1,"started":"2026-01-01T00:00:00Z","health":""}' ;;
    "ps --format"*) [ ! -e "$STATE/running" ] || echo game-demo ;;
    "inspect"*)
        if [ -e "$STATE/broken-world" ] && cmp -s "$STATE/broken-world" "$DATA/game/worlds/world" ||
            { [ -e "$STATE/broken-empty" ] && [ ! -e "$DATA/game/worlds/world" ]; }; then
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
# Only root can give files away.
# shellcheck disable=SC2016
printf '#!/bin/sh\necho "chown $*" >>"$STATE/calls"\n' >"$TMP/bin/chown"
chmod +x "$TMP/bin"/*
export DATA

start_daemon() {
    # Here, only the commands on the saves watch the start of a game.
    START_CHECK_SECONDS=0 "$APP/bin/nservd" >>"$TMP/daemon" 2>&1 &
    DAEMON=$!
    local _
    for _ in {1..100}; do
        ! "$APP/nserv" status >/dev/null 2>&1 || return 0
        sleep 0.05
    done
    fail "nservd does not start: $(cat "$TMP/daemon")"
}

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
active_is() { nserv save list demo; grep -qxE "\* $1( \([0-9a-f]{8}\))?" "$TMP/out" || fail "expected active save: $1"; }
nothing_tagged() {
    if compgen -G "$BACKUPS/*/pre-restore-*" >/dev/null; then fail "a backup is still tagged"; fi
}
last_backup_is() {
    local last
    last="$(find "$BACKUPS/default" -name '[0-9]*.tar.gz' | sort | tail -n 1)"
    [[ "$(tar -xzOf "$last" game/worlds/world)" == "$1" ]] || fail "expected last backup: $1"
}
# dir_of <label> [game]: the folder of a save.
dir_of() { dirname "$(grep -lxF -e "$1" "$TMP/srv/backups/${2:-demo}"/*/.label)"; }
count() { find "$1" -name '*.tar.gz' | wc -l; }

start_daemon

# An archive can hold the configuration.
mkdir -p "$DATA/game"
echo "password" >"$DATA/game/config"
write_world old
mkdir -p "$BACKUPS/default"
tar -czf "$BACKUPS/default/20260101-050000.tar.gz" -C "$DATA" game
cp "$BACKUPS/default/20260101-050000.tar.gz" "$TMP/old.tar.gz"

nserv save list || fail "list"
active_is default

nserv save export demo default 20260101-050000.tar.gz || fail "export of an old backup"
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
refused save new demo default

# Each save comes back as it was, without leftovers from the other one.
write_world coop-1
nserv save use demo default || fail "use default"
world_is main-1
[[ "$(cat "$DATA/game/world id")" == id-main ]] || fail "the second path was not restored"
nserv save use demo coop || fail "use coop"
world_is coop-1
[[ ! -e "$DATA/game/world id" ]] || fail "two saves were mixed"

# A stopped game stays stopped, a crashed one is started again.
nserv stop || fail "stop"
nserv save use demo default || fail "use while stopped"
[[ ! -e "$STATE/running" ]] || fail "the game was started"
nserv start demo || fail "start"
rm "$STATE/running"
nserv save use demo default || fail "use the active save"
nserv save use demo coop || fail "use after a crash"
[[ -e "$STATE/running" ]] || fail "the crashed game was not started again"
nserv save use demo default || fail "back to default after a crash"

# A save that crashes the game is rolled back.
echo coop-1 >"$STATE/broken-world"
refused save use demo coop
world_is main-1
active_is default
[[ -e "$STATE/running" ]] || fail "the game was not restarted after the rollback"
rm "$STATE/broken-world"

# Without a backup, nothing is replaced.
touch "$STATE/run-fails"
refused save use demo coop
rm "$STATE/run-fails"
world_is main-1
active_is default

# Export and import.
write_world main-2
backups="$(cd "$BACKUPS" && find . | sort)"
nserv save export demo || fail "export"
cp "$TMP/out" "$TMP/main.tar.gz"
touch "$STATE/run-fails"
refused save export demo
rm "$STATE/run-fails"
[[ "$(cd "$BACKUPS" && find . | sort)" == "$backups" ]] || fail "an export changed the backups"
nserv save import demo copy <"$TMP/main.tar.gz" || fail "import from stdin"
nserv save import demo copy2 "$TMP/main.tar.gz" || fail "import from a file"
refused save import demo copy "$TMP/main.tar.gz"
world_is main-2
active_is default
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
if grep -qx bad "$BACKUPS"/*/.label || compgen -G "$BACKUPS/.import*" >/dev/null; then
    fail "a refused import left files behind"
fi

# Files of another server or of a PC, for each game.
# zip_files <file...>: writes $TMP/save.zip, where every file contains its own name.
zip_files() {
    python3 - "$TMP/save.zip" "$@" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w") as z:
    for name in sys.argv[2:]:
        z.writestr(name, name)
PY
}

# imported <game>: lists the files of the save that was just imported, and extracts them to $TMP/got.
imported() {
    rm -rf "$TMP/got"
    mkdir "$TMP/got"
    local dir
    dir="$(dir_of pc "$1")"
    tar -xzf "$dir"/*.tar.gz -C "$TMP/got"
    rm -r "$dir"
    (cd "$TMP/got" && find . -type f | LC_ALL=C sort)
}

# import_gives <game> <expected files, one per line>
import_gives() {
    nserv save import "$1" pc "$TMP/save.zip" || fail "import for $1"
    [[ "$(imported "$1")" == "$2" ]] || fail "$1: unexpected files: $(cd "$TMP/got" && find . -type f)"
}

for game in "$REPO"/games/*/; do
    mkdir -p "$APP/games/$(basename "$game")"
    cp "$game"/{compose.yml,backup-paths,import.sh} "$APP/games/$(basename "$game")/"
done

zip_files "dir/game/worlds/world" "__MACOSX/dir/game/worlds/._world"
import_gives demo ./game/worlds/world
head -c 60 "$TMP/save.zip" >"$TMP/cut.zip"
refused save import demo bad "$TMP/cut.zip"

printf 'PUID=1234\nPGID=1235\n' >"$TMP/etc/games/enshrouded.env"
world=$'./server/savegame/3ad85aea\n./server/savegame/3ad85aea-1\n./server/savegame/3ad85aea-index'
zip_files my\ save/3ad85aea{,-1,-index}
import_gives enshrouded "$world"
grep -q 'chown -R 1234:1235' "$STATE/calls" || fail "the files do not belong to the game"
zip_files server/savegame/3ad85aea{,-1,-index} server/enshrouded_server.json
import_gives enshrouded "$world"
zip_files remote/3bd85c7d{,-1,-index} remote/characters
import_gives enshrouded "$world"
[[ "$(cat "$TMP/got/server/savegame/3ad85aea-1")" == remote/3bd85c7d-1 ]] || fail "wrong Enshrouded file"
zip_files remote/3bd85c7d remote/3ad85aea
refused save import enshrouded bad "$TMP/save.zip"
grep -q '^✗ Several worlds.*3ad85aea 3bd85c7d' "$TMP/err" || fail "the worlds are not listed"
zip_files notes.txt
refused save import enshrouded bad "$TMP/save.zip"

id=0123456789ABCDEF0123456789ABCDEF
ini=Config/LinuxServer/GameUserSettings.ini
world="./$ini
./SaveGames/0/$id/Level.sav
./SaveGames/0/$id/Players/00000000000000000000000000000001.sav
./SaveGames/0/$id/backup/world/1/Level.sav"
zip_files "$id"/{Level.sav,WorldOption.sav,backup/world/1/Level.sav,Players/00000000000000000000000000000001.sav}
import_gives palworld "$world"
grep -q 'hosted on a PC' "$TMP/err" || fail "no message about the host"
grep -qx "DedicatedServerName=$id" "$TMP/got/$ini" || fail "the Palworld world is not selected"
zip_files Saved/SaveGames/0/"$id"/{Level.sav,backup/world/1/Level.sav,Players/00000000000000000000000000000001.sav}
import_gives palworld "$world"
zip_files Level.sav LevelMeta.sav
nserv save import palworld pc "$TMP/save.zip" || fail "import of the content of a Palworld world"
imported palworld >/dev/null
new_id="$(sed -n 's/^DedicatedServerName=//p' "$TMP/got/$ini")"
[[ "$new_id" =~ ^[0-9A-F]{32}$ && -f "$TMP/got/SaveGames/0/$new_id/Level.sav" ]] || fail "Palworld world ID: $new_id"
zip_files {a,b}/Level.sav
refused save import palworld bad "$TMP/save.zip"

# An export of nserv, then a Windows server with two worlds: its configuration tells which one to load.
other=FEDCBA9876543210FEDCBA9876543210
for folder in LinuxServer WindowsServer; do
    rm -rf "$TMP/pal"
    mkdir -p "$TMP/pal/Config/$folder" "$TMP/pal/SaveGames/0/"{"$id","$other"}
    touch "$TMP/pal/SaveGames/0/"{"$id","$other"}/Level.sav
    printf '[/Script/Pal.PalGameLocalSettings]\r\nKept=1\r\nDedicatedServerName=%s\r\n' "$other" \
        >"$TMP/pal/Config/$folder/GameUserSettings.ini"
    tar -czf "$TMP/pal.tar.gz" -C "$TMP/pal" Config SaveGames
    nserv save import palworld pc "$TMP/pal.tar.gz" || fail "import of a Palworld $folder"
    imported palworld >/dev/null
    grep -q "^DedicatedServerName=$other" "$TMP/got/$ini" || fail "$folder: wrong world"
    if [[ $folder == LinuxServer ]]; then grep -q Kept "$TMP/got/$ini" || fail "an export was changed"; fi
done

zip_files SaveGames/765/{one,two}.sav SaveGames/blueprints/one/wall.sbp
import_gives satisfactory $'./saved/blueprints/one/wall.sbp\n./saved/server/one.sav\n./saved/server/two.sav'
zip_files World.sav
import_gives dragonwilds ./RSDragonwilds/Saved/SaveGames/World.sav
zip_files SaveProfiles/765/RocksDB/1.0/Worlds/ABC/{WorldDescription.json,data}
import_gives windrose "./SaveProfiles/Default/RocksDB/1.0/Worlds/ABC/WorldDescription.json
./SaveProfiles/Default/RocksDB/1.0/Worlds/ABC/data"
zip_files ABC/WorldDescription.json
refused save import windrose bad "$TMP/save.zip"
world=$'./persistentdata/Saves/v4/world/AutoSave_1.save.gz\n./persistentdata/Saves/v4/world/SessionId.json'
zip_files v4/0a1b-2c3d/{AutoSave_1.save.gz,ServerHostSettings.json,SessionId.json}
import_gives vrising "$world"
zip_files AutoSave_1.save.gz SessionId.json
import_gives vrising "$world"
zip_files persistentdata/Saves/v4/world/{AutoSave_1.save.gz,ServerHostSettings.json,SessionId.json}
import_gives vrising "$world"
zip_files Saves/v3/friends/AutoSave_1.save.gz
import_gives vrising ./persistentdata/Saves/v3/world/AutoSave_1.save.gz
zip_files v4/{one,two}/AutoSave_1.save.gz
refused save import vrising bad "$TMP/save.zip"
if grep -qx bad "$TMP/srv/backups"/*/*/.label; then fail "a refused import added a save"; fi
for game in "$REPO"/games/*/; do rm -r "$APP/games/$(basename "$game")"; done

# Labels: free text, but unique.
long="$(printf 'é%.0s' {1..50})"
for label in "" "  " -x --yes "${long}x" $'two\nlines' default copy " copy " "$(basename "$(dir_of copy)")"; do
    refused save import demo "$label" "$TMP/main.tar.gz"
    refused save rename demo copy2 "$label"
    refused save new demo "$label"
done
LC_ALL=C nserv save rename demo copy2 "$long" || fail "a long label"
label='  ../Léa & "co" \ #2  '
nserv save rename demo "$long" "$label" || fail "rename"
label='../Léa & "co" \ #2'
id="$(basename "$(dir_of "$label")")"
[[ "$id" =~ ^[0-9a-f]{8}$ ]] || fail "unexpected ID: $id"
nserv save rename demo "$id" "$label" || fail "rename to the same label"
nserv save list --json || fail "list --json with a special label"
python3 - "$TMP/out" "$id" "$label" <<'PY' || fail "unexpected label in the JSON"
import json, sys
saves = json.load(open(sys.argv[1]))["games"][0]["saves"]
assert [s["label"] for s in saves if s["id"] == sys.argv[2]] == [sys.argv[3]]
PY
nserv save export demo "$id" || fail "export by ID"
nserv save export demo "$label" || fail "export by label"
nserv save rename demo "$id" copy2 || fail "rename back"
: >"$STATE/calls"
nserv save rename demo copy active || fail "rename the active save"
active_is active
[[ -e "$STATE/running" ]] || fail "a rename stopped the game"
if grep -q down "$STATE/calls"; then fail "a rename restarted the game"; fi
nserv save rename demo active copy || fail "rename the active save back"
nserv save rename demo default main || fail "rename default"
refused save new demo default
nserv save rename demo main default || fail "rename default back"
refused save use demo unknown
refused save rename demo unknown other
refused save export demo default ../copy/x.tar.gz

# A new save that cannot be loaded leaves nothing.
backups="$(find "$BACKUPS" -name .label | sort)"
touch "$STATE/run-fails"
refused save new demo failed
rm "$STATE/run-fails"
touch "$STATE/broken-empty"
refused save new demo failed
rm "$STATE/broken-empty"
active_is copy
world_is main-2
[[ "$(find "$BACKUPS" -name .label | sort)" == "$backups" ]] || fail "a failed new save was kept"

# Restore acts on the active save only.
nserv save use demo default || fail "back to default"
world_is main-3
refused restore demo 20260101-050000.tar.gz </dev/null
world_is main-3
nserv restore demo 20260101-050000.tar.gz --yes || fail "restore"
world_is old
[[ "$(cat "$DATA/game/config")" == password ]] || fail "restore touched the configuration"
nothing_tagged
last_backup_is main-3

# A backup that crashes the game, or that holds no save, is rolled back.
write_world main-3b
echo old >"$STATE/broken-world"
refused restore demo 20260101-050000.tar.gz --yes
grep -q 'Restore cancelled' "$TMP/err" || fail "no message about the rollback"
world_is main-3b
active_is default
[[ -e "$STATE/running" ]] || fail "the game was not restarted after a failed restore"
grep -qx 'operation=' "$TMP/var/state" || fail "the failed restore is still in progress"
nothing_tagged
last_backup_is main-3b
rm "$STATE/broken-world"
sleep 1 # The names of the backups are precise to the second.
write_world main-3c
: >"$STATE/calls"
refused restore demo "$TMP/other.tar.gz" --yes
world_is main-3c
[[ -e "$STATE/running" ]] || fail "the game was not restarted after a bad archive"
[[ "$(grep -c '^run .*:/data:rw' "$STATE/calls")" -eq 1 ]] || fail "an untouched save was loaded again"
nothing_tagged
last_backup_is main-3c

# The previous state still crashes: its archive keeps the tag.
echo main-3c >"$STATE/broken-world"
refused restore demo "$TMP/other.tar.gz" --yes
world_is main-3c
compgen -G "$BACKUPS/default/pre-restore-*.tar.gz" >/dev/null || fail "the tag was removed without a restart"
rm "$STATE/broken-world" "$BACKUPS/default"/pre-restore-*.tar.gz

# A stopped game stays stopped. The rotation never deletes the archive before it is loaded.
nserv stop || fail "stop before a restore"
cp "$TMP/old.tar.gz" "$BACKUPS/default/20260101-050000.tar.gz"
BACKUP_KEEP=1 nserv restore demo 20260101-050000.tar.gz --yes || fail "restore while stopped"
world_is old
[[ ! -e "$STATE/running" ]] || fail "restore started a stopped game"
nothing_tagged
[[ "$(count "$BACKUPS/default")" -eq 1 ]] || fail "no rotation after a restore"
nserv start demo || fail "start after a restore"
nserv save use demo copy || fail "use after a restore"
nserv save use demo default || fail "back to the restored save"
world_is old

# nserv and its container killed while a save is loaded, just before a command of the container.
for name in mv touch; do
    cat >"$TMP/bin/$name" <<SH
#!/bin/sh
if [ -e "\$STATE/kill-before" ] && [ "$name \$*" = "\$(cat "\$STATE/kill-before")" ]; then
    rm "\$STATE/kill-before"
    kill -9 "\$(cat "\$STATE/pid")" "\$PPID"
    exit 1
fi
exec $(command -v "$name") "\$@"
SH
    chmod +x "$TMP/bin/$name"
done

# killed_before <command of the container> <nserv arguments...>
killed_before() {
    echo "$1" >"$STATE/kill-before"
    shift
    "$APP/nserv" "$@" >"$TMP/out" 2>"$TMP/err" &
    echo $! >"$STATE/pid"
    if wait $! 2>/dev/null; then fail "should be killed: $*"; fi
    [[ ! -e "$STATE/kill-before" ]] || fail "was not killed: $*"
}

nothing_left() {
    [[ ! -e "$DATA/.restore" && ! -e "$DATA/.nserv-loading" ]] || fail "the loading left files behind"
}

nserv save use demo default || fail "default before the interruptions"
write_world main-4
echo id-4 >"$DATA/game/world id"
nserv save new demo spare || fail "new save before the interruptions"
write_world spare-1

# Before the mark, nothing has changed.
killed_before "mv .restore .nserv-loading" save use demo default
world_is spare-1
active_is spare
[[ ! -e "$STATE/running" ]] || fail "the game should be stopped"
nserv update || fail "update after an early interruption"
world_is spare-1
nothing_left
[[ -e "$STATE/running" ]] || fail "update did not start the game"

# After it, the loading is finished wherever it stopped. No game crashes here: no need to watch its start.
export START_CHECK_SECONDS=0
for step in "touch .nserv-loading/cleared" \
    "mv .nserv-loading/files/game/worlds game/worlds" \
    "mv .nserv-loading/files/game/world id game/world id" \
    "mv .nserv-loading/save .nserv-save" \
    "mv .nserv-loading .restore"; do
    for resume in "save use demo default" "update" "start demo" "backup create demo" "save export demo"; do
        killed_before "$step" save use demo default
        active_is default
        # shellcheck disable=SC2086
        nserv $resume || fail "$resume after: $step"
        world_is main-4
        [[ "$(cat "$DATA/game/world id")" == id-4 ]] || fail "$resume after: $step: incomplete save"
        active_is default
        nothing_left
        case "$resume" in
            backup* | *export*) ;;
            *) [[ -e "$STATE/running" ]] || fail "$resume did not start the game" ;;
        esac
        nserv save use demo spare || fail "back to spare"
        world_is spare-1
    done
done

export START_CHECK_SECONDS=1

# As long as it cannot be finished, the game neither starts nor is backed up.
killed_before "touch .nserv-loading/cleared" save use demo default
backups="$(cd "$BACKUPS" && find . | sort)"
touch "$STATE/run-fails"
for command in "update" "backup create demo" "save use demo default" "save export demo" "start demo"; do
    # shellcheck disable=SC2086
    refused $command
    [[ ! -e "$STATE/running" ]] || fail "$command started a half-loaded save"
done
rm "$STATE/run-fails"
[[ "$(cd "$BACKUPS" && find . | sort)" == "$backups" ]] || fail "a half-loaded save was backed up"
nserv start demo || fail "start once the loading can be finished"
world_is main-4

killed_before "touch .nserv-loading/cleared" save new demo empty
refused save delete demo empty --yes
active_is empty
[[ ! -e "$DATA/game/worlds" ]] || fail "the interrupted new save is not empty"
nothing_left
nserv save use demo default || fail "default after an interrupted new save"
world_is main-4
archive="$(basename "$(find "$BACKUPS/default" -name '[0-9]*.tar.gz' | sort | tail -n 1)")"
write_world main-5
killed_before "touch .nserv-loading/cleared" restore demo "$archive" --yes
nserv start demo || fail "start after an interrupted restore"
world_is main-4
write_world main-3

# nservd repairs by itself what was cut with it, for example by a reboot.
killed_before "touch .nserv-loading/cleared" save use demo spare
kill "$DAEMON"
wait "$DAEMON" || true
start_daemon
for _ in {1..100}; do
    if grep -qx 'operation=' "$TMP/var/state"; then break; fi
    sleep 0.05
done
[[ -e "$STATE/running" ]] || fail "nservd did not repair the change of save"
active_is spare
nothing_left
nserv save use demo default || fail "default after a repair"
# Both respect the same lock.
exec 5>"$TMP/var/lock"
flock 5
refused stop
refused save use demo spare
exec 5>&-

write_world main-3
for save in spare empty; do nserv save delete demo "$save" --yes || fail "delete $save"; done

# Rotation: per save.
for day in 1 2 3 4 5 6 7 8 9; do
    cp "$TMP/main.tar.gz" "$BACKUPS/default/2026020$day-050000.tar.gz"
done
COPY="$(dir_of copy)"
before="$(count "$COPY")"
nserv backup create demo || fail "backup"
[[ "$(find "$BACKUPS/default" -name '[0-9]*.tar.gz' | wc -l)" -eq 7 ]] || fail "rotation"
[[ "$(count "$COPY")" -eq "$before" ]] || fail "the rotation touched another save"

nserv logs demo || fail "logs"
nserv logs demo --no-follow --timestamps --tail all --since 2h || fail "logs with options"
refused logs demo --tail
refused logs demo --tail many
refused logs demo --since --tail

nserv save list --json || fail "list --json"
python3 - "$TMP/out" <<'PY' || fail "unexpected JSON"
import json, sys
game, = json.load(open(sys.argv[1]))["games"]
saves = {s["label"]: s for s in game["saves"]}
assert game["name"] == "demo" and set(saves) == {"default", "coop", "copy", "copy2"}
assert [n for n, s in saves.items() if s["active"]] == ["default"]
backup = saves["copy2"]["backups"][0]
assert backup["file"].endswith(".tar.gz") and backup["bytes"] > 0 and backup["time"] > 0
PY

refused save delete demo default --yes
refused save delete demo copy </dev/null
nserv save delete demo "$(basename "$COPY")" --yes || fail "delete"
[[ ! -e "$COPY" ]] || fail "the save was not deleted"

echo "nserv save: all tests passed"
