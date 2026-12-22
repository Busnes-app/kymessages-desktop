#!/bin/bash
# screenshots.sh <folder> [krotri|ky]: draw every page at the two sizes the project checks, light
# and dark, from the build scripts/build.sh made. All four run at once.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p "$1"
out=$(cd "$1" && pwd)
KY_SDK_FILESYSTEM=$out scripts/sdk.sh env QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software QT_SCALE_FACTOR=1 LC_ALL=C.UTF-8 bash -c '
  for size in 1280x800 360x720; do for mode in light dark; do
    "build/$2/tests/screenshots" "$1" $size $mode & jobs+=($!)
  done; done
  for job in "${jobs[@]}"; do wait "$job" || exit 1; done' _ "$out" "${2:-krotri}"
