#!/usr/bin/env bash
# Runs inside the container, see docs/development.md. The game has no known way to count its players.
set -euo pipefail

[[ "${MAX_PLAYERS:-}" =~ ^[1-9][0-9]*$ ]] || MAX_PLAYERS=null
printf '{"players":null,"max":%s}\n' "$MAX_PLAYERS"
