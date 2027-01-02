#!/usr/bin/env bash
# Runs inside the container, see docs/development.md. Reads the API of the server, with the admin password of
# the settings: if it was changed in-game, the players are unknown.
set -euo pipefail

TOKEN_FILE="${TOKEN_FILE:-/tmp/nserv-stats-token}"
REFUSED_FILE="$TOKEN_FILE.refused"
umask 077

# ask [token]: sends the request of stdin. Passwords and tokens stay out of the process list.
ask() {
    curl --insecure --silent --show-error --max-time 5 --data-binary @- \
        --header "Content-Type: application/json" \
        --header @<(if [[ -n "${1:-}" ]]; then echo "Authorization: Bearer $1"; fi) \
        "https://127.0.0.1:${SERVERGAMEPORT:-7777}/api/v1"
}

log_in() {
    local answer
    # Not every time: each refusal is a failed login for the server.
    if [[ -n "$(find "$REFUSED_FILE" -mmin -10 2>/dev/null)" ]]; then return 1; fi
    answer="$(jq --null-input '{function: "PasswordLogin", data:
        {MinimumPrivilegeLevel: "Administrator", Password: env.SERVERADMINPASSWORD}}' | ask)" || return 1
    if jq --exit-status '.errorCode == "wrong_password"' <<<"$answer" >/dev/null; then touch "$REFUSED_FILE"; fi
    jq --exit-status --raw-output '.data.authenticationToken // empty' <<<"$answer" >"$TOKEN_FILE"
}

read_state() {
    [[ -s "$TOKEN_FILE" ]] || return 1
    ask "$(<"$TOKEN_FILE")" <<<'{"function":"QueryServerState","data":{}}' |
        jq --exit-status --compact-output '.data.serverGameState // empty | {
            players: .numConnectedPlayers,
            max: .playerLimit,
            extra: [{title: "Factory", value: "Tier \(.techTier) · \(.averageTickRate | round) ticks/s"}]
        }'
}

# The token is kept, but the server may have forgotten it.
if read_state || { log_in && read_state; }; then exit 0; fi
[[ "${MAXPLAYERS:-}" =~ ^[1-9][0-9]*$ ]] || MAXPLAYERS=null
printf '{"players":null,"max":%s}\n' "$MAXPLAYERS"
