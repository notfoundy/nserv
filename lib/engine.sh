# shellcheck shell=bash
# Docker/Podman access and command locking.

detect_engine() {
    local candidate
    for candidate in ${GAME_ENGINE:-docker podman}; do
        if "$candidate" compose version >/dev/null 2>&1; then
            ENGINE="$candidate"
            return
        fi
    done
    die "Neither 'docker compose' nor 'podman compose' is usable."
}

# Set to setsid when a Ctrl-C must not reach the engine any more.
DETACH=()

# Close the lock (fd 9) for child processes, otherwise conmon (podman) would keep holding it.
engine() { "${DETACH[@]}" "$ENGINE" "$@" 9>&-; }

compose() {
    local game="$1"
    shift
    GAME_DATA_DIR="$DATA_DIR/$game" GAME_ENV_FILE="$(game_env_file "$game")" engine compose \
        --project-name "game-$game" --env-file "$(game_env_file "$game")" \
        --file "$INSTALL_DIR/games/$game/compose.yml" "$@"
}

lock() {
    exec 9>"$STATE_DIR/lock"
    # Retry for a moment: is_locked holds the lock for an instant. BusyBox flock has no -w.
    local _
    for _ in 1 2 3 4; do
        if flock -n 9; then return; fi
        sleep 0.5
    done
    die "Another nserv command is already running."
}

is_locked() {
    [[ -f "$STATE_DIR/lock" ]] || return 1
    ! flock -s -n "$STATE_DIR/lock" true
}
