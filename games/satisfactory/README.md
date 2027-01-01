# Satisfactory

Needs an x86-64 CPU and 8 GB of RAM (16 GB for a large factory or more than 4 players).

## Ports

Open these in the hosting provider's firewall:

| Port | Protocol  |
| ---- | --------- |
| 7777 | TCP + UDP |
| 8888 | TCP       |

Stuck on the loading screen? Port 8888 is probably closed.

## Settings

In `/etc/nserv/games/satisfactory.env`:

| Variable              | Role                                        |
| --------------------- | ------------------------------------------- |
| `SERVERNAME`          | Server name                                 |
| `SERVERADMINPASSWORD` | Admin password (required)                   |
| `SERVERPASSWORD`      | Password to join (required)                 |
| `MAXPLAYERS`          | Maximum number of players                   |
| `AUTOSAVENUM`         | Number of autosaves kept                    |
| `MEMORY_LIMIT`        | Maximum RAM                                 |
| `SKIPUPDATE`          | `true` to stop updating the game on startup |
| `PUID` / `PGID`       | Owner of the files in `/srv/nserv/data/`    |

The name and passwords only apply on the first start: change them in-game afterwards. For the rest,
run `nserv update` after a change.

## Playing

1. The first start downloads several GB: follow it with `nserv logs`.
2. In-game: _Server Manager_ → _Add Server_ → VPS IP, port 7777.
3. Save in-game before stopping or switching.

The game updates when the server starts, so the nightly update is enough. To get a game patch right
away, run `nserv update`.

## Saves

A save holds the `.sav` files, with the factory and its players, and the blueprints. The name and
passwords of the server are not part of it.

The server remembers the name of the session to load. After `nserv save use`, if the game does not
load, pick the session in _Server Manager_ → _Manage Saves_. After `nserv save new`, create the game
in _Server Manager_ → _Create Game_.

To import a game, send its `.sav` files, with the `blueprints` folder if you want to keep it.

## Image

There is no official image, so we use [`robtme/satisfactory-server`](https://github.com/robtme/satisfactory-server), the one named by the [Satisfactory wiki](https://satisfactory.wiki.gg/wiki/Dedicated_servers).
