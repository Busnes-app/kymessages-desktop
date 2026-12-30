package crypto_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

// forger is an account the server made up and passes off as someone's device.
type forger struct {
	*vodo.Account
	row crypto.DeviceKeys
}

func forge(t *testing.T, user, deviceID string) forger {
	t.Helper()
	a, err := vodo.NewAccount()
	ok(t, err)
	t.Cleanup(a.Close)
	curve, err := a.Curve25519()
	ok(t, err)
	return forger{a, signRow(t, a, user, deviceID, curve)}
}

// signRow is a key server row for curve that a's own key signs.
func signRow(t *testing.T, a *vodo.Account, user, deviceID, curve string) crypto.DeviceKeys {
	t.Helper()
	ed, err := a.Ed25519()
	ok(t, err)
	sig, err := a.Sign("kymessages.device.v1\n" + user + "\n" + deviceID + "\n" + curve + "\n" + ed)
	ok(t, err)
	return crypto.DeviceKeys{DeviceID: deviceID, Curve25519: curve, Ed25519: ed, Signature: sig}
}

// mail is a room key in an Olm message that opens, from user on the forged device.
func (f forger) mail(t *testing.T, k *memserver.Keys, user string, to *crypto.Engine) crypto.InMail {
	t.Helper()
	var bob crypto.DeviceKeys
	var otk crypto.SignedKey
	k.Lock(func() {
		bob = *k.Devices[to.UserID()][to.DeviceID()]
		slot := to.UserID() + "/" + to.DeviceID()
		otk, k.OTKs[slot] = k.OTKs[slot][0], k.OTKs[slot][1:]
	})
	g, err := vodo.NewGroup()
	ok(t, err)
	defer g.Close()
	sid, err := g.ID()
	ok(t, err)
	key, err := g.Key()
	ok(t, err)
	plain, err := json.Marshal(map[string]any{
		"type": "kymessages.room_key.v1", "sender_user_id": user, "sender_device_id": f.row.DeviceID, "sender_ed25519": f.row.Ed25519,
		"recipient_user_id": to.UserID(), "recipient_device_id": bob.DeviceID, "recipient_ed25519": bob.Ed25519,
		"content": map[string]string{"room_id": room, "session_id": sid, "device_id": f.row.DeviceID, "session_key": key},
	})
	ok(t, err)
	s, err := f.Outbound(bob.Curve25519, otk.Key)
	ok(t, err)
	defer s.Close()
	kind, body, err := s.Encrypt(string(plain))
	ok(t, err)
	content, err := json.Marshal(map[string]any{"algorithm": "olm.v1", "sender_key": f.row.Curve25519, "type": kind, "body": body})
	ok(t, err)
	return crypto.InMail{ID: 1 << 40, SenderUserID: user, SenderDeviceID: f.row.DeviceID, SenderKeys: f.row, Type: "kymessages.room_key.v1", Content: string(content)}
}

func deliver(k *memserver.Keys, to *crypto.Engine, m crypto.InMail) {
	k.Lock(func() {
		slot := to.UserID() + "/" + to.DeviceID()
		k.Mail[slot] = append(k.Mail[slot], m)
	})
}

// receive wants exactly want room keys in the mailbox.
func receive(t *testing.T, e *crypto.Engine, want int) {
	t.Helper()
	n, err := e.Receive()
	ok(t, err)
	if n != want {
		t.Errorf("%d room keys arrived, want %d", n, want)
	}
}

// Mail under a device's ID that is not that device's must not stop the device's own mail.
func TestForgedMailLeavesNothingBehind(t *testing.T) {
	fromAlice := func(t *testing.T, alice, bob *crypto.Engine) {
		t.Helper()
		if m := read(t, bob, "m1", "alice", send(t, alice, "the real text", "bob"), "the real text"); !m.Authenticated {
			t.Error("the real device's key was not authenticated")
		}
	}
	bobs := func(t *testing.T, k *memserver.Keys) (*crypto.Engine, *crypto.MemoryStore) {
		t.Helper()
		bob, s := device(t, k, "bob")
		_, err := bob.Setup(false)
		ok(t, err)
		return bob, s
	}
	t.Run("it does not open", func(t *testing.T) {
		k := memserver.NewKeys()
		alice, _ := verified(t, k, "alice")
		bob, s := bobs(t, k)
		m := forge(t, "alice", alice.DeviceID()).mail(t, k, "alice", bob)
		m.Content = strings.Replace(m.Content, `"body":"`, `"body":"AAAA`, 1)
		deliver(k, bob, m)
		receive(t, bob, 0)
		pins(t, s, "bob")
		fromAlice(t, alice, bob)
		pins(t, s, "bob", "alice")
	})
	t.Run("it opens", func(t *testing.T) {
		k := memserver.NewKeys()
		alice, _ := verified(t, k, "alice")
		bob, s := bobs(t, k)
		deliver(k, bob, forge(t, "alice", alice.DeviceID()).mail(t, k, "alice", bob))
		receive(t, bob, 1) // kept as a key from an unverified device
		pins(t, s, "bob")
		fromAlice(t, alice, bob)
		pins(t, s, "bob", "alice")
		// Now the device is known, and nobody else can use its ID.
		deliver(k, bob, forge(t, "alice", alice.DeviceID()).mail(t, k, "alice", bob))
		receive(t, bob, 0)
	})
	t.Run("the real mail under another signing key", func(t *testing.T) {
		k := memserver.NewKeys()
		alice, _ := verified(t, k, "alice")
		bob, s := bobs(t, k)
		ct := send(t, alice, "the real text", "bob")
		slot := "bob/" + bob.DeviceID()
		var m crypto.InMail
		k.Lock(func() { m, k.Mail[slot] = k.Mail[slot][0], nil })
		bad := m
		bad.SenderKeys = signRow(t, forge(t, "alice", "").Account, "alice", alice.DeviceID(), m.SenderKeys.Curve25519)
		deliver(k, bob, bad)
		receive(t, bob, 0)
		pins(t, s, "bob")
		deliver(k, bob, m)
		if m := read(t, bob, "m1", "alice", ct, "the real text"); !m.Authenticated {
			t.Error("the real device's key was not authenticated")
		}
	})
}

func TestStatusTrustsOnlyASignedCurrentList(t *testing.T) {
	k := memserver.NewKeys()
	alice, s := device(t, k, "alice")
	r, err := alice.Setup(false)
	ok(t, err)
	var first crypto.DeviceList
	k.Lock(func() { first = *k.Masters["alice"].DeviceList })
	second, _ := device(t, k, "alice")
	_, err = second.Restore(r.RecoveryKey)
	ok(t, err)
	var current crypto.DeviceList
	k.Lock(func() { current = *k.Masters["alice"].DeviceList })

	st, err := s.Load()
	ok(t, err)
	priv, err := e2eeid.MasterFromSeed(st.Identity.MasterSeed)
	ok(t, err)
	list := func(epoch int64, ids ...string) *crypto.DeviceList {
		slices.Sort(ids)
		msg, err := e2eeid.DeviceListMessage(memserver.Tenant, "alice", 1, epoch, ids)
		ok(t, err)
		sig, err := priv.Sign(e2eeid.DomainDeviceList, msg)
		ok(t, err)
		return &crypto.DeviceList{Epoch: epoch, DeviceIDs: ids, Signature: base64.RawStdEncoding.EncodeToString(sig)}
	}
	show := func(name string, l *crypto.DeviceList, state string, problem bool) {
		t.Helper()
		k.Lock(func() { k.Masters["alice"].DeviceList = l })
		got, err := alice.Status()
		ok(t, err)
		if got.State != state || (got.Problem != "") != problem {
			t.Errorf("%s: state %q, problem %q", name, got.State, got.Problem)
		}
	}
	me, other := alice.DeviceID(), second.DeviceID()
	show("the current list", &current, crypto.Verified, false)
	show("an older list", &first, crypto.Unverified, true)
	show("no list", nil, crypto.Unverified, true)
	unsigned := current
	unsigned.Epoch++
	show("a list with another list's signature", &unsigned, crypto.Unverified, true)
	unsigned.Signature = ""
	show("a list without a signature", &unsigned, crypto.Unverified, true)
	show("the current list again", &current, crypto.Verified, false)
	show("a newer list without this device", list(current.Epoch+1, other), crypto.Unverified, false)
	show("the list from before the removal", &current, crypto.Unverified, true)
	show("two lists at one epoch", list(current.Epoch+1, me, other), crypto.Unverified, true)
	show("a newer list with it", list(current.Epoch+2, me, other), crypto.Verified, false)
}

func TestServerCannotDenyAnIdentityThisDeviceHolds(t *testing.T) {
	k := memserver.NewKeys()
	alice, _ := verified(t, k, "alice")
	var m *crypto.OwnMaster
	k.Lock(func() { m = k.Masters["alice"]; delete(k.Masters, "alice") })
	if s, err := alice.Status(); err != nil || s.State != crypto.Moved || s.Problem == "" {
		t.Errorf("state %+v, %v", s, err)
	}
	if _, err := alice.Setup(false); err == nil {
		t.Error("the identity was replaced without a reset")
	}
	k.Lock(func() { k.Masters["alice"] = m })
	if s, err := alice.Status(); err != nil || s.State != crypto.Verified {
		t.Errorf("state %q, %v", s.State, err)
	}
}

// boastful answers writes with a count far above the one it stored.
type boastful struct {
	crypto.KeyServer
	pins, master bool
}

func (b *boastful) PutPins(version, expected int64, sealed, sig string) (int64, error) {
	n, err := b.KeyServer.PutPins(version, expected, sealed, sig)
	if b.pins && err == nil {
		n += 1 << 40
	}
	return n, err
}

func (b *boastful) PutMaster(w crypto.MasterWrite) (int64, error) {
	n, err := b.KeyServer.PutMaster(w)
	if b.master && err == nil {
		n += 1 << 40
	}
	return n, err
}

func TestUnsignedCountsAreNotKept(t *testing.T) {
	k := memserver.NewKeys()
	verified(t, k, "bob")
	server := &boastful{KeyServer: k.As("alice"), pins: true, master: true}
	alice, err := crypto.Open("alice", server, &crypto.MemoryStore{})
	ok(t, err)
	ok(t, alice.PublishKeys())
	var refused *crypto.IdentityError
	if _, err := alice.Setup(false); !errors.As(err, &refused) {
		t.Errorf("a made-up identity version was taken: %v", err)
	}
	server.master = false
	_, err = alice.Setup(false)
	ok(t, err)
	if _, err := alice.Encrypt(room, []string{"bob"}, text("hello bob")); !errors.As(err, &refused) {
		t.Errorf("a made-up pin count was taken: %v", err)
	}
	server.pins = false
	send(t, alice, "hello bob", "bob") // and it did not stay
}

// Mail from a device that was removed before it arrived is readable, and nobody vouches for it.
func TestMailFromARemovedDeviceIsNotAuthenticated(t *testing.T) {
	k := memserver.NewKeys()
	alice, key := verified(t, k, "alice")
	second, _ := device(t, k, "alice")
	_, err := second.Restore(key)
	ok(t, err)
	bob, s := device(t, k, "bob")
	_, err = bob.Setup(false)
	ok(t, err)
	early := send(t, second, "sent before", "bob")
	if m := read(t, bob, "m1", "alice", early, "sent before"); !m.Authenticated {
		t.Error("a listed device's key was not authenticated")
	}
	ok(t, second.ForgetRoomSession(room))
	late := send(t, second, "on its way", "bob")
	ok(t, second.DeleteDevice())
	if m := read(t, bob, "m2", "alice", late, "on its way"); m.Authenticated || m.Proven() {
		t.Error("a removed device's key was authenticated")
	}
	st, err := s.Load()
	ok(t, err)
	if len(st.BackupQueue) != 1 {
		t.Errorf("%d keys wait for the backup, want the listed device's", len(st.BackupQueue))
	}
	if m := read(t, bob, "m3", "alice", send(t, alice, "still listed", "bob"), "still listed"); !m.Authenticated {
		t.Error("the other device's key was not authenticated")
	}
}

func TestAnOlderIdentityDoesNotReplaceANewerOne(t *testing.T) {
	k := memserver.NewKeys()
	alice, s := device(t, k, "alice")
	first, err := alice.Setup(false)
	ok(t, err)
	var old crypto.OwnMaster
	k.Lock(func() { old = *k.Masters["alice"] })
	second, err := alice.Setup(true)
	ok(t, err)
	before, err := s.Load()
	ok(t, err)
	var current *crypto.OwnMaster
	k.Lock(func() { current, k.Masters["alice"] = k.Masters["alice"], &old })
	var refused *crypto.IdentityError
	if _, err := alice.Restore(first.RecoveryKey); !errors.As(err, &refused) {
		t.Errorf("an older identity was taken: %v", err)
	}
	after, err := s.Load()
	ok(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("a refused identity changed what is stored: version %d", after.Identity.Version)
	}
	k.Lock(func() { k.Masters["alice"] = current })
	_, err = alice.Restore(second.RecoveryKey)
	ok(t, err)
	state(t, alice, crypto.Verified)
}

// twoFaced answers one key query with another master key for the user's own account.
type twoFaced struct {
	crypto.KeyServer
	user  string
	other *crypto.MasterKey
}

func (s *twoFaced) QueryKeys(users []string) (crypto.KeyBatch, error) {
	b, err := s.KeyServer.QueryKeys(users)
	if s.other != nil && err == nil {
		if _, ok := b.MasterKeys[s.user]; ok {
			b.MasterKeys[s.user], s.other = *s.other, nil
		}
	}
	return b, err
}

// One answer naming another key for the user's own account must not lock this device out once the
// server answers honestly again. Its own identity is checked against what it holds, not pinned.
func TestOneLieAboutMyOwnKeyDoesNotLockMeOut(t *testing.T) {
	elsewhere := memserver.NewKeys()
	verified(t, elsewhere, "alice")
	b, err := elsewhere.As("alice").QueryKeys([]string{"alice"})
	ok(t, err)
	other, found := b.MasterKeys["alice"]
	if !found {
		t.Fatal("no master key to lie with")
	}

	k := memserver.NewKeys()
	server := &twoFaced{KeyServer: k.As("alice"), user: "alice"}
	alice, err := crypto.Open("alice", server, &crypto.MemoryStore{})
	ok(t, err)
	ok(t, alice.PublishKeys())
	_, err = alice.Setup(false)
	ok(t, err)
	server.other = &other
	_, _ = alice.Status()
	_, _ = alice.Encrypt(room, []string{"alice"}, text("while the server lies"))
	if server.other != nil {
		t.Fatal("the lie was never told")
	}
	if s, err := alice.Status(); err != nil || s.State != crypto.Verified || len(s.Pending) > 0 {
		t.Errorf("state %q, pending %v, %v", s.State, s.Pending, err)
	}
	send(t, alice, "after the server is honest", "alice")
}

// A device that kept such a change before this rule recovers when it next opens.
func TestAKeptChangeToMyOwnKeyIsDropped(t *testing.T) {
	k := memserver.NewKeys()
	store := &crypto.MemoryStore{}
	alice, err := crypto.Open("alice", k.As("alice"), store)
	ok(t, err)
	ok(t, alice.PublishKeys())
	_, err = alice.Setup(false)
	ok(t, err)
	alice.Close()
	st, err := store.Load()
	ok(t, err)
	st.Trust.Pending["alice"] = crypto.PendingChange{UserID: "alice", Pinned: st.Trust.Pins["alice"], Candidate: strings.Repeat("0", 64)}
	ok(t, store.Save(st))
	alice, err = crypto.Open("alice", k.As("alice"), store)
	ok(t, err)
	if s, err := alice.Status(); err != nil || s.State != crypto.Verified {
		t.Errorf("state %q, %v", s.State, err)
	}
	send(t, alice, "after reopening", "alice")
}
