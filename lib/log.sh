# shellcheck shell=bash
# Terminal output.

info() { printf '\033[1;34m»\033[0m %s\n' "$*"; }
err() { printf '\033[1;31m✗\033[0m %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }
