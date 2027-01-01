# shellcheck shell=bash
# systemd user services.

UNIT_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"

require_systemd() {
    systemctl --user show-environment >/dev/null 2>&1 ||
        die "systemd user services are unavailable. Log in directly as this user, not through su or sudo."
}

# write_unit <name>: installs a unit from systemd/, with the paths of lib/paths.sh in place
# of @INSTALL@, @CONFIG@ and @STATE@.
write_unit() {
    local unit
    unit="$(<"$INSTALL_DIR/systemd/$1")"
    mkdir -p "$UNIT_DIR"
    # "%" is special in unit files.
    unit="${unit//@INSTALL@/"${INSTALL_DIR//%/%%}"}"
    unit="${unit//@CONFIG@/"${CONFIG_DIR//%/%%}"}"
    printf '%s\n' "${unit//@STATE@/"${STATE_DIR//%/%%}"}" >"$UNIT_DIR/$1"
    systemctl --user daemon-reload
}
