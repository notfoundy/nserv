#!/usr/bin/env bash
# Runs inside the container. The image takes no environment variables: this copies the settings from
# the .env file into PalWorldSettings.ini, starts the game, and saves the world before stopping.
set -euo pipefail

APP="${APP:-/pal/Package}"
SERVER="$APP/Pal/Binaries/Linux/PalServer-Linux-Shipping"
SAVED="$APP/Pal/Saved"
CONFIG="$SAVED/Config/LinuxServer/PalWorldSettings.ini"
# Only reachable inside the container: never publish this port.
API_PORT=8212

die() { echo "start.sh: $*" >&2; exit 1; }

# set_option <key> <value>: the whole configuration is one line, OptionSettings=(Key=Value,...).
set_option() {
    local key="$1" value="$2"
    local pattern="^(.*[(,]$key=)(\"[^\"]*\"|[^,)]*)(.*)\$"
    if [[ "$OPTIONS" =~ $pattern ]]; then
        OPTIONS="${BASH_REMATCH[1]}$value${BASH_REMATCH[3]}"
    else
        OPTIONS="OptionSettings=($key=$value,${OPTIONS#*\(}"
    fi
}

# The other options must stay untouched: they can be edited by hand.
apply_settings() {
    local before after
    mkdir -p "$(dirname "$CONFIG")"
    # The game leaves an empty file when nothing was ever configured.
    grep -qs '^OptionSettings=(' "$CONFIG" || cp "$APP/DefaultPalWorldSettings.ini" "$CONFIG"
    OPTIONS="$(grep -m 1 '^OptionSettings=(' "$CONFIG")" || die "no OptionSettings in $CONFIG"
    before="$(sed '/^OptionSettings=(/,$d' "$CONFIG")"
    after="$(sed '1,/^OptionSettings=(/d' "$CONFIG")"

    set_option ServerName "\"$SERVER_NAME\""
    set_option ServerDescription "\"$SERVER_DESCRIPTION\""
    set_option AdminPassword "\"$ADMIN_PASSWORD\""
    set_option ServerPassword "\"$SERVER_PASSWORD\""
    set_option ServerPlayerMaxNum "$PLAYERS"
    set_option RESTAPIEnabled True
    set_option RESTAPIPort "$API_PORT"
    printf '%s\n' "$before" "$OPTIONS" "$after" >"$CONFIG.new"
    mv "$CONFIG.new" "$CONFIG"
}

save_world() {
    # Through stdin, to keep the password out of the process list.
    curl --fail --silent --show-error --output /dev/null --max-time 60 --request POST --config - \
        "http://127.0.0.1:$API_PORT/v1/api/save" <<<"user = \"admin:$ADMIN_PASSWORD\""
}

stop() {
    trap '' TERM INT
    echo "start.sh: saving the world"
    if save_world; then
        echo "start.sh: world saved"
    else
        echo "start.sh: the world could not be saved, the last autosave will be used" >&2
    fi
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" || true
    exit 0
}

for name in SERVER_NAME SERVER_DESCRIPTION ADMIN_PASSWORD SERVER_PASSWORD; do
    [[ "${!name}" != *[\"\\[:cntrl:]]* ]] || die "$name must not contain quotes or backslashes"
done
[[ "$PLAYERS" =~ ^[1-9][0-9]?$ && "$PLAYERS" -le 32 ]] || die "PLAYERS must be between 1 and 32"
[[ -f "$SERVER" ]] || die "$SERVER not found: has the image changed?"

apply_settings
# What PalServer.sh does before starting the game.
cp "$APP/linux64/steamclient.so" "$(dirname "$SERVER")/"
chmod a+x "$SERVER"
chown -R user:usergroup "$SAVED"

cd "$APP"
export HOME=~user
# Without PalServer.sh in between, the game receives the stop signal itself.
setpriv --reuid=user --regid=usergroup --clear-groups "$SERVER" Pal -port=8211 \
    -useperfthreads -NoAsyncLoadingThread -UseMultithreadForDS &
pid=$!
trap stop TERM INT
wait "$pid"
