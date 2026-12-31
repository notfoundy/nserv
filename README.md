# nserv

Multiplayer game servers to play with friends, hosted on a VPS with Docker or Podman. Only one game
runs at a time, and `./nserv` switches between them.

## Quick start

You need Linux and Docker or Podman with Compose.

```sh
git clone <repo-url> nserv && cd nserv
./nserv list
cp games/<game>/.env.example games/<game>/.env
chmod 600 games/<game>/.env
vim games/<game>/.env
./nserv switch <game>
```

To run `nserv` from anywhere, link it into your `PATH`:

```sh
sudo ln -s "$PWD/nserv" /usr/local/bin/nserv
```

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
| `./nserv bot install`              | Install the Discord bot, see below          |

If a game crashes right after a `switch`, the previous one is restarted.

The last 7 backups of each game are kept, on the VPS only: copy some elsewhere from time to time.

## Discord bot

Saba-chan lets your friends check and switch games from Discord, and announces when a game is ready
or crashes. It is optional: see [bot/README.md](bot/README.md).

## Adding a game

Create `games/<game>/` with:

- `compose.yml`: mount `${GAME_DATA_DIR}` with the `:z` option
- `.env.example`: settings, without secrets
- `backup-paths`: what to back up in `data/<game>/`, one path per line
- `README.md`: settings and ports to open

Use the publisher's official image. If there is none, explain your choice in the game's README and
pin the image by digest.
