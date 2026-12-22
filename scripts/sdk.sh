#!/bin/bash
# sdk.sh <cmd...>: run a command in org.kde.Sdk 6.11 with its Go and Rust extensions, using the
# usual persistent Go and Cargo caches. FLATPAK_USER_DIR picks the Flatpak installation.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
# Not /tmp: the sandbox has its own, which others may write to, and the test server refuses that.
tmp=${TMPDIR:-$HOME/.cache/kychat-tmp}
mkdir -p "$tmp" "$HOME/go/pkg/mod" "$HOME/.cargo/registry" "$HOME/.cache/go-build"
exec flatpak run --user --devel --share=network \
  --filesystem="$root" --filesystem="$tmp" ${KY_SDK_FILESYSTEM:+--filesystem="$KY_SDK_FILESYSTEM"} \
  --filesystem="$HOME/go/pkg/mod" --filesystem="$HOME/.cargo/registry" --filesystem="$HOME/.cache/go-build" \
  --env=PATH=/app/bin:/usr/bin:/usr/lib/sdk/golang/bin:/usr/lib/sdk/rust-stable/bin \
  --env=GOMODCACHE="$HOME/go/pkg/mod" --env=GOCACHE="$HOME/.cache/go-build" \
  --env=CARGO_HOME="$HOME/.cargo" --env=GOTOOLCHAIN=local --env=GOFLAGS=-trimpath --env=TMPDIR="$tmp" \
  --cwd="$PWD" --command="$1" org.kde.Sdk//6.11 "${@:2}"
