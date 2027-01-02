# shellcheck shell=bash
# nservd, which follows the games for the Discord bot and the web interface.

cmd_daemon() { service_command nservd daemon "$@"; }

# The state of all the games, in JSON.
daemon_status() {
    curl --fail --silent --show-error --unix-socket "$STATE_DIR/nservd.sock" http://nservd/v1/status && return
    err "nservd does not give the state of the games."
    hint "Find out why:" "nserv daemon status"
    exit 1
}
