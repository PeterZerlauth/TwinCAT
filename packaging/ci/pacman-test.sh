#!/bin/bash
# Build the AUR PKGBUILD inside an Arch Linux container and
# smoke-install the result. The packaging.yml workflow stages
# /build with TwinCAT.tar.gz (the checked-out tree, via git
# archive) and a PKGBUILD whose source line points at that
# tarball, so the test builds exactly the tree under test.
#
# Run inside archlinux:latest with the repo mounted at /src:
#   bash /src/packaging/ci/pacman-test.sh
set -euo pipefail

cd /build
# fakeroot + debugedit: the two makepkg demands beyond makedepends.
pacman -Sy --noconfirm git go namcap fakeroot debugedit

# makepkg refuses to build as root, so build as a normal user.
useradd -m builder
chown -R builder:builder /build
su builder -c 'cd /build && makepkg --noconfirm'

# namcap lint: errors (E:) fail the job, warnings (W:) inform.
namcap ads-router-*.pkg.tar.zst > namcap.log 2>&1 || true
cat namcap.log
if grep -qE '^E:' namcap.log; then
  echo "namcap reported errors" >&2
  exit 1
fi

# Smoke-install in the container and verify the binary runs.
pacman -U --noconfirm ads-router-*.pkg.tar.zst
ads-router -h
pacman -Q ads-router