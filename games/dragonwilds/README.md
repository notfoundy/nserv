# RuneScape: Dragonwilds

Needs an x86-64 CPU and, according to the developer, 2 GB of RAM plus 1 GB per player: 8 GB for 6.

## Ports

Open these in the hosting provider's firewall:

| Port | Protocol |
| ---- | -------- |
| 7777 | UDP      |
| 8888 | UDP      |

The developer only mentions 7777. The image also publishes 8888, the game's beacon port.

## Settings

In `.env`:

| Variable             | Role                                               |
| -------------------- | -------------------------------------------------- |
| `SERVER_NAME`        | Server name                                        |
| `DEFAULT_WORLD_NAME` | Name of the world created on the first start       |
| `OWNER_ID`           | Player ID of the server's owner (required)         |
| `ADMIN_PASSWORD`     | Password to manage the server in-game (required)   |
| `WORLD_PASSWORD`     | Password to join (required)                        |
| `MAX_PLAYERS`        | Maximum number of players (1 to 6)                 |
| `MEMORY_LIMIT`       | Maximum RAM                                        |
| `UPDATE_ON_START`    | Update the game on startup                         |
| `PUID` / `PGID`      | Owner of the files in `data/`                      |

To find your Player ID, open the in-game _Settings_ menu: it is at the bottom, with a copy button.

Run `./nserv update` after a change. The image rewrites `DedicatedServer.ini` from these settings on
every start: do not edit that file by hand.

## Playing

1. The first start downloads the game: follow it with `./nserv logs`.
2. In-game: _Worlds_ → _Public_, search for the exact name of the world (case sensitive), then type
   the world password.

If the world is listed but cannot be joined, check the ports. Steam invites do not work with dedicated
servers, according to the [developer's guide][guide].

## Saves

A save holds the world. The name of a world created by `./nserv save new` is `DEFAULT_WORLD_NAME`.

The game also writes the world password into the `.sav` file: change `WORLD_PASSWORD` before sharing an
export if it must stay secret.

The server loads the most recent `.sav` file. To import a single-player world, run
`./nserv save new dragonwilds <save>`, then `./nserv stop`, and replace the `.sav` file in
`data/dragonwilds/RSDragonwilds/Saved/SaveGames/` with yours, without renaming it.

## Updating

The server's version must match the players'. The game updates when the server starts, so the nightly
update is enough. To get a game patch right away, run `./nserv update`.

## Image

We found no official image, so we use
[`indifferentbroccoli/runescape-dragonwilds-server-docker`](https://github.com/indifferentbroccoli/runescape-dragonwilds-server-docker).
It runs the native Linux server, has versioned releases and a configurable file owner, and stops the
game cleanly.

[guide]: https://dragonwilds.runescape.com/news/how-to-dedicated-servers
