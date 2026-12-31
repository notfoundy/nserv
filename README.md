# games-server

Multiplayer game servers to play with friends, hosted on a VPS with Docker or Podman. Only one game
runs at a time, and `./game.sh` switches between them.

## Quick start

You need Linux and Docker or Podman with Compose.

```sh
git clone <repo-url> games-server && cd games-server
./game.sh list
cp games/<game>/.env.example games/<game>/.env
chmod 600 games/<game>/.env
vim games/<game>/.env
./game.sh switch <game>
```

Each game has its own README in `games/<game>/`, with its settings and the ports to open.

## Commands

| Command                              | Effect                                      |
| ------------------------------------ | ------------------------------------------- |
| `./game.sh list`                     | List the games (`*` = active)               |
| `./game.sh status`                   | Show the active game                        |
| `./game.sh switch <game>`            | Back up the active game, start another one  |
| `./game.sh stop`                     | Stop and back up the active game            |
| `./game.sh update`                   | Back up, update and restart the active game |
| `./game.sh logs [game]`              | Follow the logs                             |
| `./game.sh backup [game]`            | Back up without stopping                    |
| `./game.sh restore <game> <archive>` | Restore an archive from `backups/<game>/`   |

If a game crashes right after a `switch`, the previous one is restarted.

The last 7 backups of each game are kept, on the VPS only: copy some elsewhere from time to time.

## Adding a game

Create `games/<game>/` with:

- `compose.yml`: mount `${GAME_DATA_DIR}` with the `:z` option
- `.env.example`: settings, without secrets
- `backup-paths`: what to back up in `data/<game>/`, one path per line
- `README.md`: settings and ports to open

Use the publisher's official image. If there is none, explain your choice in the game's README and
pin the image by digest.
