#!/usr/bin/env bash
# Runs inside the container, instead of the script of the image, which runs the game as root and kills
# it without letting it exit. Updates the game, starts it, and stops it cleanly.
set -euo pipefail

SERVER="${SERVER:-/mnt/vrising/server}"
PERSISTENT="${PERSISTENT:-/mnt/vrising/persistentdata}"
LOG="$PERSISTENT/VRisingServer.log"
ASSETS="$SERVER/VRisingServer_Data/StreamingAssets"
APP_ID=1829350
# Less than stop_grace_period in compose.yml.
STOP_SECONDS="${STOP_SECONDS:-90}"

die() { echo "start.sh: $*" >&2; exit 1; }

# The user "steam" comes from the image.
as_steam() { setpriv --reuid=steam --regid=steam --clear-groups "$@"; }

update_game() {
    local try
    # SteamCMD often fails the first time, while it updates itself.
    for try in 1 2 3; do
        echo "start.sh: updating the game (try $try)"
        if as_steam /usr/bin/steamcmd +@sSteamCmdForcePlatformType windows +force_install_dir "$SERVER" \
            +login anonymous +app_update "$APP_ID" validate +quit </dev/null; then
            return
        fi
        sleep 5
    done
    return 1
}

# check_preset <variable> <folder>: with an unknown name, the world could be created with other rules.
check_preset() {
    local name="${!1:-}" dir="$ASSETS/$2" file
    if [[ -z "$name" || ! -d "$dir" || -f "$dir/$name.json" ]]; then return; fi
    echo "start.sh: presets available for $1:" >&2
    for file in "$dir"/*.json; do echo "  $(basename "$file" .json)" >&2; done
    die "unknown preset in $1: $name"
}

# Wine names the process after the .exe file. Prints nothing if the game is not running.
game_pid() {
    local file name
    for file in /proc/[0-9]*/comm; do
        name="$(cat "$file" 2>/dev/null)" || continue
        if [[ "$name" == VRisingServer* ]]; then
            basename "$(dirname "$file")"
            return
        fi
    done
}

stop() {
    local game second
    trap '' TERM INT
    game="$(game_pid)"
    if [[ -n "$game" ]]; then
        echo "start.sh: stopping the game"
        # Wine turns SIGINT into Ctrl+C, but ends the program at once on SIGTERM.
        kill -INT "$game" 2>/dev/null || true
        for ((second = 0; second < STOP_SECONDS; second++)); do
            if [[ -z "$(game_pid)" ]]; then
                echo "start.sh: game stopped"
                exit 0
            fi
            sleep 1
        done
        echo "start.sh: the game did not exit, the last autosave will be used" >&2
    fi
    exit 0
}

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
[[ "$PUID" =~ ^[1-9][0-9]*$ && "$PGID" =~ ^[1-9][0-9]*$ ]] || die "PUID and PGID must be numbers other than 0"

# Bash only runs a trap between two commands, or during "wait": long commands run in the background.
trap stop TERM INT

groupmod --non-unique --gid "$PGID" steam
usermod --non-unique --uid "$PUID" --gid "$PGID" steam
export HOME=/home/steam
mkdir -p "$SERVER" "$PERSISTENT"
chown -R steam:steam "$HOME" "$SERVER" "$PERSISTENT"
cd "$SERVER"

update_game &
if ! wait "$!"; then
    [[ -f "$SERVER/VRisingServer.exe" ]] || die "the game could not be downloaded"
    echo "start.sh: the update failed, starting the installed version" >&2
fi
[[ -f "$SERVER/VRisingServer.exe" ]] || die "VRisingServer.exe not found after the download"
check_preset VR_PRESET GameSettingPresets
check_preset VR_DIFFICULTY_PRESET GameDifficultyPresets

# The lock remains when the container restarts after a crash.
rm -f /tmp/.X0-lock /tmp/.X11-unix/X0
mkdir -p /tmp/.X11-unix
chmod 1777 /tmp/.X11-unix
as_steam Xvfb :0 -screen 0 1024x768x16 -nolisten tcp &
for _ in {1..20}; do
    if [[ -S /tmp/.X11-unix/X0 ]]; then break; fi
    sleep 0.5
done

as_steam truncate --size 0 "$LOG"
tail -n +1 -F "$LOG" &

echo "start.sh: starting the game"
export DISPLAY=:0 WINEDEBUG="${WINEDEBUG:-fixme-all}"
# Without this, Wine offers to install Mono and Gecko, which the game does not need.
export WINEDLLOVERRIDES="${WINEDLLOVERRIDES:-mscoree,mshtml=}"
as_steam wine64 "$SERVER/VRisingServer.exe" -persistentDataPath "$PERSISTENT" -logFile "$LOG" &
wait "$!"
