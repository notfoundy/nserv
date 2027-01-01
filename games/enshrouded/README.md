# Enshrouded

Needs an x86-64 CPU with 6 cores, 16 GB of RAM and 30 GB of disk, according to the image.

## Ports

Open this in the hosting provider's firewall:

| Port  | Protocol |
| ----- | -------- |
| 15637 | UDP      |

## Settings

In `.env`:

| Variable                         | Role                                                     |
| -------------------------------- | -------------------------------------------------------- |
| `SERVER_NAME`                    | Server name                                              |
| `SERVER_SLOT_COUNT`              | Maximum number of players (1 to 16)                      |
| `SERVER_ROLE_0_PASSWORD`         | Password to join as an admin (required)                  |
| `SERVER_ROLE_1_PASSWORD`         | Password to join as a friend (required)                  |
| `SERVER_ROLE_<n>_NAME`           | Role name                                                |
| `SERVER_ROLE_<n>_CAN_*`          | [Permissions][roles] of the role                         |
| `MEMORY_LIMIT`                   | Maximum RAM                                              |
| `PUID` / `PGID`                  | Owner of the files in `data/`                            |

Give your friends the friend password only: the password decides the role. Run `./nserv update` after
a change.

[roles]: https://github.com/mornedhels/enshrouded-server/blob/main/docs/SERVER_ROLES.md

## Playing

1. The first start downloads several GB: follow it with `./nserv logs`.
2. In Steam: _View_ → _Game Servers_ → _Favorites_ → _+_ → `<VPS IP>:15637`.
3. In-game: _Play_ → _Join_, pick the server and type the password of your role.

The game updates when the server starts, so the nightly update is enough. To get a game patch right
away, run `./nserv update`.

## Saves

A save holds the world. The characters stay on each player's PC: they keep their level and inventory
when you change saves.

To import a world, send all its files: they start with the same 8 characters, such as `3ad85aea`,
`3ad85aea-1` and `3ad85aea-index`. On a PC they are in the `savegame` or `remote` folder, next to your
other worlds: leave those out. `nserv` renames the files to the only world that the server loads.

## Image

We found no official image, so we use
[`mornedhels/enshrouded-server`](https://github.com/mornedhels/enshrouded-server), which runs the
Windows server through Proton. Unlike the other popular image, `sknnr/enshrouded-dedicated-server`,
it has versioned releases, configurable roles and a configurable file owner.
