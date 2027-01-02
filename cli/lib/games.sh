# shellcheck shell=bash
# Game discovery, startup and shutdown.

START_CHECK_SECONDS="${START_CHECK_SECONDS:-15}"

games() {
    local file
    for file in "$INSTALL_DIR"/games/*/compose.yml; do
        [[ -f "$file" ]] && basename "$(dirname "$file")"
    done
    return 0
}

require_game() {
    [[ "$1" =~ ^[a-z0-9][a-z0-9_-]*$ && -f "$INSTALL_DIR/games/$1/compose.yml" ]] ||
        die "Unknown game: '$1'. See nserv list."
}

# check_game_info <folder>: what people see of a game, next to its compose.yml.
check_game_info() {
    grep -qsE '^label = ".+"$' "$1/game.toml" || die "Missing label: $1/game.toml"
    [[ -s "$1/icon.jpg" ]] || die "Missing icon: $1/icon.jpg"
    [[ -s "$1/cover.jpg" ]] || die "Missing cover: $1/cover.jpg"
}

running_games() {
    local running game
    running="$(engine ps --format '{{.Label "com.docker.compose.project"}}')" || return 1
    while read -r game; do
        if grep -qxF "game-$game" <<<"$running"; then echo "$game"; fi
    done < <(games)
}

# Sets WANTED, the active game, and RUNNING, which may hold others if they were started without nserv.
load_active() {
    local out
    out="$(running_games)" || die "Cannot list containers."
    RUNNING=()
    [[ -z "$out" ]] || mapfile -t RUNNING <<<"$out"
    # Before the first command that writes the state, the active game is the one that runs.
    load_state || WANTED="${RUNNING[0]:-}"
}

is_running() { [[ -n "$1" && " ${RUNNING[*]-} " == *" $1 "* ]]; }

# For commands that replace the files of a game: it must be stopped, then started again.
is_active() { [[ "$1" == "$WANTED" ]] || is_running "$1"; }

# After an interrupted start: the new game only starts once the previous one is stopped and backed up.
# If it runs, people may already be playing on it.
# shellcheck disable=SC2153
start_can_finish() {
    [[ "$OPERATION" == start ]] && is_running "$TARGET" &&
        { [[ "$TARGET" == "$WANTED" ]] || ! is_running "$WANTED"; }
}

# Sets GAME, read by lib/commands.sh.
# shellcheck disable=SC2034
resolve_game() {
    if [[ -n "${1:-}" ]]; then
        require_game "$1"
        GAME="$1"
        return
    fi
    load_active
    [[ -n "$WANTED" ]] || die "No active game: specify one."
    GAME="$WANTED"
}

start_game() {
    local game="$1" ids id state restarts second
    local -A restarts_before=()
    finish_loading "$game" || return 1
    info "Starting $game"
    mkdir -p "$DATA_DIR/$game"
    # The game may already be running, with restarts that are not a failure of this start.
    ids="$(compose "$game" ps --all --quiet)" || return 1
    for id in $ids; do
        state="$(engine inspect --format '{{.State.Status}} {{.RestartCount}}' "$id")" || return 1
        restarts_before[$id]="${state##* }"
    done
    compose "$game" up --detach || return 1

    # A container that crashes on startup is restarted in a loop, which "up" alone does not detect.
    for ((second = 0; second < START_CHECK_SECONDS; second++)); do
        sleep 1
        ids="$(compose "$game" ps --all --quiet)" || return 1
        [[ -n "$ids" ]] || return 1
        for id in $ids; do
            state="$(engine inspect --format '{{.State.Status}} {{.RestartCount}}' "$id")" || return 1
            restarts="${state##* }"
            if [[ "$state" != "running "* || "$restarts" -gt "${restarts_before[$id]:-0}" ]]; then
                err "$game fails to start (state: $state). Last logs:"
                compose "$game" logs --tail 30 >&2 || true
                return 1
            fi
        done
    done
}

stop_game() {
    info "Stopping $1"
    compose "$1" down
}
