# shellcheck shell=bash
# nservd, which follows the games and runs the operations.

cmd_daemon() { service_command nservd daemon "$@"; }
