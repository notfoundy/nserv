#!/usr/bin/env bash
# Runs inside the container, see docs/development.md. Reads the API that start.sh enables.
set -euo pipefail

# Through stdin, to keep the password out of the process list.
answer="$(curl --fail --silent --show-error --max-time 5 --config - \
    "http://127.0.0.1:8212/v1/api/metrics" <<<"user = \"admin:$ADMIN_PASSWORD\"")"

# The image has no jq. Prints a whole number of the answer, or null.
number() {
    if [[ "$answer" =~ \"$1\"[[:space:]]*:[[:space:]]*([0-9]+) ]]; then echo "${BASH_REMATCH[1]}"; else echo null; fi
}

days="$(number days)" fps="$(number serverfps)" extra=""
if [[ "$days" != null && "$fps" != null ]]; then
    extra="{\"title\":\"World\",\"value\":\"Day $days · $fps FPS\"}"
fi
printf '{"players":%s,"max":%s,"extra":[%s]}\n' "$(number currentplayernum)" "$(number maxplayernum)" "$extra"
