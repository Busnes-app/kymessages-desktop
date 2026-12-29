package session

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// again is how a test signs in, asks the server for keys, and waits for it to end the old session.
type again struct {
	signIn func(*ui)
	keys   func(*account) crypto.KeyServer
	ended  func(*ui)
}

// A sign-out takes the device off the server, and then the keyring refuses, so the account's files
// stay. The same person signs in again, at once or after a restart: this is a new device, which asks
// to be verified, and what was kept is still there. lifted: the keyring works again before the restart.
func signInAgain(t *testing.T, how again, restart, lifted bool) {
	vault, dir := &brittle{}, t.TempDir()
	u := newUI(t, vault, dir)
	how.signIn(u)
	type status struct {
		State        string
		Device       string `json:"device_id"`
		Reregistered bool
	}
	now := func() (s status) {
		t.Helper()
		u.call("cryptoStatus", nil, &s)
		return s
	}
	// The devices on the signed list, and those the server has.
	devices := func() (listed, rows []string) {
		t.Helper()
		l, err := u.app.account()
		if err != nil {
			t.Fatal(err)
		}
		own, err := how.keys(l).Master()
		if err != nil || own.Master == nil {
			t.Fatal(own, err)
		}
		all, err := how.keys(l).QueryKeys([]string{l.Account.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range all.Devices[l.Account.ID] {
			rows = append(rows, d.DeviceID)
		}
		return own.Master.DeviceList.DeviceIDs, rows
	}

	var made struct {
		Key string `json:"recovery_key"`
	}
	u.call("setup", m{"reset": now().State != "none"}, &made)
	u.call("confirmSetup", nil, nil)
	old := now()
	if listed, rows := devices(); old.State != "verified" || !slices.Contains(listed, old.Device) || !slices.Contains(rows, old.Device) {
		t.Fatalf("after setup: %+v, listed %v, on the server %v", old, listed, rows)
	}
	var room Room
	u.call("createChannel", m{"name": fmt.Sprint("kept-", time.Now().UnixNano()), "private": true}, &room)
	u.call("send", m{"room": room.ID, "text": "before signing out"}, nil)
	u.shows(room.ID, "before signing out")

	vault.at = "refused"
	if err := u.try("signOut", nil, nil); err == nil {
		t.Fatal("signed out with a keyring that refuses")
	}
	if lifted {
		vault.at = ""
	}
	if restart {
		u.app.Quit()
		u = newUI(t, vault, dir)
		u.call("restore", nil, nil)
		how.ended(u)
	}
	if s := u.app.State(); s.SignedIn || s.Expired == nil {
		t.Fatalf("after the refusal: %+v", s)
	}
	vault.at = ""
	if left, _ := os.ReadDir(dir + "/accounts"); len(left) != 1 {
		t.Fatalf("the files did not stay: %v", left)
	}

	u.mu.Lock()
	u.events = nil // the sign-in waits for its own
	u.mu.Unlock()
	how.signIn(u)
	fresh := now()
	if fresh.State != "unverified" || !fresh.Reregistered || fresh.Device == old.Device {
		t.Fatalf("signed in again as %+v, after %+v", fresh, old)
	}
	if s := u.app.State(); !s.SignedIn || s.MemoryOnly || s.Expired != nil {
		t.Errorf("signed in again: %+v", s)
	}
	if listed, rows := devices(); slices.Contains(listed, old.Device) || slices.Contains(rows, old.Device) ||
		slices.Contains(listed, fresh.Device) || !slices.Contains(rows, fresh.Device) {
		t.Errorf("before the check: listed %v, on the server %v, was %s and is %s", listed, rows, old.Device, fresh.Device)
	}
	u.shows(room.ID, "before signing out")
	if err := u.try("send", m{"room": room.ID, "text": "x"}, nil); err == nil || Describe(err).Code != "verify" {
		t.Errorf("before the check it sent: %v", err)
	}

	u.call("recover", m{"key": made.Key}, nil)
	if s := now(); s.State != "verified" || s.Device != fresh.Device {
		t.Fatalf("after the recovery key: %+v", s)
	}
	u.call("send", m{"room": room.ID, "text": "after signing in again"}, nil)
	u.shows(room.ID, "after signing in again")
	if p := u.page(room.ID).Messages; len(p) != 2 || p[0].Body != "before signing out" || !p[0].Vouched {
		t.Errorf("the chat has %+v", p)
	}
	if listed, rows := devices(); slices.Contains(listed, old.Device) || slices.Contains(rows, old.Device) ||
		!slices.Contains(listed, fresh.Device) || !slices.Contains(rows, fresh.Device) {
		t.Errorf("after it: listed %v, on the server %v, was %s and is %s", listed, rows, old.Device, fresh.Device)
	}
	if u.saw("error") || u.saw("ended") {
		u.mu.Lock()
		t.Errorf("signing in again said %v", u.events)
		u.mu.Unlock()
	}
	// Nothing is left to do for the old device, and the account is an ordinary saved one again.
	raw, _ := vault.Load()
	var k kept
	if err := json.Unmarshal([]byte(raw), &k); err != nil || k.Token == "" || len(k.Retire) != 0 {
		t.Errorf("the keyring has %v, a session %v, and %v to remove", err, k.Token != "", k.Retire)
	}
	u.call("signOut", nil, nil)
	if left, _ := os.ReadDir(dir + "/accounts"); len(left) != 0 {
		t.Errorf("signing out left %v", left)
	}
}

func TestSignInAgainAfterARefusedSignOut(t *testing.T) {
	const origin = "https://127.0.0.1:1" // nothing answers there: the servers below are in memory
	for name, restart := range map[string]bool{"at once": false, "after a restart": true} {
		t.Run(name, func(t *testing.T) {
			srv, keys := memserver.NewChat(api.User{ID: "alice", Username: "alice"}), memserver.NewKeys()
			signInAgain(t, again{
				signIn: func(u *ui) {
					t.Helper()
					s := saved{Origin: origin, Token: "a session token", Account: api.Account{ID: "alice", Username: "alice"}}
					kv, err := u.app.keep(&s)
					if err != nil || kv == nil {
						t.Fatal(kv, err)
					}
					client, err := api.New(origin, "")
					if err != nil {
						t.Fatal(err)
					}
					l := &account{saved: s, client: client.WithToken(s.Token), kv: kv}
					if l.crypto, err = crypto.Open("alice", keys.As("alice"), &store.Crypto{KV: kv}); err != nil {
						t.Fatal(err)
					}
					if err := u.app.run(l, srv.As("alice")); err != nil {
						t.Fatal(err)
					}
					u.wait("the device to register", func() bool { return u.saw("crypto") })
				},
				keys: func(*account) crypto.KeyServer { return keys.As("alice") },
				ended: func(u *ui) {
					l, err := u.app.account()
					if err != nil {
						t.Fatal(err)
					}
					u.app.end(l, api.SessionRevoked) // what a server says of a session that was signed out
				},
			}, restart, false)
		})
	}
}

func TestServerSignInAgainAfterARefusedSignOut(t *testing.T) {
	server(t)
	for name, way := range map[string]struct{ restart, lifted bool }{"at once": {}, "after a restart": {restart: true}, "after a restart with a keyring that works": {true, true}} {
		t.Run(name, func(t *testing.T) {
			signInAgain(t, again{
				signIn: func(u *ui) { u.signIn("carol") },
				keys:   func(l *account) crypto.KeyServer { return api.Keys{Client: l.client} },
				ended:  func(u *ui) { u.wait("the old session to end", func() bool { return !u.app.State().SignedIn }) },
			}, way.restart, way.lifted)
		})
	}
}
