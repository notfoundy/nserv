# shellcheck shell=bash
# Terminal output. Messages go to stderr: stdout is for data, such as "nserv save export".

info() { printf '\033[1;34m»\033[0m %s\n' "$*" >&2; }
err() { printf '\033[1;31m✗\033[0m %s\n' "$*" >&2; }
# hint <text> <command>: how to fix the error above. The web interface makes the command easy to copy.
hint() { printf '\033[1;33m→\033[0m %s\n  $ %s\n' "$1" "$2" >&2; }
die() { err "$*"; exit 1; }
