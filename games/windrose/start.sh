#!/usr/bin/env bash
# Runs inside the container. The image takes no environment variables: this copies the settings from
# the .env file into ServerDescription.json, then starts the game.
set -euo pipefail

APP="${APP:-/home/ue_user/app}"
SERVER="$APP/R5/Binaries/Linux/WindroseServer-Linux-Shipping"
CONFIG="$APP/R5/Saved/ServerDescription.json"
FIRST_START_SECONDS="${FIRST_START_SECONDS:-300}"

die() { echo "start.sh: $*" >&2; exit 1; }

as_game_user() { exec setpriv --reuid=ue_user --regid=ue_user --clear-groups "$@"; }

has_world() { grep -qE '"WorldIslandId"[[:space:]]*:[[:space:]]*"[^"]+"' "$CONFIG"; }

# Prints the ID of the world to load among the ones in the save, or nothing if there is none. After
# "nserv save use", the ID in the configuration is the one of another save.
saved_world() {
    local file id newest="" world=""
    for file in "$APP"/R5/Saved/SaveProfiles/Default/RocksDB*/*/Worlds/*/WorldDescription.json; do
        [[ -f "$file" ]] || continue
        id="$(basename "$(dirname "$file")")"
        [[ "$id" =~ ^[0-9A-Za-z]+$ ]] || continue
        if grep -qE "\"WorldIslandId\"[[:space:]]*:[[:space:]]*\"$id\"" "$CONFIG"; then
            world="$id"
            break
        fi
        if [[ -z "$newest" || "$(dirname "$file")" -nt "$newest" ]]; then
            newest="$(dirname "$file")"
            world="$id"
        fi
    done
    echo "$world"
}

# Without this, the server would create a new world instead of loading the one in the save.
select_world() {
    WORLD="$1" perl -0777 -i -pe '
        s/("WorldIslandId"\s*:\s*)"[^"]*"/$1"$ENV{WORLD}"/
            or die "start.sh: WorldIslandId not found in ServerDescription.json\n";
    ' "$CONFIG"
}

# The server creates the IDs of the server and the world itself, so let it write the file once.
generate_config() {
    local pid second
    echo "start.sh: first start, generating ServerDescription.json"
    (as_game_user "$SERVER" R5) &
    pid=$!
    trap 'kill -TERM "$pid" 2>/dev/null; wait "$pid"; exit 143' TERM INT
    for ((second = 0; second < FIRST_START_SECONDS; second++)); do
        if has_world || ! kill -0 "$pid" 2>/dev/null; then break; fi
        sleep 1
    done
    # Let the server finish writing the new world.
    if has_world; then sleep 10; fi
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" || true
    trap - TERM INT
    has_world || die "the server did not generate ServerDescription.json"
}

# perl is the only suitable tool in the image. The other fields must stay untouched.
apply_settings() {
    perl -0777 -i -pe '
        BEGIN {
            sub text { my $v = shift; $v =~ s/(["\\])/\\$1/g; "\"$v\"" }
            %new = (
                ServerName                 => text($ENV{SERVER_NAME}),
                Password                   => text($ENV{SERVER_PASSWORD}),
                IsPasswordProtected        => "true",
                MaxPlayerCount             => $ENV{MAX_PLAYERS},
                UseDirectConnection        => "true",
                DirectConnectionServerPort => 7777,
            );
        }
        for my $key (sort keys %new) {
            s/("$key"\s*:\s*)(?:"(?:[^"\\]|\\.)*"|[^\s,}]+)/$1$new{$key}/
                or die "start.sh: $key not found in ServerDescription.json\n";
        }
    ' "$CONFIG"
}

# With other characters the game may save the file as UTF-16, which apply_settings cannot read.
LC_ALL=C
[[ "$SERVER_NAME$SERVER_PASSWORD" != *[!\ -~]* ]] ||
    die "SERVER_NAME and SERVER_PASSWORD must not contain accents or special characters"
[[ "$MAX_PLAYERS" =~ ^[1-9][0-9]*$ ]] || die "MAX_PLAYERS must be a number"

cd "$APP"
export HOME=/home/ue_user
chmod a+x "$SERVER"
touch "$CONFIG"
ln -sfn "$CONFIG" "$APP/R5/ServerDescription.json"
chown -R ue_user:ue_user "$APP/R5/Saved"

# Before generate_config, which creates another world.
world="$(saved_world)"
has_world || generate_config
if [[ -n "$world" ]]; then select_world "$world"; fi
apply_settings
chown ue_user:ue_user "$CONFIG"

# Without WindroseServer.sh in between, the game receives the stop signal itself.
as_game_user "$SERVER" R5 -log
