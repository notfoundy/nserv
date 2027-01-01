# shellcheck shell=bash
# systemd user services.

UNIT_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"

require_systemd() {
    systemctl --user show-environment >/dev/null 2>&1 ||
        die "systemd user services are unavailable. Log in directly as this user, not through su or sudo."
}

# write_unit <name>: installs a unit from systemd/, with the path of the repo in place of @ROOT@.
write_unit() {
    local unit
    unit="$(<"$ROOT/systemd/$1")"
    mkdir -p "$UNIT_DIR"
    # "%" is special in unit files.
    printf '%s\n' "${unit//@ROOT@/"${ROOT//%/%%}"}" >"$UNIT_DIR/$1"
    systemctl --user daemon-reload
}
