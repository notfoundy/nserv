# shellcheck shell=bash
# One cmd_* function per nserv command. nservd runs the others, see cli/nserv.

cmd_list() {
    local game
    load_active
    while read -r game; do
        if [[ "$game" == "$WANTED" ]]; then echo "* $game"; else echo "  $game"; fi
    done < <(games)
}

# After a start that was cut by a kill or a reboot, if nservd could not repair it. Needs load_active.
repair_start() {
    [[ "$OPERATION" == start ]] || return 0
    if start_can_finish && start_game "$TARGET"; then
        info "The interrupted start of $TARGET is now complete."
        WANTED="$TARGET"
    else
        info "The last start was interrupted, going back to ${WANTED:-no active game}"
        if [[ -n "$TARGET" && "$TARGET" != "$WANTED" ]]; then
            stop_game "$TARGET" || die "Cannot stop $TARGET."
        fi
        [[ -z "$WANTED" ]] || start_game "$WANTED" || die "$WANTED could not be restarted."
    fi
    end_operation
    load_active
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
