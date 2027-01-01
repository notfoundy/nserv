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
needed. It adds `nserv` to your `PATH`, sets up the nightly update and, if you want it, the Discord
bot. It can be run again safely: the configuration is kept.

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
| `./nserv logs [game]`              | Follow the logs                             |
| `./nserv backup [game]`            | Back up without stopping                    |
| `./nserv restore <game> <archive>` | Restore an archive from `backups/<game>/`   |
| `./nserv bot update`               | Update the Discord bot, see below           |

If a game crashes right after a `switch`, the previous one is restarted.

The last 7 backups of each game are kept, on the VPS only: copy some elsewhere from time to time.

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

## Adding a game

Create `games/<game>/` with:

- `compose.yml`: mount `${GAME_DATA_DIR}` with the `:z` option
- `.env.example`: settings, without secrets
- `backup-paths`: what to back up in `data/<game>/`, one path per line
- `README.md`: settings and ports to open

Use the publisher's official image, with the `latest` tag if it contains the game. If there is none,
explain your choice in the game's README and pin the image by digest: the game must then update
itself on startup.
