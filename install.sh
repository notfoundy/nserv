#!/usr/bin/env bash
# Installs what nserv needs: tools, nserv command, nightly update and Discord bot.
# Can be run again safely. See README.md.
set -euo pipefail

ROOT="$(cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
NSERV_LINK="${NSERV_LINK:-/usr/local/bin/nserv}"

# shellcheck source=lib/log.sh
source "$ROOT/lib/log.sh"
# shellcheck source=lib/engine.sh
source "$ROOT/lib/engine.sh"
# shellcheck source=lib/systemd.sh
source "$ROOT/lib/systemd.sh"
# shellcheck source=lib/bot.sh
source "$ROOT/lib/bot.sh"

as_root() {
    if [[ "$(id -u)" -eq 0 ]]; then "$@"; else sudo "$@"; fi
}

has() { command -v "$1" >/dev/null 2>&1; }

confirm() {
    local answer=""
    read -r -p "$1 [y/N] " answer || true
    [[ "$answer" == [yY] ]]
}

install_tools() {
    local packages=() compose=docker-compose new_docker=false
    has curl || packages+=(curl)
    has flock || packages+=(util-linux)
    if ! (detect_engine) 2>/dev/null; then
        if has podman && ! has docker; then
            die "Podman is installed without Compose: install a Compose provider, then run ./install.sh again."
        fi
        # Ubuntu has Compose v2 under another name.
        if has apt-get && apt-cache show docker-compose-v2 >/dev/null 2>&1; then
            compose=docker-compose-v2
        fi
        if ! has docker; then
            new_docker=true
            if has apt-get; then packages+=(docker.io); else packages+=(moby-engine); fi
        fi
        packages+=("$compose")
    fi

    if [[ ${#packages[@]} -gt 0 ]]; then
        has apt-get || has dnf || die "Install these tools, then run ./install.sh again: ${packages[*]}"
        confirm "Install the missing packages (${packages[*]})?" || die "Installation cancelled."
        if has apt-get; then
            as_root apt-get update
            as_root apt-get install --yes "${packages[@]}"
        else
            as_root dnf install --assumeyes "${packages[@]}"
        fi
    fi
    if $new_docker; then
        as_root systemctl enable --now docker
        if [[ "$(id -u)" -ne 0 ]] &&
            confirm "Let $(id -un) use Docker? This is equivalent to giving root access."; then
            as_root usermod --append --groups docker "$(id -un)"
            info "Log out, log in again, then run ./install.sh to finish."
            exit 0
        fi
    fi

    detect_engine
    engine info >/dev/null 2>&1 ||
        die "$ENGINE does not respond. Is it running, and is $(id -un) allowed to use it?"
}

install_command() {
    [[ "$(readlink -f "$NSERV_LINK")" != "$ROOT/nserv" ]] || return 0
    if [[ -e "$NSERV_LINK" || -L "$NSERV_LINK" ]]; then
        err "$NSERV_LINK already exists and was left as is."
        return
    fi
    info "Creating $NSERV_LINK"
    if [[ -w "$(dirname "$NSERV_LINK")" ]]; then
        ln -s "$ROOT/nserv" "$NSERV_LINK"
    else
        as_root ln -s "$ROOT/nserv" "$NSERV_LINK"
    fi
}

install_updates() {
    write_unit nserv-update.service
    write_unit nserv-update.timer
    systemctl --user --quiet enable nserv-update.timer
    # Unlike "start", also applies a new schedule.
    systemctl --user restart nserv-update.timer
    info "The active game will be updated every night at 5:00."
}

install_bot() {
    if [[ ! -f "$BOT_UNIT_FILE" ]] && ! confirm "Install the Discord bot (see bot/README.md)?"; then
        return 0
    fi
    bot_download
    configure_bot
    write_unit "$BOT_UNIT"
    mv "$BOT_DIR/saba-chan.new" "$BOT_DIR/saba-chan"
    systemctl --user --quiet enable "$BOT_UNIT"
    bot_restart || die "The bot does not start. Fix bot/.env if needed, then run ./install.sh again."
    info "Saba-chan is running."
}

# Only asks for what is missing, so the configuration survives a new install.
configure_bot() {
    [[ -f "$BOT_DIR/.env" ]] || install -m 600 "$BOT_DIR/.env.example" "$BOT_DIR/.env"
    ask_setting DISCORD_TOKEN "Bot token (hidden)" '^[A-Za-z0-9._-]+$' --silent
    ask_setting CHANNEL_ID "Channel ID (one per Discord server, separated by commas)" '^[0-9]+(,[0-9]+)*$'
}

ask_setting() {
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

# Without it, systemd stops the services when the user logs out.
enable_linger() {
    local user
    user="$(id -un)"
    [[ "$(loginctl show-user "$user" --property Linger --value 2>/dev/null)" != yes ]] || return 0
    loginctl --no-ask-password enable-linger "$user" 2>/dev/null ||
        as_root loginctl enable-linger "$user" ||
        err "The services will stop when you log out. Run: sudo loginctl enable-linger $user"
}

[[ $# -eq 0 ]] || die "Usage: ./install.sh"
require_systemd
install_tools
install_command
enable_linger
install_updates
install_bot
info "Installation complete."
