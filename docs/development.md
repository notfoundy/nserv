# Development

| Folder               | Content                                             |
| -------------------- | --------------------------------------------------- |
| `cli/`               | The `nserv` command, in Bash for the saves          |
| `src/cmd/nserv/`     | The rest of the `nserv` command, in Go              |
| `games/<game>/`      | Definition of each game                             |
| `src/cmd/nservd/`    | Service that runs the operations, in Go             |
| `src/cmd/saba-chan/` | Discord bot, in Go                                  |
| `src/cmd/nserv-web/` | Web interface, in Go with [htmx](https://htmx.org)  |
| `src/internal/`      | Go packages: games, containers, client of `nservd`… |
| `proxy/`             | Traefik, for HTTPS                                  |
| `systemd/`           | Services and nightly update                         |

The command, the bot and the web interface ask `nservd` for everything, except the saves: these are still
commands in Bash. `cli/` is moving to Go step by step. Until then, Bash and Go share the lock and the `state`
file of `/var/lib/nserv/`, and `cli/lib/loading.sh`.

## Tests

They need no real game. `saves_test.sh` and `src/` need Go 1.26.

```sh
tests/install_test.sh
tests/saves_test.sh
(cd src && go test ./...)
```

## Release

Push a tag such as `v0.1.0`. GitHub Actions runs the tests, then publishes the programs. With a dash, such as
`v0.1.0-rc1`, it is a trial version, marked as such on GitHub.

`./install.sh` only works on a tag, and downloads the programs of that release. To try others, give their
folder, with a `checksums.txt`: `RELEASE_URL=file:///path ./install.sh`.

## Add a game

Create `games/<game>/`, then run `./install.sh`:

| File           | Content                                                                            |
| -------------- | ---------------------------------------------------------------------------------- |
| `compose.yml`  | Mounts `${GAME_DATA_DIR}` with `:z`, reads the settings from `${GAME_ENV_FILE}`    |
| `.env.example` | Settings, without secrets                                                          |
| `backup-paths` | Files of the save in the data folder, one path per line, without the configuration |
| `game.toml`    | Name shown to people, and where to find the players, see below                     |
| `icon.jpg`     | Small square icon from the Steam library, 256 KiB at most, for the bot and the web |
| `cover.jpg`    | Wide image from the Steam store, 460×215, shown by the web interface               |
| `import.sh`    | Optional: finds the save in an archive that `nserv` did not export                 |

- Use the official image, with the `latest` tag if it contains the game. If there is none, pin another one by
  digest: the game must then update itself on startup.
- Check that the right world is loaded after `nserv save new` and `nserv save use`.
- `game.toml` has the `label`, then in `[players]`, `steam_port` if the game answers the Steam server browser, or
  `limit_setting`, the variable of the container with the maximum number of players.
- A game with its own API also needs `src/internal/games/<game>.go`, a line in `sources` in `games.go` next to
  it, and a release. Keep passwords out of the arguments of its commands. Nothing else names a game.
- Write `docs/games/<game>.md`, with the ports and the choice of image, and link it in the
  [README](../README.md).

## Add a language to the bot

Add `active.<language>.toml` in `src/cmd/saba-chan/locales/`, with the keys of `active.en.toml`. Numbered keys
(`event.ready.1`, `event.ready.2`) are variants picked at random. The tests report what is missing.
