# Web interface

Controls `nserv` from a browser. It runs on the VPS, next to `nserv`. If it is down, the games keep
running and `nserv` still works over SSH.

- **Games**: see their state, start, stop, update.
- **Saves**: load, create, import, rename, download, restore, delete.
- **Logs**: see the last lines.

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

In `/etc/nserv/proxy.env`, `DOMAIN` and `ACME_EMAIL`. Run `./install.sh` after a change.

## Security

Whoever has the password controls the games and their saves: do not share it. After 5 wrong
passwords, an address is blocked for 15 minutes. The interface only listens on the VPS itself:
Traefik is the only way in.

## Development

The code is in `src/cmd/nserv-web/`: only the Go standard library, and [htmx](https://htmx.org)
2.0.11 (0BSD license) in `static/`. It only runs `nserv` commands, through `src/internal/nserv/`, which
the Discord bot also uses.

From `src/`, with Go 1.26:

```sh
go test ./...
../tests/install_test.sh
```

Releases contain the bot and the interface: see [bot/README.md](../bot/README.md#development).
