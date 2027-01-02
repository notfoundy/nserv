# shellcheck shell=bash
# One cmd_* function per nserv command.

cmd_list() {
    local game
    load_active
    while read -r game; do
        if [[ "$game" == "$WANTED" ]]; then echo "* $game"; else echo "  $game"; fi
    done < <(games)
}

cmd_status() {
    local game
    case "${1:-}" in
        "") ;;
        --json) status_json; return ;;
        *) die "Usage: nserv status [--json]" ;;
    esac
    load_active
    if [[ -z "$WANTED" ]]; then
        echo "No active game."
    else
        echo "Active game: $WANTED"
        is_running "$WANTED" || echo "It is not running. Start it again with: nserv switch $WANTED"
        compose "$WANTED" ps --all
    fi
    load_others "$WANTED"
    for game in "${OTHERS[@]}"; do
        echo "Started without nserv: $game"
    done
    if [[ -n "$OPERATION" ]]; then
        if is_locked; then
            echo "In progress: $OPERATION $TARGET"
        else
            echo "Interrupted: $OPERATION $TARGET"
            [[ "$OPERATION" != switch ]] || echo "Choose the game to run with: nserv switch <game>"
        fi
    fi
}

# Read by the Discord bot and the web interface. Includes stopped containers: "nserv stop" removes
# them, so one that is still there but not running has crashed or was stopped by other means.
status_json() {
    local list game state label icon cover busy=false operation=null separator=""
    if is_locked; then busy=true; fi
    load_active
    [[ -z "$OPERATION" ]] || operation="{\"name\":\"$OPERATION\",\"game\":\"$TARGET\"}"
    list="$(games)"
    printf '{"busy":%s,"active":"%s","operation":%s,"games":[' "$busy" "$WANTED" "$operation"
    for game in $list; do
        check_game_info "$INSTALL_DIR/games/$game"
        label="$(json_escape "$(game_label "$game")")"
        icon="$(json_escape "$(game_icon "$game")")"
        cover="$(json_escape "$(game_cover "$game")")"
        state="$(game_state "$game")" || die "Cannot inspect $game."
        printf '%s{"name":"%s","label":"%s","icon":"%s","cover":"%s",%s}' \
            "$separator" "$game" "$label" "$icon" "$cover" "$state"
        separator=","
    done
    printf ']}\n'
}

# Read by the web interface. games/<game>/stats.sh knows how to ask the game, from inside its container.
cmd_stats() {
    [[ $# -eq 2 && "$2" == --json ]] || die "Usage: nserv stats <game> --json"
    local script ids
    require_game "$1"
    script="$INSTALL_DIR/games/$1/stats.sh"
    if [[ ! -f "$script" ]]; then
        echo '{}'
        return
    fi
    ids="$(engine ps --quiet --filter "label=com.docker.compose.project=game-$1")" || die "Cannot list containers."
    [[ -n "$ids" ]] || die "$1 is not running."
    engine exec "${ids%%$'\n'*}" bash -c "$(<"$script")" || die "$1 does not give its stats."
}

cmd_switch() {
    [[ $# -eq 1 ]] || die "Usage: nserv switch <game>"
    local target="$1" game
    require_game "$target"
    lock
    load_active
    load_others "$target"
    if is_running "$target" && [[ ${#OTHERS[@]} -eq 0 ]]; then
        # It may have been started without nserv.
        WANTED="$target"
        end_operation
        info "$target is already active."
        return
    fi

    check_backup_paths
    prepare "$target"
    [[ "$target" == "$TARGET" ]] || remove_unfinished
    PREVIOUS=""
    [[ ${#OTHERS[@]} -eq 0 ]] || PREVIOUS="${OTHERS[-1]}"
    trap 'exit 130' INT TERM HUP PIPE
    trap switch_interrupted EXIT
    begin_operation switch "$target"
    # The container of a crashed game is replaced: its restarts would count as a failed start.
    if [[ "$target" == "$WANTED" ]] && ! is_running "$target"; then
        stop_game "$target" || die "Cannot remove the stopped container of $target."
    fi
    for game in "${OTHERS[@]}"; do
        if ! stop_game "$game" || ! backup_game "$game"; then
            rollback "$game"
        fi
        prune_backups "$game"
    done

    start_game "$target" || rollback "$PREVIOUS"
    WANTED="$target"
    end_operation
    remove_old_images "$target"
    info "$target is running. Follow the startup with: nserv logs"
}

# The signals, and the errors that nobody handles, such as writing to a closed SSH session.
switch_interrupted() {
    $IN_OPERATION || return 0
    trap '' INT TERM HUP PIPE
    DETACH=(setsid)
    exec >&2
    err "Switch interrupted." || exec >/dev/null 2>&1
    rollback "$PREVIOUS"
}

rollback() {
    stop_game "$TARGET" || true
    if [[ -z "$1" ]]; then
        WANTED=""
        die "Startup failed, no game is active."
    fi
    err "Switch failed, going back to $1"
    if [[ -z "$WANTED" || "$WANTED" == "$TARGET" ]]; then WANTED="$1"; fi
    start_game "$1" || die "$1 could not be restarted either. No game is running."
    die "Switch cancelled, $1 is active again."
}

# After a switch that could not go back by itself, because of a kill or a reboot. For the commands that
# act on the active game: "switch" and "stop" already stop and back up both games. Needs load_active.
repair_switch() {
    [[ "$OPERATION" == switch ]] || return 0
    if switch_can_finish && start_game "$TARGET"; then
        info "The interrupted switch to $TARGET is now complete."
        WANTED="$TARGET"
    else
        info "The last switch was interrupted, going back to ${WANTED:-no active game}"
        if [[ -n "$TARGET" && "$TARGET" != "$WANTED" ]]; then
            stop_game "$TARGET" || die "Cannot stop $TARGET."
        fi
        [[ -z "$WANTED" ]] || start_game "$WANTED" || die "$WANTED could not be restarted."
    fi
    end_operation
    load_active
}

# The container of an interrupted switch can exist without running: load_others does not see it.
remove_unfinished() {
    [[ "$OPERATION" == switch && -n "$TARGET" && "$TARGET" != "$WANTED" ]] || return 0
    is_running "$TARGET" || stop_game "$TARGET" || die "Cannot remove the container of $TARGET."
}

# A game that cannot be backed up must not be stopped. Needs load_others.
check_backup_paths() {
    local game
    for game in "${OTHERS[@]}"; do load_backup_paths "$game"; done
}

cmd_stop() {
    local game
    lock
    load_active
    load_others
    check_backup_paths
    remove_unfinished
    if [[ ${#OTHERS[@]} -eq 0 ]]; then
        [[ "$OPERATION" != switch ]] || end_operation
        info "No active game."
        return
    fi
    ensure_helper
    for game in "${OTHERS[@]}"; do
        begin_operation stop "$game"
        stop_game "$game" || die "Cannot stop $game."
        [[ "$game" != "$WANTED" ]] || WANTED=""
        save_state || die "$game is stopped, but $STATE_DIR cannot be written."
        backup_game "$game" || die "$game is stopped, but was not backed up."
        prune_backups "$game"
    done
    end_operation
}

cmd_update() {
    lock
    load_active
    repair_switch
    # Not an error: the nightly update also runs when no game is active.
    [[ -n "$WANTED" ]] || { info "No active game."; return; }
    GAME="$WANTED"
    prepare "$GAME"
    begin_operation update "$GAME"
    stop_game "$GAME" || die "Cannot stop $GAME."
    if ! backup_game "$GAME"; then
        start_game "$GAME" || die "Both the backup and the restart of $GAME failed."
        die "Update cancelled because the backup failed, $GAME was restarted."
    fi
    prune_backups "$GAME"
    start_game "$GAME" || die "$GAME fails to restart. Its saves are in $BACKUP_DIR/$GAME/$SAVE/."
    end_operation
    remove_old_images "$GAME"
    info "$GAME was restarted."
}

cmd_logs() {
    local follow=--follow timestamps="" since="" tail=100 game=""
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --no-follow) follow="" ;;
            --timestamps) timestamps=--timestamps ;;
            --tail)
                [[ "${2:-}" =~ ^([0-9]+|all)$ ]] || die '--tail needs a number of lines, or "all".'
                tail="$2"
                shift
                ;;
            --since)
                [[ "${2:-}" =~ ^[0-9] ]] || die "--since needs a date or a duration, such as 2h."
                since="$2"
                shift
                ;;
            *) game="$1" ;;
        esac
        shift
    done
    resolve_game "$game"
    compose "$GAME" logs ${follow:+"$follow"} ${timestamps:+"$timestamps"} --tail "$tail" ${since:+--since "$since"}
}

cmd_backup() {
    lock
    load_active
    repair_switch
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
    [[ ${#ARGS[@]} -eq 2 ]] || die "Usage: nserv restore <game> <archive> [--yes]"
    local game="${ARGS[0]}" archive label
    require_game "$game"
    lock_save "$game"
    label="$(save_label "$game" "$SAVE")"
    archive="$BACKUP_DIR/$game/$SAVE/${ARGS[1]}"
    [[ -f "$archive" ]] || archive="${ARGS[1]}"
    [[ -f "$archive" ]] || die "Archive not found in the active save, $label: ${ARGS[1]}"
    gzip -t "$archive" || die "Corrupt archive: $archive"

    confirm "Replace the save $label of $game with $(basename "$archive")?" || die "Restore cancelled."
    replace_save "$game" "$SAVE" "$archive" "pre-restore-"
}
