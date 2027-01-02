# Windrose

- **Needs**: x86-64, 8 GB of RAM for 2 players, 12 GB for 4, 16 GB for 10
- **Ports**: 7777 TCP + UDP
- **Settings**: `/etc/nserv/games/windrose.env`. They are copied on every start into
  `/srv/nserv/data/windrose/ServerDescription.json`. Edit the other fields in that file, except the IDs, while
  the server is stopped.

## Join

_Direct IP_ → VPS IP, port 7777. Invite codes are disabled. The first start is longer: the server runs twice.

## Saves

A save holds the world. The characters stay on each player's PC.

**Import**: send the whole `RocksDB` folder, not only the one of the world.

## Image

`windroseserver/windroseserver`, named by the
[developer's guide](https://playwindrose.com/dedicated-server-guide/). It contains the game.
