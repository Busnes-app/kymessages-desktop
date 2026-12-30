package crypto

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Busnes-app/ky-primitives/hybridsig"
	"github.com/Busnes-app/ky-primitives/kt"
	"github.com/Busnes-app/ky-primitives/xwing"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

// Identity states, as Status reports them.
const (
	NoIdentity = "none"       // the user has no identity yet: Setup
	Unverified = "unverified" // it exists, this device does not hold or is not on it
	Verified   = "verified"
	Moved      = "moved"     // it was reset on another device
	Unchecked  = "unchecked" // it could not be found out: neither verified nor not
)

// Status is this device's place in the user's identity.
type Status struct {
	State       string          `json:"state"`
	DeviceID    string          `json:"device_id"`
	Fingerprint string          `json:"fingerprint"`
	Pending     []PendingChange `json:"pending"`
	// Problem says why this device is not Verified although it holds the identity: the server's
	// device list is not one to trust, or it shows no identity at all.
	Problem string `json:"problem"`
}

// Status asks the server for the user's identity and compares it with this device's. Verified takes
// the same check as sending a message; the server's word is never enough. A check that could not be
// finished is Unchecked, with the reason as the Problem.
func (e *Engine) Status() (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.read()
	if err != nil {
		return Status{}, err
	}
	out := Status{State: NoIdentity, DeviceID: e.device.DeviceID, Pending: sortedPending(st)}
	unchecked := func(err error) (Status, error) {
		if errors.Is(err, ErrClosed) {
			return Status{}, err
		}
		out.State, out.Problem = Unchecked, err.Error()
		return out, nil
	}
	ans, err := e.server.Master()
	if err != nil {
		return unchecked(err)
	}
	if ans.Master == nil {
		if st.Identity != nil && st.Identity.TenantID == ans.TenantID {
			out.State = Moved // this device holds one, so "none" is not the server's to say
			out.Problem = "the server shows no encryption identity for this account any more. This device keeps its own"
		}
		return out, nil
	}
	pub, err := parseMaster(ans.Master.MasterKey.MasterKey)
	if err != nil {
		return out, identityErr("The server's encryption identity cannot be read.")
	}
	out.Fingerprint = fingerprintHex(pub)
	id := st.Identity
	switch {
	case id == nil:
		out.State = Unverified
	case id.TenantID != ans.TenantID || id.Version != ans.Master.Version || id.Fingerprint != out.Fingerprint:
		out.State = Moved
	default:
		out.State = Unverified
		listed, err := e.listed(ans.Master, pub)
		if err == nil && listed {
			listed, err = e.passes()
		}
		var refused *IdentityError
		switch {
		case errors.As(err, &refused):
			out.Problem = refused.Error()
		case err != nil:
			return unchecked(err)
		case listed:
			out.State = Verified
		}
		if st, err := e.read(); err == nil {
			out.Pending = sortedPending(st)
		}
	}
	return out, nil
}

// passes reports whether this device passes the check its messages must pass.
func (e *Engine) passes() (bool, error) {
	st, err := e.load()
	if err != nil {
		return false, err
	}
	v, err := e.judge(st, nil)
	if err != nil {
		return false, err
	}
	v.commit(&st.Trust)
	return v.trusted, e.save(st)
}

// PeerVerified reports whether another device of this user is verified by now: signed by the
// identity and on its list.
func (e *Engine) PeerVerified(deviceID string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return false, err
	}
	if st.Identity == nil {
		return false, ErrNotVerified
	}
	v, err := e.verifiedLook(st, nil)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(v.targets, func(t Target) bool {
		return t.UserID == e.userID && t.DeviceID == deviceID
	}), nil
}

// listed reports whether m's device list names this device, once the list has passed the same
// checks as before a write. A newer list becomes this device's mark.
func (e *Engine) listed(m *OwnMaster, pub *hybridsig.PublicKey) (bool, error) {
	st, err := e.load()
	if err != nil {
		return false, err
	}
	id := st.Identity
	if !selfSigned(id.TenantID, e.userID, &m.MasterKey, pub) {
		return false, identityErr("The server's encryption identity is not signed by its own key.")
	}
	if m.DeviceList != nil && !validList(id.TenantID, e.userID, id.Version, m.DeviceList, pub) {
		return false, identityErr("The server's device list is not signed by this identity.")
	}
	key := markKey(id.TenantID, e.userID, id.Fingerprint, id.Version)
	before := st.Trust.ListMarks[key]
	if err := e.observeList(st, id, m.DeviceList); err != nil {
		return false, err
	}
	if st.Trust.ListMarks[key] != before {
		if err := e.save(st); err != nil {
			return false, err
		}
	}
	return m.DeviceList != nil && slices.Contains(m.DeviceList.DeviceIDs, e.device.DeviceID), nil
}

// SetupResult carries the recovery key, which is for showing once.
type SetupResult struct {
	RecoveryKey string `json:"recovery_key"`
	Fingerprint string `json:"fingerprint"`
}

// Setup is PrepareSetup and ConfirmSetup in one, for the demo and tests, where nobody has to write
// the recovery key down.
func (e *Engine) Setup(reset bool) (SetupResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.prepareSetup(reset)
	if err == nil {
		err = e.confirmSetup()
	}
	if err != nil {
		return SetupResult{}, err
	}
	return r, nil
}

// PrepareSetup makes an identity for the user's first device, or (reset) one to replace theirs, and
// returns its recovery key to show. Nothing is published or stored until ConfirmSetup: the user has
// to have saved the key first. A set-up that was confirmed and failed half way gives its key again.
func (e *Engine) PrepareSetup(reset bool) (SetupResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.prepareSetup(reset)
}

// CancelSetup forgets an identity that was prepared and not confirmed.
func (e *Engine) CancelSetup() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropPrepared()
}

// ConfirmSetup publishes the prepared identity: the user has saved its recovery key. After an error
// it can be called again, also when the app was started anew, and goes on where it stopped.
func (e *Engine) ConfirmSetup() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.confirmSetup()
}

func (e *Engine) dropPrepared() {
	if p := e.prepared; p != nil {
		clear(p.MasterSeed)
		clear(p.BackupSeed)
		clear(p.RecoverySecret)
		e.prepared = nil
	}
}

// at compares p with the identity the server shows: whether p is that one already, and otherwise
// whether p can still be published after it.
func (p *PendingSetup) at(ans MasterAnswer) (published, fits bool) {
	if p == nil || p.TenantID != ans.TenantID {
		return false, false
	}
	if ans.Master == nil {
		return false, p.ExpectedVersion == 0
	}
	if ans.Master.Version == p.ExpectedVersion+1 {
		k, err := e2eeid.MasterFromSeed(p.MasterSeed)
		return err == nil && publicText(k) == ans.Master.MasterKey.MasterKey, false
	}
	return false, ans.Master.Version == p.ExpectedVersion
}

func (e *Engine) prepareSetup(reset bool) (SetupResult, error) {
	var none SetupResult
	e.dropPrepared()
	st, err := e.load()
	if err != nil {
		return none, err
	}
	ans, err := e.server.Master()
	if err != nil {
		return none, err
	}
	p := st.PendingSetup
	published, fits := p.at(ans)
	if !published {
		var expected int64
		if ans.Master != nil {
			if !reset {
				return none, errors.New("an encryption identity already exists; verify this device instead")
			}
			expected = ans.Master.Version
		} else if !reset && st.Identity != nil && st.Identity.TenantID == ans.TenantID {
			return none, errors.New("this device already holds an encryption identity, which the server left out; start over with new keys only if you reset it")
		}
		var known int64
		if id := st.Identity; id != nil && id.TenantID == ans.TenantID && id.Version <= expected {
			known = id.Version
		}
		if !plausible(expected, known) {
			return none, identityErr("The server named an unusable identity version. Nothing was changed.")
		}
		if !fits {
			if p, err = newSetup(ans.TenantID, expected); err != nil {
				return none, err
			}
			e.prepared = p
		}
	}
	if e.prepared == nil {
		defer clear(p.RecoverySecret) // it was confirmed, and is in the store
	}
	priv, err := e2eeid.MasterFromSeed(p.MasterSeed)
	if err != nil {
		return none, err
	}
	text, err := e2eeid.FormatRecoveryKey(p.RecoverySecret)
	return SetupResult{text, fingerprintHex(priv.Public())}, err
}

func (e *Engine) confirmSetup() error {
	st, err := e.load()
	if err != nil {
		return err
	}
	p := e.prepared
	if p == nil {
		p = st.PendingSetup
	}
	if p == nil {
		return errors.New("there is no new recovery key to confirm; start again")
	}
	ans, err := e.server.Master()
	if err != nil {
		return err
	}
	published, fits := p.at(ans)
	if !published && !fits {
		e.dropPrepared()
		return identityErr("This account's encryption changed in the meantime. Nothing was published, and this recovery key opens nothing; start again.")
	}
	if e.prepared != nil {
		st.PendingSetup = p
		if err := e.save(st); err != nil {
			return err
		}
		e.prepared = nil
	}
	defer clear(p.RecoverySecret) // a set-up to resume is read from the store again
	priv, err := e2eeid.MasterFromSeed(p.MasterSeed)
	if err != nil {
		return err
	}
	backup, err := xwing.FromSeed(p.BackupSeed)
	if err != nil {
		return err
	}
	version := p.ExpectedVersion + 1
	if !published {
		w, err := e.masterWrite(p, priv, backup)
		if err != nil {
			return err
		}
		got, err := e.server.PutMaster(w)
		if err != nil {
			return err
		}
		if got != version {
			return identityErr("The server stored the encryption identity at another version.")
		}
	}
	id := &Identity{
		TenantID: p.TenantID, Version: version, MasterKey: publicText(priv), Fingerprint: fingerprintHex(priv.Public()),
		MasterSeed: p.MasterSeed, BackupKey: b64(backup.Public().Bytes()), BackupSeed: p.BackupSeed,
	}
	e.take(st, id)
	// Stored before listing this device, so a failure there loses nothing.
	if err := e.save(st); err != nil {
		return err
	}
	if err := e.enlist(st, id); err != nil {
		return err
	}
	st.PendingSetup = nil
	return e.save(st)
}

func newSetup(tenant string, expected int64) (*PendingSetup, error) {
	k, err := hybridsig.Generate()
	if err != nil {
		return nil, err
	}
	b, err := xwing.Generate()
	if err != nil {
		return nil, err
	}
	r, err := e2eeid.NewSecret()
	return &PendingSetup{tenant, expected, e2eeid.MasterSeed(k), b.Seed(), r}, err
}

func (e *Engine) masterWrite(p *PendingSetup, priv *hybridsig.PrivateKey, backup xwing.PrivateKey) (MasterWrite, error) {
	w := MasterWrite{ExpectedVersion: p.ExpectedVersion, MasterKey: publicText(priv)}
	self, err1 := priv.Sign(e2eeid.DomainMaster, e2eeid.MasterSelfMessage(p.TenantID, e.userID, priv.Public()))
	pub := backup.Public().Bytes()
	bsig, err2 := priv.Sign(e2eeid.DomainBackupKey, e2eeid.BackupKeyMessage(p.TenantID, e.userID, p.ExpectedVersion+1, pub))
	wm, err3 := e2eeid.WrapRecovery(p.RecoverySecret, "master-key", p.TenantID, e.userID, p.MasterSeed)
	wb, err4 := e2eeid.WrapRecovery(p.RecoverySecret, "backup-key", p.TenantID, e.userID, p.BackupSeed)
	w.SelfSignature = b64(self)
	w.BackupKey.PublicKey, w.BackupKey.Signature = b64(pub), b64(bsig)
	w.Recovery.WrappedMasterKey, w.Recovery.WrappedBackupKey = b64(wm), b64(wb)
	return w, errors.Join(err1, err2, err3, err4)
}

// take makes id this device's identity. A new one queues all verified room keys for its backup.
func (e *Engine) take(st *State, id *Identity) {
	if old := st.Identity; old == nil || old.Version != id.Version || old.Fingerprint != id.Fingerprint {
		for _, m := range []map[string]*InboundEntry{st.Inbound, st.Covers} {
			for k, s := range m {
				if s.Verified {
					st.BackupQueue[k] = true
				}
			}
		}
	}
	st.Identity = id
	st.Trust.Pins[e.userID] = id.Fingerprint
	delete(st.Trust.Pending, e.userID)
}

// Restore verifies this device with the recovery key and restores the key backup. It returns how
// many sessions came back.
func (e *Engine) Restore(recoveryKey string) (int, error) {
	secret, err := e2eeid.ParseRecoveryKey(recoveryKey)
	if err != nil {
		return 0, errors.New("that is not a recovery key; check for a mistyped or missing group")
	}
	defer clear(secret)
	e.mu.Lock()
	defer e.mu.Unlock()
	ans, err := e.server.Master()
	if err != nil {
		return 0, err
	}
	if ans.Master == nil {
		return 0, errors.New("this account has no encryption identity yet")
	}
	unwrap := func(purpose, wrapped string) ([]byte, error) {
		b, err := e2eeid.DecodeB64(wrapped)
		if err == nil {
			b, err = e2eeid.UnwrapRecovery(secret, purpose, ans.TenantID, e.userID, b)
		}
		if err != nil {
			return nil, errors.New("this recovery key does not open this account's encryption identity")
		}
		return b, nil
	}
	m, err := unwrap("master-key", ans.Master.Recovery.WrappedMasterKey)
	if err != nil {
		return 0, err
	}
	b, err := unwrap("backup-key", ans.Master.Recovery.WrappedBackupKey)
	if err != nil {
		return 0, err
	}
	return e.adopt(ans, m, b, "")
}

// adopt checks that the seeds are the published identity's, syncs the pins, lists this device and
// restores the backup. Nothing is taken on unless every check passes.
func (e *Engine) adopt(ans MasterAnswer, masterSeed, backupSeed []byte, wantFP string) (int, error) {
	priv, err := e2eeid.MasterFromSeed(masterSeed)
	if err != nil {
		return 0, err
	}
	backup, err := xwing.FromSeed(backupSeed)
	if err != nil {
		return 0, err
	}
	m, pub := ans.Master, priv.Public()
	fp := fingerprintHex(pub)
	if wantFP != "" && wantFP != fp {
		return 0, identityErr("The transferred key does not match the verification code.")
	}
	if m.MasterKey.MasterKey != publicText(priv) || !selfSigned(ans.TenantID, e.userID, &m.MasterKey, pub) {
		return 0, identityErr("The recovered key is not this account's published identity.")
	}
	bpub := backup.Public().Bytes()
	if m.BackupKey.PublicKey != b64(bpub) || !signed(pub, e2eeid.DomainBackupKey,
		e2eeid.BackupKeyMessage(ans.TenantID, e.userID, m.Version, bpub), m.BackupKey.Signature) {
		return 0, identityErr("The recovered backup key is not this account's published one.")
	}
	st, err := e.load()
	if err != nil {
		return 0, err
	}
	// The recovery key and the signatures of an identity from before a reset stay good, so only what
	// this device holds tells that the server shows an old one.
	if old := st.Identity; old != nil && old.TenantID == ans.TenantID &&
		(m.Version < old.Version || (m.Version == old.Version && fp != old.Fingerprint)) {
		return 0, identityErr("The server shows an older encryption identity than the one this device holds. Nothing was changed.")
	}
	id := &Identity{
		TenantID: ans.TenantID, Version: m.Version, MasterKey: m.MasterKey.MasterKey, Fingerprint: fp,
		MasterSeed: masterSeed, BackupKey: m.BackupKey.PublicKey, BackupSeed: backupSeed, BackupGeneration: m.BackupGeneration,
	}
	if !plausible(id.BackupGeneration, 0) {
		return 0, errGeneration
	}
	if m.DeviceList != nil && !validList(id.TenantID, e.userID, id.Version, m.DeviceList, pub) {
		return 0, identityErr("The server's device list is not signed by the recovered identity.")
	}
	if err := e.observeList(st, id, m.DeviceList); err != nil {
		return 0, err
	}
	if err := e.syncPins(st, id, pinWork{}); err != nil {
		return 0, err
	}
	if err := e.enlist(st, id); err != nil {
		return 0, err
	}
	e.take(st, id)
	// The identity is durable before the backup pages in, so a failed page only delays history.
	if err := e.save(st); err != nil {
		return 0, err
	}
	n, err := e.restoreBackup(st, id, backup)
	if serr := e.save(st); serr != nil {
		return n, serr
	}
	return n, err
}

// --- The signed device list ---

// observeList raises this device's high-water mark for its own list and refuses a rollback, a fork
// or a list that vanished.
func (e *Engine) observeList(st *State, id *Identity, l *DeviceList) error {
	key := markKey(id.TenantID, e.userID, id.Fingerprint, id.Version)
	mark := lookup(st.Trust.ListMarks, key)
	if mark != nil && mark.Forked && (l == nil || l.Epoch <= mark.Epoch) {
		return identityErr("The server showed two different device lists for this identity.")
	}
	if l == nil {
		if mark != nil {
			return identityErr("The server left out this account's signed device list.")
		}
		return nil
	}
	if mark != nil && l.Epoch < mark.Epoch {
		return identityErr("The server returned an older device list than one already seen.")
	}
	next := advance(mark, l.Epoch, e2eeid.DeviceListDigest(l.DeviceIDs))
	st.Trust.ListMarks[key] = *next
	if next.Forked {
		if err := e.save(st); err != nil {
			return err
		}
		return identityErr("The server showed two different device lists for this identity.")
	}
	return nil
}

// ownMaster is the published identity, checked to still be id.
func (e *Engine) ownMaster(id *Identity, pub *hybridsig.PublicKey) (*OwnMaster, error) {
	ans, err := e.server.Master()
	if err != nil {
		return nil, err
	}
	m := ans.Master
	if m == nil || ans.TenantID != id.TenantID || m.Version != id.Version ||
		m.MasterKey.MasterKey != id.MasterKey || !selfSigned(id.TenantID, e.userID, &m.MasterKey, pub) {
		return nil, identityErr("This account's encryption identity changed. Verify this device again.")
	}
	return m, nil
}

// plausible reports whether count, which only the server named, may be signed or kept by a device
// whose newest checked count is known.
func plausible(count, known int64) bool {
	return count >= 0 && count < maxCount && count-known <= maxCountStep
}

var errGeneration = identityErr("The server named an unusable generation of the key backup. Nothing was changed.")

// signSelf gives the server the identity's signature over this device's keys.
func (e *Engine) signSelf(id *Identity) error {
	priv, err := id.master()
	if err != nil {
		return err
	}
	xw, err := e2eeid.DecodeB64(e.device.XWingKey)
	if err != nil {
		return err
	}
	sig, err := priv.Sign(e2eeid.DomainDeviceV3, e2eeid.DeviceMessageV3(id.TenantID, e.userID, e.device.DeviceID,
		e.device.Curve25519, e.device.Ed25519, xw))
	if err != nil {
		return err
	}
	return e.server.SignDevice(e.device.DeviceID, id.Version, b64(sig), e.device.XWingKey)
}

// enlist cross-signs this device and adds it to the signed device list.
func (e *Engine) enlist(st *State, id *Identity) error {
	if err := e.signSelf(id); err != nil {
		return err
	}
	return e.editList(st, id, func(ids []string) []string {
		if !slices.Contains(ids, e.device.DeviceID) {
			ids = append(ids, e.device.DeviceID)
			slices.Sort(ids)
		}
		return ids
	})
}

// unlist takes devices off the signed device list.
func (e *Engine) unlist(st *State, id *Identity, devices []string) error {
	return e.editList(st, id, func(ids []string) []string {
		return slices.DeleteFunc(ids, func(d string) bool { return slices.Contains(devices, d) })
	})
}

// formerListed reports whether the device this one stands in for is still on the user's list: a
// device that was taken off does not come back by itself.
func (e *Engine) formerListed(st *State, id *Identity) (bool, error) {
	if st.Former == "" {
		return true, nil // stored before Former was
	}
	priv, err := id.master()
	if err != nil {
		return false, err
	}
	l, err := e.ownList(st, id, priv)
	return l != nil && slices.Contains(l.DeviceIDs, st.Former), err
}

// ownList is the user's current device list (nil if there never was one), signed by id and no
// older than one already seen.
func (e *Engine) ownList(st *State, id *Identity, priv *hybridsig.PrivateKey) (*DeviceList, error) {
	m, err := e.ownMaster(id, priv.Public())
	if err != nil {
		return nil, err
	}
	if m.DeviceList != nil && !validList(id.TenantID, e.userID, id.Version, m.DeviceList, priv.Public()) {
		return nil, identityErr("The server's device list is not signed by this identity.")
	}
	return m.DeviceList, e.observeList(st, id, m.DeviceList)
}

// editList signs the device list that edit makes of a copy of the current one, unless it is the
// same, reserving the next epoch before signing it.
func (e *Engine) editList(st *State, id *Identity, edit func([]string) []string) error {
	priv, err := id.master()
	if err != nil {
		return err
	}
	for range listAttempts {
		done, err := e.editListOnce(st, id, priv, edit)
		if done || (err != nil && !errors.Is(err, ErrConflict)) {
			return err
		}
	}
	return ErrConflict
}

func (e *Engine) editListOnce(st *State, id *Identity, priv *hybridsig.PrivateKey, edit func([]string) []string) (bool, error) {
	l, err := e.ownList(st, id, priv)
	if err != nil {
		return false, err
	}
	have := []string{}
	var expected int64
	if l != nil {
		have, expected = l.DeviceIDs, l.Epoch
	}
	ids := edit(append([]string{}, have...))
	if slices.Equal(ids, have) {
		return true, nil
	}
	digest := e2eeid.DeviceListDigest(ids)
	rsig, err := priv.Sign(e2eeid.DomainDeviceListReserve, e2eeid.DeviceListReserveMessage(id.TenantID, e.userID, id.Version, expected, digest))
	if err != nil {
		return false, err
	}
	asked := e.now()
	epoch, ms, err := e.server.ReserveList(id.Version, expected, digest, b64(rsig))
	if err != nil {
		return false, err
	}
	if epoch <= expected || !plausible(epoch, expected) {
		return false, identityErr("The server granted an unusable device list epoch. Nothing was changed.")
	}
	msg, err := e2eeid.DeviceListMessage(id.TenantID, e.userID, id.Version, epoch, ids)
	if err != nil {
		return false, err
	}
	// Counted from before the request, so a grant that arrives late is not signed under once spent.
	if e.now().Sub(asked) >= time.Duration(ms)*time.Millisecond {
		return false, ErrConflict
	}
	lsig, err := priv.Sign(e2eeid.DomainDeviceList, msg)
	if err != nil {
		return false, err
	}
	got, err := e.server.PutList(id.Version, expected, DeviceList{epoch, ids, b64(lsig)})
	if err != nil {
		return false, err
	}
	if got != epoch {
		return false, identityErr("The server stored the device list at another epoch.")
	}
	st.Trust.ListMarks[markKey(id.TenantID, e.userID, id.Fingerprint, id.Version)] = Mark{Epoch: epoch, Digest: digest}
	return true, nil
}

// --- Verifying a new device with a code ---

// Offer is what a verified device shows a new one.
type Offer struct {
	PairingID   string `json:"pairing_id"`
	Text        string `json:"text"`
	ExpiresInMS int64  `json:"expires_in_ms"`
	secret      []byte
}

// Peer is the device that answered an Offer. Both screens must show the same Code.
type Peer struct {
	DeviceID  string `json:"device_id"`
	Code      string `json:"code"`
	ephemeral string
}

// Join is the new device's side of an Offer.
type Join struct {
	Code string `json:"code"`
	qr   e2eeid.QRCode
	id   string
	priv xwing.PrivateKey
}

// OfferVerification starts a pairing for one of the user's other devices.
func (e *Engine) OfferVerification() (*Offer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return nil, err
	}
	if err := e.stillVerified(st); err != nil {
		return nil, err
	}
	p, err := e.server.StartPairing(e.device.DeviceID)
	if err != nil {
		return nil, err
	}
	id, err := unb64url(p.PairingID)
	if err != nil {
		return nil, err
	}
	secret, err := e2eeid.NewSecret()
	if err != nil {
		return nil, err
	}
	fp, err := hex.DecodeString(st.Identity.Fingerprint)
	if err != nil {
		return nil, err
	}
	qr, err := e2eeid.QRCode{PairingID: id, Secret: secret, Fingerprint: fp}.Bytes()
	if err != nil {
		return nil, err
	}
	return &Offer{p.PairingID, b64url(qr), p.ExpiresInMS, secret}, nil
}

// PollOffer returns the device that joined, or nil while none has.
func (e *Engine) PollOffer(o *Offer) (*Peer, error) {
	p, err := e.server.Pairing(o.PairingID)
	if err != nil || p.NewDevice == "" || p.EphemeralKey == "" {
		return nil, err
	}
	b, err := e2eeid.DecodeB64(p.EphemeralKey)
	if err != nil {
		return nil, err
	}
	if _, err := xwing.ParsePublicKey(b); err != nil {
		return nil, err
	}
	code, err := e2eeid.ComparisonCode(o.secret, o.PairingID, p.NewDevice, b)
	return &Peer{p.NewDevice, code, p.EphemeralKey}, err
}

// Approve sends the identity to peer, exactly as shown. The user has compared the codes.
func (e *Engine) Approve(o *Offer, peer *Peer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return err
	}
	if err := e.stillVerified(st); err != nil {
		return err
	}
	pub, err := parseXWing(peer.ephemeral)
	if err != nil {
		return err
	}
	keys := e2eeid.Fields(st.Identity.MasterSeed, st.Identity.BackupSeed)
	defer clear(keys)
	sealed, err := e2eeid.SealTransfer(pub, o.secret, o.PairingID, e.device.DeviceID, peer.DeviceID, keys)
	if err != nil {
		return err
	}
	return e.server.SealPairing(o.PairingID, e.device.DeviceID, b64(sealed))
}

// CancelOffer ends a pairing whose keys were not sent.
func (e *Engine) CancelOffer(pairingID string) error { return e.server.DeletePairing(pairingID, true) }

// JoinVerification answers the code another device shows.
func (e *Engine) JoinVerification(text string) (*Join, error) {
	raw, err := unb64url(trim(text))
	if err != nil {
		return nil, e2eeid.ErrQR
	}
	qr, err := e2eeid.ParseQRCode(raw)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ans, err := e.server.Master()
	if err != nil {
		return nil, err
	}
	if ans.Master == nil {
		return nil, identityErr("This account has no encryption identity yet.")
	}
	pub, err := parseMaster(ans.Master.MasterKey.MasterKey)
	if err != nil {
		return nil, err
	}
	if fp := e2eeid.Fingerprint(pub); subtle.ConstantTimeCompare(fp[:], qr.Fingerprint) != 1 {
		return nil, identityErr("This code is for another account or an identity that has been reset.")
	}
	priv, err := xwing.Generate()
	if err != nil {
		return nil, err
	}
	j := &Join{qr: qr, id: b64url(qr.PairingID), priv: priv}
	eph := priv.Public().Bytes()
	if j.Code, err = e2eeid.ComparisonCode(qr.Secret, j.id, e.device.DeviceID, eph); err != nil {
		return nil, err
	}
	return j, e.server.JoinPairing(j.id, e.device.DeviceID, b64(eph))
}

// FinishJoin takes the identity once the other device has approved; done is false until then. The
// user has confirmed on this device that the codes match.
func (e *Engine) FinishJoin(j *Join) (done bool, restored int, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return false, 0, err
	}
	if p := st.PendingAdoption; p == nil || p.PairingID != j.id {
		s, err := e.server.Pairing(j.id)
		if err != nil || !s.Sealed {
			return false, 0, err
		}
		from, sealed, err := e.server.ConsumePairing(j.id, e.device.DeviceID)
		if err != nil {
			return false, 0, err
		}
		raw, err := e2eeid.DecodeB64(sealed)
		if err != nil {
			return false, 0, err
		}
		keys, err := e2eeid.OpenTransfer(j.priv, j.qr.Secret, j.id, from, e.device.DeviceID, raw)
		if err != nil {
			return false, 0, err
		}
		defer clear(keys)
		m, b, err := splitTransfer(keys)
		if err != nil {
			return false, 0, err
		}
		// The pairing is spent: keep the seeds until they are adopted.
		st.PendingAdoption = &PendingAdoption{j.id, hex.EncodeToString(j.qr.Fingerprint), m, b}
		if err := e.save(st); err != nil {
			return false, 0, err
		}
	}
	n, err := e.finishAdoption(st.PendingAdoption)
	return err == nil, n, err
}

// ResumeAdoption finishes a verification that failed after its keys arrived. It does nothing
// without one.
func (e *Engine) ResumeAdoption() (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil || st.PendingAdoption == nil {
		return false, err
	}
	_, err = e.finishAdoption(st.PendingAdoption)
	return err == nil, err
}

func (e *Engine) finishAdoption(p *PendingAdoption) (int, error) {
	ans, err := e.server.Master()
	if err != nil {
		return 0, err
	}
	if ans.Master == nil {
		return 0, identityErr("This account has no encryption identity any more.")
	}
	n, err := e.adopt(ans, p.MasterSeed, p.BackupSeed, p.Fingerprint)
	if err != nil {
		return n, err
	}
	st, err := e.load()
	if err != nil {
		return n, err
	}
	st.PendingAdoption = nil
	return n, e.save(st)
}

func splitTransfer(b []byte) (master, backup []byte, err error) {
	const m, x = e2eeid.MasterSeedBytes, 32
	if len(b) != 4+m+4+x {
		return nil, nil, e2eeid.ErrOpen
	}
	master, backup = slices.Clone(b[4:4+m]), slices.Clone(b[8+m:])
	if !slices.Equal(e2eeid.Fields(master, backup), b) {
		return nil, nil, e2eeid.ErrOpen
	}
	return master, backup, nil
}

// --- Key backup ---

type backupPlain struct {
	V            int    `json:"v"`
	RoomID       string `json:"room_id"`
	SenderKey    string `json:"sender_key"`
	SessionID    string `json:"session_id"`
	FirstIndex   int64  `json:"first_index"`
	SenderUser   string `json:"sender_user"`
	SenderDevice string `json:"sender_device"`
	SessionKey   string `json:"session_key"`
}

// FlushBackup uploads the room keys waiting for the key backup and returns how many were stored.
// Entries the server refuses stay queued.
func (e *Engine) FlushBackup() (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return 0, err
	}
	id := st.Identity
	if id == nil || len(st.BackupQueue) == 0 {
		return 0, nil
	}
	priv, err := id.master()
	if err != nil {
		return 0, err
	}
	pub, err := parseXWing(id.BackupKey)
	if err != nil {
		return 0, err
	}
	stored := 0
	for chunk := range slices.Chunk(sortedKeys(st.BackupQueue), backupBatch) {
		var keys []string
		var entries []e2eeid.BackupEntry
		var blobs [][]byte
		var out []BackupSession
		for _, k := range chunk {
			rec := earliestVerified(st.Inbound[k], st.Covers[k])
			if rec == nil {
				delete(st.BackupQueue, k)
				continue
			}
			ref, sealed, err := e.sealSession(rec, pub, id.MasterSeed)
			if err != nil {
				return stored, err
			}
			keys, entries, blobs = append(keys, k), append(entries, ref), append(blobs, sealed)
			out = append(out, BackupSession{ref.RoomID, ref.SenderKey, ref.SessionID, ref.FirstIndex, b64(sealed)})
		}
		if len(out) == 0 {
			continue
		}
		write := func() (BackupResult, error) {
			sig, err := priv.Sign(e2eeid.DomainBackupWrite,
				e2eeid.BackupWriteMessage(id.TenantID, e.userID, id.Version, id.BackupGeneration, entries, blobs))
			if err != nil {
				return BackupResult{}, err
			}
			return e.server.PutBackup(id.Version, id.BackupGeneration, out, b64(sig))
		}
		res, err := write()
		if errors.Is(err, ErrConflict) {
			// The backup was deleted since: its generation moved on.
			m, merr := e.ownMaster(id, priv.Public())
			if merr != nil {
				return stored, merr
			}
			if m.BackupGeneration < id.BackupGeneration || !plausible(m.BackupGeneration, id.BackupGeneration) {
				return stored, errGeneration
			}
			id.BackupGeneration = m.BackupGeneration
			res, err = write()
		}
		if err != nil {
			return stored, errors.Join(err, e.save(st))
		}
		for i, k := range keys {
			if !slices.Contains(res.Refused, i) {
				delete(st.BackupQueue, k)
			}
		}
		stored += res.Stored
	}
	return stored, e.save(st)
}

func earliestVerified(a, b *InboundEntry) *InboundEntry {
	if a != nil && !a.Verified {
		a = nil
	}
	if b != nil && !b.Verified {
		b = nil
	}
	if a == nil || (b != nil && b.FirstIndex < a.FirstIndex) {
		return b
	}
	return a
}

func (e *Engine) sealSession(rec *InboundEntry, pub xwing.PublicKey, masterSeed []byte) (e2eeid.BackupEntry, []byte, error) {
	var none e2eeid.BackupEntry
	s, err := vodo.UnpickleInbound(rec.Pickle, e.key)
	if err != nil {
		return none, nil, err
	}
	defer s.Close()
	sid, err := s.ID()
	if err != nil {
		return none, nil, err
	}
	export, err := s.Export()
	if err != nil {
		return none, nil, err
	}
	ref := e2eeid.BackupEntry{RoomID: rec.RoomID, SenderKey: rec.SenderKey, SessionID: sid, FirstIndex: s.FirstIndex()}
	plain, err := json.Marshal(backupPlain{1, ref.RoomID, ref.SenderKey, sid, ref.FirstIndex, rec.SenderUser, rec.SenderDevice, export})
	if err != nil {
		return none, nil, err
	}
	sealed, err := e2eeid.SealBackup(pub, masterSeed, ref, plain)
	return ref, sealed, err
}

func (e *Engine) restoreBackup(st *State, id *Identity, backup xwing.PrivateKey) (int, error) {
	n := 0
	var last BackupSession
	for {
		page, err := e.server.Backup(id.Version, last.RoomID, last.SenderKey, last.SessionID)
		if err != nil {
			return n, err
		}
		for _, b := range page.Sessions {
			got := e.openBackup(backup, id.MasterSeed, b)
			if got == nil {
				continue // not written by a device holding the master key
			}
			key := devKey(got.SenderKey, b.SessionID)
			have := st.Inbound[key]
			switch {
			case have == nil || (!have.authenticates() && got.FirstIndex < have.FirstIndex):
				st.Inbound[key] = got
			case have.authenticates() && got.FirstIndex < have.FirstIndex && covers(st.Covers[key], got):
				st.Covers[key] = got
			default:
				continue
			}
			n++
		}
		if !page.More || len(page.Sessions) == 0 {
			return n, nil
		}
		next := page.Sessions[len(page.Sessions)-1]
		if next.RoomID == last.RoomID && next.SenderKey == last.SenderKey && next.SessionID == last.SessionID {
			return n, errors.New("the server repeated a page of the key backup")
		}
		last = next
	}
}

// covers reports whether candidate reaches further back than the current cover.
func covers(current, candidate *InboundEntry) bool {
	return current == nil || candidate.FirstIndex < current.FirstIndex
}

func (e *Engine) openBackup(priv xwing.PrivateKey, masterSeed []byte, b BackupSession) *InboundEntry {
	raw, err := e2eeid.DecodeB64(b.Sealed)
	if err != nil {
		return nil
	}
	ref := e2eeid.BackupEntry{RoomID: b.RoomID, SenderKey: b.SenderKey, SessionID: b.SessionID, FirstIndex: b.FirstIndex}
	plain, err := e2eeid.OpenBackup(priv, masterSeed, ref, raw)
	if err != nil {
		return nil
	}
	var p backupPlain
	if json.Unmarshal(plain, &p) != nil || p.V != 1 || p.RoomID != b.RoomID || p.SenderKey != b.SenderKey ||
		p.SessionID != b.SessionID || p.FirstIndex != b.FirstIndex || p.SenderUser == "" || p.SenderDevice == "" {
		return nil
	}
	s, err := vodo.ImportInbound(p.SessionKey)
	if err != nil {
		return nil
	}
	defer s.Close()
	sid, err := s.ID()
	if err != nil || sid != p.SessionID || s.FirstIndex() != p.FirstIndex {
		return nil
	}
	pickle, err := s.Pickle(e.key)
	if err != nil {
		return nil
	}
	return &InboundEntry{pickle, p.RoomID, p.SenderUser, p.SenderDevice, p.SenderKey, p.FirstIndex, true, true}
}

// --- Safety numbers ---

// ContactKey is a colleague's key, the pinned one if there is one, and the number both people compare.
type ContactKey struct {
	UserID       string `json:"user_id"`
	Fingerprint  string `json:"fingerprint"`
	SafetyNumber string `json:"safety_number"`
	Verified     bool   `json:"verified"`
	// Checked: the server showed exactly this key, signed, just now. Without it nothing is Verified.
	Checked bool `json:"checked"`
}

// SafetyNumber is the shared v1 safety number of two fingerprints, in either order.
func SafetyNumber(aHex, bHex string) (string, error) {
	a, err := hex.DecodeString(aHex)
	if err != nil {
		return "", err
	}
	b, err := hex.DecodeString(bHex)
	if err != nil {
		return "", err
	}
	s, err := kt.SafetyNumber("kymessages", a, b)
	if err != nil {
		return "", err
	}
	return s.Digits(), nil
}
