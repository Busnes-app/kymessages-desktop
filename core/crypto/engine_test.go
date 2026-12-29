package crypto_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
)

const room = "room_1"

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func device(t *testing.T, k *memserver.Keys, user string) (*crypto.Engine, *crypto.MemoryStore) {
	t.Helper()
	s := &crypto.MemoryStore{}
	e, err := crypto.Open(user, k.As(user), s)
	ok(t, err)
	ok(t, e.PublishKeys())
	return e, s
}

func verified(t *testing.T, k *memserver.Keys, user string) (*crypto.Engine, string) {
	t.Helper()
	e, _ := device(t, k, user)
	r, err := e.Setup(false)
	ok(t, err)
	return e, r.RecoveryKey
}

func text(s string) crypto.Inner { return crypto.Inner{Type: "text", Body: &s} }

func send(t *testing.T, e *crypto.Engine, body string, members ...string) string {
	t.Helper()
	if len(body) < 7 {
		t.Fatalf("%q could be in the ciphertext by chance", body)
	}
	ct, err := e.Encrypt(room, members, text(body))
	ok(t, err)
	if strings.Contains(ct, body) {
		t.Fatal("the envelope holds the plaintext")
	}
	return ct
}

func read(t *testing.T, e *crypto.Engine, id, from, ct, want string) crypto.Opened {
	t.Helper()
	_, err := e.Receive()
	ok(t, err)
	m, err := e.Decrypt(id, room, from, ct)
	ok(t, err)
	if *m.Body != want {
		t.Fatalf("read %q, want %q", *m.Body, want)
	}
	return m
}

func TestMessagesBothWays(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	bob, _ := verified(t, k, "bob")
	ct := send(t, alice, "hello bob", "alice", "bob")
	if m := read(t, bob, "m1", "alice", ct, "hello bob"); !m.Authenticated || m.Restored {
		t.Errorf("authenticated %v, restored %v", m.Authenticated, m.Restored)
	}
	read(t, alice, "m1", "alice", ct, "hello bob") // our own message
	read(t, alice, "m2", "bob", send(t, bob, "hello alice", "alice", "bob"), "hello alice")
	read(t, bob, "m3", "alice", send(t, alice, "the text again", "alice", "bob"), "the text again")

	for name, f := range map[string]func() error{
		"replay":        func() error { _, err := bob.Decrypt("m9", room, "alice", ct); return err },
		"another room":  func() error { _, err := bob.Decrypt("m1", "room_2", "alice", ct); return err },
		"wrong sender":  func() error { _, err := bob.Decrypt("m1", room, "mallory", ct); return err },
		"not encrypted": func() error { _, err := bob.Decrypt("m1", room, "alice", "the text hi"); return err },
	} {
		var m *crypto.MessageError
		if err := f(); !errors.As(err, &m) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUnverifiedDeviceNeitherSendsNorReceives(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	bob, _ := verified(t, k, "bob")
	bob2, _ := device(t, k, "bob")
	if _, err := bob2.Encrypt(room, []string{"alice"}, text("x")); !errors.Is(err, crypto.ErrNotVerified) {
		t.Errorf("an unverified device sent: %v", err)
	}
	ct := send(t, alice, "the text secret", "bob")
	read(t, bob, "m1", "alice", ct, "the text secret")
	n, err := bob2.Receive()
	ok(t, err)
	var w *crypto.WaitingError
	if _, err := bob2.Decrypt("m1", room, "alice", ct); n != 0 || !errors.As(err, &w) {
		t.Errorf("an unverified device got %d keys: %v", n, err)
	}
}

func TestRecoveryKeyVerifiesAndRestores(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	bob, key := verified(t, k, "bob")
	var cts []string
	for range 5 { // five sessions, so the backup pages
		cts = append(cts, send(t, alice, "the text old", "bob"))
		ok(t, alice.ForgetRoomSession(room))
	}
	read(t, bob, "m0", "alice", cts[0], "the text old")
	n, err := bob.FlushBackup()
	ok(t, err)
	if n != 5 {
		t.Fatalf("backed up %d sessions, want 5", n)
	}
	bob2, _ := device(t, k, "bob")
	if s, _ := bob2.Status(); s.State != crypto.Unverified {
		t.Errorf("state %q", s.State)
	}
	if _, err := bob2.Restore(strings.Replace(key, key[:1], "Z", 1)); err == nil {
		t.Error("a mistyped recovery key was taken")
	}
	got, err := bob2.Restore(strings.ToLower(key))
	ok(t, err)
	if s, _ := bob2.Status(); s.State != crypto.Verified || got != 5 {
		t.Errorf("state %q, %d restored", s.State, got)
	}
	if m := read(t, bob2, "m4", "alice", cts[4], "the text old"); m.Authenticated || !m.Restored {
		t.Error("a restored key counted as authenticated")
	}
	// Both of Bob's devices now read new messages, and Bob's own reach his other device.
	ct := send(t, alice, "the text new", "bob")
	read(t, bob, "m8", "alice", ct, "the text new")
	if m := read(t, bob2, "m8", "alice", ct, "the text new"); !m.Authenticated {
		t.Error("a fresh key was not authenticated")
	}
	read(t, bob, "m9", "bob", send(t, bob2, "from two", "alice"), "from two")
}

func TestBackupRefusalsAndDeletion(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	send(t, alice, "plain x", "alice")
	k.Lock(func() { k.Masters["alice"].BackupGeneration = 7 }) // deleted from another device
	n, err := alice.FlushBackup()
	ok(t, err)
	if n != 1 {
		t.Errorf("stored %d after the generation moved", n)
	}
	ok(t, alice.ForgetRoomSession(room))
	send(t, alice, "plain y", "alice")
	k.Lock(func() {
		for _, b := range k.Backups["alice"] {
			k.Refuse[b.SessionID] = true
		}
	})
	if n, err = alice.FlushBackup(); err != nil || n != 1 {
		t.Errorf("stored %d, %v", n, err)
	}
}

func TestVerificationByCode(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	bob, _ := verified(t, k, "bob")
	bob2, _ := device(t, k, "bob")
	o, err := bob.OfferVerification()
	ok(t, err)
	if p, err := bob.PollOffer(o); p != nil || err != nil {
		t.Fatal("a peer before anyone joined", err)
	}
	if _, err := alice.JoinVerification(o.Text); err == nil {
		t.Error("another user joined Bob's pairing")
	}
	j, err := bob2.JoinVerification(o.Text)
	ok(t, err)
	p, err := bob.PollOffer(o)
	ok(t, err)
	if p.Code != j.Code || len(p.Code) != 6 || p.DeviceID != bob2.DeviceID() {
		t.Errorf("codes %q and %q", p.Code, j.Code)
	}
	if done, _, err := bob2.FinishJoin(j); done || err != nil {
		t.Errorf("finished before approval: %v", err)
	}
	ok(t, bob.Approve(o, p))
	done, _, err := bob2.FinishJoin(j)
	ok(t, err)
	if s, _ := bob2.Status(); !done || s.State != crypto.Verified {
		t.Errorf("done %v, state %q", done, s.State)
	}
	read(t, bob2, "m1", "alice", send(t, alice, "the text hi", "bob"), "the text hi")
}

func TestIdentityChangeBlocksUntilAccepted(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	bob, _ := verified(t, k, "bob")
	read(t, bob, "m1", "alice", send(t, alice, "the text one", "bob"), "the text one")
	keys, err := alice.ContactKeys([]string{"alice", "bob"})
	ok(t, err)
	if len(keys) != 1 || keys[0].Verified || len(keys[0].SafetyNumber) != 71 {
		t.Fatalf("contacts %+v", keys)
	}
	theirs, err := bob.ContactKeys([]string{"alice"})
	ok(t, err)
	if theirs[0].SafetyNumber != keys[0].SafetyNumber {
		t.Error("the two safety numbers differ")
	}
	ok(t, alice.MarkVerified("bob", keys[0].Fingerprint, true))
	if err := alice.MarkVerified("bob", strings.Repeat("0", 64), true); err == nil {
		t.Error("marked a key that is not the pinned one")
	}
	if keys, _ = alice.ContactKeys([]string{"bob"}); !keys[0].Verified {
		t.Error("the mark did not stay")
	}

	if _, err := bob.Setup(false); err == nil {
		t.Error("an identity was replaced without a reset")
	}
	_, err = bob.Setup(true)
	ok(t, err)
	var none *crypto.NoReaderError
	if err := alice.CanSend([]string{"alice", "bob"}); !errors.As(err, &none) || none.Reason != crypto.ReaderChanged || !slices.Equal(none.Users, []string{"bob"}) {
		t.Errorf("before sending to nobody but a changed identity: %v", err)
	}
	carol, _ := verified(t, k, "carol")
	ct := send(t, alice, "the text two", "bob", "carol")
	read(t, carol, "m2", "alice", ct, "the text two")
	_, err = bob.Receive()
	ok(t, err)
	var w *crypto.WaitingError
	if _, err := bob.Decrypt("m2", room, "alice", ct); !errors.As(err, &w) {
		t.Errorf("a changed identity got the key: %v", err)
	}
	ch, err := alice.PendingChanges()
	ok(t, err)
	if len(ch) != 1 || ch[0].Pinned != keys[0].Fingerprint {
		t.Fatalf("changes %+v", ch)
	}
	wrong := ch[0]
	wrong.Candidate = strings.Repeat("1", 64)
	if err := alice.AcceptChange(wrong); err == nil {
		t.Error("accepted a change that was not shown")
	}
	ok(t, alice.AcceptChange(ch[0]))
	read(t, bob, "m3", "alice", send(t, alice, "the text three", "bob"), "the text three")
	if keys, _ = alice.ContactKeys([]string{"bob"}); keys[0].Verified {
		t.Error("a changed key kept the verified mark")
	}
}

func TestHostileServer(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	verified(t, k, "bob")
	_, evil := device(t, k, "bob") // a device the server adds for Bob
	_ = evil
	send(t, alice, "plain x", "bob")
	k.Lock(func() {
		for slot, mail := range k.Mail {
			if len(mail) > 0 && !strings.HasPrefix(slot, "bob/") {
				t.Errorf("mail to %s", slot)
			}
			for id, d := range k.Devices["bob"] {
				if d.MasterSignature == "" && slot == "bob/"+id && len(mail) > 0 {
					t.Error("an unsigned device got a room key")
				}
			}
		}
	})
	// A rolled-back pin set is a verdict, not a fresh start.
	k.Lock(func() { k.Masters["alice"].Pins.Counter-- })
	var id *crypto.IdentityError
	if _, err := alice.Encrypt(room, []string{"bob"}, text("y")); !errors.As(err, &id) {
		t.Errorf("a rolled-back pin set was taken: %v", err)
	}
	k.Lock(func() { k.Masters["alice"].Pins.Counter++; k.Masters["alice"].DeviceList = nil })
	if _, err := alice.Encrypt(room, []string{"bob"}, text("y")); !errors.As(err, &id) {
		t.Errorf("a missing device list was taken: %v", err)
	}
}

func TestForgottenDeviceRegistersAgain(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	ct := send(t, alice, "keep me", "alice")
	old := alice.DeviceID()
	k.Lock(func() { delete(k.Devices, "alice") })
	ok(t, alice.PublishKeys())
	if s, _ := alice.Status(); alice.DeviceID() == old || s.State != crypto.Verified {
		t.Errorf("state %q", s.State)
	}
	if n, _ := alice.Reregistered(); !n {
		t.Error("the user is not told")
	}
	ok(t, alice.DismissReregistered())
	read(t, alice, "m1", "alice", ct, "keep me")
}

func TestStateSurvivesRestartAndCloseEndsIt(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	s := &crypto.MemoryStore{}
	bob, err := crypto.Open("bob", k.As("bob"), s)
	ok(t, err)
	ok(t, bob.PublishKeys())
	_, err = bob.Setup(false)
	ok(t, err)
	ct := send(t, alice, "plain x", "bob")
	read(t, bob, "m1", "alice", ct, "plain x")
	bob.Close()
	if _, err := bob.Receive(); !errors.Is(err, crypto.ErrClosed) {
		t.Errorf("a closed engine ran: %v", err)
	}
	bob, err = crypto.Open("bob", k.As("bob"), s)
	ok(t, err)
	read(t, bob, "m1", "alice", ct, "plain x")
	if _, err := bob.Decrypt("m2", room, "alice", ct); err == nil {
		t.Error("a replay opened after a restart")
	}
}

// watched keeps the state it was given to save, to see what is left in it.
type watched struct {
	crypto.MemoryStore
	setups []*crypto.PendingSetup
}

func (w *watched) Save(st *crypto.State) error {
	if st.PendingSetup != nil {
		w.setups = append(w.setups, st.PendingSetup)
	}
	return w.MemoryStore.Save(st)
}

func TestSetupLeavesNoRecoverySecretInMemory(t *testing.T) {
	k := memserver.NewKeys()
	s := &watched{}
	e, err := crypto.Open("alice", k.As("alice"), s)
	ok(t, err)
	ok(t, e.PublishKeys())
	r, err := e.Setup(false)
	ok(t, err)
	if len(s.setups) == 0 {
		t.Fatal("no set-up was saved")
	}
	for _, p := range s.setups {
		if len(p.RecoverySecret) != 32 || !bytes.Equal(p.RecoverySecret, make([]byte, 32)) {
			t.Error("the recovery secret stayed in memory")
		}
	}
	// The key that was shown is still the right one.
	other, _ := device(t, k, "alice")
	_, err = other.Restore(r.RecoveryKey)
	ok(t, err)
}

// The user has to have saved the recovery key before anything rests on it.
func TestSetupPublishesNothingBeforeItIsConfirmed(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, s := onMoody(t, k, "alice")
	nothing := func(when string) {
		t.Helper()
		k.Lock(func() {
			if k.Masters["alice"] != nil || m.signed != 0 {
				t.Errorf("%s: an identity was published", when)
			}
		})
		st, err := s.Load()
		ok(t, err)
		if st.Identity != nil || st.PendingSetup != nil {
			t.Errorf("%s: an identity was stored", when)
		}
	}
	first, err := alice.PrepareSetup(false)
	ok(t, err)
	nothing("prepared")
	alice.CancelSetup()
	nothing("cancelled")
	if alice.ConfirmSetup() == nil {
		t.Error("confirmed a key that was cancelled")
	}
	_, err = alice.PrepareSetup(false)
	ok(t, err)
	alice.Close()
	nothing("closed")
	alice, err = crypto.Open("alice", m, s)
	ok(t, err)
	if alice.ConfirmSetup() == nil {
		t.Error("confirmed a key from before the app closed")
	}
	nothing("opened again")

	// Confirmed, it survives a failure half way, and a new start.
	r, err := alice.PrepareSetup(false)
	ok(t, err)
	if r.RecoveryKey == first.RecoveryKey {
		t.Error("a cancelled key came back")
	}
	m.sign = errors.New("the server is away")
	if err := alice.ConfirmSetup(); !errors.Is(err, m.sign) {
		t.Errorf("confirmed: %v", err)
	}
	alice.CancelSetup() // too late: it is published
	alice.Close()
	alice, err = crypto.Open("alice", m, s)
	ok(t, err)
	m.sign = nil
	if again, err := alice.PrepareSetup(false); err != nil || again != r {
		t.Errorf("another key for a set-up that was confirmed: %v", err)
	}
	ok(t, alice.ConfirmSetup())
	state(t, alice, crypto.Verified)
	other, _ := device(t, k, "alice")
	_, err = other.Restore(r.RecoveryKey)
	ok(t, err)

	// A new identity made elsewhere meanwhile is not overwritten.
	_, err = alice.PrepareSetup(true)
	ok(t, err)
	theirs, err := other.Setup(true)
	ok(t, err)
	if alice.ConfirmSetup() == nil {
		t.Error("replaced an identity it never saw")
	}
	_, err = alice.Restore(theirs.RecoveryKey)
	ok(t, err)
}
