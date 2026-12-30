package crypto_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
)

// moody is a key server with outages and wrong counts.
type moody struct {
	crypto.KeyServer
	down     error // every look-up of keys fails with it
	noClaims bool
	sign     error // the answer to a device signature
	mute     bool  // it takes a device signature and does not show it
	signed   int
	epoch    int64 // added to a reserved epoch
	version  int64 // the identity version it names, if not 0
	gone     error // the answer to a device's removal
	putPins  int
}

func (m *moody) DeleteDevice(device string) error {
	if m.gone != nil {
		return m.gone
	}
	return m.KeyServer.DeleteDevice(device)
}

func (m *moody) PutPins(version, expected int64, sealed, sig string) (int64, error) {
	m.putPins++
	return m.KeyServer.PutPins(version, expected, sealed, sig)
}

func (m *moody) QueryKeys(users []string) (crypto.KeyBatch, error) {
	if m.down != nil {
		return crypto.KeyBatch{}, m.down
	}
	return m.KeyServer.QueryKeys(users)
}

func (m *moody) ClaimKeys(refs []crypto.DeviceRef) ([]crypto.ClaimedKey, error) {
	if m.noClaims {
		return nil, nil
	}
	return m.KeyServer.ClaimKeys(refs)
}

func (m *moody) SignDevice(device string, version int64, sig, xw string) error {
	m.signed++
	if m.sign != nil || m.mute {
		return m.sign
	}
	return m.KeyServer.SignDevice(device, version, sig, xw)
}

func (m *moody) ReserveList(version, expected int64, digest, sig string) (int64, int64, error) {
	e, ms, err := m.KeyServer.ReserveList(version, expected, digest, sig)
	return e + m.epoch, ms, err
}

func (m *moody) Master() (crypto.MasterAnswer, error) {
	a, err := m.KeyServer.Master()
	if m.version != 0 && a.Master != nil {
		a.Master.Version = m.version
	}
	return a, err
}

func onMoody(t *testing.T, k *memserver.Keys, user string) (*crypto.Engine, *moody, *crypto.MemoryStore) {
	t.Helper()
	m, s := &moody{KeyServer: k.As(user)}, &crypto.MemoryStore{}
	e, err := crypto.Open(user, m, s)
	ok(t, err)
	ok(t, e.PublishKeys())
	return e, m, s
}

func state(t *testing.T, e *crypto.Engine, want string) crypto.Status {
	t.Helper()
	s, err := e.Status()
	ok(t, err)
	if s.State != want {
		t.Errorf("state %q (%s), want %q", s.State, s.Problem, want)
	}
	return s
}

func TestAnOutageIsNeitherVerifiedNorNot(t *testing.T) {
	k := memserver.NewKeys()
	verified(t, k, "bob")
	alice, m, _ := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	state(t, alice, crypto.Verified)
	keys, err := alice.ContactKeys([]string{"bob"})
	ok(t, err)
	if len(keys) != 1 || !keys[0].Checked {
		t.Fatalf("contacts %+v", keys)
	}
	offer, err := alice.OfferVerification()
	ok(t, err)

	m.down = errors.New("the server is away")
	if s := state(t, alice, crypto.Unchecked); s.Problem == "" {
		t.Error("no reason for an unfinished check")
	}
	var unchecked *crypto.UncheckedError
	for name, f := range map[string]func() error{
		"an offer":        func() error { _, err := alice.OfferVerification(); return err },
		"an approval":     func() error { return alice.Approve(offer, &crypto.Peer{DeviceID: "x"}) },
		"a verified mark": func() error { return alice.MarkVerified("bob", keys[0].Fingerprint, true) },
		"an acceptance":   func() error { return alice.AcceptChange(crypto.PendingChange{UserID: "bob"}) },
		"contact keys":    func() error { _, err := alice.ContactKeys([]string{"bob"}); return err },
	} {
		if err := f(); !errors.As(err, &unchecked) || !errors.Is(err, m.down) || errors.Is(err, crypto.ErrNotVerified) {
			t.Errorf("%s during an outage: %v", name, err)
		}
	}
	m.down = nil
	state(t, alice, crypto.Verified)
	ok(t, alice.MarkVerified("bob", keys[0].Fingerprint, true))
}

func TestADeviceOffTheListActsNoMore(t *testing.T) {
	k := memserver.NewKeys()
	verified(t, k, "bob")
	alice, m, _ := onMoody(t, k, "alice")
	r, err := alice.Setup(false)
	ok(t, err)
	keys, err := alice.ContactKeys([]string{"bob"})
	ok(t, err)
	other, _ := device(t, k, "alice")
	_, err = other.Restore(r.RecoveryKey)
	ok(t, err)
	// The device signs itself off, and goes on running.
	ok(t, alice.DeleteDevice())
	k.Lock(func() {
		if ids := k.Masters["alice"].DeviceList.DeviceIDs; !slices.Equal(ids, []string{other.DeviceID()}) {
			t.Errorf("on the list: %v", ids)
		}
	})
	signed := m.signed
	var pins int64
	k.Lock(func() { pins = k.Masters["alice"].Pins.Counter })
	state(t, alice, crypto.Unverified)
	for name, f := range map[string]func() error{
		"an offer":        func() error { _, err := alice.OfferVerification(); return err },
		"a verified mark": func() error { return alice.MarkVerified("bob", keys[0].Fingerprint, true) },
		"a message":       func() error { _, err := alice.Encrypt(room, []string{"bob"}, text("hello bob")); return err },
	} {
		if err := f(); !errors.Is(err, crypto.ErrNotVerified) {
			t.Errorf("%s from a device off the list: %v", name, err)
		}
	}
	k.Lock(func() {
		if m.signed != signed || k.Masters["alice"].Pins.Counter != pins {
			t.Error("a device off the list signed something")
		}
	})
	// Registered afresh, it does not list itself either.
	ok(t, alice.PublishKeys())
	state(t, alice, crypto.Unverified)
	state(t, other, crypto.Verified)
	_, err = alice.Restore(r.RecoveryKey)
	ok(t, err)
	state(t, alice, crypto.Verified)
}

func TestADeviceSignsItselfAgainOnce(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, _ := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	lose := func() {
		k.Lock(func() { k.Devices["alice"][alice.DeviceID()].MasterSignature = "" })
	}
	before := m.signed
	lose()
	state(t, alice, crypto.Verified)
	if m.signed != before+1 {
		t.Errorf("signed %d times", m.signed-before)
	}
	lose()
	m.sign = crypto.ErrConflict
	state(t, alice, crypto.Unverified)
	m.sign = errors.New("the server is away")
	state(t, alice, crypto.Unchecked)
	m.sign = nil
	state(t, alice, crypto.Verified)
	// A signature that never shows is not sent over and over.
	lose()
	m.mute = true
	before = m.signed
	state(t, alice, crypto.Unverified)
	state(t, alice, crypto.Unverified)
	if m.signed != before+1 {
		t.Errorf("signed %d times", m.signed-before)
	}
}

func TestOnlyAVerifiedDevicePins(t *testing.T) {
	k := memserver.NewKeys()
	bob, _ := verified(t, k, "bob")
	alice, m, s := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	k.Lock(func() { k.Devices["alice"][alice.DeviceID()].MasterSignature = "" })
	m.sign = crypto.ErrConflict
	if _, err := alice.Encrypt(room, []string{"bob"}, text("hello bob")); !errors.Is(err, crypto.ErrNotVerified) {
		t.Errorf("sent: %v", err)
	}
	st, err := s.Load()
	ok(t, err)
	if len(st.Pins) != 0 || len(st.DevicePins) != 0 || st.Trust.Pins["bob"] != "" {
		t.Errorf("pinned %v %v %v", st.Pins, st.DevicePins, st.Trust.Pins)
	}
	m.sign = nil
	read(t, bob, "m1", "alice", send(t, alice, "hello bob", "bob"), "hello bob")
}

func TestUnusableCountsAreNotSigned(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, _ := onMoody(t, k, "alice")
	m.epoch = 1_000_001
	var refused *crypto.IdentityError
	if _, err := alice.Setup(false); !errors.As(err, &refused) {
		t.Errorf("an unusable list epoch was signed: %v", err)
	}
	m.epoch = 0
	_, err := alice.Setup(false)
	ok(t, err)
	m.version = 1_000_002
	if _, err := alice.Setup(true); !errors.As(err, &refused) {
		t.Errorf("an unusable identity version was signed: %v", err)
	}
	m.version = 0
	state(t, alice, crypto.Verified)
}

func TestSomebodyMustBeAbleToRead(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, s := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	why := func(want string, members ...string) {
		t.Helper()
		var none *crypto.NoReaderError
		if _, err := alice.Encrypt(room, members, text("anyone there")); !errors.As(err, &none) || none.Reason != want {
			t.Errorf("sent to %v: %v, want %q", members, err, want)
		}
		if err := alice.CanSend(members); !errors.As(err, &none) || none.Reason != want {
			t.Errorf("may send to %v: %v, want %q", members, err, want)
		}
		pins(t, s, "alice") // a message that was not sent pins nobody
	}
	send(t, alice, "a note to me", "alice")
	device(t, k, "bob")
	why(crypto.ReaderNone, "alice", "bob")
	carol, _ := verified(t, k, "carol")
	m.noClaims = true
	why(crypto.ReaderUnreachable, "alice", "bob", "carol")
	m.noClaims = false
	members := []string{"alice", "bob", "carol"}
	ok(t, alice.CanSend(members))
	pins(t, s, "alice") // nor does the check before the files leave
	read(t, carol, "m1", "alice", send(t, alice, "hello carol", members...), "hello carol")
	pins(t, s, "alice", "carol")
	if m.putPins != 1 {
		t.Errorf("shared the pins %d times", m.putPins)
	}

	// A device without a key is left out, and gets the key with a later message.
	dave, _ := verified(t, k, "dave")
	slot := "dave/" + dave.DeviceID()
	otks, fallback := k.OTKs[slot], k.Fallback[slot]
	k.Lock(func() { delete(k.OTKs, slot); delete(k.Fallback, slot) })
	ct := send(t, alice, "without dave", "carol", "dave")
	read(t, carol, "m2", "alice", ct, "without dave")
	k.Lock(func() { k.OTKs[slot], k.Fallback[slot] = otks, fallback })
	next := send(t, alice, "with dave", "carol", "dave")
	read(t, dave, "m3", "alice", next, "with dave")
	var waits *crypto.WaitingError
	var closed *crypto.MessageError
	if _, err := dave.Decrypt("m2", room, "alice", ct); !errors.As(err, &waits) && !errors.As(err, &closed) {
		t.Errorf("read a message from before the key: %v", err)
	}
	read(t, carol, "m3", "alice", next, "with dave")
}

// Looking at a safety number keeps nothing of a key seen for the first time. Saying that the numbers
// match keeps exactly the key that was shown, with the mark, in one write.
func TestLookingAtASafetyNumberPinsNobody(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, s := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	bob, _ := verified(t, k, "bob")
	look := func(is bool) crypto.ContactKey {
		t.Helper()
		keys, err := alice.ContactKeys([]string{"alice", "bob"})
		ok(t, err)
		if len(keys) != 1 || keys[0].UserID != "bob" || !keys[0].Checked || keys[0].Verified != is || len(keys[0].SafetyNumber) != 71 {
			t.Fatalf("contacts %+v", keys)
		}
		return keys[0]
	}
	first := look(false)
	pins(t, s, "alice")
	_, err = bob.Setup(true)
	ok(t, err)
	second := look(false)
	if second.Fingerprint == first.Fingerprint {
		t.Fatal("still shows the key from before")
	}
	pins(t, s, "alice")
	if ch, err := alice.PendingChanges(); err != nil || len(ch) != 0 {
		t.Errorf("a key that was only looked at counts as changed: %v, %v", ch, err)
	}

	if err := alice.MarkVerified("bob", first.Fingerprint, true); err == nil {
		t.Error("marked a key the user is not shown any more")
	}
	if err := alice.MarkVerified("bob", second.Fingerprint, false); err == nil {
		t.Error("took back a mark that was never there")
	}
	pins(t, s, "alice")
	if m.putPins != 0 {
		t.Errorf("shared the pins %d times before anything was decided", m.putPins)
	}
	ok(t, alice.MarkVerified("bob", second.Fingerprint, true))
	pins(t, s, "alice", "bob")
	if m.putPins != 1 {
		t.Errorf("shared the pins %d times", m.putPins)
	}
	look(true)
	read(t, bob, "m1", "alice", send(t, alice, "we compared", "bob"), "we compared")
}

func edit(t *testing.T, e *crypto.Engine, id, body string, from int64, members ...string) string {
	t.Helper()
	ct, err := e.Encrypt(room, members, crypto.Inner{Type: "edit", Body: &body, MessageID: id, Revision: from})
	ok(t, err)
	return ct
}

func TestAnOlderVersionIsNotShown(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	s := &crypto.MemoryStore{}
	bob, err := crypto.Open("bob", k.As("bob"), s)
	ok(t, err)
	ok(t, bob.PublishKeys())
	_, err = bob.Setup(false)
	ok(t, err)
	first := send(t, alice, "the first text", "bob")
	one := edit(t, alice, "m1", "the second text", 0, "bob")
	read(t, alice, "m1", "alice", one, "the second text")
	two := edit(t, alice, "m1", "the third text", 0, "bob") // counts from what was shown, not only from what it names
	if _, err := bob.DecryptWhole("m1", room, "alice", two, func(crypto.Opened) error { return crypto.Refuse("no") }); err == nil {
		t.Error("took a version whose rest was refused")
	}
	_, err = bob.Receive()
	ok(t, err)
	refusal := crypto.Refuse("the rest does not fit")
	if _, err := bob.DecryptWhole("m1", room, "alice", two, func(crypto.Opened) error { return refusal }); err != refusal {
		t.Errorf("a version whose rest was refused: %v", err)
	}
	if v, err := bob.Shown(room, "alice", "m1"); v != nil || err != nil {
		t.Errorf("a refused version left %v, %v", v, err)
	}
	read(t, bob, "m1", "alice", one, "the second text") // so the one before still opens
	if o := read(t, bob, "m1", "alice", two, "the third text"); o.Version.N != 2 || len(o.Version.Hash) != 64 {
		t.Errorf("version %+v", o.Version)
	}
	again := func(e *crypto.Engine) {
		t.Helper()
		for _, ct := range []string{first, one} {
			if _, err := e.Decrypt("m1", room, "alice", ct); !errors.Is(err, crypto.ErrOlder) {
				t.Errorf("an older version: %v", err)
			}
		}
		read(t, e, "m1", "alice", two, "the third text")
	}
	again(bob)
	bob.Close()
	bob, err = crypto.Open("bob", k.As("bob"), s)
	ok(t, err)
	again(bob)
	// The first envelope, which holds the files, is exempt; it still belongs to one message.
	yes := func(crypto.Opened) error { return nil }
	if _, err := bob.DecryptFirst("m1", room, "alice", first, yes); err != nil {
		t.Errorf("the first envelope: %v", err)
	}
	if _, err := bob.DecryptFirst("m2", room, "alice", first, yes); err == nil {
		t.Error("the first envelope opened for another message")
	}
	last := crypto.Inner{Type: "edit", Body: new(string), MessageID: "m1", Revision: 1<<53 - 1}
	if _, err := alice.Encrypt(room, []string{"bob"}, last); !errors.Is(err, crypto.ErrLastVersion) {
		t.Errorf("an edit past the last number: %v", err)
	}
}

func TestSigningOutWorksWithoutTheList(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, _ := onMoody(t, k, "alice")
	_, err := alice.Setup(false)
	ok(t, err)
	m.epoch = 1 << 40
	if alice.DeleteDevice() == nil {
		t.Error("a device still on the list counts as removed")
	}
	k.Lock(func() {
		if len(k.Devices["alice"]) != 0 {
			t.Error("the device stayed on the server")
		}
	})
}

func TestAnotherDeviceFinishesARemoval(t *testing.T) {
	k := memserver.NewKeys()
	alice, m, _ := onMoody(t, k, "alice")
	r, err := alice.Setup(false)
	ok(t, err)
	old := alice.DeviceID()
	m.epoch, m.gone = 1<<40, errors.New("the server is away")
	if alice.DeleteDevice() == nil {
		t.Error("nothing was removed, without an error")
	}
	alice.Close()

	next, m, _ := onMoody(t, k, "alice")
	if err := next.Retire([]string{old}); !errors.Is(err, crypto.ErrNotVerified) {
		t.Errorf("an unverified device removed another: %v", err)
	}
	_, err = next.Restore(r.RecoveryKey)
	ok(t, err)
	on := func(want ...string) {
		t.Helper()
		slices.Sort(want)
		k.Lock(func() {
			if ids := k.Masters["alice"].DeviceList.DeviceIDs; !slices.Equal(ids, want) {
				t.Errorf("on the list: %v, want %v", ids, want)
			}
		})
	}
	on(old, next.DeviceID())
	m.gone = errors.New("the server is away")
	if err := next.Retire([]string{old}); !errors.Is(err, m.gone) {
		t.Errorf("an unfinished removal: %v", err)
	}
	m.gone = nil
	ok(t, next.Retire([]string{old, next.DeviceID()}))
	ok(t, next.Retire([]string{old})) // and once more does no harm
	on(next.DeviceID())
	state(t, next, crypto.Verified)
	k.Lock(func() {
		if len(k.Devices["alice"]) != 1 {
			t.Errorf("%d devices on the server", len(k.Devices["alice"]))
		}
	})
}

// pins wants exactly users pinned in s, which is me's, with every kind of pin.
func pins(t *testing.T, s crypto.Store, me string, users ...string) {
	t.Helper()
	st, err := s.Load()
	ok(t, err)
	have := map[string]bool{}
	for u := range st.Pins {
		have[u] = true
	}
	for u := range st.Trust.Pins {
		have[u] = true
	}
	for d := range st.DevicePins {
		have[strings.Split(d, "\n")[0]] = true
	}
	for d := range st.Trust.PQ {
		have[strings.Split(d, "\n")[0]] = true
	}
	delete(have, me)
	if got := slices.Sorted(maps.Keys(have)); !slices.Equal(got, users) {
		t.Errorf("pinned %v, want %v", got, users)
	}
}
