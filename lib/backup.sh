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

backup_game() {
    local game="$1" prefix="${2:-}" dir archive code=0
    load_backup_paths "$game"
    dir="$ROOT/backups/$game"
    archive="$dir/$prefix$(date +%Y%m%d-%H%M%S).tar.gz"
    mkdir -p "$dir" "$ROOT/data/$game"
    chmod 700 "$dir"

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
    info "Backup: ${archive#"$ROOT"/}"
}

# pre-restore-* archives are never deleted automatically.
prune_backups() {
    local old
    while read -r old; do
        rm -f -- "$old"
    done < <(printf '%s\n' "$ROOT/backups/$1"/[0-9]*.tar.gz | sort -r | tail -n +"$((BACKUP_KEEP + 1))")
}

# Extract aside, then replace: an incomplete archive never touches the saves.
extract_backup() {
    local game="$1" archive="$2"
    # shellcheck disable=SC2016
    helper "$game" rw '
        rm -rf .restore
        mkdir .restore
        trap "rm -rf /data/.restore" EXIT
        tar -xzpf - -C .restore
        found=0
        for path; do [ ! -e ".restore/$path" ] || found=1; done
        [ "$found" = 1 ] || { echo "No known save found in this archive" >&2; exit 1; }
        for path; do
            [ -e ".restore/$path" ] || continue
            rm -rf "$path"
            mkdir -p "$(dirname "$path")"
            mv ".restore/$path" "$path"
        done
    ' "${BACKUP_PATHS[@]}" <"$archive"
}
