# Enshrouded

- **Needs**: x86-64 with 6 cores, 16 GB of RAM, 30 GB of disk
- **Ports**: 15637 UDP
- **Settings**: `/etc/nserv/games/enshrouded.env`. The password typed by a player decides their
  [role](https://github.com/mornedhels/enshrouded-server/blob/main/docs/SERVER_ROLES.md): give your friends
  `SERVER_ROLE_1_PASSWORD` only, the other one is for admins.

## Join

1. In Steam: _View_ → _Game Servers_ → _Favorites_ → _+_ → `<VPS IP>:15637`.
2. In-game: _Play_ → _Join_, then type the password.

## Saves

A save holds the world. The characters stay on each player's PC, with their level and inventory.

**Import**: send all the files of one world. They start with the same 8 characters, such as `3ad85aea`,
`3ad85aea-1` and `3ad85aea-index`, in the `savegame` or `remote` folder of the PC. Leave the other worlds out.

## Image

[`mornedhels/enshrouded-server`](https://github.com/mornedhels/enshrouded-server), as we found no official one:
Windows server through Proton, versioned releases, configurable roles.
