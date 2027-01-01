# V Rising

Needs an x86-64 CPU. The developer does not publish any requirement: we start with 8 GB of RAM for 4
players.

## Ports

Open these in the hosting provider's firewall:

| Port | Protocol |
| ---- | -------- |
| 9876 | UDP      |
| 9877 | UDP      |

Players join through 9876. 9877 answers Steam queries.

## Settings

In `/etc/nserv/games/vrising.env`:

| Variable               | Role                                                          |
| ---------------------- | ------------------------------------------------------------- |
| `VR_NAME`              | Server name                                                   |
| `VR_DESCRIPTION`       | Server description                                            |
| `VR_PASSWORD`          | Password to join (required)                                   |
| `VR_MAX_USERS`         | Maximum number of players                                     |
| `VR_PRESET`            | Rules of the game, such as `StandardPvE` or `StandardPvP`     |
| `VR_DIFFICULTY_PRESET` | `Difficulty_Easy`, `Difficulty_Normal` or `Difficulty_Brutal` |
| `MEMORY_LIMIT`         | Maximum RAM                                                   |
| `PUID` / `PGID`        | Owner of the files in `/srv/nserv/data/`                      |

Run `nserv update` after a change. If a preset does not exist, the server does not start and
`nserv logs` lists the available ones.

The server also reads the other `VR_*` variables of the [developer's guide][guide], except the ones set
in `compose.yml`. For custom rules, leave `VR_PRESET` empty and create
`/srv/nserv/data/vrising/persistentdata/Settings/ServerGameSettings.json`, with only the values to change.

### Admins

Write the SteamID64 of each admin in `/srv/nserv/data/vrising/persistentdata/Settings/adminlist.txt`, one per line.
In-game, enable the console in the options, open it and type `adminauth`.

## Playing

1. The first start downloads the game: follow it with `nserv logs`.
2. In-game, choose the direct connection to a server, then type `<VPS IP>:9876` and the password.

The server is not listed publicly: join it by its address.

## Saves

A save holds the world and its players: characters, inventories and castles. The server saves every 2
minutes, and `start.sh` asks the game to exit cleanly when it stops.

The game can write `ServerHostSettings.json`, which has a field for the password, next to a world. Check
an export before sharing it outside your group.

To import a world, send its folder, which contains files such as `AutoSave_1.save.gz`. On a PC it is in
`%USERPROFILE%\AppData\LocalLow\Stunlock Studios\VRising`, under `Saves\v4` or
`CloudSaves\<SteamID>\v4`, and its name is a long ID. `nserv` leaves out `ServerHostSettings.json`, which
belongs to the other server. To keep the rules of that world, leave `VR_PRESET` empty before loading it.

## Updating

The server's version must match the players'. The game updates when the server starts, so the nightly
update is enough. To get a game patch right away, run `nserv update`.

## Image

There is no official image, and the developer only publishes a Windows server. We use
[`trueosiris/vrising`](https://github.com/TrueOsiris/docker-vrising), the most popular image that runs it
through Wine, with dated versions. We replace its startup script with `start.sh`: the original runs the
game as root and, when it stops, does not wait for the game to exit.

[guide]: https://github.com/StunlockStudios/vrising-dedicated-server-instructions/blob/master/1.1.x-pc/INSTRUCTIONS.md
