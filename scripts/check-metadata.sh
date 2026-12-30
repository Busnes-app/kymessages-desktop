#!/bin/bash
# check-metadata.sh: validate the desktop entry, the AppStream metadata and the Flatpak manifest of
# both apps, and that each has exactly its own names. The names are written out here on purpose:
# they are fixed from the first release, and packaging/app-id.json must not change unnoticed.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(sed -n 's/^project(kymessages VERSION \([0-9.]*\).*/\1/p' CMakeLists.txt)
check() { # brand, ID, executable, name
  local out=build/metadata-$1
  rm -rf "$out"
  cmake -DKY_BRAND_OUT="$out" -DKY_BRAND="$1" -DKY_VERSION="$version" -P packaging/brand/brand.cmake
  local files; files=$(cd "$out" && LC_ALL=C ls | xargs)
  [ "$files" = "$2.desktop $2.metainfo.xml $2.yaml $3.notifyrc" ] || { echo "$1 is $2, but its files are: $files" >&2; exit 1; }
  desktop-file-validate "$out/$2.desktop"
  appstreamcli validate --no-net "$out/$2.metainfo.xml"
  has() { grep -qxF -e "$2" "$out/$1" || { echo "$out/$1 does not say: $2" >&2; exit 1; }; }
  for line in "Name=$4" "Exec=$3" "Icon=$2" 'X-Purism-FormFactor=Workstation;Mobile;'; do has "$2.desktop" "$line"; done
  for line in "  <id>$2</id>" "  <name>$4</name>" "  <launchable type=\"desktop-id\">$2.desktop</launchable>" "  <developer id=\"${2%.*}\">"; do has "$2.metainfo.xml" "$line"; done
  for line in "app-id: $2" "command: $3" "      - -DKY_BRAND=$1"; do has "$2.yaml" "$line"; done
  for line in "IconName=$2" "DesktopEntry=$2" "Name=$4"; do has "$3.notifyrc" "$line"; done
  if grep -r "@KY_" "$out"; then exit 1; fi
}
check krotri com.krotri.chat krotri-chat 'Krotri Chat'
check ky com.kysecurity.chat kymessages KyMessages
# Neither says the other's names. (The Krotri description names the KyMessages server.)
if grep -r 'com\.kysecurity\|Exec=kymessages' build/metadata-krotri || grep -ri krotri build/metadata-ky; then exit 1; fi
# The app itself never spells an ID out: app-id.json is the one place.
if grep -rE 'com[._/](kysecurity|krotri)' app core packaging CMakeLists.txt --exclude=app-id.json --exclude='*_test.go' --exclude=check-app.sh --exclude='.build-*'; then
  echo "take the ID from packaging/app-id.json" >&2
  exit 1
fi
