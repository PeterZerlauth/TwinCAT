# Packaging — `ads-router`

Service and packaging artifacts for the AMS router (`cmd/router`).
The router binds only unprivileged ports (TCP 48898, UDP 48899,
TLS 8016), so it runs as a normal user service — no root needed.

## Contents

| Path | Purpose |
|---|---|
| `config.json` | default zero-config JSON (every field optional) |
| `systemd/ads-router.service` | systemd **user** unit |
| `launchd/com.peterzerlauth.ads-router.plist` | macOS user agent |
| `aur/PKGBUILD`, `aur/.SRCINFO` | Arch Linux AUR package |

## Arch Linux (AUR)

Build and install locally from a checkout:

```bash
cd packaging/aur
makepkg -si
```

The package installs `/usr/bin/ads-router`,
`/etc/ads-router/config.json` and
`/usr/lib/systemd/user/ads-router.service`. Enable it:

```bash
systemctl --user enable --now ads-router
```

Publishing (once, from an AUR account): commit `PKGBUILD` plus the
`.SRCINFO` generated with `makepkg --printsrcinfo` to the AUR git for
`ads-router`; users then install with `paru -S ads-router` (or
`makepkg -si` themselves). The PKGBUILD is a VCS package tracking the
`main` branch; `pkgver()` refreshes the version from the repo's
`VERSION` file. Once release tags are cut, pin `#tag=<tag>` instead.

## Any distro (manual)

```bash
cd cmd/router && go build -o router .
sudo install -Dm755 router /usr/local/bin/ads-router
sudo install -Dm644 ../../packaging/config.json /usr/local/etc/ads-router/config.json
```

Then copy `systemd/ads-router.service` to `/usr/lib/systemd/user/`
(or `~/.config/systemd/user/`) and adjust the `ExecStart` paths.

## macOS

Copy the plist to `~/Library/LaunchAgents/` and load it — the exact
commands are in the plist's header comment. Adjust the binary/config
paths in the plist if you installed elsewhere than `/usr/local`.

## Configuration

The shipped config is zero-config: TCP 48898, UDP 48899 (broadcast
discovery + ADDROUTE), TLS 8016 (bound only when `Tls` is set), client
port pool 30000–30127, NetId derived from the host. `router -h` prints
the full config schema. Route dial failures are not fatal: routes
re-dial on use.

## Firewall

Allow **TCP 48898** and **UDP 48899** inbound so other machines can
reach the router and answer broadcast searches.

## Interim (no service manager)

`internal/Makefile` wraps background start/stop with SIGTERM shutdown:

```bash
make -C internal start   # background, terminal stays free
make -C internal stop    # clean shutdown
make -C internal logs    # follow the log
```