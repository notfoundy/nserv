# How it works

## Switch

`nserv switch <game>`:

1. checks the settings and downloads the image of the new game, while the old one still runs;
2. stops the old game and backs it up;
3. starts the new game and watches it for 15 seconds.

If step 2 or 3 fails, or if you interrupt it, the old game is restarted. Wait for it to be back.

## Active game

The active game is the last one started by `nserv`, until `nserv stop`. It stays active if it crashes:
`nserv switch` to the same game starts it again.

## nservd

This service follows the containers and the players, for the bot and the web interface. They ask it through
`/var/lib/nserv/nservd.sock`, which only the user of `nserv` can open. It changes nothing: without it, the
games keep running and the `nserv` commands still work, except `nserv status --json`.

```sh
nserv daemon status                # state and last messages
systemctl --user restart nservd
```

## Nightly update

Every night at 5:00, in the time zone of the VPS, `nserv update` backs up, updates and restarts the active
game. This keeps its version in line with the players'. To get a patch right away, run it yourself.

- If someone is playing, it waits for the next night. This is guessed from 30 seconds of network traffic.
  Running `nserv update` yourself skips this check.
- If the new version does not start, `nserv` does not go back to the old one.

```sh
systemctl --user list-timers nserv-update.timer    # next update
journalctl --user --unit nserv-update              # past updates
systemctl --user disable --now nserv-update.timer  # turn off, until the next ./install.sh
```

## After a reboot or a kill

`nserv status`, the web interface and `/status` on Discord show the command that was interrupted, and how to
repair it. The bot also announces it, unless it was restarted at the same time.

- **During a switch**: run `nserv switch <game>` to choose the game. Otherwise the next `update`, `backup` or
  change of save, or the nightly update, keeps the new game if it runs, or restarts the old one.
- **During an update**: run `nserv switch <game>` to start the game again.
- **During a stop**: the backup may be missing. Run `nserv backup <game>`.
- **While loading a save**: the game stays stopped. Run `nserv switch <game>`: it finishes the loading, then
  starts the game. A half-loaded save is never started nor backed up.

## Folders

The repo only holds the sources: a change has no effect until `./install.sh`.

| Path                    | Content                                                             |
| ----------------------- | ------------------------------------------------------------------- |
| `/usr/local/lib/nserv/` | Scripts, games and programs. `/usr/local/bin/nserv` is a link to it |
| `/etc/nserv/`           | Settings and passwords                                              |
| `/srv/nserv/data/`      | Files of the games                                                  |
| `/srv/nserv/backups/`   | Backups                                                             |
| `/var/lib/nserv/`       | Active game, lock, socket, output of the last operations            |
