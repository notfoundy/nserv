#!/usr/bin/env bash
# Manages the game servers: only one is active at a time. See README.md.
set -euo pipefail

ROOT="$(cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"

# shellcheck source=lib/log.sh
source "$ROOT/lib/log.sh"
# shellcheck source=lib/engine.sh
source "$ROOT/lib/engine.sh"
# shellcheck source=lib/games.sh
source "$ROOT/lib/games.sh"
# shellcheck source=lib/backup.sh
source "$ROOT/lib/backup.sh"
# shellcheck source=lib/commands.sh
source "$ROOT/lib/commands.sh"

usage() {
    cat <<'USAGE'
Usage: ./game.sh <command>

  list                       available games (* = active)
  status                     state of the active game
  switch <game>              stop and back up the active game, start <game>
  stop                       stop and back up the active game
  update                     back up, update and restart the active game
  logs [game]                follow the logs (default: active game)
  backup [game]              back up (default: active game)
  restore <game> <archive>   restore an archive from backups/<game>/
USAGE
}

main() {
    local command="${1:-help}"
    [[ $# -eq 0 ]] || shift
    case "$command" in
        list | status | switch | stop | update | logs | backup | restore)
            detect_engine
            "cmd_$command" "$@"
            ;;
        help | -h | --help) usage ;;
        *) usage >&2; exit 1 ;;
    esac
}

main "$@"
