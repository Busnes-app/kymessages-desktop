#!/bin/bash
# install-sdk.sh [flatpak-builder]: set up an Ubuntu CI machine with the KDE SDK the scripts use,
# and with flatpak-builder when asked.
set -euo pipefail
packages=(flatpak)
# flatpak-builder strips with elfutils, and reads the SVG icon for the metadata with librsvg.
[ "${1:-}" != flatpak-builder ] || packages+=(flatpak-builder elfutils librsvg2-common)
sudo apt-get update
sudo apt-get install -y --no-install-recommends "${packages[@]}"
flatpak remote-add --user --if-not-exists flathub https://flathub.org/repo/flathub.flatpakrepo
for try in 1 2 3 4; do # downloads fail now and then, and a retry goes on where the last one stopped
  if flatpak install --user -y --noninteractive flathub org.kde.Sdk//6.11 org.kde.Platform//6.11 \
    org.freedesktop.Sdk.Extension.golang//25.08 org.freedesktop.Sdk.Extension.rust-stable//25.08; then exit; fi
  sleep $((try * 20))
done
echo "could not install the SDK from Flathub" >&2
exit 1
