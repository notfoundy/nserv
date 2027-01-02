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

# Sets OTHERS, every game to stop before running only <game>, or none. The wanted one comes last.
# shellcheck disable=SC2034
load_others() {
    local game
    OTHERS=()
    for game in "${RUNNING[@]}"; do
        [[ "$game" == "${1:-}" || "$game" == "$WANTED" ]] || OTHERS+=("$game")
    done
    [[ -z "$WANTED" || "$WANTED" == "${1:-}" ]] || OTHERS+=("$WANTED")
}

# After an interrupted switch: the new game only starts once the previous one is stopped and backed up.
# If it runs, people may already be playing on it.
# shellcheck disable=SC2153
switch_can_finish() {
    [[ "$OPERATION" == switch ]] && is_running "$TARGET" &&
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

# Everything that can fail before the running game has to be stopped.
prepare() {
    local env_file
    env_file="$(game_env_file "$1")"
    if [[ ! -f "$env_file" ]]; then
        err "The settings file of $1 is missing."
        hint "Create it on the server:" "install -m 600 $INSTALL_DIR/games/$1/.env.example $env_file"
        hint "Then fill in the passwords:" "vim $env_file"
        exit 1
    fi
    load_backup_paths "$1"
    compose "$1" config --quiet || die "Invalid config for $1."
    OLD_IMAGES="$(image_ids "$1")"
    info "Pulling the image for $1"
    compose "$1" pull || die "Pull failed, nothing was stopped."
    ensure_helper
}

# IDs of the local images the game would start with.
image_ids() {
    local image
    while read -r image; do
        engine image inspect --format '{{.Id}}' "$image" 2>/dev/null || true
    done < <(sed -n 's/^ *image: *//p' "$INSTALL_DIR/games/$1/compose.yml")
}

# Removes the images replaced by the pull in "prepare": some contain the whole game.
remove_old_images() {
    local id current
    current="$(image_ids "$1")"
    for id in $OLD_IMAGES; do
        if grep -qxF "$id" <<<"$current"; then continue; fi
        info "Removing the previous image of $1"
        engine image rm "$id" >/dev/null || err "The previous image of $1 could not be removed."
    done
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
