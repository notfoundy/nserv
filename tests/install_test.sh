#!/usr/bin/env bash
# Tests install.sh, "nserv bot" and "nserv web" with a local release and a fake systemd. Usage: tests/install_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# A path with a space and special characters, to check the systemd units.
APP="$TMP/my & 100% app"
mkdir -p "$APP/bot" "$APP/web" "$TMP/bin" "$TMP/release" "$TMP/config" "$TMP/link"
cp -R "$REPO/nserv" "$REPO/install.sh" "$REPO/lib" "$REPO/systemd" "$REPO/proxy" "$APP/"
cp "$REPO/bot/.env.example" "$APP/bot/"

export XDG_CONFIG_HOME="$TMP/config" RELEASE_URL="file://$TMP/release" PATH="$TMP/bin:$PATH"
export NSERV_LINK="$TMP/link/nserv" BOT_BINARY="$APP/bot/saba-chan" CALLS="$TMP/calls"

# The bot "starts" unless its binary contains "broken".
cat >"$TMP/bin/systemctl" <<'SH'
#!/bin/sh
echo "$*" >>"$CALLS"
case "$*" in *"restart saba-chan"*) ! grep -q broken "$BOT_BINARY" ;; esac
SH
printf '#!/bin/sh\necho "journal output"\n' >"$TMP/bin/journalctl"
printf '#!/bin/sh\necho yes\n' >"$TMP/bin/loginctl"
# shellcheck disable=SC2016
printf '#!/bin/sh\necho "docker $*" >>"$CALLS"\n' >"$TMP/bin/docker"
chmod +x "$TMP/bin"/*

release() {
    local arch
    for arch in amd64 arm64; do
        echo "$1" >"$TMP/release/saba-chan-linux-$arch"
        echo "$1" >"$TMP/release/nserv-web-linux-$arch"
    done
    (cd "$TMP/release" && sha256sum ./*-linux-* | sed 's, \./, ,' >checksums.txt)
}

nserv() { "$APP/nserv" bot "$@" >"$TMP/out" 2>&1; }

run_install() { "$APP/install.sh" >"$TMP/out" 2>&1; }

fail() {
    echo "FAIL: $*" >&2
    cat "$TMP/out" >&2
    exit 1
}

expect_binary() { [[ "$(cat "$BOT_BINARY")" == "$1" ]] || fail "$2"; }

release v1
if nserv update; then fail "update without install should fail"; fi

run_install <<<n || fail "install without the bot"
[[ ! -e "$BOT_BINARY" ]] || fail "bot installed without consent"
[[ "$(readlink "$NSERV_LINK")" == "$APP/nserv" ]] || fail "nserv not linked"
grep -qxF "ExecStart=\"${APP//%/%%}/nserv\" update" "$TMP/config/systemd/user/nserv-update.service" ||
    fail "wrong path in the update unit"
grep -q -- '--user --quiet enable nserv-update.timer' "$CALLS" || fail "timer not enabled"

# The first two channel lists are invalid and must be asked again.
run_install <<<$'y\nmy.secret-token_1\nnot-a-number\n1234,\n1234,5678' || fail "install"
expect_binary v1 "install"
grep -qx 'DISCORD_TOKEN=my.secret-token_1' "$APP/bot/.env" || fail "token not saved"
grep -qx 'CHANNEL_ID=1234,5678' "$APP/bot/.env" || fail "channel not saved"
[[ "$(stat -c %a "$APP/bot/.env")" == 600 ]] || fail ".env is readable by others"
! grep -q 'my.secret' "$TMP/out" || fail "token displayed"
grep -qxF "ExecStart=\"${APP//%/%%}/bot/saba-chan\"" "$TMP/config/systemd/user/saba-chan.service" ||
    fail "wrong path in the unit"
grep -q -- '--user --quiet enable saba-chan.service' "$CALLS" || fail "service not enabled"

run_install </dev/null || fail "second install should not ask anything"
nserv update || fail "update without a new version"
grep -q "already up to date" "$TMP/out" || fail "should be up to date"

release v2
nserv update || fail "update"
expect_binary v2 "update"

release broken
if nserv update; then fail "a broken version should fail"; fi
expect_binary v2 "rollback"
grep -q "the previous version is running" "$TMP/out" || fail "rollback message"

release v3
echo tampered >>"$TMP/release/saba-chan-linux-amd64"
echo tampered >>"$TMP/release/saba-chan-linux-arm64"
if nserv update; then fail "a wrong checksum should fail"; fi
expect_binary v2 "wrong checksum"

rm "$TMP/release/checksums.txt"
if nserv update; then fail "a missing checksum should fail"; fi
expect_binary v2 "missing checksum"

# The web interface, first without a domain name. The bot is already installed.
release v4
[[ ! -e "$APP/web/nserv-web" ]] || fail "web interface installed without consent"
run_install <<<$'y\n\n' || fail "web install"
[[ "$(cat "$APP/web/nserv-web")" == v4 ]] || fail "web binary"
grep -qE '^WEB_PASSWORD=[A-Za-z0-9_-]{24}$' "$APP/web/.env" || fail "no generated password"
[[ "$(stat -c %a "$APP/web/.env")" == 600 ]] || fail "web/.env is readable by others"
grep -q 'ssh -L 8090' "$TMP/out" || fail "how to connect is missing"
[[ ! -e "$APP/proxy/.env" ]] || fail "proxy configured without a domain name"
if grep -q 'nserv-proxy' "$CALLS"; then fail "Traefik started without a domain name"; fi

# Then with one. The password must survive.
cp "$APP/web/.env" "$TMP/web.env"
run_install <<<$'not a domain\nnserv.example.com\nbad mail\nme@example.com' || fail "proxy install"
cmp -s "$APP/web/.env" "$TMP/web.env" || fail "the password changed"
[[ "$(cat "$APP/proxy/.env")" == $'DOMAIN=nserv.example.com\nACME_EMAIL=me@example.com' ]] || fail "proxy/.env"
grep -q 'nserv-proxy .* up --detach$' "$CALLS" || fail "Traefik not started"
grep -q 'https://nserv.example.com' "$TMP/out" || fail "address not shown"
run_install </dev/null || fail "another install should not ask anything"

release v5
"$APP/nserv" web update >"$TMP/out" 2>&1 || fail "web update"
[[ "$(cat "$APP/web/nserv-web")" == v5 ]] || fail "web update"
grep -q 'nserv-proxy .* pull' "$CALLS" || fail "Traefik not updated"

echo "install.sh, nserv bot and nserv web: all tests passed"
