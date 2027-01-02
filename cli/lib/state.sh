# shellcheck shell=bash
# What nserv is asked to run, in $STATE_DIR/state, shared with nservd. What really runs is only known by the container engine.
#
#   wanted     the active game, even if it crashed. A start only changes it once the new game runs.
#   operation  the command that is changing something. Still there without a lock: it was interrupted.
#   target     the game of this command

IN_OPERATION=false

state_file() { echo "$STATE_DIR/state"; }

# Sets WANTED, OPERATION and TARGET. Returns 1 if nserv has not written anything yet.
load_state() {
    local key value
    WANTED="" OPERATION="" TARGET=""
    [[ -f "$(state_file)" ]] || return 1
    while IFS='=' read -r key value; do
        case "$key" in
            wanted) WANTED="$value" ;;
            # "switch" was left by an older version.
            operation) OPERATION="${value/#switch/start}" ;;
            target) TARGET="$value" ;;
        esac
    done <"$(state_file)"
    if [[ -n "$WANTED" && ! -f "$INSTALL_DIR/games/$WANTED/compose.yml" ]]; then
        err "The active game, $WANTED, is not installed any more."
        WANTED=""
    fi
    [[ -f "$INSTALL_DIR/games/$TARGET/compose.yml" ]] || TARGET=""
}

# Needs the lock, and load_active before any change.
save_state() {
    local file
    file="$(state_file)"
    printf 'wanted=%s\noperation=%s\ntarget=%s\n' "$WANTED" "$OPERATION" "$TARGET" >"$file.new" &&
        mv "$file.new" "$file"
}

# begin_operation <name> <game>: to call before the first change.
begin_operation() {
    OPERATION="$1" TARGET="$2"
    save_state || die "Cannot write in $STATE_DIR, nothing was changed."
    IN_OPERATION=true
}

end_operation() {
    OPERATION="" TARGET="" IN_OPERATION=false
    save_state || err "Cannot write in $STATE_DIR."
}

# An error that nserv reports itself is not an interruption.
die() {
    err "$*"
    if $IN_OPERATION; then end_operation; fi
    exit 1
}
