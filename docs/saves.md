# Saves and backups

- A **save** is a playthrough, such as `default` or `Coop with Ana`. Each game has one active save, the one
  it loads.
- A **backup** is a dated copy of a save. Every `start` of another game, `stop`, `restart`, `update` and change of save makes one.

To load another save, `nserv` stops the game, backs up the active save, puts the other one in its place, then
starts the game. If it does not start, the previous save is put back.

A save holds the progress, not the settings nor the passwords. With some games, the characters stay on each
player's PC: see the page of the game.

## Commands

| Command                                    | Effect                                            |
| ------------------------------------------ | ------------------------------------------------- |
| `nserv save list [game]`                   | List the saves and their backups (`*` = active)   |
| `nserv save use <game> <save>`             | Load another save                                 |
| `nserv save new <game> <save>`             | Start a new world                                 |
| `nserv save export <game> [save] [backup]` | Write a save to stdout, by default the active one |
| `nserv save import <game> <save> [file]`   | Add a save, without loading it                    |
| `nserv save rename <game> <save> <label>`  | Change the label of a save                        |
| `nserv save delete <game> <save>`          | Delete an inactive save and its backups           |
| `nserv restore <game> <archive>`           | Go back to a backup of the active save            |

`<save>` is the label, in quotes if it has spaces, or the ID shown by `save list`.

## Download and upload

From your PC:

```sh
ssh <vps> nserv save export palworld > palworld.tar.gz
ssh <vps> nserv save import palworld coop < palworld.tar.gz
```

`import` also accepts a world from a PC or another server, as a `.zip` or `.tar.gz`. The page of each game
says which files to send.

## Backups

They are in `/srv/nserv/backups/<game>/<id>/`. Only the last 7 of each save are kept, and only on the VPS:
**download some from time to time**.

`restore` first backs up the current state, as `pre-restore-*` until the game runs again. If a file keeps this
name, the restore was interrupted or the game could not be restarted: it is never deleted automatically.

## Scripts

`nserv status --json` and `nserv save list --json` print JSON. `--yes` skips the confirmation of `restore` and
`save delete`. Messages go to stderr, and the exit code is not 0 on failure, see [how it works](how-it-works.md#exit-codes).
