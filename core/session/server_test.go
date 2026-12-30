package session

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"fmt"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
)

// These tests run the whole core against a real KyMessages server: scripts/test-server.sh starts
// one on loopback with the accounts alice, bob, carol and dave, whose password is temporary. The Ky
// test build reaches it over http, and the Krotri build, as it is released, over https.

func server(t *testing.T) (origin, password string) {
	origin, password = os.Getenv("KY_TEST_SERVER"), os.Getenv("KY_TEST_PASSWORD")
	if origin == "" {
		t.Skip("KY_TEST_SERVER is not set; run scripts/test-server.sh")
	}
	return origin, password
}

func signIn(t *testing.T, user string) *ui {
	t.Helper()
	u := newUI(t, &MemoryVault{}, t.TempDir())
	u.signIn(user)
	return u
}

func (u *ui) signIn(user string) {
	t := u.t
	t.Helper()
	origin, password := server(t)
	var check struct{ Method string }
	u.call("checkServer", m{"server": origin}, &check)
	if check.Method != "password" {
		t.Fatalf("sign-in method %q", check.Method)
	}
	u.call("signIn", m{"server": origin, "username": user, "password": password}, nil)
	u.wait("the device to register", func() bool { return u.saw("crypto") })
}

func (u *ui) status() (s struct {
	State   string
	Changes []any
}) {
	u.t.Helper()
	u.call("cryptoStatus", nil, &s)
	return s
}

// ready signs in and makes this device a verified one, taking a new identity.
func ready(t *testing.T, user string) (*ui, string) {
	t.Helper()
	u := signIn(t, user)
	var r struct {
		Key string `json:"recovery_key"`
	}
	before := u.status().State
	u.call("setup", m{"reset": before != "none"}, &r)
	u.call("cancelSetup", nil, nil)
	if s := u.status(); s.State != before {
		t.Fatalf("a recovery key nobody saved changed the account: %+v", s)
	}
	u.call("setup", m{"reset": before != "none"}, &r)
	u.call("confirmSetup", nil, nil)
	if s := u.status(); s.State != "verified" || r.Key == "" {
		t.Fatalf("after setup: %+v", s)
	}
	return u, r.Key
}

func (u *ui) page(room string) (p chat.Page) {
	u.t.Helper()
	u.call("messages", m{"room": room}, &p)
	return p
}

// shows waits, with no refresh asked for, until the room's last message reads want.
func (u *ui) shows(room, want string) chat.Message {
	u.t.Helper()
	var last chat.Message
	u.wait("the message "+want, func() bool {
		p := u.page(room)
		if len(p.Messages) == 0 {
			return false
		}
		last = p.Messages[len(p.Messages)-1]
		return last.Body == want
	})
	return last
}

func (u *ui) id() string { return u.app.State().Account.ID }

func (u *ui) dm(peer *ui) string {
	u.t.Helper()
	var r struct{ ID string }
	u.call("openDM", m{"user": peer.id()}, &r)
	return r.ID
}

func TestServerChat(t *testing.T) {
	alice, _ := ready(t, "alice")
	bob, _ := ready(t, "bob")
	room := alice.dm(bob)
	hello := fmt.Sprint("hello ", time.Now().UnixNano())
	var sent chat.Message
	alice.call("send", m{"room": room, "text": hello}, &sent)
	got := bob.shows(room, hello) // delivered over the live socket
	if !got.Vouched || got.SenderID != alice.id() {
		t.Errorf("got %+v", got)
	}
	if !bob.saw(`unread {"count"`) {
		t.Error("no unread count")
	}
	bob.call("read", m{"room": room, "seq": got.Seq}, nil)
	for _, r := range rooms(bob) {
		if r.ID == room && r.Unread != 0 {
			t.Errorf("unread %d after reading", r.Unread)
		}
	}
	bob.call("refresh", nil, nil)
	time.Sleep(500 * time.Millisecond)
	for _, r := range rooms(bob) {
		if r.ID == room && r.Unread != 0 {
			t.Errorf("the server still counts %d unread", r.Unread)
		}
	}

	path := filepath.Join(t.TempDir(), "notes.txt")
	data := bytes.Repeat([]byte("0123456789abcdef"), 20000)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	bob.call("send", m{"room": room, "text": "a file", "reply_to": got.ID, "files": []string{path}}, &sent)
	file := alice.shows(room, "a file")
	if file.ReplyTo != got.ID || len(file.Files) != 1 {
		t.Fatalf("file message %+v", file)
	}
	bob.call("edit", m{"room": room, "message": file.ID, "text": "a file, edited", "edited": file.Edited}, nil)
	if e := alice.shows(room, "a file, edited"); len(e.Files) != 1 || e.Edited == 0 {
		t.Errorf("edited %+v", e)
	}
	save := filepath.Join(t.TempDir(), "saved")
	alice.call("saveFile", m{"room": room, "message": file.ID, "path": save}, nil)
	if b, _ := os.ReadFile(save); !bytes.Equal(b, data) {
		t.Errorf("saved %d bytes", len(b))
	}
	alice.call("react", m{"room": room, "message": file.ID, "emoji": "👍", "on": true}, nil)
	if r := alice.page(room).Messages; len(r[len(r)-1].Reactions) != 1 {
		t.Error("no reaction")
	}
	alice.call("react", m{"room": room, "message": file.ID, "emoji": "👍", "on": false}, nil)
	bob.call("delete", m{"room": room, "message": file.ID}, nil)
	alice.wait("the deletion", func() bool { p := alice.page(room).Messages; return p[len(p)-1].State == chat.Deleted })
	var hits []chat.Hit
	bob.call("search", m{"query": hello}, &hits)
	if len(hits) != 1 {
		t.Errorf("%d hits", len(hits))
	}

	// Both people see the same safety number.
	var a, b []chat.Contact
	alice.call("contacts", m{"room": room}, &a)
	bob.call("contacts", m{"room": room}, &b)
	if len(a) != 1 || len(b) != 1 || a[0].Key == nil || b[0].Key == nil || a[0].Key.SafetyNumber != b[0].Key.SafetyNumber {
		t.Errorf("contacts %+v and %+v", a, b)
	}
	alice.call("markVerified", m{"user": bob.id(), "key": a[0].Key.Fingerprint, "on": true}, nil)
}

func TestServerChannelAndCatchUp(t *testing.T) {
	bob, _ := ready(t, "bob")
	carol, _ := ready(t, "carol")
	var r Room
	bob.call("createChannel", m{"name": fmt.Sprint("team-", time.Now().Unix()), "topic": "testing", "members": []string{carol.id()}}, &r)
	for i := range 60 {
		bob.call("send", m{"room": r.ID, "text": fmt.Sprint("line ", i)}, nil)
	}
	carol.shows(r.ID, "line 59")
	late := carol.page(r.ID)
	for late.More {
		carol.call("older", m{"room": r.ID}, nil)
		late = carol.page(r.ID)
	}
	if n := len(late.Messages); n != 60 || late.Messages[0].Body != "line 0" {
		t.Errorf("%d messages, first %q", n, late.Messages[0].Body)
	}
}

func TestServerSecondDeviceByCodeAndRecoveryKey(t *testing.T) {
	alice, key := ready(t, "alice")
	bob, _ := ready(t, "bob")
	room := bob.dm(alice)
	bob.call("send", m{"room": room, "text": "before the second device"}, nil)
	alice.shows(room, "before the second device")
	alice.wait("the backup", func() bool {
		l, _ := alice.app.account()
		n, err := l.crypto.FlushBackup()
		return err == nil && n == 0
	})

	second := signIn(t, "alice")
	if s := second.status(); s.State != "unverified" {
		t.Fatalf("a new device is %q", s.State)
	}
	if err := second.try("send", m{"room": room, "text": "x"}, nil); err == nil || Describe(err).Code != "verify" {
		t.Errorf("an unverified device sent: %v", err)
	}
	var offer struct{ Text string }
	alice.call("offer", nil, &offer)
	var joined, peer struct{ Code string }
	second.call("join", m{"text": offer.Text}, &joined)
	alice.call("pollOffer", nil, &peer)
	if joined.Code == "" || joined.Code != peer.Code {
		t.Fatalf("codes %q and %q", joined.Code, peer.Code)
	}
	alice.call("approve", m{"code": peer.Code}, nil)
	var fin struct {
		Done     bool
		Restored int
	}
	second.call("finishJoin", nil, &fin)
	if !fin.Done || fin.Restored < 1 || second.status().State != "verified" {
		t.Fatalf("finished %+v", fin)
	}
	second.shows(room, "before the second device")

	third := signIn(t, "alice")
	third.call("recover", m{"key": key}, nil)
	if third.status().State != "verified" {
		t.Error("the recovery key did not verify the device")
	}
	third.shows(room, "before the second device")
	bob.call("send", m{"room": room, "text": "to all three"}, nil)
	for _, u := range []*ui{alice, second, third} {
		if !u.shows(room, "to all three").Vouched {
			t.Error("not vouched")
		}
	}
}

func post(t *testing.T, origin, token, path string, in, out any) int {
	t.Helper()
	raw, _ := json.Marshal(in)
	req, _ := http.NewRequest("POST", origin+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if out != nil && json.Unmarshal(body, out) != nil {
		t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
	}
	return resp.StatusCode
}

func totp(t *testing.T, secret string, at time.Time) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	sum := mac.Sum(nil)
	o := sum[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[o:o+4])&0x7fffffff)%1_000_000)
}

func TestServerSecondStepPairingAndEndedSessions(t *testing.T) {
	origin, password := server(t)
	c, err := api.New(origin, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.SignIn("alice", "wrong"); err == nil {
		t.Fatal("a wrong password worked")
	}
	if _, _, err := c.SignIn("dave", password); err == nil || !strings.Contains(err.Error(), "new password") {
		t.Errorf("a temporary password: %v", err)
	}
	in, _, err := c.SignIn("alice", password)
	if err != nil {
		t.Fatal(err)
	}

	// Pair a device from the signed-in session, as the web app's QR code does.
	var pair struct {
		QR string `json:"qr_payload"`
	}
	post(t, origin, in.Token, "/api/devices/pair/init", m{}, &pair)
	vault, dir := &MemoryVault{}, t.TempDir()
	u := newUI(t, vault, dir)
	u.call("pair", m{"code": pair.QR}, nil)
	if err := newUI(t, &MemoryVault{}, t.TempDir()).try("pair", m{"code": pair.QR}, nil); err == nil {
		t.Error("a pairing code worked twice")
	}
	u.wait("the device to register", func() bool { return u.saw("crypto") })
	if left, _ := filepath.Glob(dir + "/accounts/*/*"); len(left) == 0 {
		t.Error("nothing was saved")
	}
	u.app.Quit()
	// The app starts again with the same keyring and folder.
	u = newUI(t, vault, dir)
	u.call("restore", nil, nil)
	if s := u.app.State(); !s.SignedIn || s.Account.Username != "alice" {
		t.Fatalf("after a restart: %+v", s)
	}
	u.wait("the server", func() bool { return u.app.State().Online })

	// Turn on the second step: this ends the sessions that had only a password.
	var begin struct{ Secret string }
	post(t, origin, in.Token, "/api/auth/totp/begin", m{}, &begin)
	var codes struct {
		Codes []string `json:"recovery_codes"`
	}
	if st := post(t, origin, in.Token, "/api/auth/totp/confirm", m{"code": totp(t, begin.Secret, time.Now())}, &codes); st != 200 || len(codes.Codes) == 0 {
		t.Fatalf("confirming TOTP: %d, %d codes", st, len(codes.Codes))
	}
	u.call("refresh", nil, nil)
	u.wait("the session to end", func() bool { return u.saw("ended") && !u.app.State().SignedIn })

	again := newUI(t, &MemoryVault{}, t.TempDir())
	var step struct{ MFA bool }
	again.call("signIn", m{"server": origin, "username": "alice", "password": password}, &step)
	if !step.MFA || again.app.State().SignedIn {
		t.Fatal("no second step was asked for")
	}
	if err := again.try("mfa", m{"code": "000000"}, nil); err == nil {
		t.Error("a wrong code worked")
	}
	again.call("mfa", m{"code": codes.Codes[0], "recovery": true}, nil)
	if !again.app.State().SignedIn {
		t.Error("a recovery code did not sign in")
	}
	again.call("signOut", nil, nil)
	again.call("signIn", m{"server": origin, "username": "alice", "password": password}, &step)
	// The next time step: the server takes no code twice.
	if err := again.try("mfa", m{"code": totp(t, begin.Secret, time.Now().Add(30*time.Second))}, nil); err != nil {
		t.Errorf("an authenticator code: %v", err)
	}
}
