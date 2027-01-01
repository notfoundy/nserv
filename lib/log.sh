# shellcheck shell=bash
# Terminal output. Messages go to stderr: stdout is for data, such as "nserv save export".

info() { printf '\033[1;34m»\033[0m %s\n' "$*" >&2; }
err() { printf '\033[1;31m✗\033[0m %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }
