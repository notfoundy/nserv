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

# Close the lock (fd 9) for child processes, otherwise conmon (podman) would keep holding it.
engine() { "$ENGINE" "$@" 9>&-; }

compose() {
    local game="$1"
    shift
    GAME_DATA_DIR="$ROOT/data/$game" engine compose \
        --project-name "game-$game" --file "$ROOT/games/$game/compose.yml" "$@"
}

lock() {
    exec 9>"$ROOT/.lock"
    flock -n 9 || die "Another ./game.sh command is already running."
}
