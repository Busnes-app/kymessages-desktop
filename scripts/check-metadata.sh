#!/bin/bash
# check-metadata.sh: validate the desktop entry and the AppStream metadata of both brands, and
# that the brand changes names only, never an identifier.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(sed -n 's/^project(kymessages VERSION \([0-9.]*\).*/\1/p' CMakeLists.txt)
for brand in krotri ky; do
  out=build/metadata-$brand
  cmake -DKY_BRAND_OUT="$out" -DKY_BRAND=$brand -DKY_VERSION="$version" -P packaging/brand/brand.cmake
  desktop-file-validate "$out/com.kysecurity.chat.desktop"
  appstreamcli validate --no-net "$out/com.kysecurity.chat.metainfo.xml"
  grep -qx 'X-Purism-FormFactor=Workstation;Mobile;' "$out/com.kysecurity.chat.desktop"
  grep -hE '^(Exec|Icon)=|<id>|desktop-id' "$out"/com.* > "$out/ids"
  if grep -r "@KY_" "$out"; then exit 1; fi
done
cmp build/metadata-krotri/ids build/metadata-ky/ids
grep -qx 'Name=Krotri Chat' build/metadata-krotri/com.kysecurity.chat.desktop
grep -qx 'Name=KyMessages' build/metadata-ky/com.kysecurity.chat.desktop
