# How it works

## Start

`nserv start <game>`:

1. checks the settings and downloads the image of the new game, while the old one still runs;
2. stops the old game and backs it up;
3. starts the new game and watches it for 15 seconds.

If step 2 or 3 fails, the old game is restarted. `restart` and `update` do the same with the active game,
`restart` without downloading anything.

## Active game

The active game is the last one started by `nserv`, until `nserv stop`. It stays active if it crashes:
`nserv start` with the same game starts it again.

## nservd

This service follows the games and runs the operations, one at a time, for the command, the bot and the web
interface. They ask it through `/var/lib/nserv/nservd.sock`, which only the user of `nserv` can open.

Ctrl-C or a lost SSH connection does not stop an operation: `nserv status` shows its current step, and
`nserv history` the last 50 ones, with who asked for them. Without `nservd`, the games keep running, but only
the commands on the saves work.

```sh
nserv daemon status                # state and last messages
systemctl --user restart nservd
```

## Cancel

`nserv cancel`, or the button of the web interface:

- **before the game is stopped**: nothing has changed;
- **after**: the previous game starts again, even for a `stop`. A stop or a start that has begun is finished
  first, which can take a few minutes.

After an `update`, the new image stays: the game starts again with the new version.

## Nightly update

Every night at 5:00, in the time zone of the VPS, `nserv update --if-empty` backs up, updates and restarts the
active game. This keeps its version in line with the players'. To get a patch right away, run `nserv update`.

- If someone is playing, it waits for the next night. For the games that
  [do not tell their players](web.md#figures-of-a-game), this is guessed from 30 seconds of network traffic.
- If the new version does not start, `nserv` does not go back to the old one.

```sh
nserv history                                      # past updates
systemctl --user list-timers nserv-update.timer    # next update
systemctl --user disable --now nserv-update.timer  # turn off, until the next ./install.sh
```

## After a reboot or a kill

When it starts, `nservd` ends the operation that was cut:

- **start**: it keeps the new game if it runs and the old one is stopped, otherwise it goes back to the old one;
- **stop**: it stops the game and backs it up;
- **restart, update, change of save**: it finishes the loading of the save if needed, and starts the game;
- **backup**: it deletes the incomplete archive.

If it cannot, `nserv status`, the web interface and `/status` on Discord show what was interrupted, and how to
repair it. A half-loaded save is never started nor backed up.

## Exit codes

| Code | Meaning                       |
| ---- | ----------------------------- |
| 0    | Done, or nothing to do        |
| 1    | Failed                        |
| 2    | Wrong command                 |
| 3    | Another operation is running  |
| 4    | `nservd` does not answer      |
| 5    | Cancelled                     |
| 130  | Ctrl-C: the operation goes on |

The commands on the saves only use 0 and 1.

## Folders

The repo only holds the sources: a change has no effect until `./install.sh`.

| Path                    | Content                                                             |
| ----------------------- | ------------------------------------------------------------------- |
| `/usr/local/lib/nserv/` | Scripts, games and programs. `/usr/local/bin/nserv` is a link to it |
| `/etc/nserv/`           | Settings and passwords                                              |
| `/srv/nserv/data/`      | Files of the games                                                  |
| `/srv/nserv/backups/`   | Backups                                                             |
| `/var/lib/nserv/`       | Active game, lock, socket, last operations and their output         |
