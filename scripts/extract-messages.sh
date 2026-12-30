#!/bin/bash
# extract-messages.sh [--check]: write the translation template po/kymessages.pot from the app's
# texts, or with --check fail when it is out of date. Translations go in po/<language>/kymessages.po.
set -euo pipefail
cd "$(dirname "$0")/.."
keys=(--from-code=UTF-8 --add-comments --package-name=kymessages --no-location -ki18n:1 -ki18nc:1c,2 -ki18np:1,2 -ki18ncp:1c,2,3)
template() {
  xgettext --c++ --kde "${keys[@]}" -o - app/*.cpp
  echo "##"
  xgettext --language=JavaScript "${keys[@]}" -o - app/qml/*.qml
}
mkdir -p build
template | python3 -c '
import re, sys
seen, out = set(), []
for part in sys.stdin.read().split("##\n"):
    for entry in part.replace("charset=CHARSET", "charset=UTF-8").strip().split("\n\n"):
        entry = "\n".join(line for line in entry.split("\n") if not line.startswith("\"POT-Creation-Date"))
        key = re.sub(r"(?m)^#.*\n", "", entry)
        if key not in seen and not ("msgid \"\"\nmsgstr \"\"" in entry and out):
            seen.add(key)
            out.append(entry)
print("\n\n".join(out))' > build/kymessages.pot
if [ "${1:-}" = --check ]; then
  cmp build/kymessages.pot po/kymessages.pot || { echo "run scripts/extract-messages.sh" >&2; exit 1; }
else
  cp build/kymessages.pot po/kymessages.pot
fi
