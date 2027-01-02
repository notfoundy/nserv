# Saba-chan

Discord bot for `nserv`. It runs on the VPS, next to `nserv`, and opens no port. If it is down, the
games keep running and `nserv` still works over SSH.

| Command          | Effect                                     |
| ---------------- | ------------------------------------------ |
| `/status`        | Show the state of every game               |
| `/switch <game>` | Stop the active game and start another one |
| `/stop`          | Stop and back up the active game           |
| `/update`        | Back up, update and restart the active one |

The last three ask for a confirmation. Saba-chan also announces in a channel of each
Discord server when a game starts, is ready, stops, crashes or recovers, including after a command
run over SSH (checked every 30 s). Now and then, she adds a remark of her own.

Games are shown with their `label` and `icon.jpg`, from `games/<game>/`. When the bot starts, it sends the
new icons to Discord as emojis of the application: they work in every server, without any permission. It
does not start if that fails.

`logs`, `backup`, `restore` and `save` are only available over SSH.

## Create the bot on Discord

1. On the [developer portal](https://discord.com/developers/applications): _New Application_, name it
   Saba-chan.
2. _Bot_: set the avatar, then _Reset Token_ and keep the token for the installation.
3. _OAuth2_ → _URL Generator_: check `bot` and `applications.commands`, then _View Channels_ and
   _Send Messages_. Open the generated URL to invite the bot.
4. If the announcement channel is private, give the bot access to it.
5. In Discord, turn on _Settings_ → _Advanced_ → _Developer Mode_, then right-click the channel →
   _Copy Channel ID_.

## Install on the VPS

As the user who runs `nserv`, run this and answer `y` when it offers the bot:

```sh
./install.sh
```

It downloads the latest release, asks for the token and the channel IDs (separated by commas), then
installs and starts a systemd user service. It may ask for your `sudo` password, to keep the bot
running when you are logged out. It can be run again safely: the configuration is kept.

## Maintenance

| Command            | Effect                                                     |
| ------------------ | ---------------------------------------------------------- |
| `nserv bot update` | Install the latest release, or go back if it doesn't start |
| `nserv bot status` | Show the state of the service                              |
| `nserv bot logs`   | Follow the logs                                            |

To update `nserv` too, run `git pull && ./install.sh` in the repo: it also installs the latest release of the
bot.

The output of the last switch, stop or update is in `/var/lib/nserv/saba-chan.log`. Restarting the bot does not
interrupt a switch in progress, but if that switch then fails, the failure is not announced.

## Settings

In `/etc/nserv/bot.env`. Run `systemctl --user restart saba-chan` after a change.

| Variable          | Role                                                       |
| ----------------- | ---------------------------------------------------------- |
| `DISCORD_TOKEN`   | Bot token. Leaked? Reset it in the developer portal        |
| `CHANNEL_ID`      | Announcement channels, one per server, separated by commas |
| `ALLOWED_ROLE_ID` | Roles allowed to switch, stop and update. Empty: everyone  |
| `BOT_LANG`        | Language of the messages: `fr` or `en`                     |
| `TZ`              | Time zone, for the remarks about the time (`Europe/Paris`) |

## Several Discord servers

Every server controls the same games and is told about every switch, stop and update, wherever it was
asked, as well as crashes, error details included. The answer to `/status` stays where it was asked.

Without `ALLOWED_ROLE_ID`, anyone on any server can stop a game while others play. Once it is set,
one of the listed roles is enough, and a server without any role in the list can only use `/status`.

To add a server, invite the bot with the same URL, add the ID of a channel to `CHANNEL_ID`
(`CHANNEL_ID=1234,5678`) and restart the service. A channel the bot can't use is reported in the
logs and ignored until the next restart.

To remove a server, remove its channel ID, restart the service, then kick the bot: otherwise its
commands stay visible there but no longer answer.

## Development

The code is in `src/cmd/saba-chan/`. Everything the bot says is in its `locales/` folder, one file per language, read with
[go-i18n](https://github.com/nicksnyder/go-i18n). Numbered keys (`event.ready.1`, `event.ready.2`)
are variants, picked at random. `chatter.go` decides when the `chatter.*` remarks apply.

To add a language, add `locales/active.<language>.toml` with the same keys as `active.en.toml`:
there is nothing to change in the code, and the tests report anything missing.

From `src/`, with Go 1.26:

```sh
go test ./...
../tests/install_test.sh
```

To publish a release, create a tag such as `v0.1.0` and push it. GitHub Actions runs the tests, then
builds and publishes the binaries.
