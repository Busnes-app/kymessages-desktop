#!/bin/bash
# build.sh <file.flatpak>: build the bundle for this machine's architecture. KY_BRAND=ky builds
# the self-hosted brand. Needs flatpak and org.flatpak.Builder; FLATPAK_USER_DIR picks the
# Flatpak installation.
set -euo pipefail
out=$(realpath "${1:?usage: build.sh <file.flatpak>}")
cd "$(dirname "$0")/../.."
root=$PWD
brand=${KY_BRAND:-krotri}
case $brand in krotri | ky) ;; *) echo "KY_BRAND must be krotri or ky" >&2; exit 1 ;; esac
# Beside the original, for its relative paths. Git ignores it.
manifest=packaging/flatpak/.build-$brand.yaml
sed "s/-DKY_BRAND=krotri/-DKY_BRAND=$brand/" packaging/flatpak/com.kysecurity.chat.yaml > "$manifest"
grep -q -e "-DKY_BRAND=$brand\$" "$manifest"
builder=(flatpak-builder)
if ! command -v flatpak-builder >/dev/null; then
  # Not its default command: that is a wrapper which resets FLATPAK_USER_DIR.
  # Inside the sandbox flatpak would look for the SDK somewhere else, so always say where it is.
  dir=${FLATPAK_USER_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/flatpak}
  builder=(flatpak run --user --filesystem="$root" --env=FLATPAK_USER_DIR="$dir" --filesystem="$dir" --command=flatpak-builder org.flatpak.Builder)
fi
mkdir -p repo
"${builder[@]}" --user --force-clean --disable-rofiles-fuse --jobs=6 --repo=repo/"$brand" build/flatpak-"$brand" "$manifest"
flatpak build-bundle --runtime-repo=https://flathub.org/repo/flathub.flatpakrepo repo/"$brand" "$out" com.kysecurity.chat
