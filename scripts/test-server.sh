#!/bin/bash
# test-server.sh <KyMessages-Native source> [--tls] [--run <command>]: test against the real server.
#
# Builds the server from its source, runs it on loopback with throwaway data and push relays off,
# adds three accounts, runs core/session's server tests as the Ky test build, and removes the data.
# With --tls the server is behind https with a throwaway certificate that only this run trusts, and
# the tests run as the Krotri build, which has no test path.
# With --run it runs a command instead, with KY_TEST_SERVER and KY_TEST_PASSWORD set.
# Needs go, python3, openssl for --tls, and a built native library (scripts/test-core.sh builds it).
set -euo pipefail
src=$(cd "${1:?usage: test-server.sh <KyMessages-Native source> [--tls] [--run <command>]}" && pwd)
shift
tls=
if [ "${1:-}" = --tls ]; then tls=1; shift; fi
cd "$(dirname "$0")/.."
# Not /tmp: the data belongs in a folder that only this user can write to.
tmp=${TMPDIR:-$HOME/.cache/kychat-tmp}
mkdir -p "$tmp"
work=$(mktemp -d "$tmp/kychat-server.XXXXXX")
pid= front=
cleanup() { [ -z "$front" ] || kill "$front" 2>/dev/null || true; [ -z "$pid" ] || { kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; }; rm -rf "$work"; }
trap cleanup EXIT
bin=${KY_SERVER_BIN:-$work/server}
[ -n "${KY_SERVER_BIN:-}" ] || (cd "$src" && CGO_ENABLED=0 go build -o "$bin" ./cmd/server)
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }
port=$(free_port)
secret() { python3 -c 'import secrets; print(secrets.token_hex(32))'; }
password="Test-$(secret | cut -c1-20)"
export KY_TEST_PASSWORD=$password KY_TEST_SERVER=http://127.0.0.1:$port
if [ -n "$tls" ]; then
  new=(openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -sha256 -nodes -days 1)
  "${new[@]}" -subj "/CN=test CA" -keyout "$work/ca.key" -out "$work/ca.pem" 2>/dev/null
  "${new[@]}" -subj /CN=localhost -addext subjectAltName=DNS:localhost -addext basicConstraints=critical,CA:FALSE \
    -CA "$work/ca.pem" -CAkey "$work/ca.key" -keyout "$work/tls.key" -out "$work/tls.pem" 2>/dev/null
  tls_port=$(free_port)
  python3 scripts/tls-front.py "$tls_port" "$port" "$work" & front=$!
  export KY_TEST_SERVER=https://localhost:$tls_port SSL_CERT_FILE=$work/ca.pem
fi
run() {
  env -i PATH="$PATH" HOME="$work" TMPDIR="$work" KY_PORT="$port" KY_HOST=127.0.0.1 KY_ENV=development KY_APP_NAME=KyMessages \
    KY_APP_URL="$KY_TEST_SERVER" KY_ADMIN_USERNAME=alice KY_ADMIN_PASSWORD="$password" KY_SESSION_SECRET="$session" \
    KY_ENCRYPTION_KEY="$encryption" KY_DB_DRIVER=sqlite KY_DATA_DIR="$work/data" KY_BACKUP_DIR= KY_SSO_ENABLED=false \
    KY_PUSH_ENABLED=false PUSH_RELAY_URL= APNS_RELAY_URL= "$bin" >>"$work/log" 2>&1 &
  pid=$!
  for _ in $(seq 100); do
    curl -fsS -o /dev/null "$KY_TEST_SERVER/readyz" 2>/dev/null && return
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.2
  done
  echo "the server did not start:" >&2; tail -20 "$work/log" >&2; exit 1
}
session=$(secret) encryption=$(secret)
mkdir "$work/data"
run
kill "$pid"; wait "$pid" 2>/dev/null || true
# A fresh server has one operator account, and gives the rest to a directory. Copy it to get people.
python3 - "$work/data/ky_server.db" <<'P'
import pathlib, sqlite3, sys
db = sqlite3.connect(pathlib.Path(sys.argv[1]).as_uri() + "?mode=rw", uri=True)
db.execute("UPDATE users SET must_change_password = 0")
cols = [r[1] for r in db.execute("PRAGMA table_info(users)")]
row = dict(zip(cols, db.execute("SELECT %s FROM users WHERE username = 'alice'" % ",".join(cols)).fetchone()))
for name in ("bob", "carol", "dave"):
    new = dict(row, id="usr_test_" + name, username=name, display_name=name.capitalize(), role="user", must_change_password=int(name == "dave"))
    if new.get("email"): new["email"] = name + "@example.invalid"
    db.execute("INSERT INTO users (%s) VALUES (%s)" % (",".join(cols), ",".join("?" * len(cols))), [new[c] for c in cols])
db.commit()
P
run
if [ "${1:-}" = --run ]; then
  test=("${@:2}")
else
  tags=ky,kylocaltest
  [ -z "$tls" ] || tags=krotri
  test=(go -C core test -count=1 -tags "$tags" -run TestServer ./session)
fi
"${test[@]}" || { echo "--- server log" >&2; grep -v '"level":"INFO"' "$work/log" | tail -20 >&2; exit 1; }
