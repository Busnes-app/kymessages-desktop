#!/bin/bash
# check-drift.sh <KyMessages-Native checkout> [ref]: compare the files copied from the server with
# their source. A difference means the protocol moved: read the change before copying it again.
set -euo pipefail
src=${1:?usage: check-drift.sh <KyMessages-Native checkout> [ref]} ref=${2:-origin/main}
cd "$(dirname "$0")/.."
fail=0
check() { # check <server path> <our path>
  # The only change made here is the import path of the package under test.
  if ! diff -u <(git -C "$src" show "$ref:$1" | sed -E 's#"[^"]*/e2eeid"#"e2eeid"#') \
               <(sed -E 's#"[^"]*/e2eeid"#"e2eeid"#' "$2"); then
    echo "drift: $1" >&2; fail=1
  fi
}
for f in b64.go b64_test.go call.go e2eeid.go e2eeid_test.go safety_test.go testdata/vectors.json; do
  check "internal/e2eeid/$f" "core/e2eeid/$f"
done
check agent-skill/tests/trust_scenarios.json core/crypto/testdata/trust_scenarios.json
check agent-skill/tests/edit_versions.json core/crypto/testdata/edit_versions.json
exit $fail
