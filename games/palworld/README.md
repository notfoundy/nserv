# Palworld

Needs 4 CPU cores and 16 GB of RAM (32 GB for stable operation).

## Ports

Open this in the hosting provider's firewall:

| Port | Protocol |
| ---- | -------- |
| 8211 | UDP      |

## Settings

In `.env`:

| Variable             | Role                                         |
| -------------------- | -------------------------------------------- |
| `SERVER_NAME`        | Server name                                  |
| `SERVER_DESCRIPTION` | Server description                           |
| `ADMIN_PASSWORD`     | Admin password (required)                    |
| `SERVER_PASSWORD`    | Password to join (required)                  |
| `PLAYERS`            | Maximum number of players (1 to 32)          |
| `MEMORY_LIMIT`       | Maximum RAM                                  |

Run `./nserv update` after a change. `start.sh` copies these settings into
`data/palworld/Config/LinuxServer/PalWorldSettings.ini` on every start. The other options of that
file, such as experience and capture rates, can be edited by hand while the server is stopped: see
the [official list](https://docs.palworldgame.com/settings-and-operation/configuration).

## Playing

1. Installing the image downloads about 5 GB. Follow the startup with `./nserv logs`.
2. In-game: _Join Multiplayer Game_ → `<VPS IP>:8211` in the address field at the bottom.

The server is not listed publicly: join it by its address. `start.sh` saves the world when the server
stops, through the game's REST API, which is only reachable inside the container.

## Saves

A save holds the world and its players: characters, Pals, inventories and bases. The settings are not
part of it, nor of the backups: keep a copy of the options you edit by hand in `PalWorldSettings.ini`.

To import a world, send its folder, which contains `Level.sav` and `Players/`. If it was hosted on a PC,
its host will start with a new character: the game gives them another ID on a server. `nserv` leaves out
`WorldOption.sav`, which would replace the settings and passwords of the server.

## Updating

The game is inside the image and its version must match the players'. We follow the `latest` tag, so
the nightly update installs new versions. To get a game patch right away, run `./nserv update`.

## Image

We use `ghcr.io/pocketpairjp/palserver`, the
[official image](https://github.com/pocketpairjp/palworld-dedicated-server-docker) named by the
[developer's documentation](https://docs.palworldgame.com/getting-started/requirements).
