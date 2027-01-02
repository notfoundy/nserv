# Satisfactory

- **Needs**: x86-64, 8 GB of RAM (16 GB for a large factory or more than 4 players)
- **Ports**: 7777 TCP + UDP, 8888 TCP
- **Settings**: `/etc/nserv/games/satisfactory.env`. The name and passwords only apply on the first start:
  change them in-game afterwards. The web interface counts the players with `SERVERADMINPASSWORD`: write the new
  admin password there too, then run `nserv update`.

## Join

_Server Manager_ → _Add Server_ → VPS IP, port 7777. Stuck on the loading screen? Port 8888 is probably closed.

**Save in-game before a stop, a start of another game or an update.**

## Saves

A save holds the factory, its players and the blueprints.

- **After `nserv save new`**: create the game in _Server Manager_ → _Create Game_.
- **After `nserv save use`**: if the game does not load, pick it in _Server Manager_ → _Manage Saves_.
- **Import**: send the `.sav` files, with the `blueprints` folder if you want to keep it.

## Image

[`robtme/satisfactory-server`](https://github.com/robtme/satisfactory-server), as there is no official one. It is
named by the [Satisfactory wiki](https://satisfactory.wiki.gg/wiki/Dedicated_servers).
