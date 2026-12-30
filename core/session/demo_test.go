package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/demo"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
)

type ui struct {
	t      *testing.T
	app    *App
	mu     sync.Mutex
	events []string
}

func newUI(t *testing.T, v Vault, dir string) *ui {
	u := &ui{t: t}
	u.app = New(Config{AppName: "Test Chat", DataDir: dir, DeviceName: "test", Vault: v}, func(event string, data any) {
		raw, _ := json.Marshal(data)
		u.mu.Lock()
		defer u.mu.Unlock()
		u.events = append(u.events, event+" "+string(raw))
	})
	t.Cleanup(u.app.Quit)
	return u
}

func (u *ui) try(method string, in any, out any) error {
	raw, _ := json.Marshal(in)
	v, err := u.app.Call(method, raw)
	if err == nil && out != nil {
		b, _ := json.Marshal(v)
		if err := json.Unmarshal(b, out); err != nil {
			u.t.Fatal(err)
		}
	}
	return err
}

func (u *ui) call(method string, in any, out any) {
	u.t.Helper()
	if err := u.try(method, in, out); err != nil {
		u.t.Fatalf("%s: %v", method, err)
	}
}

func (u *ui) saw(prefix string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, e := range u.events {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

func (u *ui) wait(what string, f func() bool) {
	u.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.t.Fatalf("timed out waiting for %s; events: %s", what, strings.Join(u.events, "\n"))
}

type m = map[string]any

func rooms(u *ui) map[string]Room {
	var list []Room
	u.call("rooms", nil, &list)
	out := map[string]Room{}
	for _, r := range list {
		out[r.Name] = r
	}
	return out
}

func TestDemo(t *testing.T) {
	dir := t.TempDir()
	u := newUI(t, &MemoryVault{}, dir)
	if err := u.try("rooms", nil, nil); err == nil {
		t.Error("answered without an account")
	}
	u.call("demo", nil, nil)
	if l, _ := u.app.account(); l.client != nil || !l.demo {
		t.Fatal("the demo has a network client")
	}
	u.wait("unread count", func() bool { return u.saw(`unread {"count":3,"new":false}`) })
	r := rooms(u)
	if len(r) != 4 || r["general"].Unread != 2 || r["Maya Chen"].Unread != 1 || r["Maya Chen"].Peer != "demo-maya" {
		t.Fatalf("rooms %+v", r)
	}
	if last := r["general"].Last; last == nil || last.SenderName != "Jordan Patel" || last.Files != 1 {
		t.Errorf("the room's last message: %+v", last)
	}
	var page chat.Page
	u.call("messages", m{"room": r["general"].ID}, &page)
	if len(page.Messages) != 3 || !strings.Contains(page.Messages[0].Body, "Test Chat") || !page.Messages[1].Vouched ||
		page.Messages[1].ReplyTo != page.Messages[0].ID || len(page.Messages[2].Files) != 1 {
		t.Fatalf("page %+v", page)
	}
	save := filepath.Join(t.TempDir(), "x.txt")
	u.call("saveFile", m{"room": r["general"].ID, "message": page.Messages[2].ID, "path": save}, nil)
	if b, _ := os.ReadFile(save); !strings.Contains(string(b), "Phone layout") {
		t.Errorf("saved %q", b)
	}
	u.call("send", m{"room": r["general"].ID, "text": "a file", "files": []string{save}}, nil)
	// The mark goes no further than what a sync has fetched, so it is asked for again, as the UI does.
	u.wait("the unread count to fall", func() bool {
		u.call("read", m{"room": r["general"].ID, "seq": 4}, nil)
		return u.saw(`unread {"count":1`)
	})
	var hits []chat.Hit
	u.call("search", m{"query": "x.txt"}, &hits)
	if len(hits) != 1 {
		t.Errorf("%d hits", len(hits))
	}
	var contacts []chat.Contact
	u.call("contacts", m{"room": r["Maya Chen"].ID}, &contacts)
	if len(contacts) != 1 || contacts[0].Name != "Maya Chen" || contacts[0].Key == nil {
		t.Fatalf("contacts %+v", contacts)
	}
	u.call("markVerified", m{"user": "demo-maya", "key": contacts[0].Key.Fingerprint, "on": true}, nil)
	var status struct{ State string }
	u.call("cryptoStatus", nil, &status)
	if status.State != "verified" {
		t.Errorf("status %q", status.State)
	}
	if err := u.try("setup", m{"reset": true}, nil); err == nil {
		t.Error("the demo let its identity be reset")
	}
	u.call("signOut", nil, nil)
	if u.app.State().SignedIn {
		t.Error("still signed in")
	}
	if left, _ := filepath.Glob(dir + "/*"); len(left) != 0 {
		t.Errorf("the demo wrote %v", left)
	}
}

func TestSignInGate(t *testing.T) {
	u := newUI(t, &MemoryVault{}, t.TempDir())
	calls := map[string]m{
		"checkServer": {"server": "https://chat.example.invalid"},
		"signIn":      {"server": "https://chat.example.invalid", "username": "a", "password": "b"},
		"pair":        {"code": "kymessages://pair?host=https://chat.example.invalid&secret=" + strings.Repeat("0a", 24)},
	}
	for name, in := range calls {
		err := u.try(name, in, nil)
		if err == nil {
			t.Fatalf("%s worked", name)
		}
		if Describe(err).Code != "offline" {
			t.Errorf("%s did not try the server: %v", name, err)
		}
	}
	// Only the Krotri build sends Krotri addresses back to Krotri Account, whatever their spelling.
	for _, server := range []string{"krotri.app", "https://Chat.KROTRI.app.:443/", "https://me@chat.krotri.app/login", "ｋrotri。app"} {
		// With no password neither build gets as far as the network.
		if err := u.try("signIn", m{"server": server, "username": "a"}, nil); (err == ErrKrotri) != Hosted {
			t.Errorf("signIn %s in this build (hosted %v): %v", server, Hosted, err)
		}
		if !Hosted {
			continue
		}
		if err := u.try("checkServer", m{"server": server}, nil); err != ErrKrotri {
			t.Errorf("checkServer %s: %v", server, err)
		}
	}
	if Hosted {
		if err := u.try("pair", m{"code": "kymessages://pair?host=https://chat.krotri.app&secret=" + strings.Repeat("0a", 24)}, nil); err != ErrKrotri {
			t.Errorf("pair: %v", err)
		}
	}
	if u.app.State().Hosted != Hosted {
		t.Error("the state names the wrong build")
	}
}

func TestSentence(t *testing.T) {
	for in, want := range map[string]string{"sign in first": "Sign in first.", "Too many.": "Too many.", "": "Something went wrong.", "a (403)": "A (403)", "one\ntwo": "One."} {
		if got := sentence(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// slow holds one answer back until it is let through.
type slow struct {
	chat.Server
	asked, answer chan struct{}
}

func (s slow) Users() ([]api.User, error) {
	users, err := s.Server.Users()
	s.asked <- struct{}{}
	<-s.answer
	return users, err
}

func TestNothingOfAnAccountComesAfterIt(t *testing.T) {
	u := newUI(t, &MemoryVault{}, t.TempDir())
	d, err := demo.Start("Test Chat")
	if err != nil {
		t.Fatal(err)
	}
	s := slow{d.Server, make(chan struct{}, 9), make(chan struct{})}
	first := &account{demo: true, memory: true, kv: d.KV, crypto: d.Crypto, saved: saved{Account: api.Account{ID: demo.UserID}}}
	if err := u.app.run(first, s); err != nil {
		t.Fatal(err)
	}
	<-s.asked // by the first sync
	late := make(chan error)
	go func() {
		v, err := u.app.Call("users", nil)
		if v != nil {
			t.Errorf("a late answer: %v", v)
		}
		late <- err
	}()
	<-s.asked
	go func() { time.Sleep(50 * time.Millisecond); close(s.answer) }()
	u.app.close()
	if err := <-late; !errors.Is(err, ErrSignedOut) {
		t.Errorf("the late call ended with %v", err)
	}
	if n := len(first.chat.Rooms()) + len(first.chat.Users()); n != 0 {
		t.Errorf("%d rooms and people are left", n)
	}
	u.call("demo", nil, nil)
	u.mu.Lock()
	u.events = nil
	u.mu.Unlock()
	first.unread = 7
	u.app.notify(first)
	u.app.emitFor(first, "error", "late")
	if u.saw("error") || u.saw(`unread {"count":0`) {
		t.Errorf("late events: %v", u.events)
	}
}

func TestSecretsAreForgotten(t *testing.T) {
	u := newUI(t, &MemoryVault{}, t.TempDir())
	raw := []byte(`{"code":"kymessages://pair?secret=0123456789"}`)
	_, _ = u.app.Call("pair", raw)
	if !bytes.Equal(raw, make([]byte, len(raw))) {
		t.Errorf("the arguments stayed in memory: %q", raw)
	}
	u.app.mfa = &pendingMFA{username: "alice", password: "pw", token: "t"}
	u.call("cancelSignIn", nil, nil)
	if u.app.mfa != nil {
		t.Error("the password outlived the second step")
	}

	keys := memserver.NewKeys()
	device := func() *account {
		c, err := crypto.Open("alice", keys.As("alice"), &crypto.MemoryStore{})
		if err == nil {
			err = c.PublishKeys()
		}
		if err != nil {
			t.Fatal(err)
		}
		return &account{crypto: c, wake: make(chan struct{}, 1)}
	}
	old, joining := device(), device()
	if _, err := old.crypto.Setup(false); err != nil {
		t.Fatal(err)
	}
	do := func(l *account, method string, in args) any {
		t.Helper()
		out, err := u.app.cryptoCall(l, method, in)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return out
	}
	offer := do(old, "offer", args{}).(*crypto.Offer)
	do(joining, "join", args{Text: offer.Text})
	peer := do(old, "pollOffer", args{}).(*crypto.Peer)
	do(old, "approve", args{Code: peer.Code})
	if old.offer != nil || old.peer != nil {
		t.Error("the offer outlived its approval")
	}
	do(joining, "cancelJoin", args{})
	if joining.join != nil {
		t.Error("the join outlived its cancellation")
	}
}
