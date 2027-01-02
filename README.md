# nserv

Game servers to play with friends, on a VPS with Docker or Podman. One game runs at a time, and `nserv`
switches between them.

```
SSH ────────────┐
Discord bot ────┼──> nserv ──> stop the game ──> back it up ──> start the other one
Web interface ──┘
```

If the other game does not start, the previous one comes back. Every night, `nserv` also updates the active
game, unless someone is playing.

## Install

You need Linux with systemd. `./install.sh` offers to install Docker and the other missing tools with `apt`
or `dnf`. Run it as the user who will run `nserv`, without `sudo`.

```sh
git clone <repo-url> nserv && cd nserv
git checkout <version>    # the latest one: git tag --sort=-version:refname | head -1
./install.sh
```

It also offers the [Discord bot](docs/discord-bot.md) and the [web interface](docs/web.md).

To update everything, run `git fetch --tags`, then the last two commands again. Your settings are kept and the
game is not restarted. To go back, do the same with the previous version.

## Start a game

1. Create its settings, then fill in the passwords:

   ```sh
   install -m 600 games/<game>/.env.example /etc/nserv/games/<game>.env
   vim /etc/nserv/games/<game>.env
   ```

2. Open its ports in the hosting provider's firewall. They are on the page of the game:
   [Dragonwilds](docs/games/dragonwilds.md), [Enshrouded](docs/games/enshrouded.md),
   [Palworld](docs/games/palworld.md), [Satisfactory](docs/games/satisfactory.md),
   [V Rising](docs/games/vrising.md), [Windrose](docs/games/windrose.md).
3. Run `nserv start <game>`, then `nserv logs`: the first start can download several GB.

After a change in the settings, run `nserv update`.

## Commands

| Command                          | Effect                                       |
| -------------------------------- | -------------------------------------------- |
| `nserv list`                     | List the games (`*` = active)                |
| `nserv status`                   | Show the active game and its players         |
| `nserv start <game>`             | Back up the active game, start another one   |
| `nserv stop`                     | Stop and back up the active game             |
| `nserv restart`                  | Back up and restart the active game          |
| `nserv update`                   | Back up, update and restart the active game  |
| `nserv cancel`                   | Cancel what is in progress, and go back      |
| `nserv history`                  | Show the last operations                     |
| `nserv logs [game]`              | Follow the logs, `--tail all` from the start |
| `nserv backup create [game]`     | Back up without stopping                     |
| `nserv restore <game> <archive>` | Go back to a backup                          |
| `nserv save`                     | Manage the [saves](docs/saves.md)            |
| `nserv bot`, `web`, `daemon`     | State and logs of the programs of `nserv`    |

## Learn more

- [How it works](docs/how-it-works.md): start, cancel, nightly update, failures, folders
- [Saves and backups](docs/saves.md)
- [Development](docs/development.md): code, tests, releases, adding a game

## License

[MIT](LICENSE). It covers the code of `nserv`, not the games or the third-party container images.
