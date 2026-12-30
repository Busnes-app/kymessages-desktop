#!/bin/bash
# build.sh [krotri|ky] [cmake options]: build the app in the SDK, in build/<brand>, and run its
# UI tests. scripts/test-core.sh tests the core.
set -euo pipefail
cd "$(dirname "$0")/.."
brand=${1:-krotri}
scripts/sdk.sh bash -c 'set -e
  dir=$1; brand=$2; shift 2
  cmake -S . -B "$dir" -G Ninja -DKY_BRAND="$brand" "$@"
  cmake --build "$dir" -j 6 -- -k 0
  ctest --test-dir "$dir" -j 6 --output-on-failure' _ "build/$brand" "$brand" "${@:2}"
