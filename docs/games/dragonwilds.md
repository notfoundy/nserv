# RuneScape: Dragonwilds

- **Needs**: x86-64, 2 GB of RAM plus 1 GB per player
- **Ports**: 7777 and 8888 UDP
- **Settings**: `/etc/nserv/games/dragonwilds.env`. Your `OWNER_ID` is at the bottom of the in-game _Settings_
  menu. Do not edit `DedicatedServer.ini`: it is rewritten on every start.

## Join

_Worlds_ → _Public_, search for the exact name of the world (`DEFAULT_WORLD_NAME`, case sensitive), then type
`WORLD_PASSWORD`. Steam invites do not work. Listed but cannot be joined? Check the ports.

## Saves

A save holds the world. `nserv save new` names it `DEFAULT_WORLD_NAME`.

- **Import**: send the `.sav` file, without renaming it.
- **Share**: the `.sav` file contains the world password. Change `WORLD_PASSWORD` before sharing an export if it
  must stay secret.

## Image

[`indifferentbroccoli/runescape-dragonwilds-server-docker`](https://github.com/indifferentbroccoli/runescape-dragonwilds-server-docker),
as we found no official one: native Linux server, versioned releases, clean stop. See also the
[developer's guide](https://dragonwilds.runescape.com/news/how-to-dedicated-servers).
