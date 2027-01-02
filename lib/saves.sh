# shellcheck shell=bash
# A save has an ID, which never changes, and a label for people. The active one is in $DATA_DIR/<game>/,
# the others only exist as their latest backup in $BACKUP_DIR/<game>/<id>/. The label is in .label there.

# ID and label of the save that a game has before any command.
DEFAULT_SAVE=default

save_usage() {
    cat <<'USAGE'
Usage: nserv save <command>

  list [game] [--json]           saves and their backups (* = active)
  use <game> <save>              back up the active save, load another one
  new <game> <save>              back up the active save, start a new world
  export <game> [save] [backup]  write a save to stdout (default: the active one, as it is now)
  import <game> <save> [file]    add a save from a .zip or .tar.gz (default: stdin)
  rename <game> <save> <label>   change the label of a save
  delete <game> <save> [--yes]   delete an inactive save and its backups

<save> is a label, or an ID for an existing save.
USAGE
}

cmd_save() {
    local command="${1:-help}"
    [[ $# -eq 0 ]] || shift
    case "$command" in
        list | use | new | export | import | rename | delete) "save_$command" "$@" ;;
        help | -h | --help) save_usage ;;
        *) save_usage >&2; exit 1 ;;
    esac
}

valid_id() { [[ "$1" == "$DEFAULT_SAVE" || "$1" =~ ^[0-9a-f]{8}$ ]]; }

save_label() {
    local file="$BACKUP_DIR/$1/$2/.label"
    if [[ -f "$file" ]]; then cat "$file"; else echo "$2"; fi
}

# find_save <game> <ID or label>: sets SAVE_ID. Needs load_save.
find_save() {
    local id ids
    ids="$(list_saves "$1")"
    while read -r id; do
        [[ "$id" != "$2" ]] || { SAVE_ID="$id"; return; }
    done <<<"$ids"
    while read -r id; do
        [[ "$(save_label "$1" "$id")" != "$2" ]] || { SAVE_ID="$id"; return; }
    done <<<"$ids"
    return 1
}

require_save() {
    find_save "$1" "$2" || die "Unknown save: '$2'. See nserv save list $1."
}

# Sets LABEL, without the spaces around it.
require_label() {
    # Characters are counted by hand, as the locale of a service may only know bytes.
    local LC_ALL=C characters
    LABEL="${1#"${1%%[! ]*}"}"
    LABEL="${LABEL%"${LABEL##*[! ]}"}"
    characters="${LABEL//[$'\x80'-$'\xbf']/}"
    [[ -n "$LABEL" && "$LABEL" != -* && "$LABEL" != *[[:cntrl:]]* && ${#characters} -le 50 ]] ||
        die "Invalid save name. Use 1 to 50 characters, and no - at the start."
}

# require_new_label <game> <label>: sets LABEL. An ID is refused too, to keep every name unambiguous.
require_new_label() {
    require_label "$2"
    ! find_save "$1" "$LABEL" || die "The save $LABEL already exists for $1."
}

new_id() {
    local id
    while true; do
        id="$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
        [[ "$id" =~ ^[0-9a-f]{8}$ ]] || die "Cannot create an ID."
        find_save "$1" "$id" || break
    done
    echo "$id"
}

# For the commands that depend on the active save. Also sets SAVE.
lock_save() {
    lock
    finish_loading "$1" || exit 1
    load_save "$1" || exit 1
}

# Sets SAVE, the ID of the active save of a game, or of the one being loaded. Returns an error instead of
# exiting: the game may be stopped and waiting for a rollback.
load_save() {
    local data="$DATA_DIR/$1"
    SAVE=""
    if [[ -r "$data" && -x "$data" ]]; then
        SAVE="$(cat "$data/.nserv-loading/save" 2>/dev/null)" || [[ ! -e "$data/.nserv-save" ]] ||
            SAVE="$(<"$data/.nserv-save")" || return 1
    elif [[ -e "$data" ]]; then
        SAVE="$(helper "$1" ro '
            cat .nserv-loading/save 2>/dev/null || [ ! -e .nserv-save ] || cat .nserv-save
        ' </dev/null)" || return 1
    fi
    SAVE="${SAVE:-$DEFAULT_SAVE}"
    valid_id "$SAVE" || { err "Invalid save ID in $DATA_DIR/$1/.nserv-save"; return 1; }
}

# Prints nothing if the save has no backup. pre-restore-* archives do not count.
latest_backup() {
    local archive latest=""
    for archive in "$BACKUP_DIR/$1/$2"/[0-9]*.tar.gz; do
        [[ ! -f "$archive" ]] || latest="$archive"
    done
    echo "$latest"
}

# One ID per line, including the active save even without any backup.
list_saves() {
    local dir id
    {
        echo "$SAVE"
        for dir in "$BACKUP_DIR/$1"/*/; do
            id="$(basename "$dir")"
            ! valid_id "$id" || echo "$id"
        done
    } | sort -u
}

save_list() {
    local arg json=false only="" list game save label archive
    for arg in "$@"; do
        if [[ "$arg" == --json ]]; then
            json=true
        elif [[ -z "$only" ]]; then
            require_game "$arg"
            only="$arg"
        else
            die "Usage: nserv save list [game] [--json]"
        fi
    done
    list="${only:-$(games)}"
    if $json; then saves_json "$list"; return; fi

    for game in $list; do
        load_save "$game" || exit 1
        echo "$game"
        while read -r save; do
            label="$(save_label "$game" "$save")"
            [[ "$label" == "$save" ]] || label+=" ($save)"
            if [[ "$save" == "$SAVE" ]]; then echo "* $label"; else echo "  $label"; fi
            for archive in "$BACKUP_DIR/$game/$save"/*.tar.gz; do
                [[ ! -f "$archive" ]] ||
                    printf '      %-40s %s\n' "$(basename "$archive")" "$(du -h "$archive" | cut -f1)"
            done
        done < <(list_saves "$game")
    done
}

# A label has no control character, so only these two need escaping.
json_escape() {
    local text="${1//\\/\\\\}"
    printf '%s' "${text//\"/\\\"}"
}

saves_json() {
    local game save label archive name active game_sep="" save_sep backup_sep
    printf '{"games":['
    for game in $1; do
        load_save "$game" || exit 1
        printf '%s{"name":"%s","saves":[' "$game_sep" "$game"
        game_sep="," save_sep=""
        while read -r save; do
            label="$(save_label "$game" "$save")"
            active=false
            [[ "$save" != "$SAVE" ]] || active=true
            printf '%s{"id":"%s","label":"%s","active":%s,"backups":[' \
                "$save_sep" "$save" "$(json_escape "$label")" "$active"
            save_sep="," backup_sep=""
            for archive in "$BACKUP_DIR/$game/$save"/*.tar.gz; do
                name="$(basename "$archive")"
                [[ -f "$archive" && "$name" =~ ^[A-Za-z0-9._-]+$ ]] || continue
                printf '%s{"file":"%s","bytes":%s,"time":%s}' "$backup_sep" "$name" \
                    "$(stat -c %s "$archive")" "$(stat -c %Y "$archive")"
                backup_sep=","
            done
            printf ']}'
        done < <(list_saves "$game")
        printf ']}'
    done
    printf ']}\n'
}

save_use() {
    [[ $# -eq 2 ]] || die "Usage: nserv save use <game> <save>"
    local archive
    require_game "$1"
    lock_save "$1"
    require_save "$1" "$2"
    if [[ "$SAVE_ID" == "$SAVE" ]]; then
        info "$(save_label "$1" "$SAVE") is already the active save of $1."
        start_again "$1"
        return
    fi
    archive="$(latest_backup "$1" "$SAVE_ID")"
    if [[ -n "$archive" ]]; then
        gzip -t "$archive" || die "Corrupt archive: $archive"
    elif compgen -G "$BACKUP_DIR/$1/$SAVE_ID/*.tar.gz" >/dev/null; then
        die "The save $2 has no regular backup to load."
    fi
    replace_save "$1" "$SAVE_ID" "$archive"
}

# An interrupted change of save leaves the active game stopped.
start_again() {
    load_active
    repair_switch
    [[ "$1" == "$WANTED" ]] && ! is_running "$1" || return 0
    begin_operation save "$1"
    # The container of a crashed game is replaced: its restarts would count as a failed start.
    stop_game "$1" || die "Cannot remove the stopped container of $1."
    start_game "$1" || die "$1 fails to start."
    end_operation
}

save_new() {
    [[ $# -eq 2 ]] || die "Usage: nserv save new <game> <save>"
    require_game "$1"
    lock_save "$1"
    require_new_label "$1" "$2"
    NEW_GAME="$1"
    NEW_ID="$(new_id "$1")"
    trap drop_unused_save EXIT
    mkdir -p "$BACKUP_DIR/$1"
    chmod 700 "$BACKUP_DIR/$1"
    # Before the loading: if it is interrupted, the next command finishes it and needs the label.
    write_label "$1" "$NEW_ID" "$LABEL"
    replace_save "$1" "$NEW_ID" ""
}

# The new save only remains if it was loaded, or is being loaded.
drop_unused_save() {
    local dir="${BACKUP_DIR:?}/$NEW_GAME/$NEW_ID"
    load_save "$NEW_GAME" 2>/dev/null || return 0
    [[ "$SAVE" != "$NEW_ID" ]] || return 0
    compgen -G "$dir/*.tar.gz" >/dev/null || rm -rf -- "$dir"
}

# write_label <game> <id> <label>
write_label() {
    local dir="$BACKUP_DIR/$1/$2"
    mkdir -p "$dir"
    chmod 700 "$dir"
    printf '%s\n' "$3" >"$dir/.label.part"
    mv "$dir/.label.part" "$dir/.label"
}

save_rename() {
    [[ $# -eq 3 ]] || die "Usage: nserv save rename <game> <save> <label>"
    local id old
    require_game "$1"
    lock
    load_save "$1" || exit 1
    require_save "$1" "$2"
    id="$SAVE_ID"
    old="$(save_label "$1" "$id")"
    require_label "$3"
    ! find_save "$1" "$LABEL" || [[ "$SAVE_ID" == "$id" ]] || die "The save $LABEL already exists for $1."
    write_label "$1" "$id" "$LABEL"
    info "The save $old of $1 is now called $LABEL."
}

# put_save <game> <save> <archive>: an empty archive means an empty save.
put_save() {
    if [[ -n "$3" ]]; then extract_backup "$1" "$3" "$2"; else clear_save "$1" "$2"; fi
}

# replace_save <game> <save> <archive> [tag]: loads a save in place of the active one, which comes back if
# the game does not start. With a tag, it goes back to a backup of the same save: the tag marks the
# backup of the current state until the game runs again.
replace_save() {
    local game="$1" target="$2" archive="$3" tag="${4:-}" previous="$SAVE" previous_archive was_active=false
    local operation=save loaded target_label previous_label code=0
    target_label="$(save_label "$game" "$target")"
    previous_label="$(save_label "$game" "$previous")"
    loaded="$target_label"
    [[ -z "$tag" ]] || operation=restore loaded="$(basename "$archive")"
    load_active
    repair_switch
    ! is_active "$game" || was_active=true
    load_backup_paths "$game"
    ensure_helper

    begin_operation "$operation" "$game"
    if $was_active; then stop_game "$game" || die "Cannot stop $game."; fi
    if ! backup_game "$game" "$tag"; then
        if $was_active; then start_game "$game" || err "$game could not be restarted."; fi
        die "Nothing was changed: the save $previous_label could not be backed up."
    fi
    previous_archive="$BACKUP_ARCHIVE"
    # With a tag, the rotation waits: it could delete the archive to load.
    [[ -n "$tag" ]] || prune_backups "$game"

    put_save "$game" "$target" "$archive" || code=$?
    if [[ $code -ne 0 ]]; then
        restore_previous
    elif $was_active && ! start_game "$game"; then
        stop_game "$game" || true
        restore_previous
    fi
    remove_tag
    # An empty save has no backup yet: its folder makes it appear in the list once inactive.
    mkdir -p "$BACKUP_DIR/$game/$target"
    end_operation
    if [[ -n "$tag" ]]; then
        info "Save $target_label of $game restored."
    else
        info "$target_label is now the active save of $game."
    fi
}

# Uses the variables of replace_save.
restore_previous() {
    err "$loaded could not be loaded, going back to ${tag:+the previous state of }$previous_label"
    # The code 4 means that the previous save is still in place.
    [[ $code -eq 4 ]] || put_save "$game" "$previous" "$previous_archive" ||
        die "$previous_label could not be put back either. Its backups are in $BACKUP_DIR/$game/$previous/."
    if $was_active; then start_game "$game" || die "$previous_label is back, but $game fails to restart."; fi
    remove_tag
    [[ -z "$tag" ]] || die "Restore cancelled, $previous_label is back as it was."
    die "$previous_label is still the active save of $game."
}

# Uses the variables of replace_save. The tagged archive becomes a regular backup.
remove_tag() {
    local name
    [[ -n "$tag" && -n "$previous_archive" ]] || return 0
    name="$(basename "$previous_archive")"
    if mv "$previous_archive" "$(dirname "$previous_archive")/${name#"$tag"}"; then
        prune_backups "$game" || true
    else
        err "$name could not be renamed."
    fi
}

save_export() {
    [[ $# -ge 1 && $# -le 3 ]] || die "Usage: nserv save export <game> [save] [backup]"
    local game="$1" save label archive code=0
    require_game "$game"
    [[ ! -t 1 ]] || die "Redirect the output to a file: nserv save export $* > $game.tar.gz"
    lock_save "$game"
    require_save "$game" "${2:-$SAVE}"
    save="$SAVE_ID"
    label="$(save_label "$game" "$save")"
    load_backup_paths "$game"
    ensure_helper

    if [[ $# -eq 3 ]]; then
        [[ "$3" != */* ]] || die "Invalid backup name: $3"
        archive="$BACKUP_DIR/$game/$save/$3"
    elif [[ "$save" == "$SAVE" ]]; then
        # Not a backup, which could push another one out of the rotation.
        mkdir -p "$BACKUP_DIR/$game" "$DATA_DIR/$game"
        chmod 700 "$BACKUP_DIR/$game"
        archive="$(mktemp "$BACKUP_DIR/$game/.export.XXXXXX")"
        # Deleted while open: nothing is left behind, even if the export is killed.
        # shellcheck disable=SC2094
        exec 7>"$archive" 8<"$archive"
        rm "$archive"
        archive_save "$game" >&7 || code=$?
        [[ $code -ne 3 ]] || die "The save $label of $game is empty."
        [[ $code -eq 0 ]] || die "Export failed."
        exec 7>&- 9>&-
        clean_archive <&8 || die "Export failed."
        return
    else
        archive="$(latest_backup "$game" "$save")"
    fi
    [[ -n "$archive" ]] || die "The save $label of $game is empty."
    [[ -f "$archive" ]] || die "Backup not found in the save $label: ${3:-}"

    # A slow download must not block the other commands: the open file survives its deletion.
    exec 8<"$archive" 9>&-
    clean_archive <&8 || die "Export failed."
}

save_import() {
    [[ $# -eq 2 || $# -eq 3 ]] || die "Usage: nserv save import <game> <save> [file]"
    local game="$1" file="${3:-}" dir="$BACKUP_DIR/$1" id archive
    require_game "$game"
    load_save "$game" || exit 1
    require_new_label "$game" "$2"
    load_backup_paths "$game"
    if [[ -n "$file" ]]; then
        [[ -f "$file" ]] || die "File not found: $file"
    else
        [[ ! -t 0 ]] || die "Give a file, or redirect one: nserv save import $game <save> < save.tar.gz"
        file=/dev/stdin
    fi
    ensure_helper

    mkdir -p "$dir"
    chmod 700 "$dir"
    IMPORT_DIR="$(mktemp -d "$dir/.import.XXXXXX")"
    trap 'rm -rf "$IMPORT_DIR"' EXIT
    # Received before taking the lock: a slow upload must not block the other commands.
    cat "$file" >"$IMPORT_DIR/received" || die "Import failed: the file could not be read."
    [[ "$(head -c 2 "$IMPORT_DIR/received" | tr -d '\0')" == PK ]] || gzip -t "$IMPORT_DIR/received" 2>/dev/null ||
        die "Not a .zip or .tar.gz archive, or an incomplete one."
    archive="$IMPORT_DIR/save/$(date +%Y%m%d-%H%M%S).tar.gz"
    mkdir "$IMPORT_DIR/save"
    import_archive "$game" <"$IMPORT_DIR/received" >"$archive" || die "Import failed, nothing was added."
    gzip -t "$archive" || die "Import failed, nothing was added."

    lock_save "$game"
    require_new_label "$game" "$LABEL"
    id="$(new_id "$game")"
    printf '%s\n' "$LABEL" >"$IMPORT_DIR/save/.label"
    mv "$IMPORT_DIR/save" "$dir/$id"
    info "$LABEL was added. Load it with: nserv save use $game $id"
}

save_delete() {
    parse_yes "$@"
    [[ ${#ARGS[@]} -eq 2 ]] || die "Usage: nserv save delete <game> <save> [--yes]"
    local game="${ARGS[0]}" save label
    require_game "$game"
    lock_save "$game"
    require_save "$game" "${ARGS[1]}"
    save="$SAVE_ID"
    label="$(save_label "$game" "$save")"
    [[ "$save" != "$SAVE" ]] || die "$label is the active save of $game: load another one first."
    confirm "Delete the save $label of $game and all its backups?" || die "Nothing was deleted."
    rm -rf -- "${BACKUP_DIR:?}/$game/$save"
    info "The save $label of $game was deleted."
}
