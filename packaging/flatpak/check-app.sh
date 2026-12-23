#!/bin/bash
# check-app.sh <krotri|ky> <build folder> <repository>: fail unless flatpak-builder made that app and
# the repository holds no other. An update replaces the app a person already has, so whoever
# publishes one runs this on what goes out. The names are written out here on purpose.
set -euo pipefail
case $1 in
krotri) id=com.krotri.chat name='Krotri Chat' executable=krotri-chat ;;
ky) id=com.kysecurity.chat name=KyMessages executable=kymessages ;;
*) echo "usage: check-app.sh <krotri|ky> <build folder> <repository>" >&2; exit 1 ;;
esac
fail() { echo "not $name ($id): $*" >&2; exit 1; }
grep -qx "name=$id" "$2/metadata" || fail "$2 has another ID"
grep -qx "command=$executable" "$2/metadata" || fail "$2 starts another program"
grep -qx "Name=$name" "$2/export/share/applications/$id.desktop" || fail "$2 has another name"
[ "$(ls "$2/export/share/applications")" = "$id.desktop" ] || fail "$2 has other desktop entries"
[ "$(ls "$3/refs/heads/app")" = "$id" ] || fail "$3 holds $(ls "$3/refs/heads/app" | xargs)"
