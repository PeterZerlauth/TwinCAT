# Packaging — `ads-router`

Service and packaging artifacts for the AMS router (`cmd/ads-router`).
The router binds only unprivileged ports (TCP 48898, UDP 48899,
TLS 8016), so it runs as a normal user service — no root needed.

## Contents

| Path | Purpose |
|---|---|
| `config.json` | default zero-config JSON (every field optional) |
| `systemd/ads-router.service` | systemd **user** unit |
| `launchd/com.peterzerlauth.ads-router.plist` | macOS user agent |
| `aur/PKGBUILD`, `aur/.SRCINFO` | Arch Linux AUR package |
| `windows/ads-router.iss` | Windows installer (Inno Setup) |
| `ci/pacman-test.sh` | Arch build/lint/install script used by CI |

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
cd cmd/ads-router && go build .
sudo install -Dm755 ads-router /usr/local/bin/ads-router
sudo install -Dm644 ../../packaging/config.json /usr/local/etc/ads-router/config.json
```

Then copy `systemd/ads-router.service` to `/usr/lib/systemd/user/`
(or `~/.config/systemd/user/`) and adjust the `ExecStart` paths.

## macOS

Copy the plist to `~/Library/LaunchAgents/` and load it — the exact
commands are in the plist's header comment. Adjust the binary/config
paths in the plist if you installed elsewhere than `/usr/local`.

## Windows (service)

`ads-router.exe` runs as a native Windows service: automatic start on
boot, restart on crash, messages in the Windows Event Log. Install and
manage it from an **elevated** PowerShell or cmd:

```powershell
go build .                      # produces ads-router.exe
.\ads-router.exe -install       # register the service
.\ads-router.exe -start         # start it now
.\ads-router.exe -status        # running / stopped
.\ads-router.exe -stop
.\ads-router.exe -uninstall
```

The service runs with `config.json` next to the executable by default
and creates a zero-config default there on first start. To use another
file, pass `-config <file>` to `-install` (the absolute path is
embedded; the file must exist at install time). `-service` runs the
router under the service manager — mainly for debugging the install;
in a plain console it behaves like a foreground run.

For a persistent log file set `AmsRouter.Logging.File` in the service
config (e.g. `C:\ProgramData\ads-router\ads-router.log`). A Windows
service has no console, so this is the only way to capture the
router's operational records; the two startup lines go to the Windows
Event Log. The service starts automatically on boot and restarts on
crash.

## Windows installer (release pipeline)

`windows/ads-router.iss` is the Inno Setup script the release pipeline
compiles on a Windows runner (`.github/workflows/release.yml`,
`windows-installer` job). The resulting `ads-router-setup-<tag>.exe`
is attached to every GitHub release next to the per-platform archives
(hashes in `SHA256SUMS.txt`).

The installer needs admin rights, installs to `%ProgramFiles%\ADS
Router`, bundles the default `config.json` (user edits survive
upgrades) and offers an optional task to register and start the
Windows service from the section above; uninstalling removes the
service again.

To build it locally you need [Inno Setup 6](https://jrsoftware.org/isinfo.php):

```powershell
go build -o packaging\windows\ads-router.exe .\cmd\ads-router
iscc /DMyAppVersion=0.5.0 packaging\windows\ads-router.iss
```

## Packaging test pipeline

`.github/workflows/packaging.yml` is a **manual** workflow
(Actions → Packaging test → Run workflow, optional `version` input,
defaults to the `VERSION` file). It builds and validates every
package format, uploading each as a run artifact — nothing is
published:

| Job | Format | What it does |
|---|---|---|
| `deb` | `.deb` | fpm builds amd64 + arm64; lintian lints; `dpkg -i` smoke-install + file check |
| `rpm` | `.rpm` | fpm builds x86_64 + aarch64 (hyphens in the version become underscores); `rpm -ivh` smoke-install + file check |
| `pacman` | `.pkg.tar.zst` | `ci/pacman-test.sh` in an `archlinux:latest` container: makepkg against a tarball of the checked-out tree, namcap lint (errors fail), `pacman -U` + `ads-router -h` |
| `winget` | installer + manifest | compiles the Inno Setup installer, generates the winget-pkgs manifest trio (`PeterZerlauth.AdsRouter`) and validates it against the built installer's SHA256 |
| `macos` | `tar.gz` | darwin/arm64 + darwin/amd64 tarballs (binary + LICENSE), `plutil -lint` on the launchd plist, smoke-run of the native binary |

The winget job only *generates* the manifest; publishing it is a
manual PR to [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs)
(copy `dist/winget/manifests/p/PeterZerlauth/AdsRouter/<version>/`
and attach the installer to a GitHub release with the exact URL the
manifest references). Version grammars differ per format: winget
takes digits/dots only (`0.5.0-pre-20261223` → `0.5.0`), rpm turns
hyphens into underscores, deb keeps the raw version, and the PKGBUILD
strips dashes in `pkgver()`.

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