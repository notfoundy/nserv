# shellcheck shell=bash
# One cmd_* function per ./nserv command.

cmd_list() {
    local game
    load_active
    while read -r game; do
        if [[ " ${ACTIVE[*]-} " == *" $game "* ]]; then echo "* $game"; else echo "  $game"; fi
    done < <(games)
}

cmd_status() {
    local game
    case "${1:-}" in
        "") ;;
        --json) status_json; return ;;
        *) die "Usage: ./nserv status [--json]" ;;
    esac
    load_active
    if [[ ${#ACTIVE[@]} -eq 0 ]]; then
        echo "No active game."
        return
    fi
    for game in "${ACTIVE[@]}"; do
        echo "Active game: $game"
        compose "$game" ps
    done
}

# Read by the Discord bot and the web interface. Includes stopped containers: "nserv stop" removes
# them, so one that is still there but not running has crashed or was stopped by other means.
status_json() {
    local list game state busy=false separator=""
    if is_locked; then busy=true; fi
    list="$(games)"
    printf '{"busy":%s,"games":[' "$busy"
    for game in $list; do
        state="$(game_state "$game")" || die "Cannot inspect $game."
        printf '%s{"name":"%s",%s}' "$separator" "$game" "$state"
        separator=","
    done
    printf ']}\n'
}

cmd_switch() {
    [[ $# -eq 1 ]] || die "Usage: ./nserv switch <game>"
    local target="$1" game previous="" others=()
    require_game "$target"
    lock
    load_active
    for game in "${ACTIVE[@]}"; do
        [[ "$game" == "$target" ]] || others+=("$game")
    done
    if [[ ${#ACTIVE[@]} -gt 0 && ${#others[@]} -eq 0 ]]; then
        info "$target is already active."
        return
    fi

    prepare "$target"
    for game in "${others[@]}"; do
        previous="$game"
        if ! stop_game "$game" || ! backup_game "$game"; then
            rollback "$game"
        fi
        prune_backups "$game"
    done

    if ! start_game "$target"; then
        stop_game "$target" || true
        rollback "$previous"
    fi
    remove_old_images "$target"
    info "$target is running. Follow the startup with: ./nserv logs"
}

rollback() {
    [[ -n "$1" ]] || die "Startup failed, no game is active."
    err "Switch failed, going back to $1"
    start_game "$1" || die "$1 could not be restarted either. No game is active."
    die "Switch cancelled, $1 is active again."
}

cmd_stop() {
    local game
    lock
    load_active
    [[ ${#ACTIVE[@]} -gt 0 ]] || { info "No active game."; return; }
    ensure_helper
    for game in "${ACTIVE[@]}"; do
        stop_game "$game" || die "Cannot stop $game."
        backup_game "$game" || die "$game is stopped, but was not backed up."
        prune_backups "$game"
    done
}

cmd_update() {
    lock
    load_active
    # Not an error: the nightly update also runs when no game is active.
    [[ ${#ACTIVE[@]} -gt 0 ]] || { info "No active game."; return; }
    GAME="${ACTIVE[0]}"
    prepare "$GAME"
    stop_game "$GAME" || die "Cannot stop $GAME."
    if ! backup_game "$GAME"; then
        start_game "$GAME" || die "Both the backup and the restart of $GAME failed."
        die "Update cancelled because the backup failed, $GAME was restarted."
    fi
    prune_backups "$GAME"
    start_game "$GAME" || die "$GAME fails to restart. Its saves are in backups/$GAME/$SAVE/."
    remove_old_images "$GAME"
    info "$GAME was restarted."
}

cmd_logs() {
    local arg follow=--follow game=""
    for arg in "$@"; do
        if [[ "$arg" == --no-follow ]]; then follow=""; else game="$arg"; fi
    done
    resolve_game "$game"
    compose "$GAME" logs ${follow:+"$follow"} --tail 100
}

cmd_backup() {
    lock
    resolve_game "${1:-}"
    ensure_helper
    backup_game "$GAME" || exit 1
    prune_backups "$GAME"
}

# Sets YES and ARGS from the arguments of a command that asks for a confirmation.
parse_yes() {
    local arg
    YES=false
    ARGS=()
    for arg in "$@"; do
        if [[ "$arg" == --yes ]]; then YES=true; else ARGS+=("$arg"); fi
    done
}

confirm() {
    local answer=""
    if $YES; then return; fi
    read -r -p "$1 [y/N] " answer || true
    [[ "$answer" == [yY] ]]
}

cmd_restore() {
    parse_yes "$@"
    [[ ${#ARGS[@]} -eq 2 ]] || die "Usage: ./nserv restore <game> <archive> [--yes]"
    local game="${ARGS[0]}" archive was_active=false
    require_game "$game"
    lock
    load_save "$game" || exit 1
    archive="$ROOT/backups/$game/$SAVE/${ARGS[1]}"
    [[ -f "$archive" ]] || archive="${ARGS[1]}"
    [[ -f "$archive" ]] || die "Archive not found in the active save, $SAVE: ${ARGS[1]}"
    gzip -t "$archive" || die "Corrupt archive: $archive"
    load_active
    [[ " ${ACTIVE[*]-} " != *" $game "* ]] || was_active=true
    load_backup_paths "$game"
    ensure_helper

    confirm "Replace the save $SAVE of $game with $(basename "$archive")?" || die "Restore cancelled."

    if $was_active; then stop_game "$game" || die "Cannot stop $game."; fi
    if ! backup_game "$game" "pre-restore-"; then
        if $was_active; then start_game "$game" || err "$game could not be restarted."; fi
        die "Restore cancelled: the current state could not be backed up."
    fi

    if ! extract_backup "$game" "$archive" "$SAVE"; then
        if $was_active; then start_game "$game" || err "$game could not be restarted."; fi
        die "Restore failed."
    fi
    info "Save $SAVE of $game restored."
    if $was_active; then start_game "$game" || die "$game fails to restart."; fi
}
