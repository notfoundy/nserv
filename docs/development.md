# Development

| Folder               | Content                                             |
| -------------------- | --------------------------------------------------- |
| `cli/`               | The `nserv` command, in Bash                        |
| `games/<game>/`      | Definition of each game                             |
| `src/cmd/saba-chan/` | Discord bot, in Go                                  |
| `src/cmd/nserv-web/` | Web interface, in Go with [htmx](https://htmx.org)  |
| `src/internal/`      | Go packages: running `nserv`, systemd, measures     |
| `proxy/`             | Traefik, for HTTPS                                  |
| `systemd/`           | Services and nightly update                         |

The bot and the web interface only run `nserv` commands: the logic stays in `cli/`.

## Tests

They need no real game. `src/` needs Go 1.26.

```sh
tests/install_test.sh
tests/update_test.sh
tests/saves_test.sh
(cd src && go test ./...)
```

## Release

Push a tag such as `v0.1.0`. GitHub Actions runs the tests, then publishes the bot and the web interface.

## Add a game

Create `games/<game>/`, then run `./install.sh`:

| File           | Content                                                                            |
| -------------- | ---------------------------------------------------------------------------------- |
| `compose.yml`  | Mounts `${GAME_DATA_DIR}` with `:z`, reads the settings from `${GAME_ENV_FILE}`    |
| `.env.example` | Settings, without secrets                                                          |
| `backup-paths` | Files of the save in the data folder, one path per line, without the configuration |
| `label`        | Name shown to people, on one line                                                  |
| `icon.jpg`     | Small square icon from the Steam library, 256 KiB at most, for the bot and the web |
| `cover.jpg`    | Wide image from the Steam store, 460×215, shown by the web interface               |
| `stats.sh`     | Optional: prints the players and a figure of the game, see below                   |
| `import.sh`    | Optional: finds the save in an archive that `nserv` did not export                 |

- Use the official image, with the `latest` tag if it contains the game. If there is none, pin another one by
  digest: the game must then update itself on startup.
- Check that the right world is loaded after `nserv save new` and `nserv save use`.
- `stats.sh` runs in the container with Bash, every 15 seconds. It prints
  `{"players": 1, "max": 4, "extra": [{"title": "World", "value": "Day 12"}]}`, with `null` for an unknown
  number. It must end within 10 seconds, and keep passwords out of the arguments of its commands. A game with a
  Steam query port does not need it: add the port to `queryPorts` in `src/cmd/nserv-web/monitoring.go`.
- Write `docs/games/<game>.md`, with the ports and the choice of image, and link it in the
  [README](../README.md).

## Add a language to the bot

Add `active.<language>.toml` in `src/cmd/saba-chan/locales/`, with the keys of `active.en.toml`. Numbered keys
(`event.ready.1`, `event.ready.2`) are variants picked at random. The tests report what is missing.
