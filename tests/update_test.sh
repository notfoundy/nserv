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
echo 'Demo "1"' >"$APP/games/demo/label"
echo image >"$APP/games/demo/icon.jpg"
echo image >"$APP/games/demo/cover.jpg"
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
    "ps --all --quiet --filter"*) echo container ;;
    "exec container cat /proc/net/dev")
        [ -e "$STATE/rate" ] || exit 1
        echo $(($(cat "$STATE/packets") + $(cat "$STATE/rate"))) >"$STATE/packets"
        printf 'Inter-| Receive\n face |bytes packets\n    lo: 9 %s000\n  eth0:9 %s 0\n' \
            "$(cat "$STATE/packets")" "$(cat "$STATE/packets")"
        ;;
    "image inspect"*) cat "$STATE/local" ;;
    "inspect"*StartedAt*) echo 'running 0 42 "2027-01-02T10:00:00.123456789Z" healthy' ;;
    "inspect"*) echo "running 0" ;;
    "exec container bash -c "*) shift 2; exec "$@" ;;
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
# status_has <text>
status_has() {
    "$APP/nserv" status --json >"$TMP/out" 2>&1 || fail "status"
    python3 -m json.tool "$TMP/out" >/dev/null || fail "invalid JSON"
    grep -qF -- "$1" "$TMP/out" || fail "missing from the status: $1"
}
rm "$STATE/running"
status_has '"active":"demo","operation":null'
status_has '"name":"demo","label":"Demo \"1\"","icon":"'"$APP/games/demo/icon.jpg"'","cover":"'"$APP/games/demo/cover.jpg"'","state":'
status_has '"health":"healthy","restarts":0,"pid":42,"started":"2027-01-02T10:00:00.123456789Z"}'
for file in label icon.jpg cover.jpg; do
    mv "$APP/games/demo/$file" "$TMP/"
    if "$APP/nserv" status --json >"$TMP/out" 2>&1; then fail "a game without $file should be refused"; fi
    grep -q "games/demo/$file" "$TMP/out" || fail "the missing $file is not reported"
    mv "$TMP/$file" "$APP/games/demo/"
done
update || fail "crashed game"
[[ -e "$STATE/running" ]] || fail "the crashed game was not started again"

# Left by a command that was killed.
printf 'wanted=demo\noperation=update\ntarget=demo\n' >"$TMP/var/state"
status_has '"active":"demo","operation":{"name":"update","game":"demo"}'
"$APP/nserv" status >"$TMP/out" 2>&1 || fail "text status"
grep -qx "Interrupted: update demo" "$TMP/out" || fail "the interruption is not shown"
update || fail "after an interruption"
status_has '"active":"demo","operation":null'

# stats_are <JSON>
stats_are() {
    "$APP/nserv" stats demo --json >"$TMP/out" 2>&1 || fail "stats"
    [[ "$(jq --compact-output . "$TMP/out")" == "$1" ]] || fail "expected stats: $1"
}
stats_are '{}'

# The API of the games: "answer" is the one of Palworld, "password" the one of Satisfactory.
cat >"$TMP/bin/curl" <<'SH'
#!/bin/bash
echo "$*" >>"$STATE/curl"
case "$*" in
    *:8212/*) [[ "$(cat)" == 'user = "admin:secret"' ]] && cat "$STATE/answer" ;;
    *:7777/*)
        body="$(cat)"
        for arg in "$@"; do
            if [[ "$arg" == @/* ]]; then token="$(cat "${arg#@}")"; fi
        done
        if [[ "$body" == *PasswordLogin* ]]; then
            echo login >>"$STATE/logins"
            if [[ "$(jq -r .data.Password <<<"$body")" == "$(cat "$STATE/password")" ]]; then
                echo '{"data":{"authenticationToken":"good"}}'
            else
                echo '{"errorCode":"wrong_password"}'
            fi
        elif [[ "$token" == "Authorization: Bearer good" ]]; then
            echo '{"data":{"serverGameState":{"numConnectedPlayers":1,"playerLimit":4,"techTier":5,"averageTickRate":29.7}}}'
        else
            echo '{"errorCode":"invalid_token"}'
        fi
        ;;
esac
SH
chmod +x "$TMP/bin/curl"

cp "$REPO/games/palworld/stats.sh" "$APP/games/demo/"
export ADMIN_PASSWORD=secret
echo '{"serverfps":57,"currentplayernum":1,"serverframetime":16.7,"maxplayernum":4,"uptime":60,"days":12}' >"$STATE/answer"
stats_are '{"players":1,"max":4,"extra":[{"title":"World","value":"Day 12 · 57 FPS"}]}'
echo '{}' >"$STATE/answer"
stats_are '{"players":null,"max":null,"extra":[]}'

cp "$REPO/games/satisfactory/stats.sh" "$APP/games/demo/"
export SERVERADMINPASSWORD='se"cr\et' MAXPLAYERS=6 TOKEN_FILE="$TMP/token"
echo "$SERVERADMINPASSWORD" >"$STATE/password"
factory='{"players":1,"max":4,"extra":[{"title":"Factory","value":"Tier 5 · 30 ticks/s"}]}'
stats_are "$factory"
stats_are "$factory"
[[ "$(wc -l <"$STATE/logins")" -eq 1 ]] || fail "the token was not kept"
echo expired >"$TOKEN_FILE"
stats_are "$factory"
echo changed >"$STATE/password"
echo expired >"$TOKEN_FILE"
stats_are '{"players":null,"max":6}'
stats_are '{"players":null,"max":6}'
[[ "$(wc -l <"$STATE/logins")" -eq 3 ]] || fail "a refused password was sent again"
if grep -qE 'secret|se"cr|good' "$STATE/curl"; then fail "a password is in the process list"; fi

for game in windrose dragonwilds; do
    cp "$REPO/games/$game/stats.sh" "$APP/games/demo/"
    MAX_PLAYERS=4 stats_are '{"players":null,"max":4}'
done
rm "$STATE/running"
if "$APP/nserv" stats demo --json >"$TMP/out" 2>&1; then fail "a stopped game has no stats"; fi
touch "$STATE/running"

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
