# Copied, not ours to edit

`b64.go`, `call.go`, `e2eeid.go`, their tests and `testdata/vectors.json` are byte copies of
`KyMessages-Native/internal/e2eeid` at `936795b4de245bd440e118ef716ebd18e221c099` (the `SERVER` pin in `.github/workflows/ci.yml`). The server and
the web client run this same code. Only the import path in the `_test.go` files differs, because
the original package is internal to the server's module.

A format change starts in KyMessages-Native. Copy it here, then run `scripts/check-drift.sh`,
which compares these files (and `trust_scenarios.json` and `edit_versions.json` in `core/crypto/testdata/`) with a checkout.
