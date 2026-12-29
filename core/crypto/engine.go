// Package crypto is the device side of KyMessages' end-to-end encryption: Olm and Megolm through
// vodozemac, the post-quantum identity layer of package e2eeid, and the trust rules of
// KyMessages-Native docs/superpowers/specs/2026-11-22-e2ee-design.md. It is a port of the Android
// client's CryptoEngine, TrustEvaluator and AttachmentCipher; a wire format never changes here.
package crypto

import (
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Busnes-app/ky-primitives/hybridsig"
	"github.com/Busnes-app/ky-primitives/xwing"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

var (
	// ErrNotVerified refuses work only a verified device can do.
	ErrNotVerified = errors.New("set up encryption or verify this device before sending encrypted messages")
	// ErrClosed reports a call on an engine whose account was signed out.
	ErrClosed = errors.New("this account is signed out")
)

// errOffList is ErrNotVerified for a device that was verified once.
var errOffList error = offList{}

type offList struct{}

func (offList) Error() string {
	return "this device is not on your list of verified devices any more, so nothing was changed"
}

func (offList) Is(err error) bool { return err == ErrNotVerified }

// UncheckedError reports that whether this device is verified could not be found out: neither yes
// nor no.
type UncheckedError struct{ cause error }

func (e *UncheckedError) Error() string {
	return "could not check whether this device is still verified, so nothing was changed"
}

func (e *UncheckedError) Unwrap() error { return e.cause }

// IdentityError is a verdict about an identity, list or pin set: never retried, never signed over.
type IdentityError struct{ msg string }

func (e *IdentityError) Error() string { return e.msg }

func identityErr(msg string) error { return &IdentityError{msg} }

const (
	roomKeyV1       = "kymessages.room_key.v1"
	roomKeyV2       = "kymessages.room_key.v2"
	rotateMessages  = 100
	rotateAge       = 7 * 24 * time.Hour
	queryBatch      = 25
	batchSize       = 100
	mailboxPage     = 100
	backupBatch     = 100
	pinSyncAttempts = 3
	listAttempts    = 5
	// maxCountStep is how far past the newest count it could check a device signs one that only the
	// server names (spec §3, "Counts").
	maxCountStep = 1_000_000
)

// Engine is one account's encryption on this device. Its methods are safe for concurrent use and
// run one at a time, network calls included.
type Engine struct {
	userID string
	server KeyServer
	store  Store
	key    []byte // the pickle key, wiped by Close
	now    func() time.Time

	mu     sync.Mutex
	closed bool
	ro     *State // the stored state, for reads only; dropped by every save
	// This device, as in the stored state; replaced only by reregister.
	device Target
}

// Open loads the account's device from store, making one on first use. It publishes nothing.
func Open(userID string, server KeyServer, store Store) (*Engine, error) {
	key, err := store.PickleKey()
	if err != nil {
		return nil, err
	}
	e := &Engine{userID: userID, server: server, store: store, key: slices.Clone(key), now: time.Now}
	st, err := e.load()
	if err != nil {
		return nil, err
	}
	if st.DeviceID == "" || st.Account == "" || len(st.XWingSeed) == 0 {
		if err := e.freshDevice(st); err != nil {
			return nil, err
		}
		if err := store.Save(st); err != nil {
			return nil, err
		}
	}
	return e, e.setDevice(st)
}

func (e *Engine) freshDevice(st *State) error {
	acct, err := vodo.NewAccount()
	if err != nil {
		return err
	}
	defer acct.Close()
	pickle, err := acct.Pickle(e.key)
	if err != nil {
		return err
	}
	xw, err := xwing.Generate()
	if err != nil {
		return err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	st.DeviceID, st.Account = b64url(id), pickle
	st.Registered, st.FallbackGenerated = false, false
	st.XWingSeed, st.XWingPublic = xw.Seed(), b64(xw.Public().Bytes())
	st.Olm, st.Outbound = map[string]*OlmEntry{}, map[string]*OutboundEntry{}
	return nil
}

func (e *Engine) setDevice(st *State) error {
	acct, err := vodo.UnpickleAccount(st.Account, e.key)
	if err != nil {
		return err
	}
	defer acct.Close()
	curve, err := acct.Curve25519()
	if err != nil {
		return err
	}
	ed, err := acct.Ed25519()
	if err != nil {
		return err
	}
	e.device = Target{UserID: e.userID, DeviceID: st.DeviceID, Curve25519: curve, Ed25519: ed, XWingKey: st.XWingPublic}
	return nil
}

func (e *Engine) load() (*State, error) {
	if e.closed {
		return nil, ErrClosed
	}
	st, err := e.store.Load()
	if err != nil {
		return nil, err
	}
	st.init()
	return st, nil
}

// read is load for callers that change nothing.
func (e *Engine) read() (*State, error) {
	if e.closed {
		return nil, ErrClosed
	}
	if e.ro == nil {
		st, err := e.load()
		if err != nil {
			return nil, err
		}
		e.ro = st
	}
	return e.ro, nil
}

func (e *Engine) save(st *State) error {
	if e.closed {
		return ErrClosed
	}
	e.ro = nil
	return e.store.Save(st)
}

// Close ends the engine: nothing in flight can write afterwards, and the pickle key is wiped.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed, e.ro = true, nil
	clear(e.key)
}

// UserID is the account's user.
func (e *Engine) UserID() string { return e.userID }

// DeviceID is this device's ID.
func (e *Engine) DeviceID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.device.DeviceID
}

// --- Publishing this device ---

// PublishKeys registers this device if needed and tops up its one-time keys. A server that no
// longer knows the device gets a fresh one (see Reregistered).
func (e *Engine) PublishKeys() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.publish()
}

func (e *Engine) publish() error {
	st, err := e.load()
	if err != nil {
		return err
	}
	res, err := e.upload(st, 0, !st.FallbackGenerated)
	if errors.Is(err, ErrUnknownDevice) && st.Registered {
		if err := e.reregister(st); err != nil {
			return err
		}
		res, err = e.upload(st, 0, true)
	}
	if err != nil {
		return err
	}
	if !res.HasFallbackKey {
		if res, err = e.upload(st, 0, true); err != nil {
			return err
		}
	}
	if err := e.topUp(st, res.OneTimeKeyCount); err != nil {
		return err
	}
	if !st.PendingEnlistment {
		return nil
	}
	if st.Identity != nil {
		on, err := e.formerListed(st, st.Identity)
		if err == nil && on {
			err = e.enlist(st, st.Identity)
		}
		if err != nil {
			return err
		}
	}
	st.PendingEnlistment, st.Former = false, ""
	return e.save(st)
}

func (e *Engine) topUp(st *State, count int) error {
	acct, err := vodo.UnpickleAccount(st.Account, e.key)
	if err != nil {
		return err
	}
	limit := acct.MaxOneTimeKeys()
	acct.Close()
	if count >= limit {
		return nil
	}
	_, err = e.upload(st, limit-count, false)
	return err
}

// upload publishes the account's unpublished keys, after generating newKeys more (and a fallback
// key). The keys are stored before they are sent, so a failed upload retries the same ones.
func (e *Engine) upload(st *State, newKeys int, fallback bool) (UploadResult, error) {
	var none UploadResult
	acct, err := vodo.UnpickleAccount(st.Account, e.key)
	if err != nil {
		return none, err
	}
	defer acct.Close()
	if fallback {
		if err := acct.GenerateFallbackKey(); err != nil {
			return none, err
		}
		st.FallbackGenerated = true
	}
	if newKeys > 0 {
		if err := acct.GenerateOneTimeKeys(newKeys); err != nil {
			return none, err
		}
	}
	sign := func(keys map[string]string) ([]SignedKey, error) {
		out := []SignedKey{}
		for id, k := range keys {
			sig, err := acct.Sign(oneTimeKeyText(e.userID, e.device.DeviceID, id, k))
			if err != nil {
				return nil, err
			}
			out = append(out, SignedKey{id, k, sig})
		}
		return out, nil
	}
	up := Upload{DeviceID: e.device.DeviceID}
	otks, err := acct.OneTimeKeys()
	if err != nil {
		return none, err
	}
	if up.OneTimeKeys, err = sign(otks); err != nil {
		return none, err
	}
	fb, err := acct.FallbackKey()
	if err != nil {
		return none, err
	}
	fbs, err := sign(fb)
	if err != nil {
		return none, err
	}
	if len(fbs) > 0 {
		up.Fallback = &fbs[0]
	}
	if !st.Registered {
		sig, err := acct.Sign(deviceSelfText(e.userID, e.device.DeviceID, e.device.Curve25519, e.device.Ed25519))
		if err != nil {
			return none, err
		}
		up.DeviceKeys = &SelfKeys{e.device.Curve25519, e.device.Ed25519, sig}
	}
	if st.Account, err = acct.Pickle(e.key); err != nil {
		return none, err
	}
	if err := e.save(st); err != nil {
		return none, err
	}
	res, err := e.server.UploadKeys(up)
	if err != nil {
		return none, err
	}
	if err := acct.MarkPublished(); err != nil {
		return none, err
	}
	if st.Account, err = acct.Pickle(e.key); err != nil {
		return none, err
	}
	st.Registered = true
	return res, e.save(st)
}

// reregister replaces a device the server forgot with a fresh one, and records a notice. Room keys
// and the identity stay; the new device lists itself in publish.
func (e *Engine) reregister(st *State) error {
	if !st.PendingEnlistment {
		st.Former = st.DeviceID
	}
	if err := e.freshDevice(st); err != nil {
		return err
	}
	st.Reregistered, st.SignedAgain = true, ""
	st.PendingEnlistment = st.Identity != nil
	if err := e.save(st); err != nil {
		return err
	}
	return e.setDevice(st)
}

// Reregistered reports that this device was registered afresh and the user has not been told.
func (e *Engine) Reregistered() (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.read()
	return err == nil && st.Reregistered, err
}

// DismissReregistered clears the notice.
func (e *Engine) DismissReregistered() error {
	return e.update(func(st *State) error { st.Reregistered = false; return nil })
}

func (e *Engine) update(f func(*State) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return err
	}
	if err := f(st); err != nil {
		return err
	}
	return e.save(st)
}

// DeleteDevice removes this device from the user's signed list, as far as that works now, and then
// from the server.
func (e *Engine) DeleteDevice() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		if e.closed {
			return err
		}
	} else if st.Identity != nil {
		// Signing out goes on without it: a server that forgets the device gives it no keys either.
		_ = e.unlist(st, st.Identity)
	}
	return e.server.DeleteDevice(e.device.DeviceID)
}

// --- Trust ---

func (e *Engine) query(users []string) (string, []KeyBatch, error) {
	var out []KeyBatch
	for chunk := range slices.Chunk(users, queryBatch) {
		b, err := e.server.QueryKeys(chunk)
		if err != nil {
			return "", nil, err
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return "", nil, nil
	}
	return out[0].TenantID, out, nil
}

// verdict is one look-up of this device and other users.
type verdict struct {
	*evaluation
	tenant  string
	batches []KeyBatch
	// trusted: this exact device is on the user's newest signed list, with the identity's signature.
	trusted bool
}

// judge looks this device and users up and decides their devices against the synced pin set. Only
// a device that is itself trusted takes first sights of colleagues on; they join the shared set
// before any of their devices is trusted. st needs an identity. The result is not committed.
func (e *Engine) judge(st *State, users []string) (*verdict, error) {
	id := st.Identity
	all := []string{e.userID}
	for _, u := range users {
		if !slices.Contains(all, u) {
			all = append(all, u)
		}
	}
	var unshared bool // written only once this device is known to be trusted
	if err := e.syncPins(st, id, pinWork{unshared: &unshared}); err != nil {
		return nil, err
	}
	v, err := e.look(st, all)
	if err != nil {
		return nil, err
	}
	keys := e.device.Curve25519 + "\n" + e.device.Ed25519 + "\n" + e.device.XWingKey
	if !v.trusted && st.SignedAgain != keys && slices.Contains(v.allowed[e.userID], e.device.DeviceID) {
		// The list names this device, but the server shows it without its signature, or with others'.
		if err := e.signSelf(id); err != nil {
			if !refusal(err) {
				return nil, err
			}
		} else {
			st.SignedAgain = keys
			if err := e.save(st); err != nil {
				return nil, err
			}
			if v, err = e.look(st, all); err != nil {
				return nil, err
			}
		}
	}
	if v.trusted {
		st.SignedAgain = ""
	}
	sights := v.staged.Pins
	delete(sights, e.userID)
	if v.trusted && (unshared || len(sights) > 0) {
		if err := e.syncPins(st, id, pinWork{sights: sights}); err != nil {
			return nil, err
		}
		if v.evaluation, err = evaluate(v.tenant, all, v.batches, &st.Trust); err != nil {
			return nil, err
		}
		v.trusted = slices.Contains(v.targets, e.device)
	}
	if !v.trusted {
		v.onlyKnown(st)
	}
	return v, nil
}

func (e *Engine) look(st *State, users []string) (*verdict, error) {
	tenant, batches, err := e.query(users)
	if err != nil {
		return nil, err
	}
	if tenant != st.Identity.TenantID {
		return nil, identityErr("The server answered for another organisation.")
	}
	ev, err := evaluate(tenant, users, batches, &st.Trust)
	if err != nil {
		return nil, err
	}
	return &verdict{ev, tenant, batches, slices.Contains(ev.targets, e.device)}, nil
}

// onlyKnown leaves out everyone who was not pinned before, for a device that may not pin.
func (v *verdict) onlyKnown(st *State) {
	v.targets = slices.DeleteFunc(v.targets, func(t Target) bool {
		if t.Bot {
			owner := st.Trust.BotOwners[t.UserID]
			return owner == "" || st.Trust.Pins[owner] == ""
		}
		return st.Trust.Pins[t.UserID] == ""
	})
	v.staged.Pins, v.staged.BotOwners, v.staged.PQ = nil, nil, nil
}

// refusal reports that the server took a request in and said no, unlike an outage.
func refusal(err error) bool {
	var r interface{ Refusal() bool }
	return errors.Is(err, ErrConflict) || errors.Is(err, ErrUnknownDevice) || (errors.As(err, &r) && r.Refusal())
}

// stillVerified refuses unless this device passes, right now, the check its messages must pass.
func (e *Engine) stillVerified(st *State) error {
	if st.Identity == nil {
		return ErrNotVerified
	}
	_, err := e.verifiedLook(st, nil)
	return err
}

// verifiedLook is judge for work that only a verified device may do; it stores what it learnt.
func (e *Engine) verifiedLook(st *State, users []string) (*verdict, error) {
	v, err := e.judge(st, users)
	var refused *IdentityError
	switch {
	case errors.As(err, &refused) || errors.Is(err, ErrClosed):
		return nil, err
	case err != nil:
		return nil, &UncheckedError{err}
	}
	v.commit(&st.Trust)
	if err := e.save(st); err != nil {
		return nil, err
	}
	if !v.trusted {
		return nil, errOffList
	}
	return v, nil
}

// matchesPin reports whether these are the identity keys pinned for a device, or none are yet.
func matchesPin(st *State, user, device, curve, ed string) bool {
	p, ok := st.DevicePins[devKey(user, device)]
	return !ok || p == devicePin{curve, ed}
}

// pinDevice keeps the first identity keys of a device and refuses any others under its ID. Call it
// only once the user's master key has vouched for the keys: a pin cannot be taken back.
func pinDevice(st *State, user, device, curve, ed string) bool {
	if !matchesPin(st, user, device, curve, ed) {
		return false
	}
	st.DevicePins[devKey(user, device)] = devicePin{curve, ed}
	return true
}

// PendingChanges are the identity changes waiting for the user, by user ID.
func (e *Engine) PendingChanges() ([]PendingChange, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.read()
	if err != nil {
		return nil, err
	}
	return sortedPending(st), nil
}

func sortedPending(st *State) []PendingChange {
	out := []PendingChange{}
	for _, p := range st.Trust.Pending {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b PendingChange) int { return strings.Compare(a.UserID, b.UserID) })
	return out
}

func publicText(k *hybridsig.PrivateKey) string { return b64(k.Public().Bytes()) }

func selfSigned(tenant, user string, m *MasterKey, pub *hybridsig.PublicKey) bool {
	return signed(pub, e2eeid.DomainMaster, e2eeid.MasterSelfMessage(tenant, user, pub), m.SelfSignature)
}
