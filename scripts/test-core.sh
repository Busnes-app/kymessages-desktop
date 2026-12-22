#!/bin/bash
# test-core.sh [go test args]: build the vodozemac library and run the core's tests, in the SDK.
# Independent packages run at the same time, with the race detector. The packages that differ
# between builds run as the Krotri build and as the Ky build. The Ky test build, which may reach a
# loopback server, is only checked here.
set -euo pipefail
cd "$(dirname "$0")/.."
scripts/sdk.sh bash -c 'set -e
  cargo build -q --release --locked -j6 --manifest-path native/kymessages-crypto/Cargo.toml
  cd core && test -z "$(gofmt -l .)"
  go vet ./... && go vet -tags ky ./... && go vet -tags ky,kylocaltest ./...
  go test -race -p 6 "$@" ./...
  go test -race -p 6 -tags ky "$@" ./api ./session
  if go vet -tags kylocaltest ./session 2>/dev/null; then echo "the Krotri build took the test tag" >&2; exit 1; fi' _ "$@"
