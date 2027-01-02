# shellcheck shell=bash
# Where everything is installed, following the Linux filesystem standard. ./install.sh creates these
# folders. The variables are only meant for the tests.
# shellcheck disable=SC2034

# Scripts, definitions of the games and programs: replaced by each ./install.sh.
INSTALL_DIR="${NSERV_INSTALL_DIR:-/usr/local/lib/nserv}"
BIN_DIR="$INSTALL_DIR/bin"
# Settings and passwords.
CONFIG_DIR="${NSERV_CONFIG_DIR:-/etc/nserv}"
# Files of the games, and backups of their saves.
DATA_DIR="${NSERV_DATA_DIR:-/srv/nserv/data}"
BACKUP_DIR="${NSERV_BACKUP_DIR:-/srv/nserv/backups}"
# What nserv, the bot and the web interface write for themselves.
STATE_DIR="${NSERV_STATE_DIR:-/var/lib/nserv}"

game_env_file() { echo "$CONFIG_DIR/games/$1.env"; }
