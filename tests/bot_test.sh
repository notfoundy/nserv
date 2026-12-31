#!/usr/bin/env bash
# Tests "nserv bot" with a local release and a fake systemd. Usage: tests/bot_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# A path with a space and special characters, to check the systemd unit.
APP="$TMP/my & 100% app"
mkdir -p "$APP/bot" "$TMP/bin" "$TMP/release" "$TMP/config"
cp -R "$REPO/nserv" "$REPO/lib" "$APP/"
cp "$REPO/bot/.env.example" "$REPO/bot/saba-chan.service" "$APP/bot/"

export XDG_CONFIG_HOME="$TMP/config" BOT_RELEASE_URL="file://$TMP/release" PATH="$TMP/bin:$PATH"
export BOT_BINARY="$APP/bot/saba-chan" CALLS="$TMP/calls"

# The bot "starts" unless its binary contains "broken".
cat >"$TMP/bin/systemctl" <<'SH'
#!/bin/sh
echo "$*" >>"$CALLS"
case "$*" in *restart*) ! grep -q broken "$BOT_BINARY" ;; esac
SH
printf '#!/bin/sh\necho "journal output"\n' >"$TMP/bin/journalctl"
printf '#!/bin/sh\necho yes\n' >"$TMP/bin/loginctl"
chmod +x "$TMP/bin"/*

release() {
    local arch
    for arch in amd64 arm64; do echo "$1" >"$TMP/release/saba-chan-linux-$arch"; done
    (cd "$TMP/release" && sha256sum saba-chan-linux-* >checksums.txt)
}

nserv() { "$APP/nserv" bot "$@" >"$TMP/out" 2>&1; }

fail() {
    echo "FAIL: $*" >&2
    cat "$TMP/out" >&2
    exit 1
}

expect_binary() { [[ "$(cat "$BOT_BINARY")" == "$1" ]] || fail "$2"; }

release v1
if nserv update; then fail "update without install should fail"; fi

# The first two channel lists are invalid and must be asked again.
nserv install <<<$'my.secret-token_1\nnot-a-number\n1234,\n1234,5678' || fail "install"
expect_binary v1 "install"
grep -qx 'DISCORD_TOKEN=my.secret-token_1' "$APP/bot/.env" || fail "token not saved"
grep -qx 'CHANNEL_ID=1234,5678' "$APP/bot/.env" || fail "channel not saved"
[[ "$(stat -c %a "$APP/bot/.env")" == 600 ]] || fail ".env is readable by others"
! grep -q 'my.secret' "$TMP/out" || fail "token displayed"
grep -qxF "ExecStart=\"${APP//%/%%}/bot/saba-chan\"" "$TMP/config/systemd/user/saba-chan.service" ||
    fail "wrong path in the unit"
grep -q -- '--user --quiet enable saba-chan.service' "$CALLS" || fail "service not enabled"

nserv install </dev/null || fail "second install should not ask anything"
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

echo "nserv bot: all tests passed"
