# shellcheck shell=bash
# Programs published with each release, installed by ./install.sh as systemd user services.
# <name> is the binary in $BIN_DIR, which is also the unit.

# service_command <name> <nserv command> status|logs
service_command() {
    case "${3:-}" in
        status) systemctl --user --no-pager status "$1.service" ;;
        logs) journalctl --user --unit "$1.service" --lines 100 --follow ;;
        update) die "All the programs are updated together, by ./install.sh. See README.md." ;;
        *) die "Usage: nserv $2 status|logs" ;;
    esac
}

# Leaves the verified binary next to the current one, as <name>.new. Needs RELEASE_URL.
service_download() {
    local new="$BIN_DIR/$1.new" arch file expected
    case "$(uname -m)" in
        x86_64) arch=amd64 ;;
        aarch64 | arm64) arch=arm64 ;;
        *) die "No binary for $(uname -m)." ;;
    esac
    file="$1-linux-$arch"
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
