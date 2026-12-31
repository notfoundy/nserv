# Saba-chan

Discord bot for `nserv`. It runs on the VPS, next to `nserv`, and opens no port. If it is down, the
games keep running and `./nserv` still works over SSH.

| Command          | Effect                                     |
| ---------------- | ------------------------------------------ |
| `/status`        | Show the state of every game               |
| `/switch <game>` | Stop the active game and start another one |
| `/stop`          | Stop and back up the active game           |
| `/update`        | Back up, update and restart the active one |

The last three ask for a confirmation. Saba-chan also announces in a channel when a game starts, is
ready, stops, crashes or recovers, including after a command run over SSH (checked every 30 s).

`logs`, `backup` and `restore` are only available over SSH.

## 1. Create the bot on Discord

1. On the [developer portal](https://discord.com/developers/applications): _New Application_, name it
   Saba-chan.
2. _Bot_: set the avatar, then _Reset Token_ and keep the token for step 3.
3. _OAuth2_ → _URL Generator_: check `bot` and `applications.commands`, then _View Channels_ and
   _Send Messages_. Open the generated URL to invite the bot.
4. If the announcement channel is private, give the bot access to it.

## 2. Build

On your computer, from `bot/`, with Go 1.25 or later (`GOARCH=arm64` for an ARM VPS):

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o saba-chan .
scp saba-chan <vps>:nserv/bot/saba-chan.new
```

## 3. Install on the VPS

As the user who runs `nserv`, not root. These commands assume the repo is in `~/nserv`; otherwise,
adjust the paths in `saba-chan.service`.

```sh
cd ~/nserv/bot
mv saba-chan.new saba-chan
cp .env.example .env
chmod 600 .env
vim .env
mkdir -p ~/.config/systemd/user
cp saba-chan.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now saba-chan
sudo loginctl enable-linger "$USER"
```

The last command keeps the bot running when you are not logged in.

| Variable          | Role                                                      |
| ----------------- | --------------------------------------------------------- |
| `DISCORD_TOKEN`   | Bot token. Leaked? Reset it in the developer portal       |
| `GUILD_ID`        | Discord server where the commands work                    |
| `CHANNEL_ID`      | Channel for the announcements                             |
| `ALLOWED_ROLE_ID` | Role required to switch, stop and update. Empty: everyone |

## Maintenance

- Logs: `journalctl --user -u saba-chan -f`. Output of the last operation: `bot/last-run.log`.
- Update: build and copy as in step 2, then
  `mv saba-chan.new saba-chan && systemctl --user restart saba-chan`.
- Restarting the bot does not interrupt a switch in progress, but if that switch then fails, the
  failure is not announced.
- Tests: `go test ./...`. Everything the bot says is in `lines.go`.
