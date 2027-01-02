#!/usr/bin/env bash
# Installs or updates nserv from this repo, with the tools it needs, the nightly update, the Discord bot
# and the web interface. Can be run again safely. See README.md.
set -euo pipefail

ROOT="$(cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
NSERV_LINK="${NSERV_LINK:-/usr/local/bin/nserv}"

# shellcheck source=cli/lib/paths.sh
source "$ROOT/cli/lib/paths.sh"
# shellcheck source=cli/lib/log.sh
source "$ROOT/cli/lib/log.sh"
# shellcheck source=cli/lib/engine.sh
source "$ROOT/cli/lib/engine.sh"
# shellcheck source=cli/lib/games.sh
source "$ROOT/cli/lib/games.sh"
# shellcheck source=cli/lib/systemd.sh
source "$ROOT/cli/lib/systemd.sh"
# shellcheck source=cli/lib/service.sh
source "$ROOT/cli/lib/service.sh"
# shellcheck source=cli/lib/web.sh
source "$ROOT/cli/lib/web.sh"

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

# The programs come from the release of this version of the repo: they are made to work with its files.
find_release() {
    local tag
    [[ -z "${RELEASE_URL:-}" ]] || return 0
    if ! tag="$(git -C "$ROOT" describe --tags --exact-match 2>/dev/null)"; then
        err "This is not a published version of nserv."
        # Without the trial versions, such as v1.0.0-rc1.
        tag="$(git -C "$ROOT" tag --list 'v*' --sort=-version:refname 2>/dev/null |
            awk '!/-/ && !found { print; found = 1 }')" || true
        [[ -n "$tag" ]] || die "No version found. Run: git fetch --tags"
        hint "Use the latest one:" "git checkout $tag && ./install.sh"
        exit 1
    fi
    RELEASE_URL="https://github.com/notfoundy/nserv/releases/download/$tag"
}

# create_dir <path> <mode>: everything belongs to the user who runs nserv, so that only ./install.sh
# needs sudo.
create_dir() {
    if [[ ! -d "$1" ]]; then
        mkdir -p "$1" 2>/dev/null ||
            as_root install -d -o "$(id -u)" -g "$(id -g)" "$1" || die "Cannot create $1."
    fi
    [[ -O "$1" ]] || die "$1 belongs to another user. Run ./install.sh as that user, or change its owner."
    chmod "$2" "$1"
}

create_dirs() {
    create_dir "$INSTALL_DIR" 755
    create_dir "$BIN_DIR" 755
    create_dir "$CONFIG_DIR" 700
    create_dir "$CONFIG_DIR/games" 700
    create_dir "$DATA_DIR" 700
    create_dir "$BACKUP_DIR" 700
    create_dir "$STATE_DIR" 700
}

check_games() {
    local file
    for file in "$ROOT"/games/*/compose.yml; do
        check_game_info "$(dirname "$file")"
    done
}

# Each item is replaced as a whole, never written in place: a container may be running its start.sh.
deploy() {
    local item new="$INSTALL_DIR/.new" old="$INSTALL_DIR/.old"
    info "Installing nserv in $INSTALL_DIR"
    rm -rf "$new" "$old"
    mkdir "$new" "$old"
    cp -R "$ROOT"/cli/{nserv,lib} "$ROOT"/{games,proxy,systemd} "$new/"
    # Passwords only belong in $CONFIG_DIR.
    find "$new" -name .env -delete
    for item in nserv lib games proxy systemd; do
        [[ ! -e "$INSTALL_DIR/$item" ]] || mv "$INSTALL_DIR/$item" "$old/"
        mv "$new/$item" "$INSTALL_DIR/$item"
    done
    rm -rf "$new" "$old"
}

install_command() {
    local target current
    target="$(readlink -f "$INSTALL_DIR/nserv")"
    current="$(readlink -f "$NSERV_LINK" || true)"
    [[ "$current" != "$target" ]] || return 0
    if [[ -e "$NSERV_LINK" || -L "$NSERV_LINK" ]]; then
        err "$NSERV_LINK already exists and was left as is."
        return
    fi
    info "Creating $NSERV_LINK"
    if [[ -w "$(dirname "$NSERV_LINK")" ]]; then
        ln -s "$INSTALL_DIR/nserv" "$NSERV_LINK"
    else
        as_root ln -s "$INSTALL_DIR/nserv" "$NSERV_LINK"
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

# Downloaded before anything is replaced, as the other programs need it.
install_daemon() {
    write_unit nservd.service
    mv "$BIN_DIR/nservd.new" "$BIN_DIR/nservd"
    systemctl --user --quiet enable nservd.service
    service_restart nservd || die "nservd does not start, so the bot and the web interface cannot work."
}

# install_service <dir> <name> <question>: fails if the user does not want it. The function
# configure_<dir> asks for the settings.
install_service() {
    local binary="$BIN_DIR/$2"
    [[ -f "$UNIT_DIR/$2.service" ]] || confirm "$3" || return 1
    service_download "$2"
    "configure_$1"
    write_unit "$2.service"
    mv "$binary.new" "$binary"
    systemctl --user --quiet enable "$2.service"
    service_restart "$2" || die "$2 does not start. Fix $CONFIG_DIR/$1.env if needed, then run ./install.sh again."
}

install_bot() {
    install_service bot saba-chan "Install the Discord bot (see docs/discord-bot.md)?" || return 0
    info "Saba-chan is running."
}

# Only asks for what is missing, so the configuration survives a new install.
configure_bot() {
    [[ -f "$CONFIG_DIR/bot.env" ]] || install -m 600 "$ROOT/src/cmd/saba-chan/.env.example" "$CONFIG_DIR/bot.env"
    ask_setting bot DISCORD_TOKEN "Bot token (hidden)" '^[A-Za-z0-9._-]+$' --silent
    ask_setting bot CHANNEL_ID "Channel ID (one per Discord server, separated by commas)" '^[0-9]+(,[0-9]+)*$'
}

install_web() {
    install_service web nserv-web "Install the web interface (see docs/web.md)?" || return 0
    if [[ -f "$CONFIG_DIR/proxy.env" ]] || configure_proxy; then
        ask_setting proxy ACME_EMAIL "E-mail for Let's Encrypt, in case of a problem with the certificate" \
            '^[A-Za-z0-9._+-]+@[A-Za-z0-9.-]+$'
        open_firewall
        start_proxy
        info "Web interface: https://$(sed -n 's/^DOMAIN=//p' "$CONFIG_DIR/proxy.env")"
    else
        info "Web interface: run \"ssh -L 8090:localhost:8090 $(id -un)@<VPS IP>\" on your computer, then open http://localhost:8090"
    fi
    info "The password is in $CONFIG_DIR/web.env."
}

# Traefik uses the host network, so unlike the ports of the games, which Docker publishes itself,
# ufw blocks it. Let's Encrypt needs these ports too, so this comes before Traefik starts.
open_firewall() {
    local status
    has ufw || return 0
    # ufw translates its output.
    status="$(as_root env LC_ALL=C ufw status)" || err "The state of ufw is unknown."
    [[ "$status" == "Status: active"* ]] || return 0
    info "Opening the ports 80 and 443 in ufw"
    as_root ufw allow 80,443/tcp || err "ufw failed. Run: sudo ufw allow 80,443/tcp"
}

configure_web() {
    [[ ! -f "$CONFIG_DIR/web.env" ]] || return 0
    local password
    password="$(head -c 18 /dev/urandom | base64 | tr '+/' '-_')"
    (umask 077 && echo "WEB_PASSWORD=$password" >"$CONFIG_DIR/web.env")
}

# Fails if there is no domain name.
configure_proxy() {
    local domain="" port
    while true; do
        read -r -p "Domain name for HTTPS access (empty: only through SSH): " domain || true
        [[ -n "$domain" ]] || return 1
        [[ ! "$domain" =~ ^([a-z0-9-]+\.)+[a-z]{2,}$ ]] || break
        err "Invalid domain name."
    done
    for port in 80 443; do
        ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null ||
            die "The port $port is already used, probably by another web server. Stop it, then run ./install.sh again."
    done
    (umask 077 && echo "DOMAIN=$domain" >"$CONFIG_DIR/proxy.env.new")
    mv "$CONFIG_DIR/proxy.env.new" "$CONFIG_DIR/proxy.env"
}

# ask_setting <bot|web|proxy> <name> <label> <pattern> [--silent]
ask_setting() {
    local file="$CONFIG_DIR/$1.env" name="$2" label="$3" pattern="$4" silent="${5:-}" value=""
    ! grep -qE "^$name=.+" "$file" || return 0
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
    if grep -q "^$name=" "$file"; then
        sed -i "s/^$name=.*/$name=$value/" "$file"
    else
        printf '%s=%s\n' "$name" "$value" >>"$file"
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
check_games
find_release
install_tools
create_dirs
lock
service_download nservd
deploy
install_command
exec 9>&-
enable_linger
install_updates
install_daemon
install_bot
install_web
info "Installation complete."
