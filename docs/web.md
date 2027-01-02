# Web interface

Start games, manage saves, read logs and find out why a game lags, from a browser.

```
browser ── HTTPS ──> Traefik ──┐
                               ├──> nserv-web ──> nservd, nserv
browser ── SSH tunnel ─────────┘
```

## Install

**With a domain name (HTTPS)**: first point it to the IP address of the VPS, and open the ports 80 and 443
(TCP) in the hosting provider's firewall. Nothing else may use them. Then run `./install.sh`, answer `y` for
the web interface, and give the domain name and an e-mail for [Let's Encrypt](https://letsencrypt.org).

**Without a domain name**: leave it empty, nothing is exposed. On your computer, run this, then open
<http://localhost:8090>:

```sh
ssh -L 8090:localhost:8090 <user>@<VPS IP>
```

To add a domain name later, run `./install.sh` again.

The password is generated in `/etc/nserv/web.env`. It gives control of the games and their saves: do not
share it. 5 wrong passwords block an address for 15 minutes.

With rootless Podman, allow the ports 80 and 443 with the `net.ipv4.ip_unprivileged_port_start` sysctl.

## Figures of a game

Above the tabs of its page. The processor and the memory are the ones of the whole VPS.

| Game                  | Players                                                                            |
| --------------------- | ---------------------------------------------------------------------------------- |
| Enshrouded, V Rising  | Steam query                                                                        |
| Palworld              | API of the server, with the day of the world and the server FPS                    |
| Satisfactory          | API of the server, with the tier and the tick rate. Needs `SERVERADMINPASSWORD`    |
| Windrose, Dragonwilds | Unknown: only the limit is shown                                                   |

`–` means that the game did not answer in the last minute, for example while it starts. `nserv daemon logs`
tells why, such as a password refused by Satisfactory.

## Operation in progress

Its steps are shown, wherever it was started. _Cancel_ goes back to the previous state, see
[how it works](how-it-works.md#cancel). A change of save cannot be cancelled.

## Interrupted operation

After a reboot or a kill, a red box tells which operation was cut. Its button starts the game again, or backs
it up if it was being stopped. After a start, choose between the two games. Most of the time, `nservd` repairs it before you see it. See
[how it works](how-it-works.md#after-a-reboot-or-a-kill).

## Read the logs

The page of a game opens on all its logs, refreshed every 5 seconds, with the time of your browser.

- Similar lines in a row are folded: click to open them. Warnings and errors never are.
- The colors come from Unreal Engine, or from words such as "error" for the other games: they can be wrong.
- Scrolling up or selecting text pauses the refresh, _Resume live_ starts it again.

The logs start at the last start of the game by nserv. The engine keeps the last 30 MB of them.

## Why does it lag?

_Monitoring_ shows the last 24 hours, kept in memory until the interface restarts. Look at what peaked during
the lag:

| Peak                                    | Meaning                                                    |
| --------------------------------------- | ---------------------------------------------------------- |
| Busiest thread near 100%                | The game is limited by the speed of one core               |
| All cores near 100%                     | The VPS has too few cores                                  |
| Steal                                   | The hosting provider gives the CPU to other customers      |
| Waiting for memory, swap                | The VPS lacks memory                                       |
| Waiting for the disk                    | The disk is too slow, often while the game saves           |
| Lost packets                            | The game is too busy to read what the players send         |
| Connection to the internet, or failures | The network of the hosting provider                        |
| Nothing                                 | Probably the connection of a player: ask if others lag too |

"Answer to Steam" only exists for Enshrouded and V Rising. The "Waiting for" charts need a kernel with PSI.

## Maintenance

| Command               | Effect                                                         |
| --------------------- | -------------------------------------------------------------- |
| `nserv web status`    | Show the state of the service                                  |
| `nserv web logs`      | Follow the logs                                                |
| `nserv daemon status` | Show why the state of the games, their players or logs is lost |

`./install.sh` updates it with the rest of `nserv`, Traefik included.

The output of the last change of save is in `/var/lib/nserv/nserv-web.log`, and the one of the other
operations in `/var/lib/nserv/operations/`.

No certificate? See `docker logs nserv-proxy-traefik-1`.

## Settings

In `/etc/nserv/web.env`. Run `systemctl --user restart nserv-web` after a change: an operation in progress
continues.

| Variable       | Role                                                                                       |
| -------------- | ------------------------------------------------------------------------------------------ |
| `WEB_PASSWORD` | At least 12 characters. Changing it logs everyone out                                      |
| `WEB_ADDR`     | Listening address (`127.0.0.1:8090`). With a domain name, then run `./install.sh`          |
| `MONITOR_ADDR` | Address contacted every 5 s to test the network (`1.1.1.1:443`, Cloudflare). `off` to stop |

`DOMAIN` and `ACME_EMAIL` are in `/etc/nserv/proxy.env`. Run `./install.sh` after a change.
