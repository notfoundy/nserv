# Discord bot

Saba-chan runs `nserv` for your friends, and announces when a game starts, is ready, stops or crashes. She
also sees what is done over SSH, within 30 seconds.

| Command         | Effect                                      |
| --------------- | ------------------------------------------- |
| `/status`       | Show the state of every game                |
| `/start <game>` | Back up the active game, start another one  |
| `/stop`         | Stop and back up the active game            |
| `/restart`      | Back up and restart the active game         |
| `/update`       | Back up, update and restart the active game |

All but `/status` ask for a confirmation. Saves and backups are not available from Discord.

In `/status`, the dot is green when the game is ready, orange while it starts, red when it crashed or does
not respond, and white when it is stopped. The players are shown if the game tells them, see
[the web interface](web.md#figures-of-a-game). The confirmations also tell how many people would be
disconnected.

If a reboot or a kill interrupted an operation, `/status` tells how to repair it, unless `nservd` already did.

## Install

1. On the [developer portal](https://discord.com/developers/applications), create an application named
   Saba-chan.
2. _Bot_ → _Reset Token_: keep the token.
3. _OAuth2_ → _URL Generator_: check `bot` and `applications.commands`, then _View Channels_ and _Send
   Messages_. Open the URL to invite the bot.
4. In Discord, turn on _Settings_ → _Advanced_ → _Developer Mode_, then right-click the announcement
   channel → _Copy Channel ID_. If the channel is private, give the bot access to it.
5. On the VPS, run `./install.sh`, answer `y` for the bot, then give the token and the channel ID.

## Maintenance

| Command            | Effect                        |
| ------------------ | ----------------------------- |
| `nserv bot status` | Show the state of the service |
| `nserv bot logs`   | Follow the logs               |

`./install.sh` updates it with the rest of `nserv`.

The output of the last operations is in `/var/lib/nserv/operations/`.

## Settings

In `/etc/nserv/bot.env`. Run `systemctl --user restart saba-chan` after a change: an operation in
progress continues, but its failure would not be announced.

| Variable          | Role                                                          |
| ----------------- | ------------------------------------------------------------- |
| `DISCORD_TOKEN`   | Bot token. Leaked? Reset it in the developer portal           |
| `CHANNEL_ID`      | Announcement channels, one per server, separated by commas    |
| `ALLOWED_ROLE_ID` | Roles allowed to do more than `/status`, separated by commas  |
| `BOT_LANG`        | `fr` or `en`                                                  |
| `TZ`              | Time zone, for the remarks about the time                     |

**Without `ALLOWED_ROLE_ID`, anyone on the server can stop a game while others play.**

## Several Discord servers

They all control the same games, and all see the announcements, error details included.

- **Add one**: invite the bot with the same URL, add a channel to `CHANNEL_ID`, restart. With
  `ALLOWED_ROLE_ID`, also add a role of that server, or it can only use `/status`.
- **Remove one**: remove its channel, restart, then kick the bot.
