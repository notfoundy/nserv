#!/usr/bin/env bash
# Tests "nserv update" and the nightly check with a fake container engine. Usage: tests/update_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

APP="$TMP/app"
export NSERV_INSTALL_DIR="$APP" NSERV_CONFIG_DIR="$TMP/etc" NSERV_DATA_DIR="$TMP/srv/data"
export NSERV_BACKUP_DIR="$TMP/srv/backups" NSERV_STATE_DIR="$TMP/var"
mkdir -p "$APP/games/demo" "$TMP/etc/games" "$TMP/var" "$TMP/bin" "$TMP/state"
cp -R "$REPO/cli/nserv" "$REPO/cli/lib" "$REPO/systemd" "$APP/"
printf 'services:\n  demo:\n    image: example/demo:latest\n' >"$APP/games/demo/compose.yml"
echo saves >"$APP/games/demo/backup-paths"
touch "$TMP/etc/games/demo.env"

export STATE="$TMP/state" PATH="$TMP/bin:$PATH" GAME_ENGINE=docker START_CHECK_SECONDS=1
export CHECK_SECONDS=1

# State: "local" and "remote" are image IDs, "running" exists while the game runs, "rate" is the
# number of packets received between two checks and "packets" their total.
cat >"$TMP/bin/docker" <<'SH'
#!/bin/sh
echo "$*" >>"$STATE/calls"
case "$*" in
    "compose version" | *" config --quiet") ;;
    *" pull") [ ! -e "$STATE/offline" ] && cp "$STATE/remote" "$STATE/local" ;;
    *" down") rm -f "$STATE/running" ;;
    *" up --detach") touch "$STATE/running" ;;
    *" ps --all --quiet") echo container ;;
    "compose "*" ps --all") ;;
    "ps --format"*) [ ! -e "$STATE/running" ] || echo game-demo ;;
    "ps --quiet --filter"*) [ ! -e "$STATE/running" ] || echo container ;;
    "exec container cat /proc/net/dev")
        [ -e "$STATE/rate" ] || exit 1
        echo $(($(cat "$STATE/packets") + $(cat "$STATE/rate"))) >"$STATE/packets"
        printf 'Inter-| Receive\n face |bytes packets\n    lo: 9 %s000\n  eth0:9 %s 0\n' \
            "$(cat "$STATE/packets")" "$(cat "$STATE/packets")"
        ;;
    "image inspect"*) cat "$STATE/local" ;;
    "inspect"*) echo "running 0" ;;
    "run "*) echo saves | gzip ;;
    "image rm "*) ;;
    *) echo "unexpected: $*" >&2; exit 1 ;;
esac
SH
chmod +x "$TMP/bin/docker"

update() {
    : >"$STATE/calls"
    "$APP/nserv" update >"$TMP/out" 2>&1
}

called() { grep -qE -- "$1" "$STATE/calls"; }

fail() {
    echo "FAIL: $*" >&2
    cat "$TMP/out" "$STATE/calls" >&2
    exit 1
}

echo sha256:v1 >"$STATE/local"
echo sha256:v1 >"$STATE/remote"

update || fail "no active game should not be an error"
if called ' (pull|up --detach)$'; then fail "nothing should start without an active game"; fi

touch "$STATE/running"
update || fail "same version"
called ' up --detach$' || fail "the game should restart"
compgen -G "$TMP/srv/backups/demo/default/*.tar.gz" >/dev/null || fail "no backup"
if called '^image rm'; then fail "the current image was removed"; fi

echo sha256:v2 >"$STATE/remote"
update || fail "new version"
called '^image rm sha256:v1$' || fail "the old image was kept"

touch "$STATE/offline"
if update; then fail "a failed pull should fail"; fi
if called ' down$'; then fail "the game was stopped despite the failed pull"; fi

rm "$STATE/offline"

mv "$TMP/etc/games/demo.env" "$TMP/"
if update; then fail "missing settings should fail"; fi
if called ' down$'; then fail "the game was stopped despite the missing settings"; fi
grep -qxF "  \$ install -m 600 $APP/games/demo/.env.example $TMP/etc/games/demo.env" "$TMP/out" ||
    fail "the command that creates the settings is not on its own line"
mv "$TMP/demo.env" "$TMP/etc/games/"

# The game that was running is now known: a crash does not change which one is active.
# state_is <wanted> <operation> <target>: what nservd reads.
state_is() {
    [[ "$(cat "$TMP/var/state")" == "wanted=$1"$'\n'"operation=$2"$'\n'"target=$3" ]] || fail "expected state: $*"
}
rm "$STATE/running"
state_is demo "" ""
update || fail "crashed game"
[[ -e "$STATE/running" ]] || fail "the crashed game was not started again"

# Left by a command that was killed.
printf 'wanted=demo\noperation=update\ntarget=demo\n' >"$TMP/var/state"
"$APP/nserv" status >"$TMP/out" 2>&1 || fail "text status"
grep -qx "Interrupted: update demo" "$TMP/out" || fail "the interruption is not shown"
grep -qx "Repair it with: nserv switch demo" "$TMP/out" || fail "the repair is not shown"
# The active game must still be started again.
"$APP/nserv" backup demo >"$TMP/out" 2>&1 || fail "backup after an interrupted update"
state_is demo update demo
"$APP/nserv" switch demo >"$TMP/out" 2>&1 || fail "switch after an interrupted update"
state_is demo "" ""
printf 'wanted=\noperation=stop\ntarget=demo\n' >"$TMP/var/state"
"$APP/nserv" status >"$TMP/out" 2>&1 || fail "status after an interrupted stop"
grep -qx "Repair it with: nserv backup demo" "$TMP/out" || fail "the repair of a stop is not shown"
"$APP/nserv" backup demo >"$TMP/out" 2>&1 || fail "backup after an interrupted stop"
state_is "" "" ""
printf 'wanted=demo\noperation=update\ntarget=demo\n' >"$TMP/var/state"
update || fail "after an interruption"
state_is demo "" ""

if "$APP/nserv" status --json >"$TMP/out" 2>&1; then fail "a state without nservd"; fi
grep -qxF '  $ nserv daemon status' "$TMP/out" || fail "the error does not tell what to do"

# nightly_check <expected exit code>
nightly_check() {
    local code=0
    "$APP/systemd/nobody-playing.sh" >"$TMP/out" 2>&1 || code=$?
    [[ $code -eq $1 ]] || fail "nightly check: exit code $code instead of $1"
}

echo 0 >"$STATE/packets"
nightly_check 255
echo 2 >"$STATE/rate"
nightly_check 0
echo 60 >"$STATE/rate"
nightly_check 1
rm "$STATE/running"
nightly_check 0

echo "nserv update: all tests passed"
