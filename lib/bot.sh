# shellcheck shell=bash
# Updates and supervision of the Discord bot, installed by ./install.sh as a systemd user service.

BOT_RELEASE_URL="${BOT_RELEASE_URL:-https://github.com/notfoundy/nserv/releases/latest/download}"
BOT_DIR="$ROOT/bot"
BOT_UNIT="saba-chan.service"
BOT_UNIT_FILE="$UNIT_DIR/$BOT_UNIT"

cmd_bot() {
    case "${1:-}" in
        update) bot_update ;;
        status) systemctl --user --no-pager status "$BOT_UNIT" ;;
        logs) journalctl --user --unit "$BOT_UNIT" --lines 100 --follow ;;
        *) die "Usage: ./nserv bot update|status|logs" ;;
    esac
}

bot_update() {
    require_systemd
    [[ -f "$BOT_DIR/saba-chan" && -f "$BOT_UNIT_FILE" ]] ||
        die "The bot is not installed: run ./install.sh."
    bot_download
    if cmp -s "$BOT_DIR/saba-chan.new" "$BOT_DIR/saba-chan"; then
        rm "$BOT_DIR/saba-chan.new"
        info "Saba-chan is already up to date."
        return
    fi
    write_unit "$BOT_UNIT"
    mv "$BOT_DIR/saba-chan" "$BOT_DIR/saba-chan.old"
    mv "$BOT_DIR/saba-chan.new" "$BOT_DIR/saba-chan"
    if ! bot_restart; then
        err "The new version does not start, going back to the previous one"
        mv "$BOT_DIR/saba-chan.old" "$BOT_DIR/saba-chan"
        bot_restart || die "The previous version does not start either."
        die "Update cancelled, the previous version is running."
    fi
    rm "$BOT_DIR/saba-chan.old"
    info "Saba-chan is updated."
}

bot_download() {
    local arch file expected
    case "$(uname -m)" in
        x86_64) arch=amd64 ;;
        aarch64 | arm64) arch=arm64 ;;
        *) die "No bot binary for $(uname -m)." ;;
    esac
    file="saba-chan-linux-$arch"
    info "Downloading $file"
    curl -fsSL --output "$BOT_DIR/saba-chan.new" "$BOT_RELEASE_URL/$file" || die "Download failed."
    expected="$(curl -fsSL "$BOT_RELEASE_URL/checksums.txt" | awk -v file="$file" '$2 == file { print $1 }')" ||
        die "Checksum download failed."
    if [[ -z "$expected" || "$(sha256sum <"$BOT_DIR/saba-chan.new")" != "$expected "* ]]; then
        rm "$BOT_DIR/saba-chan.new"
        die "Wrong checksum for $file, nothing was installed."
    fi
    chmod 755 "$BOT_DIR/saba-chan.new"
}

# The bot tells systemd when it is connected to Discord, so this fails if it can't.
bot_restart() {
    info "Starting Saba-chan"
    systemctl --user restart "$BOT_UNIT" && return
    journalctl --user --unit "$BOT_UNIT" --lines 5 --no-pager --output cat >&2 || true
    return 1
}
