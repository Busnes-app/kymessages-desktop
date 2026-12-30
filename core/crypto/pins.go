package crypto

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Busnes-app/ky-primitives/hybridsig"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
)

// pinWork is what one pin sync should do besides merging.
type pinWork struct {
	sights map[string]string // first sights to commit, user ID to fingerprint
	accept *PendingChange
	mark   *markWork
	// unshared, unless nil, keeps the sync from writing: it says whether there was something to write.
	unshared *bool
}

type markWork struct {
	user, fingerprint string
	verified          bool
}

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

var errChangedAgain = identityErr("This identity changed again. Check the new fingerprint before accepting.")

// syncPins merges this device's pins with the set the user's verified devices share, through a
// compare-and-swap on its counter, and applies w. First sights, accepted changes and marks are
// kept here only once the shared write took them. st is changed but not saved, except where a
// refusal has to be remembered.
func (e *Engine) syncPins(st *State, id *Identity, w pinWork) error {
	priv, err := id.master()
	if err != nil {
		return err
	}
	for range pinSyncAttempts {
		err := e.syncPinsOnce(st, id, priv, w)
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrConflict
}

func (e *Engine) syncPinsOnce(st *State, id *Identity, priv *hybridsig.PrivateKey, w pinWork) error {
	m, err := e.ownMaster(id, priv.Public())
	if err != nil {
		return err
	}
	markID := id.TenantID + "\n" + id.Fingerprint + "\n" + itoa(id.Version)
	if m.Pins.Counter < st.PinsMarks[markID] {
		return identityErr("The server returned an older set of verified contacts than one already seen.")
	}
	if m.DeviceList == nil || validList(id.TenantID, e.userID, id.Version, m.DeviceList, priv.Public()) {
		if err := e.observeList(st, id, m.DeviceList); err != nil {
			return err
		}
	}
	remote := map[string]Pin{}
	if m.Pins.Counter > 0 {
		raw, err := e2eeid.DecodeB64(m.Pins.Sealed)
		if err == nil {
			raw, err = e2eeid.OpenPins(id.MasterSeed, id.TenantID, e.userID, m.Pins.Counter, raw)
		}
		if err == nil {
			remote, err = parsePins(raw)
		}
		if err != nil {
			return identityErr("The shared set of verified contacts does not open.")
		}
	}
	st.PinsMarks[markID] = m.Pins.Counter

	merged := e.mergePins(st, remote)
	fresh := map[string]Pin{}
	for uid, fp := range w.sights {
		if _, known := st.Pins[uid]; known || uid == e.userID {
			if p, ok := st.Pins[uid]; ok && p.Fingerprint != fp {
				if _, waiting := st.Trust.Pending[uid]; !waiting {
					st.Trust.Pending[uid] = PendingChange{uid, p.Fingerprint, fp}
				}
			}
			continue
		}
		fresh[uid] = Pin{Fingerprint: fp, N: 1}
		merged[uid] = fresh[uid]
	}

	var took *Pin
	var rebased *PendingChange
	refused := false
	if a := w.accept; a != nil {
		local, pending := st.Pins[a.UserID], st.Trust.Pending[a.UserID]
		shared, ok := remote[a.UserID]
		switch {
		case ok && shared.Fingerprint == a.Candidate:
			// Another device accepted exactly this key. A newer candidate here stays pending.
			took = &shared
			if pending.UserID != "" && pending.Candidate != a.Candidate {
				pending.Pinned = shared.Fingerprint
				rebased, refused = &pending, true
			}
		case !ok || shared.Fingerprint != a.Pinned || local.Fingerprint != a.Pinned || pending != *a:
			refused = true
		default:
			took = &Pin{Fingerprint: a.Candidate, N: max(local.N, shared.N) + 1, Accepted: true, Prev: a.Pinned}
			merged[a.UserID] = *took
		}
	}
	var marked *Pin
	if k := w.mark; k != nil {
		p, ok := merged[k.user]
		if _, waiting := st.Trust.Pending[k.user]; !ok || waiting || p.Fingerprint != k.fingerprint {
			return errors.Join(identityErr("This key changed; compare it again."), e.save(st))
		}
		p.Verified, p.VN = k.verified, p.VN+1
		marked, merged[k.user] = &p, p
	}

	counter := m.Pins.Counter
	if w.unshared != nil {
		*w.unshared = !maps.Equal(merged, remote)
	} else if !maps.Equal(merged, remote) {
		if counter, err = e.writePins(id, priv, counter, merged); err != nil {
			return err
		}
		st.PinsMarks[markID] = counter
	}
	for uid, p := range fresh {
		e.setPin(st, uid, p)
	}
	if marked != nil {
		e.setPin(st, w.mark.user, *marked)
	}
	if took != nil {
		e.setPin(st, w.accept.UserID, *took)
		delete(st.Trust.Pending, w.accept.UserID)
		if rebased != nil {
			st.Trust.Pending[w.accept.UserID] = *rebased
		}
	}
	id.PinsCounter = counter
	if refused {
		return errors.Join(errChangedAgain, e.save(st))
	}
	return nil
}

func (e *Engine) setPin(st *State, uid string, p Pin) {
	st.Pins[uid] = p
	st.Trust.Pins[uid] = p.Fingerprint
}

// mergePins reconciles both sets and returns the one to share. This device adopts another's
// different pin only as an accepted change from exactly its own; any other disagreement leaves the
// shared pin and becomes a pending change here.
func (e *Engine) mergePins(st *State, remote map[string]Pin) map[string]Pin {
	merged := map[string]Pin{}
	for uid, r := range remote {
		if uid == e.userID {
			continue
		}
		a, ok := st.Pins[uid]
		pending, waiting := st.Trust.Pending[uid]
		switch {
		case !ok:
			merged[uid] = r
			e.setPin(st, uid, r)
		case a.Fingerprint == r.Fingerprint:
			c := combine(a, r)
			merged[uid] = c
			e.setPin(st, uid, c)
			if waiting && pending.Candidate == a.Fingerprint {
				delete(st.Trust.Pending, uid)
			}
		case r.Accepted && r.N > a.N && r.Prev == a.Fingerprint:
			merged[uid] = r
			e.setPin(st, uid, r)
			if waiting && pending.Candidate == r.Fingerprint {
				delete(st.Trust.Pending, uid)
			} else if waiting {
				pending.Pinned = r.Fingerprint
				st.Trust.Pending[uid] = pending
			}
		case a.Accepted && a.N > r.N && a.Prev == r.Fingerprint:
			merged[uid] = a
		default:
			merged[uid] = r
			if !waiting {
				st.Trust.Pending[uid] = PendingChange{uid, a.Fingerprint, r.Fingerprint}
			}
		}
	}
	for uid, a := range st.Pins {
		if _, ok := remote[uid]; !ok && uid != e.userID {
			merged[uid] = a
		}
	}
	return merged
}

// combine joins two records of the same key. The newer verified mark wins; two marks that differ
// at one count read as not verified.
func combine(a, r Pin) Pin {
	c := a
	if r.N > a.N {
		c = r
	}
	c.N, c.Accepted, c.VN = max(a.N, r.N), a.Accepted || r.Accepted, max(a.VN, r.VN)
	switch {
	case a.VN == r.VN:
		c.Verified = a.Verified && r.Verified
	case a.VN > r.VN:
		c.Verified = a.Verified
	default:
		c.Verified = r.Verified
	}
	c.Verified = c.Verified && c.VN > 0
	return c
}

// writePin always names verified with its count, as the web client does.
type writePin struct {
	Accepted    bool   `json:"accepted"`
	Fingerprint string `json:"fingerprint"`
	N           int64  `json:"n"`
	Prev        string `json:"prev,omitempty"`
	Verified    *bool  `json:"verified,omitempty"`
	VN          int64  `json:"vn,omitempty"`
}

func (e *Engine) writePins(id *Identity, priv *hybridsig.PrivateKey, counter int64, pins map[string]Pin) (int64, error) {
	out := map[string]writePin{}
	for uid, p := range pins {
		w := writePin{p.Accepted, p.Fingerprint, p.N, p.Prev, nil, p.VN}
		if p.VN > 0 {
			w.Verified = &p.Verified
		}
		out[uid] = w
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return 0, err
	}
	next := counter + 1
	sealed, err := e2eeid.SealPins(id.MasterSeed, id.TenantID, e.userID, next, raw)
	if err != nil {
		return 0, err
	}
	sig, err := priv.Sign(e2eeid.DomainPinsWrite, e2eeid.PinsWriteMessage(id.TenantID, e.userID, id.Version, next, sealed))
	if err != nil {
		return 0, err
	}
	got, err := e.server.PutPins(id.Version, counter, b64(sealed), b64(sig))
	if err == nil && got != next {
		// The answer is not signed: a higher count kept as this device's mark would refuse every real set.
		err = identityErr("The server stored the verified contacts at another count.")
	}
	return got, err
}

// parsePins reads a synced set. A record that is not well formed is left out; an old set may hold
// bare fingerprints.
func parsePins(raw []byte) (map[string]Pin, error) {
	var set map[string]json.RawMessage
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, err
	}
	out := map[string]Pin{}
	for uid, r := range set {
		var p Pin
		var bare string
		if json.Unmarshal(r, &bare) == nil {
			p = Pin{Fingerprint: bare, N: 1}
		} else if json.Unmarshal(r, &p) != nil {
			continue
		}
		if hex64.MatchString(p.Fingerprint) && (p.Prev == "" || hex64.MatchString(p.Prev)) && p.N >= 1 && p.VN >= 0 {
			out[uid] = p
		}
	}
	return out, nil
}

// AcceptChange trusts exactly the change the user was shown.
func (e *Engine) AcceptChange(c PendingChange) error { return e.pinUpdate(pinWork{accept: &c}) }

// MarkVerified records that the user compared (or no longer vouches for) a colleague's key, if it
// is still exactly fingerprint. The user's other devices see the mark. A key seen for the first time
// is pinned with its mark, in one write.
func (e *Engine) MarkVerified(user, fingerprint string, verified bool) error {
	return e.update(func(st *State) error {
		if st.Identity == nil {
			return ErrNotVerified
		}
		v, err := e.verifiedLook(st, []string{user})
		if err != nil {
			return err
		}
		w := pinWork{mark: &markWork{user, fingerprint, verified}}
		if verified && v.sights[user] == fingerprint {
			w.sights = map[string]string{user: fingerprint}
		}
		if err := e.syncPins(st, st.Identity, w); err != nil || w.sights == nil {
			return err
		}
		if err := e.decide(st, v); err != nil {
			return err
		}
		v.commit(&st.Trust)
		return nil
	})
}

func (e *Engine) pinUpdate(w pinWork) error {
	return e.update(func(st *State) error {
		if err := e.stillVerified(st); err != nil {
			return err
		}
		return e.syncPins(st, st.Identity, w)
	})
}

// ContactKeys are the colleagues' keys to compare by safety number. A colleague whose key change
// waits is left out: the change is shown instead. It looks users up first, so a member no message
// was exchanged with yet can be compared too, and only a verified device compares. A key seen for
// the first time is shown and not pinned: that takes a message to them, or MarkVerified.
func (e *Engine) ContactKeys(users []string) ([]ContactKey, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil || st.Identity == nil {
		return nil, err
	}
	v, err := e.verifiedLook(st, users)
	if err != nil {
		return nil, err
	}
	var out []ContactKey
	for _, uid := range users {
		p, ok := st.Pins[uid]
		if !ok {
			p.Fingerprint, ok = v.sights[uid]
		}
		if _, waiting := st.Trust.Pending[uid]; !ok || waiting || uid == e.userID {
			continue
		}
		checked := v.seen[uid] == p.Fingerprint
		n, err := SafetyNumber(st.Identity.Fingerprint, p.Fingerprint)
		if err != nil {
			return nil, err
		}
		out = append(out, ContactKey{uid, p.Fingerprint, n, p.Verified && checked, checked})
	}
	return out, nil
}

func sortedKeys[K cmp.Ordered, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }

func trim(s string) string { return strings.TrimSpace(s) }
