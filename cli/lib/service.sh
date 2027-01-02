# shellcheck shell=bash
# Programs published with each release, installed by ./install.sh as systemd user services.
# <dir> is its nserv command, "bot" or "web", also used for its settings in $CONFIG_DIR/<dir>.env.
# <name> is its binary in $BIN_DIR, which is also its unit.

RELEASE_URL="${RELEASE_URL:-https://github.com/notfoundy/nserv/releases/latest/download}"

# service_command <dir> <name> update|status|logs
service_command() {
    local dir="$1" name="$2"
    case "${3:-}" in
        update) service_update "$dir" "$name" ;;
        status) systemctl --user --no-pager status "$name.service" ;;
        logs) journalctl --user --unit "$name.service" --lines 100 --follow ;;
        *) die "Usage: nserv $dir update|status|logs" ;;
    esac
}

service_installed() { [[ -f "$BIN_DIR/$2" && -f "$UNIT_DIR/$2.service" ]]; }

service_update() {
    local binary="$BIN_DIR/$2" name="$2"
    require_systemd
    service_installed "$1" "$name" || die "$name is not installed: run ./install.sh."
    service_download "$1" "$name"
    if cmp -s "$binary.new" "$binary"; then
        rm "$binary.new"
        info "$name is already up to date."
        return
    fi
    write_unit "$name.service"
    mv "$binary" "$binary.old"
    mv "$binary.new" "$binary"
    if ! service_restart "$name"; then
        err "The new version does not start, going back to the previous one"
        mv "$binary.old" "$binary"
        service_restart "$name" || die "The previous version does not start either."
        die "Update cancelled, the previous version is running."
    fi
    rm "$binary.old"
    info "$name is updated."
}

# Leaves the verified binary next to the current one, as <name>.new.
service_download() {
    local new="$BIN_DIR/$2.new" arch file expected
    case "$(uname -m)" in
        x86_64) arch=amd64 ;;
        aarch64 | arm64) arch=arm64 ;;
        *) die "No binary for $(uname -m)." ;;
    esac
    file="$2-linux-$arch"
    info "Downloading $file"
    curl -fsSL --output "$new" "$RELEASE_URL/$file" || die "Download failed."
    expected="$(curl -fsSL "$RELEASE_URL/checksums.txt" | awk -v file="$file" '$2 == file { print $1 }')" ||
        die "Checksum download failed."
    if [[ -z "$expected" || "$(sha256sum <"$new")" != "$expected "* ]]; then
        rm "$new"
        die "Wrong checksum for $file, nothing was installed."
    fi
    chmod 755 "$new"
}

# The programs tell systemd when they are ready, so this fails if they can't start.
service_restart() {
    info "Starting $1"
    systemctl --user restart "$1.service" && return
    journalctl --user --unit "$1.service" --lines 5 --no-pager --output cat >&2 || true
    return 1
}
