package session

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// remote is a key server that can be out of reach for what removes a device.
type remote struct {
	crypto.KeyServer
	mu   sync.Mutex
	away bool // for everything
	busy int  // how many more removals fail
}

func (r *remote) set(away bool, busy int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.away, r.busy = away, busy
}

func (r *remote) DeleteDevice(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy > 0 {
		r.busy--
		return &api.NetworkError{}
	}
	if r.away {
		return &api.NetworkError{}
	}
	return r.KeyServer.DeleteDevice(id)
}

func (r *remote) Master() (crypto.MasterAnswer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.away {
		return crypto.MasterAnswer{}, &api.NetworkError{}
	}
	return r.KeyServer.Master()
}

// Signing out without the server leaves a device to remove. That is remembered without anything else
// of the account, and the next device here removes it once it is verified.
func TestASignOutWithoutTheServerIsFinishedLater(t *testing.T) {
	old := retryFirst
	retryFirst = 10 * time.Millisecond
	t.Cleanup(func() { retryFirst = old })
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const origin = "https://127.0.0.1:1" // nothing answers there
	srv := memserver.NewChat(api.User{ID: "alice", Username: "alice"})
	keys := memserver.NewKeys()
	vault, dir := &MemoryVault{}, t.TempDir()
	start := func(u *ui) (*account, *remote) {
		t.Helper()
		s := saved{Origin: origin, Token: "a session token", Account: api.Account{ID: "alice", Username: "alice"}}
		kv, err := u.app.keep(&s)
		check(err)
		client, err := api.New(origin, "")
		check(err)
		far := &remote{KeyServer: keys.As("alice")}
		l := &account{saved: s, client: client.WithToken(s.Token), kv: kv}
		l.crypto, err = crypto.Open("alice", far, &store.Crypto{KV: kv})
		check(err)
		check(u.app.run(l, srv.As("alice")))
		u.wait("the keys on the server", func() bool { return u.saw("crypto") })
		return l, far
	}
	record := func() (k kept) {
		t.Helper()
		raw, err := vault.Load()
		check(err)
		if raw != "" {
			check(json.Unmarshal([]byte(raw), &k))
		}
		return k
	}
	devices := func() (listed, rows []string) {
		keys.Lock(func() {
			listed = slices.Clone(keys.Masters["alice"].DeviceList.DeviceIDs)
			for id := range keys.Devices["alice"] {
				rows = append(rows, id)
			}
		})
		return
	}

	u := newUI(t, vault, dir)
	l, far := start(u)
	var r struct {
		Key string `json:"recovery_key"`
	}
	u.call("setup", m{"reset": false}, &r)
	u.call("confirmSetup", nil, nil)
	gone := l.crypto.DeviceID()
	far.set(true, 0)
	u.call("signOut", nil, nil)

	raw, _ := vault.Load()
	if want := []retirement{{origin, "alice", gone}}; !slices.Equal(record().Retire, want) {
		t.Fatalf("the device to remove was not remembered: %s", raw)
	}
	if k := record(); k.Origin != "" || k.Token != "" || len(k.Key) != 0 || strings.Contains(raw, "token\":\"a") {
		t.Errorf("signing out kept more than the device to remove: %s", raw)
	}
	if left, _ := os.ReadDir(dir + "/accounts"); len(left) != 0 {
		t.Errorf("signing out left %v", left)
	}

	// Another start of the app, signed out, and a sign-in, which is not verified yet.
	u = newUI(t, vault, dir)
	check(u.app.Restore())
	if s := u.app.State(); s.SignedIn || s.Expired != nil {
		t.Fatalf("after signing out: %+v", s)
	}
	l, far = start(u)
	if len(record().Retire) != 1 || record().Token == "" {
		t.Fatal("signing in lost the device to remove, or itself")
	}
	if listed, rows := devices(); !slices.Contains(listed, gone) || len(rows) != 2 {
		t.Fatalf("listed %v, on the server %v", listed, rows)
	}
	far.set(false, 1)
	u.call("recover", m{"key": r.Key}, nil)
	u.wait("the removal", func() bool {
		_, rows := devices()
		return len(rows) == 1 && len(record().Retire) == 0
	})
	if listed, _ := devices(); !slices.Equal(listed, []string{l.crypto.DeviceID()}) {
		t.Errorf("on the signed list: %v", listed)
	}
	if k := record(); k.Token == "" || len(k.Key) == 0 {
		t.Error("the account is not saved any more")
	}
}

// A device whose session ended is remembered too, when its files make room for another account's or
// are erased.
func TestEveryWayOutRemembersTheDevice(t *testing.T) {
	vault := &MemoryVault{}
	u := newUI(t, vault, t.TempDir())
	device := func(user string) string {
		t.Helper()
		s := saved{Origin: "https://127.0.0.1:1", Account: api.Account{ID: user}}
		kv, err := u.app.keep(&s)
		if err != nil {
			t.Fatal(err)
		}
		c, err := crypto.Open(user, memserver.NewKeys().As(user), &store.Crypto{KV: kv})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.DeviceID()
	}
	want := []retirement{{"https://127.0.0.1:1", "alice", device("alice")}, {"https://127.0.0.1:1", "bob", device("bob")}}
	if s, err := u.app.load(); err != nil || s == nil {
		t.Fatal(err)
	} else {
		u.app.expired = s
	}
	u.call("signOut", nil, nil)
	again := newUI(t, vault, t.TempDir())
	if err := again.app.Restore(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.app.retire, want) {
		t.Errorf("remembered %v, want %v", again.app.retire, want)
	}
}
