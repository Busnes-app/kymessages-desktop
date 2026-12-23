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
		if err := e.enlist(st, st.Identity); err != nil {
			return err
		}
	}
	st.PendingEnlistment = false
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
	if err := e.freshDevice(st); err != nil {
		return err
	}
	st.Reregistered = true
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

// DeleteDevice removes this device from the server.
func (e *Engine) DeleteDevice() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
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

// judge looks users up and decides their devices against the synced pin set. First sights of
// colleagues join the shared set before any of their devices is trusted.
func (e *Engine) judge(st *State, users []string) (string, *evaluation, []KeyBatch, error) {
	tenant, batches, err := e.query(users)
	if err != nil {
		return "", nil, nil, err
	}
	if st.Identity != nil {
		if tenant != st.Identity.TenantID {
			return "", nil, nil, identityErr("The server answered for another organisation.")
		}
		staged, err := evaluate(tenant, users, batches, &st.Trust)
		if err != nil {
			return "", nil, nil, err
		}
		sights := staged.staged.Pins
		delete(sights, e.userID)
		if err := e.syncPins(st, st.Identity, pinWork{sights: sights}); err != nil {
			return "", nil, nil, err
		}
	}
	ev, err := evaluate(tenant, users, batches, &st.Trust)
	return tenant, ev, batches, err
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
