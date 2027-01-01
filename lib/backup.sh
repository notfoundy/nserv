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
        --volume "$ROOT/data/$game:/data:$mode" --workdir /data \
        "$HELPER_IMAGE" sh -euc "$script" sh "$@"
}

load_backup_paths() {
    local file="$ROOT/games/$1/backup-paths" path
    [[ -f "$file" ]] || die "Missing file: games/$1/backup-paths"
    mapfile -t BACKUP_PATHS < <(grep -vE '^[[:space:]]*(#|$)' "$file")
    [[ ${#BACKUP_PATHS[@]} -gt 0 ]] || die "games/$1/backup-paths is empty."
    for path in "${BACKUP_PATHS[@]}"; do
        [[ "$path" != /* && "$path" != -* && "/$path/" != */../* && "/$path/" != */./* ]] ||
            die "Forbidden path in games/$1/backup-paths: $path"
    done
}

# Backs up the active save. Sets BACKUP_ARCHIVE, empty if there was nothing to back up.
backup_game() {
    local game="$1" prefix="${2:-}" dir archive code=0
    BACKUP_ARCHIVE=""
    load_backup_paths "$game"
    load_save "$game" || return 1
    dir="$ROOT/backups/$game/$SAVE"
    archive="$dir/$prefix$(date +%Y%m%d-%H%M%S).tar.gz"
    mkdir -p "$dir" "$ROOT/data/$game"
    chmod 700 "$ROOT/backups/$game" "$dir"

    # Code 3: nothing to back up (game never started).
    # shellcheck disable=SC2016
    helper "$game" ro '
        for path; do shift; [ ! -e "$path" ] || set -- "$@" "$path"; done
        [ $# -gt 0 ] || exit 3
        tar -czf - "$@"
    ' "${BACKUP_PATHS[@]}" </dev/null >"$archive.part" || code=$?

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
    info "Backup: ${archive#"$ROOT"/}"
}

# Prunes the active save. pre-restore-* archives are never deleted automatically.
prune_backups() {
    local old keep="$BACKUP_KEEP"
    load_save "$1" || return 1
    # An inactive save only exists as its latest backup.
    [[ "$keep" -ge 1 ]] || keep=1
    while read -r old; do
        rm -f -- "$old"
    done < <(printf '%s\n' "$ROOT/backups/$1/$SAVE"/[0-9]*.tar.gz | sort -r | tail -n +"$((keep + 1))")
}

# extract_backup <game> <archive> <save>: puts an archive in place as the active save.
# Extract aside, then replace: an incomplete archive never touches the saves.
extract_backup() {
    local game="$1" archive="$2" save="$3"
    # shellcheck disable=SC2016
    helper "$game" rw '
        save="$1"
        shift
        rm -rf .restore
        mkdir .restore
        trap "rm -rf \"$PWD/.restore\"" EXIT
        tar -xzpf - -C .restore
        found=0
        for path; do [ ! -e ".restore/$path" ] || found=1; done
        [ "$found" = 1 ] || { echo "No known save found in this archive" >&2; exit 1; }

        # If the game never started, its folders must still belong to the user that runs it.
        make_dir() {
            [ -d "$1" ] && return
            make_dir "$(dirname "$1")"
            mkdir "$1"
            chown "$owner" "$1"
        }
        # Also remove what the archive lacks, to never mix two saves.
        for path; do rm -rf "$path"; done
        for path; do
            [ -e ".restore/$path" ] || continue
            owner="$(stat -c %u:%g ".restore/$path")"
            make_dir "$(dirname "$path")"
            mv ".restore/$path" "$path"
        done
        echo "$save" >.nserv-save
    ' "$save" "${BACKUP_PATHS[@]}" <"$archive"
}

# clear_save <game> <save>: starts an empty save, the game will create a new world.
clear_save() {
    local game="$1" save="$2"
    mkdir -p "$ROOT/data/$game"
    # shellcheck disable=SC2016
    helper "$game" rw '
        save="$1"
        shift
        for path; do rm -rf "$path"; done
        echo "$save" >.nserv-save
    ' "$save" "${BACKUP_PATHS[@]}" </dev/null
}

# Archive from stdin to stdout, with only the saves of the game: an imported archive is not trusted,
# and the ones made by older versions of nserv contain passwords.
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
