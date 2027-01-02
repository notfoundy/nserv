#!/usr/bin/env bash
# Run by nserv-update.service before the nightly update. Exit code: 0 to update, 1 to skip it because
# someone is playing, 255 (a failure for systemd) if that is unknown.
set -euo pipefail

ROOT="$(cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/.." && pwd)"
CHECK_SECONDS="${CHECK_SECONDS:-30}"
# The games have no common way to count players, but each one sends dozens of packets per second. An
# empty server only receives a few.
PLAYING_PACKETS_PER_SECOND=10

# shellcheck source=cli/lib/paths.sh
source "$ROOT/lib/paths.sh"
# shellcheck source=cli/lib/log.sh
source "$ROOT/lib/log.sh"
# shellcheck source=cli/lib/state.sh
source "$ROOT/lib/state.sh"
# shellcheck source=cli/lib/engine.sh
source "$ROOT/lib/engine.sh"
# shellcheck source=cli/lib/games.sh
source "$ROOT/lib/games.sh"

die() { err "$*"; exit 255; }

# Packets received so far by the active game, local traffic excluded.
received_packets() {
    local ids id count total=0
    ids="$(engine ps --quiet --filter "label=com.docker.compose.project=game-$WANTED")" || return 1
    for id in $ids; do
        count="$(engine exec "$id" cat /proc/net/dev |
            awk 'NR > 2 { sub(":", " "); if ($1 != "lo") sum += $3 } END { print sum + 0 }')" || return 1
        total=$((total + count))
    done
    echo "$total"
}

detect_engine
load_active
# The update will keep this game.
if switch_can_finish; then WANTED="$TARGET"; fi
# Without a game there is nothing to disturb, nor if it crashed: the update starts it again.
is_running "$WANTED" || exit 0

before="$(received_packets)" || die "Cannot read the network traffic of the game."
sleep "$CHECK_SECONDS"
after="$(received_packets)" || die "Cannot read the network traffic of the game."

rate=$(((after - before) / CHECK_SECONDS))
if [[ $rate -ge $PLAYING_PACKETS_PER_SECOND ]]; then
    info "Someone is playing ($rate packets/s): no update tonight."
    exit 1
fi
info "Nobody is playing ($rate packets/s)."
