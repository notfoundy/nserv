#!/usr/bin/env bash
# Tests install.sh with a local release and a fake systemd. Usage: tests/install_test.sh
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

CLONE="$TMP/clone"
# Paths with a space and special characters, to check the systemd units.
APP="$TMP/my & 100% app"
ETC="$TMP/my & 100% etc"
export NSERV_INSTALL_DIR="$APP" NSERV_CONFIG_DIR="$ETC" NSERV_DATA_DIR="$TMP/srv/data"
export NSERV_BACKUP_DIR="$TMP/srv/backups" NSERV_STATE_DIR="$TMP/var"
mkdir -p "$CLONE/src/cmd/saba-chan" "$TMP/bin" "$TMP/release" "$TMP/config" "$TMP/link"
cp -R "$REPO/cli" "$REPO/install.sh" "$REPO/systemd" "$REPO/proxy" "$REPO/games" "$CLONE/"
cp "$REPO/src/cmd/saba-chan/.env.example" "$CLONE/src/cmd/saba-chan/"

export XDG_CONFIG_HOME="$TMP/config" RELEASE_URL="file://$TMP/release" PATH="$TMP/bin:$PATH"
export NSERV_LINK="$TMP/link/nserv" BOT_BINARY="$APP/bin/saba-chan" CALLS="$TMP/calls"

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
        echo "$1" >"$TMP/release/nservd-linux-$arch"
    done
    (cd "$TMP/release" && sha256sum ./*-linux-* | sed 's, \./, ,' >checksums.txt)
}

run_install() { "$CLONE/install.sh" >"$TMP/out" 2>&1; }

fail() {
    echo "FAIL: $*" >&2
    cat "$TMP/out" >&2
    exit 1
}

expect_binary() { [[ "$(cat "$BOT_BINARY")" == "$1" ]] || fail "$2"; }

release v1
run_install <<<n || fail "install without the bot"
[[ ! -e "$BOT_BINARY" ]] || fail "bot installed without consent"
[[ "$(cat "$APP/bin/nservd")" == v1 ]] || fail "nservd not installed"
grep -q -- '--user restart nservd.service' "$CALLS" || fail "nservd not started"
grep -qF "\"NSERV_INSTALL_DIR=${APP//%/%%}\"" "$TMP/config/systemd/user/nservd.service" || fail "wrong path in nservd.service"
[[ "$(readlink "$NSERV_LINK")" == "$APP/nserv" ]] || fail "nserv not linked"
grep -qxF "ExecStart=\"${APP//%/%%}/nserv\" update" "$TMP/config/systemd/user/nserv-update.service" ||
    fail "wrong path in the update unit"
grep -q -- '--user --quiet enable nserv-update.timer' "$CALLS" || fail "timer not enabled"

# The first two channel lists are invalid and must be asked again.
run_install <<<$'y\nmy.secret-token_1\nnot-a-number\n1234,\n1234,5678' || fail "install"
expect_binary v1 "install"
grep -qx 'DISCORD_TOKEN=my.secret-token_1' "$ETC/bot.env" || fail "token not saved"
grep -qx 'CHANNEL_ID=1234,5678' "$ETC/bot.env" || fail "channel not saved"
[[ "$(stat -c %a "$ETC/bot.env")" == 600 ]] || fail "bot.env is readable by others"
! grep -q 'my.secret' "$TMP/out" || fail "token displayed"
grep -qxF "ExecStart=\"${APP//%/%%}/bin/saba-chan\"" "$TMP/config/systemd/user/saba-chan.service" ||
    fail "wrong path in the unit"
grep -q -- '--user --quiet enable saba-chan.service' "$CALLS" || fail "service not enabled"

run_install </dev/null || fail "second install should not ask anything"

release v2
run_install </dev/null || fail "update"
expect_binary v2 "update"

release broken
if run_install </dev/null; then fail "a broken version should fail"; fi
grep -q "saba-chan does not start" "$TMP/out" || fail "the failure is not reported"

# A download that fails, or is not the expected one, must change nothing.
release v3
echo tampered >>"$TMP/release/nservd-linux-amd64"
echo tampered >>"$TMP/release/nservd-linux-arm64"
touch "$APP/games/untouched"
if run_install </dev/null; then fail "a wrong checksum should fail"; fi
rm "$TMP/release/checksums.txt"
if run_install </dev/null; then fail "a missing checksum should fail"; fi
[[ "$(cat "$APP/bin/nservd")" == broken && -e "$APP/games/untouched" ]] || fail "changed despite a wrong download"

# The programs come from the version of the repo.
git -C "$CLONE" init --quiet
git -C "$CLONE" -c user.name=test -c user.email=test@example.com commit --quiet --allow-empty --message test
unset RELEASE_URL
if run_install </dev/null; then fail "installed without a version"; fi
grep -q "git fetch --tags" "$TMP/out" || fail "the missing versions are not reported"
git -C "$CLONE" tag v0.9.0
git -C "$CLONE" tag v0.10.0
git -C "$CLONE" tag v0.11.0-rc1
git -C "$CLONE" -c user.name=test -c user.email=test@example.com commit --quiet --allow-empty --message test
if run_install </dev/null; then fail "installed between two versions"; fi
grep -qxF '  $ git checkout v0.10.0 && ./install.sh' "$TMP/out" || fail "the version to install is not given"
git -C "$CLONE" tag v0.12.0
# shellcheck disable=SC2016
printf '#!/bin/sh\necho "$*" >>"$CALLS"; exit 1\n' >"$TMP/bin/curl"
chmod +x "$TMP/bin/curl"
if run_install </dev/null; then fail "the download should fail"; fi
grep -q 'releases/download/v0.12.0/nservd-linux-' "$CALLS" || fail "not the release of the repo"
rm "$TMP/bin/curl"
export RELEASE_URL="file://$TMP/release"

# The web interface, first without a domain name. The bot is already installed.
release v4
[[ ! -e "$APP/bin/nserv-web" ]] || fail "web interface installed without consent"
run_install <<<$'y\n\n' || fail "web install"
[[ "$(cat "$APP/bin/nserv-web")" == v4 ]] || fail "web binary"
grep -qE '^WEB_PASSWORD=[A-Za-z0-9_-]{24}$' "$ETC/web.env" || fail "no generated password"
[[ "$(stat -c %a "$ETC/web.env")" == 600 ]] || fail "web.env is readable by others"
grep -q 'ssh -L 8090' "$TMP/out" || fail "how to connect is missing"
[[ ! -e "$ETC/proxy.env" ]] || fail "proxy configured without a domain name"
if grep -q 'nserv-proxy' "$CALLS"; then fail "Traefik started without a domain name"; fi

# Then with one. The password must survive.
cp "$ETC/web.env" "$TMP/web.env"
run_install <<<$'not a domain\nnserv.example.com\nbad mail\nme@example.com' || fail "proxy install"
cmp -s "$ETC/web.env" "$TMP/web.env" || fail "the password changed"
[[ "$(cat "$ETC/proxy.env")" == $'DOMAIN=nserv.example.com\nACME_EMAIL=me@example.com' ]] || fail "proxy.env"
grep -q 'nserv-proxy .* up --detach --force-recreate$' "$CALLS" || fail "Traefik not started"
grep -q 'https://nserv.example.com' "$TMP/out" || fail "address not shown"
run_install </dev/null || fail "another install should not ask anything"

release v5
run_install </dev/null || fail "web update"
[[ "$(cat "$APP/bin/nserv-web")" == v5 ]] || fail "web update"
grep -q 'nserv-proxy .* pull' "$CALLS" || fail "Traefik not updated"
if "$APP/nserv" web update >"$TMP/out" 2>&1; then fail "nserv web update is gone"; fi
grep -q 'install.sh' "$TMP/out" || fail "how to update is missing"

# An update of the repo only applies after ./install.sh, which also removes what is gone.
echo "# new" >>"$CLONE/systemd/saba-chan.service"
mkdir "$APP/games/gone"
grep -qx "# new" "$TMP/config/systemd/user/saba-chan.service" && fail "the repo is used directly"
run_install </dev/null || fail "redeployment"
grep -qx "# new" "$TMP/config/systemd/user/saba-chan.service" || fail "the unit was not updated"
[[ ! -e "$APP/games/gone" && ! -e "$APP/.new" && ! -e "$APP/.old" ]] || fail "leftovers of the previous version"
for file in game.toml icon.jpg cover.jpg; do
    mv "$CLONE/games/palworld/$file" "$TMP/"
    touch "$APP/games/untouched"
    if run_install </dev/null; then fail "installed a game without $file"; fi
    grep -q "games/palworld/$file" "$TMP/out" || fail "the missing $file is not reported"
    [[ -e "$APP/games/untouched" ]] || fail "the installation was changed despite the missing $file"
    mv "$TMP/$file" "$CLONE/games/palworld/"
done
exec 5>"$TMP/var/lock"
flock 5
if run_install </dev/null; then fail "installed during another command"; fi
exec 5>&-

echo "install.sh: all tests passed"
