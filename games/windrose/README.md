# Windrose

Needs an x86-64 CPU and, according to the developer, 8 GB of RAM for 2 players, 12 GB for 4 and 16 GB
for 10.

## Ports

Open this in the hosting provider's firewall:

| Port | Protocol  |
| ---- | --------- |
| 7777 | TCP + UDP |

## Settings

In `/etc/nserv/games/windrose.env`:

| Variable          | Role                        |
| ----------------- | --------------------------- |
| `SERVER_NAME`     | Server name (required)      |
| `SERVER_PASSWORD` | Password to join (required) |
| `MAX_PLAYERS`     | Maximum number of players   |
| `MEMORY_LIMIT`    | Maximum RAM                 |

Run `nserv update` after a change. `start.sh` copies these settings into
`/srv/nserv/data/windrose/ServerDescription.json` on every start. The other fields of that file can be edited
by hand while the server is stopped, except the IDs.

## Playing

1. The first start runs the server twice, to generate its files and then apply the settings: follow
   it with `nserv logs`.
2. In-game, join with _Direct IP_: VPS IP, port 7777. Invite codes are disabled.

## Saves

A save holds the world. According to the developer, the characters stay on each player's PC: they
keep their progress when you change saves.

The ID of the world is in `ServerDescription.json`, which is not part of a save: `start.sh` sets it to
the world it finds in the save.

To import a world, send the whole `RocksDB` folder: the one of the world alone lacks the version of the
game.

## Updating

The game is inside the image and its version must match the players'. We follow the `latest` tag, so
the nightly update installs new versions. To get a game patch right away, run `nserv update`.

## Image

We use `windroseserver/windroseserver`, the image named by the
[developer's guide](https://playwindrose.com/dedicated-server-guide/).
