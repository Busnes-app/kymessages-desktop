package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// brittle is a Vault under which the app ends, or which refuses, at the next Save.
type brittle struct {
	MemoryVault
	at string
}

func (b *brittle) Save(raw string) error {
	switch b.at {
	case "before":
		panic("the app ended")
	case "after":
		_ = b.MemoryVault.Save(raw)
		panic("the app ended")
	case "refused":
		return errors.New("the Secret Service refuses")
	}
	return b.MemoryVault.Save(raw)
}

// Clear is one more write.
func (b *brittle) Clear() error { return b.Save("") }

// Another account takes the place of the saved one. Wherever that stops, the next start has the old
// account with its files, or the note of its device.
func TestAnotherAccountNeverLosesTheOldDevice(t *testing.T) {
	const origin = "https://127.0.0.1:1"
	account := func(user string) *saved { return &saved{Origin: origin, Account: api.Account{ID: user}} }
	for _, at := range []string{"before", "refused", "after", ""} {
		t.Run("ends "+at, func(t *testing.T) {
			vault, dir := &brittle{}, t.TempDir()
			device := func(kv store.KV, user string) string {
				t.Helper()
				c, err := crypto.Open(user, memserver.NewKeys().As(user), &store.Crypto{KV: kv})
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				return c.DeviceID()
			}
			u := newUI(t, vault, dir)
			kv, err := u.app.keep(account("alice"))
			if err != nil {
				t.Fatal(err)
			}
			old := device(kv, "alice")

			vault.at = at
			func() {
				defer func() {
					if r := recover(); (r != nil) != (at == "before" || at == "after") {
						t.Errorf("ended with %v", r)
					}
				}()
				kv, err := u.app.keep(account("bob"))
				if err != nil || (kv == nil) != (at == "refused") {
					t.Errorf("kept %v, %v", kv, err)
				}
			}()
			vault.at = ""

			u = newUI(t, vault, dir)
			if err := u.app.Restore(); err != nil {
				t.Fatal(err)
			}
			has := u.app.expired
			if has == nil {
				t.Fatal("no account after the restart")
			}
			if at == "before" || at == "refused" {
				if kv, err = u.app.keep(account("alice")); err != nil || kv == nil {
					t.Fatal(kv, err)
				}
				if now := device(kv, "alice"); has.Account.ID != "alice" || now != old {
					t.Errorf("kept the account of %s, with device %s, want alice's %s", has.Account.ID, now, old)
				}
				return
			}
			if want := []retirement{{origin, "alice", old}}; has.Account.ID != "bob" || !slices.Equal(u.app.retire, want) {
				t.Errorf("kept the account of %s and remembered %v, want bob and %v", has.Account.ID, u.app.retire, want)
			}
			if kv, err = u.app.keep(account("bob")); err != nil || kv == nil {
				t.Fatal(kv, err)
			}
			device(kv, "bob")
			if _, err := os.Stat(u.app.accountDir(origin, "alice")); at == "" && !os.IsNotExist(err) {
				t.Errorf("the old account's files stay: %v", err)
			}
		})
	}
}

// An account leaves in one of these ways. While the keyring does not take the note of its device, its
// files stay, and leaving can be tried again, at once or after a restart.
func TestFilesStayUntilTheNoteIsSaved(t *testing.T) {
	const origin = "https://127.0.0.1:1" // nothing answers there
	leave := map[string]func(*ui) error{
		"signing out": func(u *ui) error { return u.try("signOut", nil, nil) },
		"revoked": func(u *ui) error {
			l, err := u.app.account()
			if err != nil {
				return u.try("signOut", nil, nil) // the second try in the same run
			}
			u.app.end(l, api.SessionRevoked)
			if u.saw(`ended "This device was signed out from another device, so its messages were removed."`) {
				return nil
			}
			return errors.New("its messages are said to be still here")
		},
		"expired": func(u *ui) error { return u.try("signOut", nil, nil) },
		"ended here, then signing out": func(u *ui) error {
			if l, err := u.app.account(); err == nil {
				u.app.end(l, api.SessionEnded)
				if u.app.State().Expired == nil {
					return ErrSignedOut
				}
			}
			return u.try("signOut", nil, nil)
		},
	}
	for way, leave := range leave {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restart %v", way, restart), func(t *testing.T) {
				vault, dir := &brittle{}, t.TempDir()
				files := func() (names []string) {
					_ = filepath.WalkDir(dir+"/accounts", func(path string, d os.DirEntry, err error) error {
						// A write still in progress elsewhere has its own short-lived "tmp-" file.
						if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), "tmp-") {
							names = append(names, path)
						}
						return nil
					})
					return
				}
				record := func() (k kept) {
					raw, _ := vault.Load()
					_ = json.Unmarshal([]byte(raw), &k)
					return
				}
				u := newUI(t, vault, dir)
				s := saved{Origin: origin, Account: api.Account{ID: "alice", Username: "alice"}}
				if way != "expired" {
					s.Token = "a session token"
				}
				kv, err := u.app.keep(&s)
				if err != nil {
					t.Fatal(err)
				}
				c, err := crypto.Open("alice", memserver.NewKeys().As("alice"), &store.Crypto{KV: kv})
				if err != nil {
					t.Fatal(err)
				}
				device := c.DeviceID()
				c.Close()
				if err := u.app.Restore(); err != nil {
					t.Fatal(err)
				}

				before := files()
				vault.at = "refused"
				if err := leave(u); err == nil || errors.Is(err, ErrSignedOut) {
					t.Errorf("with a keyring that refuses: %v", err)
				}
				if st := u.app.State(); st.SignedIn || st.Expired == nil {
					t.Errorf("no account to try again with: %+v", st)
				}
				for _, f := range before {
					if _, err := os.Stat(f); err != nil {
						t.Errorf("a file went before the note was saved: %v", err)
					}
				}
				if k := record(); len(before) == 0 || k.Account.ID != "alice" || !slices.Equal(k.Key, s.Key) {
					t.Fatalf("%d files, and the keyring has %+v", len(before), k)
				}
				vault.at = ""
				if restart {
					u.app.Quit()
					u = newUI(t, vault, dir)
					if err := u.app.Restore(); err != nil {
						t.Fatal(err)
					}
				}
				if err := leave(u); err != nil {
					t.Errorf("the second try: %v", err)
				}
				if left := files(); len(left) != 0 {
					t.Errorf("left %v", left)
				}
				if k := record(); k.Origin != "" || len(k.Key) != 0 || !slices.Equal(k.Retire, []retirement{{origin, "alice", device}}) {
					t.Errorf("the keyring has %+v, want only the note of %s", k, device)
				}
				if st := u.app.State(); st.SignedIn || st.Expired != nil {
					t.Errorf("after it: %+v", st)
				}
			})
		}
	}
}

// An account whose files cannot be read now is not erased or replaced: its device is not known. One
// whose files are damaged is, as they will never be readable.
func TestFilesThatCannotBeReadNowStay(t *testing.T) {
	const origin = "https://127.0.0.1:1"
	vault, dir := &MemoryVault{}, t.TempDir()
	u := newUI(t, vault, dir)
	alice := saved{Origin: origin, Account: api.Account{ID: "alice"}}
	kv, err := u.app.keep(&alice)
	if err != nil {
		t.Fatal(err)
	}
	c, err := crypto.Open("alice", memserver.NewKeys().As("alice"), &store.Crypto{KV: kv})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	folder := u.app.accountDir(origin, "alice")
	each := func(f func(path string) error) {
		t.Helper()
		list, err := os.ReadDir(folder)
		if err != nil || len(list) == 0 {
			t.Fatal(len(list), err)
		}
		for _, e := range list {
			if err := f(filepath.Join(folder, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	each(func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0o700)) }) // for root too
	if err := u.app.Restore(); err != nil {
		t.Fatal(err)
	}
	if err := u.try("signOut", nil, nil); err == nil {
		t.Error("erased an account whose device could not be read")
	}
	if kv, err := u.app.keep(&saved{Origin: origin, Account: api.Account{ID: "bob"}}); kv != nil || err != nil {
		t.Errorf("replaced it: %v, %v", kv, err)
	}
	if s, err := u.app.load(); err != nil || s == nil || s.Account.ID != "alice" {
		t.Fatalf("the keyring has %+v, %v", s, err)
	}
	each(func(path string) error {
		return errors.Join(os.Remove(path), os.WriteFile(path, []byte("damaged"), 0o600))
	})
	u.call("signOut", nil, nil)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the damaged files stay: %v", err)
	}
}
