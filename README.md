# nserv

Multiplayer game servers to play with friends, hosted on a VPS with Docker or Podman. Only one game
runs at a time, and `./nserv` switches between them.

## Quick start

You need Linux with systemd, and Docker or Podman with Compose. `./install.sh` offers to install
Docker and the other missing tools with `apt` or `dnf`.

```sh
git clone <repo-url> nserv && cd nserv
./install.sh
./nserv list
cp games/<game>/.env.example games/<game>/.env
chmod 600 games/<game>/.env
vim games/<game>/.env
./nserv switch <game>
```

Run `./install.sh` as the user who will run `nserv`, without `sudo`: it asks for your password when
needed. It adds `nserv` to your `PATH`, sets up the nightly update and, if you want them, the Discord
bot and the web interface. It can be run again safely: the configuration is kept.

Each game has its own README in `games/<game>/`, with its settings and the ports to open.

## Commands

| Command                            | Effect                                      |
| ---------------------------------- | ------------------------------------------- |
| `./nserv list`                     | List the games (`*` = active)               |
| `./nserv status`                   | Show the active game                        |
| `./nserv status --json`            | State of every game, for scripts            |
| `./nserv switch <game>`            | Back up the active game, start another one  |
| `./nserv stop`                     | Stop and back up the active game            |
| `./nserv update`                   | Back up, update and restart the active game |
| `./nserv logs [game]`              | Follow the logs (`--no-follow`: only show)  |
| `./nserv backup [game]`            | Back up without stopping                    |
| `./nserv restore <game> <archive>` | Go back to a backup of the active save      |
| `./nserv save ...`                 | Manage the saves, see below                 |
| `./nserv bot update`               | Update the Discord bot, see below           |
| `./nserv web update`               | Update the web interface, see below         |

If a game crashes right after a `switch`, the previous one is restarted.

## Saves and backups

- A **save** is a playthrough with a name, such as `main` or `coop`. Each game has one active save,
  the one it loads. The first one is called `main`.
- A **backup** is a dated copy of a save, in `backups/<game>/<save>/`. An inactive save only exists
  as its latest backup.

A save holds all the progress stored on the server, but no configuration: server name, passwords and
settings stay in place when you change saves, and are neither exported nor backed up. Some games keep
the characters on each player's PC instead: see the README of the game.

| Command                                        | Effect                                              |
| ---------------------------------------------- | --------------------------------------------------- |
| `./nserv save list [game]`                     | List the saves and their backups (`*` = active)     |
| `./nserv save use <game> <save>`               | Back up the active save, load another one           |
| `./nserv save new <game> <save>`               | Back up the active save, start a new world          |
| `./nserv save export <game> [save] [backup]`   | Write a save to stdout, by default the active one   |
| `./nserv save import <game> <save> [file]`     | Add a save from a file, without loading it          |
| `./nserv save delete <game> <save>`            | Delete an inactive save and its backups             |

If the game is running, `use` and `new` restart it. If it does not start with the other save, the
previous one is put back.

An export adds no backup and deletes none.

To download and upload saves, run this on your PC, with the path of `nserv` on the VPS:

```sh
ssh <vps> nserv/nserv save export palworld > palworld.tar.gz
ssh <vps> nserv/nserv save import palworld coop < palworld.tar.gz
```

`import` also accepts the saves of another server or of a PC, as a `.zip` or a `.tar.gz` with a single
world: the README of each game says which folder to send. It does not matter if that folder is inside
another one.

The last 7 backups of each save are kept, on the VPS only: download some from time to time. Backups
made before a `restore` (`pre-restore-*`) are never deleted automatically.

Archives made before saves had names also contain the configuration, with its passwords. Share them
through `save export`, which removes it, rather than by copying the files.

For scripts, `save list --json` describes the saves, and `--yes` skips the confirmation of `restore`
and `save delete`. Messages go to stderr, and the exit code is not 0 on failure.

## Nightly update

Every night at 5:00, in the time zone of the VPS, a systemd timer runs `./nserv update`: the active
game is backed up, updated and restarted, even without a new version. If the new version does not
start, it is not rolled back.

If someone is playing, nothing is restarted and the next try is the following night. This is guessed
from the network traffic of the game, measured for 30 seconds. `./nserv update` does not check it.

```sh
systemctl --user list-timers nserv-update.timer    # next update
journalctl --user --unit nserv-update              # past updates
systemctl --user disable --now nserv-update.timer  # stop updating at night
```

`./install.sh` turns it back on.

## Discord bot

Saba-chan lets your friends check and switch games from Discord, and announces when a game is ready
or crashes. It is optional: see [bot/README.md](bot/README.md).

## Web interface

Start games and manage their saves from a browser, over HTTPS or an SSH tunnel. It is optional: see [web/README.md](web/README.md).

## Adding a game

Create `games/<game>/` with:

- `compose.yml`: mount `${GAME_DATA_DIR}` with the `:z` option
- `.env.example`: settings, without secrets
- `backup-paths`: the saves in `data/<game>/`, one path per line. Leave out the configuration, and
  check that the game loads the right world after `./nserv save new` and `./nserv save use`
- `import.sh`: optional, finds the files of the game in a save that `nserv` did not export, and puts
  them in the layout of `backup-paths`
- `README.md`: settings and ports to open

Use the publisher's official image, with the `latest` tag if it contains the game. If there is none,
explain your choice in the game's README and pin the image by digest: the game must then update
itself on startup.
