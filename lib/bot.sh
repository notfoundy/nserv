# shellcheck shell=bash
# Installation and updates of the Discord bot, as a systemd user service.

BOT_RELEASE_URL="${BOT_RELEASE_URL:-https://github.com/notfoundy/nserv/releases/latest/download}"
BOT_DIR="$ROOT/bot"
BOT_UNIT="saba-chan.service"
BOT_UNIT_FILE="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$BOT_UNIT"

cmd_bot() {
    case "${1:-}" in
        install) bot_install ;;
        update) bot_update ;;
        status) systemctl --user --no-pager status "$BOT_UNIT" ;;
        logs) journalctl --user --unit "$BOT_UNIT" --lines 100 --follow ;;
        *) die "Usage: ./nserv bot install|update|status|logs" ;;
    esac
}

bot_install() {
    bot_require_systemd
    bot_download
    bot_configure
    bot_write_unit
    mv "$BOT_DIR/saba-chan.new" "$BOT_DIR/saba-chan"
    systemctl --user --quiet enable "$BOT_UNIT"
    bot_restart || die "The bot does not start. Fix bot/.env if needed, then run ./nserv bot install again."
    bot_enable_linger
    info "Saba-chan is running."
}

bot_update() {
    bot_require_systemd
    [[ -f "$BOT_DIR/saba-chan" && -f "$BOT_UNIT_FILE" ]] ||
        die "The bot is not installed: run ./nserv bot install."
    bot_download
    if cmp -s "$BOT_DIR/saba-chan.new" "$BOT_DIR/saba-chan"; then
        rm "$BOT_DIR/saba-chan.new"
        info "Saba-chan is already up to date."
        return
    fi
    bot_write_unit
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

bot_require_systemd() {
    systemctl --user show-environment >/dev/null 2>&1 ||
        die "systemd user services are unavailable. Log in directly as this user, not through su or sudo."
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

# Only asks for what is missing, so the configuration survives a new install.
bot_configure() {
    [[ -f "$BOT_DIR/.env" ]] || install -m 600 "$BOT_DIR/.env.example" "$BOT_DIR/.env"
    bot_ask DISCORD_TOKEN "Bot token (hidden)" '^[A-Za-z0-9._-]+$' --silent
    bot_ask CHANNEL_ID "Channel ID (one per Discord server, separated by commas)" '^[0-9]+(,[0-9]+)*$'
}

bot_ask() {
    local name="$1" label="$2" pattern="$3" silent="${4:-}" value=""
    ! grep -qE "^$name=.+" "$BOT_DIR/.env" || return 0
    while true; do
        if [[ -n "$silent" ]]; then
            read -r -s -p "$label: " value || die "Installation cancelled."
            echo
        else
            read -r -p "$label: " value || die "Installation cancelled."
        fi
        [[ ! "$value" =~ $pattern ]] || break
        err "Invalid value."
    done
    if grep -q "^$name=" "$BOT_DIR/.env"; then
        sed -i "s/^$name=.*/$name=$value/" "$BOT_DIR/.env"
    else
        printf '%s=%s\n' "$name" "$value" >>"$BOT_DIR/.env"
    fi
}

bot_write_unit() {
    local unit
    unit="$(<"$BOT_DIR/$BOT_UNIT")"
    mkdir -p "$(dirname "$BOT_UNIT_FILE")"
    # "%" is special in unit files.
    printf '%s\n' "${unit//@BOT_DIR@/"${BOT_DIR//%/%%}"}" >"$BOT_UNIT_FILE"
    systemctl --user daemon-reload
}

# The bot tells systemd when it is connected to Discord, so this fails if it can't.
bot_restart() {
    info "Starting Saba-chan"
    systemctl --user restart "$BOT_UNIT" && return
    journalctl --user --unit "$BOT_UNIT" --lines 5 --no-pager --output cat >&2 || true
    return 1
}

# Without it, systemd stops the bot when the user logs out.
bot_enable_linger() {
    local user
    user="$(id -un)"
    [[ "$(loginctl show-user "$user" --property Linger --value 2>/dev/null)" != yes ]] || return 0
    loginctl --no-ask-password enable-linger "$user" 2>/dev/null ||
        sudo loginctl enable-linger "$user" ||
        err "The bot will stop when you log out. Run: sudo loginctl enable-linger $user"
}
