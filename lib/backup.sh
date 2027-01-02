# shellcheck shell=bash
# Creation, rotation and restoration of backups.

BACKUP_KEEP="${BACKUP_KEEP:-7}"
HELPER_IMAGE="docker.io/library/alpine:3"

ensure_helper() {
    engine image inspect "$HELPER_IMAGE" >/dev/null 2>&1 ||
        engine pull --quiet "$HELPER_IMAGE" >/dev/null ||
        die "Image $HELPER_IMAGE is unavailable."
}

# Files belong to the container user, so they are accessed from within a container.
# label=disable avoids relabelling every game file under SELinux.
helper() {
    local game="$1" mode="$2" script="$3"
    shift 3
    engine run --rm --interactive --network none --security-opt label=disable \
        --volume "$DATA_DIR/$game:/data:$mode" --workdir /data \
        "$HELPER_IMAGE" sh -euc "$script" sh "$@"
}

load_backup_paths() {
    local file="$INSTALL_DIR/games/$1/backup-paths" path
    [[ -f "$file" ]] || die "Missing file: games/$1/backup-paths"
    mapfile -t BACKUP_PATHS < <(grep -vE '^[[:space:]]*(#|$)' "$file")
    [[ ${#BACKUP_PATHS[@]} -gt 0 ]] || die "games/$1/backup-paths is empty."
    for path in "${BACKUP_PATHS[@]}"; do
        [[ "$path" != /* && "$path" != -* && "/$path/" != */../* && "/$path/" != */./* ]] ||
            die "Forbidden path in games/$1/backup-paths: $path"
    done
}

# archive_save <game>: writes an archive of the active save to stdout. Fails with the code 3 if there is
# nothing to archive (game never started). Needs load_backup_paths.
archive_save() {
    # shellcheck disable=SC2016
    helper "$1" ro '
        for path; do shift; [ ! -e "$path" ] || set -- "$@" "$path"; done
        [ $# -gt 0 ] || exit 3
        tar -czf - "$@"
    ' "${BACKUP_PATHS[@]}" </dev/null
}

# Backs up the active save. Sets BACKUP_ARCHIVE, empty if there was nothing to back up.
backup_game() {
    local game="$1" prefix="${2:-}" dir archive code=0
    BACKUP_ARCHIVE=""
    load_backup_paths "$game"
    finish_loading "$game" || return 1
    load_save "$game" || return 1
    dir="$BACKUP_DIR/$game/$SAVE"
    archive="$dir/$prefix$(date +%Y%m%d-%H%M%S).tar.gz"
    mkdir -p "$dir" "$DATA_DIR/$game"
    chmod 700 "$BACKUP_DIR/$game" "$dir"

    archive_save "$game" >"$archive.part" || code=$?

    if [[ $code -eq 3 ]]; then
        rm -f "$archive.part"
        info "Nothing to back up for $game"
        return 0
    elif [[ $code -ne 0 ]] || ! gzip -t "$archive.part"; then
        rm -f "$archive.part"
        err "Backup of $game failed"
        return 1
    fi
    mv "$archive.part" "$archive"
    BACKUP_ARCHIVE="$archive"
    info "Backup: $archive"
}

# Prunes the active save. pre-restore-* archives, left by an interrupted restore, are never deleted.
prune_backups() {
    local old keep="$BACKUP_KEEP"
    load_save "$1" || return 1
    # An inactive save only exists as its latest backup.
    [[ "$keep" -ge 1 ]] || keep=1
    while read -r old; do
        rm -f -- "$old"
    done < <(printf '%s\n' "$BACKUP_DIR/$1/$SAVE"/[0-9]*.tar.gz | sort -r | tail -n +"$((keep + 1))")
}

# Replaces the active save. The new one is prepared in .restore/: files/ and its name, save. Renaming
# this folder to .nserv-loading marks the save as being loaded, before anything is deleted. From then on
# nothing else is needed to finish, and "finish" can be run again wherever it was interrupted.
# shellcheck disable=SC2016
LOADING_SCRIPT='
    # The container of a killed nserv may still be working on this folder.
    exec 9<.
    flock 9

    # If the game never started, its folders must still belong to the user that runs it.
    make_dir() {
        [ -d "$1" ] && return
        make_dir "$(dirname "$1")"
        mkdir "$1"
        chown "$owner" "$1"
    }

    finish() {
        rm -rf .restore
        [ -e .nserv-loading ] || return 0
        # Also remove what the new save lacks, to never mix two saves.
        if [ ! -e .nserv-loading/cleared ]; then
            for path; do rm -rf "$path"; done
            touch .nserv-loading/cleared
        fi
        for path; do
            [ -e ".nserv-loading/files/$path" ] || continue
            owner="$(stat -c %u:%g ".nserv-loading/files/$path")"
            make_dir "$(dirname "$path")"
            mv ".nserv-loading/files/$path" "$path"
        done
        [ ! -e .nserv-loading/save ] || mv .nserv-loading/save .nserv-save
        # Renamed first: without "cleared", a half-deleted mark would delete the new save.
        mv .nserv-loading .restore
        rm -rf .restore
    }

    # The code 4 tells that the save in place was not touched.
    loading=""
    on_exit() {
        code=$?
        rm -rf .restore
        [ "$code" = 0 ] || [ -n "$loading" ] || exit 4
    }

    # load <save> <path...>
    load() {
        echo "$1" >.restore/save
        shift
        sync
        mv .restore .nserv-loading
        loading=1
        finish "$@"
    }
'

# finish_loading <game>: ends the loading of a save that was interrupted. Until then, the game must
# neither start nor be backed up.
finish_loading() {
    local data="$DATA_DIR/$1"
    [[ -e "$data" ]] || return 0
    if [[ -r "$data" && -x "$data" ]]; then
        [[ -e "$data/.restore" || -e "$data/.nserv-loading" ]] || return 0
        [[ ! -e "$data/.nserv-loading" ]] || info "Finishing the interrupted loading of a save of $1"
    fi
    load_backup_paths "$1"
    # shellcheck disable=SC2016
    helper "$1" rw "$LOADING_SCRIPT"'finish "$@"' "${BACKUP_PATHS[@]}" </dev/null && return
    err "The loading of a save of $1 was interrupted and cannot be finished."
    return 1
}

# extract_backup <game> <archive> <save>: puts an archive in place as the active save.
# An incomplete archive never touches the saves: it fails with the code 4.
extract_backup() {
    local game="$1" archive="$2" save="$3"
    # shellcheck disable=SC2016
    helper "$game" rw "$LOADING_SCRIPT"'
        save="$1"
        shift
        finish "$@"
        trap on_exit EXIT
        mkdir -p .restore/files
        tar -xzpf - -C .restore/files
        found=0
        for path; do [ ! -e ".restore/files/$path" ] || found=1; done
        [ "$found" = 1 ] || { echo "No known save found in this archive" >&2; exit 1; }
        load "$save" "$@"
    ' "$save" "${BACKUP_PATHS[@]}" <"$archive"
}

# clear_save <game> <save>: starts an empty save, the game will create a new world.
clear_save() {
    local game="$1" save="$2"
    mkdir -p "$DATA_DIR/$game"
    # shellcheck disable=SC2016
    helper "$game" rw "$LOADING_SCRIPT"'
        save="$1"
        shift
        finish "$@"
        trap on_exit EXIT
        mkdir -p .restore/files
        load "$save" "$@"
    ' "$save" "${BACKUP_PATHS[@]}" </dev/null
}

# Archive from stdin to stdout, with only the saves of the game: the ones made by older versions of
# nserv contain passwords.
clean_archive() {
    # shellcheck disable=SC2016
    engine run --rm --interactive --network none "$HELPER_IMAGE" sh -euc '
        dir="$(mktemp -d)"
        trap "rm -rf \"$dir\"" EXIT
        cd "$dir"
        tar -xzpf -
        [ -z "$(find . ! -type f ! -type d)" ] || { echo "Links are not allowed in an archive" >&2; exit 1; }
        for path; do shift; [ ! -e "$path" ] || set -- "$@" "$path"; done
        [ $# -gt 0 ] || { echo "No known save found in this archive" >&2; exit 1; }
        tar -czf - "$@"
    ' sh "${BACKUP_PATHS[@]}"
}

# import_archive <game>: turns the .zip or .tar.gz from stdin, which is not trusted, into a backup on
# stdout. The files can be in any folder, and games/<game>/import.sh sorts the ones of the game itself.
import_archive() {
    local script="" owner
    [[ ! -f "$INSTALL_DIR/games/$1/import.sh" ]] || script="$(<"$INSTALL_DIR/games/$1/import.sh")"
    owner="$(env_id "$1" PUID):$(env_id "$1" PGID)"
    # shellcheck disable=SC2016
    engine run --rm --interactive --network none "$HELPER_IMAGE" sh -euc '
        fail() { echo "✗ $*" >&2; exit 1; }
        script="$1" owner="$2"
        shift 2
        dir="$(mktemp -d)"
        trap "chmod -R u+rwX \"$dir\"; rm -rf \"$dir\"" EXIT
        export OUT="$dir/out"
        mkdir "$dir/in" "$OUT"
        cat >"$dir/received"
        cd "$dir/in"
        if [ "$(head -c 2 "$dir/received")" = PK ]; then
            unzip -q -o "$dir/received" </dev/null >&2 || fail "This .zip file cannot be extracted."
        else
            tar -xzf "$dir/received" || fail "This .tar.gz file cannot be extracted."
        fi
        rm "$dir/received"
        [ -z "$(find . ! -type f ! -type d)" ] || fail "Links are not allowed in an archive"
        chmod -R u+rwX .
        # Added by macOS.
        find . \( -name __MACOSX -o -name "._*" \) -prune -exec rm -rf {} +

        # The folder that holds the paths of the game, the least deep one.
        root="$(for path; do
            find . -path "*/$path" -prune | while IFS= read -r found; do echo "${found%"/$path"}"; done
        done | awk -F/ "{ print NF, \$0 }" | sort -n | head -n 1 | cut -d " " -f 2-)"
        if [ -n "$root" ]; then
            for path; do
                [ -e "$root/$path" ] || continue
                mkdir -p "$OUT/$(dirname "$path")"
                cp -a "$root/$path" "$OUT/$path"
            done
        fi
        [ -z "$script" ] || sh -c "$script"

        cd "$OUT"
        for path; do shift; [ ! -e "$path" ] || set -- "$@" "$path"; done
        [ $# -gt 0 ] || fail "No known save found in this archive"
        # The archive can come from a PC: its files must belong to the user that runs the game.
        chown -R "$owner" .
        tar -czf - "$@"
    ' sh "$script" "$owner" "${BACKUP_PATHS[@]}"
}

# env_id <game> <PUID|PGID>: the images use 1000 by default.
env_id() {
    local id="" file
    file="$(game_env_file "$1")"
    [[ ! -r "$file" ]] || id="$(sed -n "s/^$2=[\"']\{0,1\}\([0-9][0-9]*\).*/\1/p" "$file" | tail -n 1)"
    echo "${id:-1000}"
}
