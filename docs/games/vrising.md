# V Rising

- **Needs**: x86-64. The developer gives no requirement: start with 8 GB of RAM for 4 players
- **Ports**: 9876 and 9877 UDP
- **Settings**: `/etc/nserv/games/vrising.env`. The server also reads the other `VR_*` variables of the
  [developer's guide](https://github.com/StunlockStudios/vrising-dedicated-server-instructions/blob/master/1.1.x-pc/INSTRUCTIONS.md),
  except the ones set in `compose.yml`. If `VR_PRESET` does not exist, the server does not start and
  `nserv logs` lists the available ones.

These files go in `/srv/nserv/data/vrising/persistentdata/Settings/`:

- **Custom rules**: leave `VR_PRESET` empty and create `ServerGameSettings.json`, with only the values to change.
- **Admins**: write their SteamID64 in `adminlist.txt`, one per line. In-game, enable the console in the
  options, then type `adminauth` in it.

## Join

Choose the direct connection, then type `<VPS IP>:9876` and the password. The server is not listed publicly.

## Saves

A save holds the world and its players: characters, inventories and castles.

- **Import**: send the folder of the world, which contains files such as `AutoSave_1.save.gz`. On a PC, it is in
  `%USERPROFILE%\AppData\LocalLow\Stunlock Studios\VRising`, under `Saves\v4` or `CloudSaves\<SteamID>\v4`. To
  keep its rules, leave `VR_PRESET` empty before loading it.
- **Share**: an export may contain `ServerHostSettings.json`, which has a field for the password. Check it first.

## Image

[`trueosiris/vrising`](https://github.com/TrueOsiris/docker-vrising), as there is no official one: Windows server
through Wine. Our `start.sh` replaces its script, which runs the game as root and does not wait for it to exit.
