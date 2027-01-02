# Palworld

- **Needs**: 4 cores, 16 GB of RAM (32 GB to be stable)
- **Ports**: 8211 UDP
- **Settings**: `/etc/nserv/games/palworld.env`. They are copied on every start into
  `/srv/nserv/data/palworld/Config/LinuxServer/PalWorldSettings.ini`. Edit the
  [other options](https://docs.palworldgame.com/settings-and-operation/configuration) in that file, while the
  server is stopped, and keep a copy: it is not backed up.

## Join

_Join Multiplayer Game_ → `<VPS IP>:8211` in the field at the bottom. The server is not listed publicly.

## Saves

A save holds the world and its players: characters, Pals, inventories and bases.

**Import**: send the folder that contains `Level.sav` and `Players/`. If the world was hosted on a PC, its host
starts with a new character, as the game gives them another ID on a server. `WorldOption.sav` is left out: it
would replace your settings and passwords.

## Image

`ghcr.io/pocketpairjp/palserver`, the
[official one](https://github.com/pocketpairjp/palworld-dedicated-server-docker). It contains the game.
