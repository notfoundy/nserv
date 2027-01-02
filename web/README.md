# Web interface

Controls `nserv` from a browser. It runs on the VPS, next to `nserv`. If it is down, the games keep
running and `nserv` still works over SSH.

- **Games**: see their state, start, stop, update.
- **Saves**: load, create, import, rename, download, restore, delete.
- **Logs**: see the last lines.
- **Monitoring**: find out why a game lags, see [below](#monitoring).

## Install on the VPS

For HTTPS access, first:

1. Create a DNS record for a domain name, such as `nserv.example.com`, to the IP address of the VPS.
2. Open the ports 80 and 443 (TCP) in the hosting provider's firewall. Nothing else may use them.

Then, as the user who runs `nserv`, run this and answer `y` when it offers the web interface:

```sh
./install.sh
```

It asks for the domain name and an e-mail for [Let's Encrypt](https://letsencrypt.org), which
provides the certificate, then starts the interface and Traefik. The password is generated in
`/etc/nserv/web.env`:

```sh
cat /etc/nserv/web.env
```

Rootless Podman cannot use the ports 80 and 443 by default: allow it with the
`net.ipv4.ip_unprivileged_port_start` sysctl.

### Without a domain name

Leave the domain name empty: nothing is exposed. On your computer, run this, then open
<http://localhost:8090>:

```sh
ssh -L 8090:localhost:8090 <user>@<VPS IP>
```

To add a domain name later, run `./install.sh` again.

## Monitoring

The interface measures the VPS and the active game every 5 seconds, even when no page is open. The last
24 hours are kept in memory: restarting the interface erases them. The charts show peaks, not averages,
which hide the short ones.

After a lag, look at what peaked at that time:

| Peak                                    | Meaning                                                                  |
| --------------------------------------- | ------------------------------------------------------------------------ |
| Busiest thread near 100%                | The game is limited by the speed of one core, even if the average is low |
| All cores near 100%                     | The VPS has too few cores                                                |
| Steal                                   | The hosting provider gives the CPU to other customers                    |
| Waiting for memory, swap                | The VPS lacks memory                                                     |
| Waiting for the disk                    | The disk is too slow, often while the game saves                         |
| Lost packets                            | The game is too busy to read what the players send                       |
| Connection to the internet, or failures | The network of the hosting provider                                      |
| Nothing                                 | Probably the connection of a player: ask if the others lag too           |

"Answer to Steam" only exists for Enshrouded. The "Waiting for" charts need a kernel with PSI. The speed
at which a game simulates its world (tick rate) is not measured.

To time connections, the interface connects to `1.1.1.1` (Cloudflare) every 5 seconds: see `MONITOR_ADDR`
below.

## Maintenance

| Command            | Effect                                                                  |
| ------------------ | ----------------------------------------------------------------------- |
| `nserv web update` | Install the latest release, or go back if it doesn't start, and Traefik |
| `nserv web status` | Show the state of the service                                           |
| `nserv web logs`   | Follow the logs                                                         |

To update `nserv` too, run `git pull && ./install.sh` in the repo: it also installs the latest release of the
interface.

The output of the last operation is in `/var/lib/nserv/nserv-web.log`. Restarting the interface does not
interrupt it.

No certificate? Look at the logs of Traefik: `docker logs nserv-proxy-traefik-1`.

## Settings

In `/etc/nserv/web.env`. Run `systemctl --user restart nserv-web` after a change.

| Variable       | Role                                                                                    |
| -------------- | --------------------------------------------------------------------------------------- |
| `WEB_PASSWORD` | Password, at least 12 characters. Changing it logs everyone out                         |
| `WEB_ADDR`     | Listening address (`127.0.0.1:8090`). Then run `./install.sh` if there is a domain name |
| `MONITOR_ADDR` | Address used to time connections (`1.1.1.1:443`), better without a name. `off` to disable |

In `/etc/nserv/proxy.env`, `DOMAIN` and `ACME_EMAIL`. Run `./install.sh` after a change.

## Security

Whoever has the password controls the games and their saves: do not share it. After 5 wrong
passwords, an address is blocked for 15 minutes. The interface only listens on the VPS itself:
Traefik is the only way in.

## Development

The code is in `src/cmd/nserv-web/`: only the Go standard library, and [htmx](https://htmx.org)
2.0.11 (0BSD license) in `static/`. It only runs `nserv` commands, through `src/internal/nserv/`, which
the Discord bot also uses. The measures are in `src/internal/metrics/`, which reads `/proc`.

From `src/`, with Go 1.26:

```sh
go test ./...
../tests/install_test.sh
```

Releases contain the bot and the interface: see [bot/README.md](../bot/README.md#development).
