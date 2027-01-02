# nserv

Multiplayer game servers to play with friends, hosted on a VPS with Docker or Podman. Only one game
runs at a time, and `nserv` switches between them.

## Quick start

You need Linux with systemd, and Docker or Podman with Compose. `./install.sh` offers to install
Docker and the other missing tools with `apt` or `dnf`.

```sh
git clone <repo-url> nserv && cd nserv
./install.sh
nserv list
install -m 600 games/<game>/.env.example /etc/nserv/games/<game>.env
vim /etc/nserv/games/<game>.env
nserv switch <game>
```

Run `./install.sh` as the user who will run `nserv`, without `sudo`: it asks for your password when
needed. It installs the `nserv` command, sets up the nightly update and, if you want them, the Discord
bot and the web interface. It can be run again safely: the configuration is kept.

To update everything, run `git pull && ./install.sh`. This does not restart the active game.

Each game has its own README in `games/<game>/`, with its settings and the ports to open.

## Where the files are

The repo only holds the sources: a change there has no effect until `./install.sh`. All these folders
belong to the user who ran it.

| Path                    | Content                                                                       |
| ----------------------- | ----------------------------------------------------------------------------- |
| `/usr/local/bin/nserv`  | The command, a link to the next folder                                        |
| `/usr/local/lib/nserv/` | Scripts, games and programs, replaced by `./install.sh`                       |
| `/etc/nserv/`           | Settings and passwords: `games/<game>.env`, `bot.env`, `web.env`, `proxy.env` |
| `/srv/nserv/data/`      | Files of the games                                                            |
| `/srv/nserv/backups/`   | Backups                                                                       |
| `/var/lib/nserv/`       | Active game, lock, output of the last operations, uploads in progress         |

## Commands

| Command                          | Effect                                      |
| -------------------------------- | ------------------------------------------- |
| `nserv list`                     | List the games (`*` = active)               |
| `nserv status`                   | Show the active game                        |
| `nserv status --json`            | State of every game, for scripts            |
| `nserv switch <game>`            | Back up the active game, start another one  |
| `nserv stop`                     | Stop and back up the active game            |
| `nserv update`                   | Back up, update and restart the active game |
| `nserv logs [game]`              | Follow the logs (`--no-follow`: only show)  |
| `nserv backup [game]`            | Back up without stopping                    |
| `nserv restore <game> <archive>` | Go back to a backup of the active save      |
| `nserv save ...`                 | Manage the saves, see below                 |
| `nserv bot update`               | Update the Discord bot, see below           |
| `nserv web update`               | Update the web interface, see below         |

If a game crashes right after a `switch`, the previous one is restarted. The same happens if the
`switch` is interrupted, by Ctrl-C or a lost SSH connection: wait for the previous game to be back.

After a reboot or a `kill -9` in the middle of a `switch`, the next `update`, `backup`, `restore`,
`save use` or `save new` repairs it first: the new game is kept if it runs, otherwise the previous one
is restarted. You can also choose with `nserv switch <game>` or `nserv stop`.

The active game is the last one `nserv` started, until `nserv stop`. It stays active if it crashes:
`switch` to the same game, or `update`, starts it again. `nserv status` also shows a command that was
interrupted, and the games started without `nserv`.

## Saves and backups

- A **save** is a playthrough with a label, such as `default` or `Coop with Ana`, which can be changed at
  any time. Each game has one active save, the one it loads. The first one is called `default`.
- A **backup** is a dated copy of a save, in
  `/srv/nserv/backups/<game>/<id>/`. An inactive save only exists
  as its latest backup.
- The **ID** of a save never changes, and names its folder: 8 characters such as `3f9a1c07`, or `default`
  for the first save. Its label is in the `.label` file of this folder.

A save holds all the progress stored on the server, but no configuration: server name, passwords and
settings stay in place when you change saves, and are neither exported nor backed up. Some games keep
the characters on each player's PC instead: see the README of the game.

| Command                                    | Effect                                            |
| ------------------------------------------ | ------------------------------------------------- |
| `nserv save list [game]`                   | List the saves and their backups (`*` = active)   |
| `nserv save use <game> <save>`             | Back up the active save, load another one         |
| `nserv save new <game> <save>`             | Back up the active save, start a new world        |
| `nserv save export <game> [save] [backup]` | Write a save to stdout, by default the active one |
| `nserv save import <game> <save> [file]`   | Add a save from a file, without loading it        |
| `nserv save rename <game> <save> <label>`  | Change the label of a save, even while it is used |
| `nserv save delete <game> <save>`          | Delete an inactive save and its backups           |

`<save>` is the label, or the ID of an existing save. A label has 1 to 50 characters, does not start with
`-`, and is unique for the game. Quote it if it has spaces.

If the game is running, `use`, `new` and `nserv restore` restart it. If it does not start with the
other save or backup, the previous state is put back.

If a change of save or a `restore` is interrupted, by a reboot for example, the game stays stopped and
the next command that needs its save finishes the loading first. Run the same `save use` again, or
`nserv switch <game>`, to start the game. It never starts on, nor backs up, a half-loaded save.

An export adds no backup and deletes none.

To download and upload saves, run this on your PC:

```sh
ssh <vps> nserv save export palworld > palworld.tar.gz
ssh <vps> nserv save import palworld coop < palworld.tar.gz
```

`import` also accepts the saves of another server or of a PC, as a `.zip` or a `.tar.gz` with a single
world: the README of each game says which folder to send. It does not matter if that folder is inside
another one.

The last 7 backups of each save are kept, on the VPS only: download some from time to time. A
`restore` first backs up the current state, as `pre-restore-*` until the game runs again, then as a
regular backup. If this name remains, the `restore` was interrupted or the game could not be restarted:
such an archive is never deleted automatically.

For scripts, `save list --json` describes the saves, with their `id` and `label`, and `--yes` skips the
confirmation of `restore` and `save delete`. Messages go to stderr, and the exit code is not 0 on failure.

## Nightly update

Every night at 5:00, in the time zone of the VPS, a systemd timer runs `nserv update`: the active
game is backed up, updated and restarted, even without a new version. If the new version does not
start, it is not rolled back. An active game that crashed is started again.

If someone is playing, nothing is restarted and the next try is the following night. This is guessed
from the network traffic of the game, measured for 30 seconds. `nserv update` does not check it.

```sh
systemctl --user list-timers nserv-update.timer    # next update
journalctl --user --unit nserv-update              # past updates
systemctl --user disable --now nserv-update.timer  # stop updating at night
```

`./install.sh` turns it back on.

## Discord bot

Saba-chan lets your friends check and switch games from Discord, and announces when a game is ready
or crashes. It is optional: see [its README](src/cmd/saba-chan/README.md).

## Web interface

Start games and manage their saves from a browser, over HTTPS or an SSH tunnel. It is optional: see [its README](src/cmd/nserv-web/README.md).

## Adding a game

Create `games/<game>/` with these files, then run `./install.sh`:

- `compose.yml`: mount `${GAME_DATA_DIR}` with the `:z` option. The settings are in the file
  `${GAME_ENV_FILE}`
- `label`: the name shown to people, on one line. The name of the folder is the one used in the commands
- `icon.jpg`: the small square icon of the game in the Steam library, 256 KiB at most
- `.env.example`: settings, without secrets
- `backup-paths`: the saves in `/srv/nserv/data/<game>/`, one path per line. Leave out the configuration, and
  check that the game loads the right world after `nserv save new` and `nserv save use`
- `import.sh`: optional, finds the files of the game in a save that `nserv` did not export, and puts
  them in the layout of `backup-paths`
- `README.md`: settings and ports to open

Only `import.sh` is optional: `./install.sh` refuses a game without a label or an icon.

Use the publisher's official image, with the `latest` tag if it contains the game. If there is none,
explain your choice in the game's README and pin the image by digest: the game must then update
itself on startup.
