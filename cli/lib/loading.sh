# shellcheck shell=sh
# Runs in a container, in the data folder of a game, with more commands after it. Shared by backup.sh and nservd.
#
# Replaces the active save. The new one is prepared in .restore/: files/ and its ID, save. Renaming
# this folder to .nserv-loading marks the save as being loaded, before anything is deleted. From then on
# nothing else is needed to finish, and "finish" can be run again wherever it was interrupted.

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
