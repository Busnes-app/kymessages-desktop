package crypto

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/Busnes-app/ky-primitives/hybridsig"
	"github.com/Busnes-app/ky-primitives/xwing"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

// DeviceKeys is one device as the key server lists it.
type DeviceKeys struct {
	DeviceID        string `json:"device_id"`
	Curve25519      string `json:"curve25519"`
	Ed25519         string `json:"ed25519"`
	Signature       string `json:"signature"`
	MasterSignature string `json:"master_signature"`
	XWingKey        string `json:"xwing_key"`
}

// DeviceList is a user's signed device list at one epoch.
type DeviceList struct {
	Epoch     int64    `json:"epoch"`
	DeviceIDs []string `json:"device_ids"`
	Signature string   `json:"signature"`
}

// MasterKey is a user's master key as a key query answers it.
type MasterKey struct {
	Version       int64       `json:"version"`
	MasterKey     string      `json:"master_key"`
	SelfSignature string      `json:"self_signature"`
	DeviceList    *DeviceList `json:"device_list"`
}

// BotDevices is a bot's device list, signed by its owner.
type BotDevices struct {
	OwnerID   string             `json:"owner_id"`
	Version   int64              `json:"version"`
	Epoch     int64              `json:"epoch"`
	Devices   []e2eeid.BotDevice `json:"devices"`
	Signature string             `json:"signature"`
}

// KeyBatch is one key query's answer.
type KeyBatch struct {
	TenantID   string                  `json:"tenant_id"`
	Devices    map[string][]DeviceKeys `json:"devices"`
	MasterKeys map[string]MasterKey    `json:"master_keys"`
	BotDevices map[string]BotDevices   `json:"bot_devices"`
}

// Mark is the newest signed list seen for one identity.
type Mark struct {
	Epoch  int64  `json:"epoch"`
	Digest string `json:"digest"`
	Forked bool   `json:"forked,omitempty"`
}

// PendingChange is a colleague's identity change waiting for the user to accept it.
type PendingChange struct {
	UserID    string `json:"user_id"`
	Pinned    string `json:"pinned"`
	Candidate string `json:"candidate"`
}

// Target is a device that may receive keys.
type Target struct {
	UserID, DeviceID, Curve25519, Ed25519 string
	XWingKey                              string // "" for a device from before E7
	Bot                                   bool
}

// Trust is the persistent trust state. evaluate never changes it; its result is committed.
type Trust struct {
	Pins      map[string]string        `json:"pins"`
	Pending   map[string]PendingChange `json:"pending"`
	ListMarks map[string]Mark          `json:"list_marks"`
	BotOwners map[string]string        `json:"bot_owners"`
	BotMarks  map[string]Mark          `json:"bot_marks"`
	// PQ maps devKey(user, device) to the X-Wing key the device was seen with.
	PQ map[string]string `json:"pq"`
}

func (t *Trust) init() {
	mk(&t.Pins)
	mk(&t.Pending)
	mk(&t.ListMarks)
	mk(&t.BotOwners)
	mk(&t.BotMarks)
	mk(&t.PQ)
}

func mk[K comparable, V any](m *map[K]V) {
	if *m == nil {
		*m = map[K]V{}
	}
}

type evaluation struct {
	targets []Target
	blocked map[string]bool
	staged  Trust
	// allowed is each user's newest signed list; a user whose list is not one to trust has none.
	allowed map[string][]string
	// seen is the key of each user whose published identity is signed and is the pinned one.
	seen map[string]string
}

func (e *evaluation) commit(t *Trust) {
	put(t.Pins, e.staged.Pins)
	put(t.Pending, e.staged.Pending)
	put(t.ListMarks, e.staged.ListMarks)
	put(t.BotOwners, e.staged.BotOwners)
	put(t.BotMarks, e.staged.BotMarks)
	put(t.PQ, e.staged.PQ)
}

func put[K comparable, V any](dst, src map[K]V) {
	for k, v := range src {
		dst[k] = v
	}
}

func devKey(user, device string) string { return user + "\n" + device }

func deviceSelfText(user, device, curve, ed string) string {
	return "kymessages.device.v1\n" + user + "\n" + device + "\n" + curve + "\n" + ed
}

func oneTimeKeyText(user, device, keyID, key string) string {
	return "kymessages.otk.v1\n" + user + "\n" + device + "\n" + keyID + "\n" + key
}

func fingerprintHex(pub *hybridsig.PublicKey) string {
	f := e2eeid.Fingerprint(pub)
	return hex.EncodeToString(f[:])
}

func parseMaster(text string) (*hybridsig.PublicKey, error) {
	b, err := e2eeid.DecodeB64(text)
	if err != nil {
		return nil, err
	}
	return hybridsig.ParsePublicKey(b)
}

func parseXWing(text string) (xwing.PublicKey, error) {
	b, err := e2eeid.DecodeB64(text)
	if err != nil {
		return xwing.PublicKey{}, err
	}
	return xwing.ParsePublicKey(b)
}

// signed reports whether signature (unpadded base64) is pub's over msg under domain.
func signed(pub *hybridsig.PublicKey, domain string, msg []byte, signature string) bool {
	sig, err := e2eeid.DecodeB64(signature)
	return err == nil && pub.Verify(domain, msg, sig) == nil
}

func validList(tenant, user string, version int64, l *DeviceList, pub *hybridsig.PublicKey) bool {
	if l.Epoch < 1 || slices.Contains(l.DeviceIDs, "") {
		return false
	}
	msg, err := e2eeid.DeviceListMessage(tenant, user, version, l.Epoch, l.DeviceIDs)
	return err == nil && signed(pub, e2eeid.DomainDeviceList, msg, l.Signature)
}

// advance raises mark to a validly signed list and reports the new mark.
func advance(mark *Mark, epoch int64, digest string) *Mark {
	switch {
	case mark == nil || epoch > mark.Epoch:
		return &Mark{Epoch: epoch, Digest: digest}
	case epoch == mark.Epoch && digest != mark.Digest:
		return &Mark{Epoch: mark.Epoch, Digest: mark.Digest, Forked: true}
	}
	return mark
}

func lookup(m map[string]Mark, k string) *Mark {
	if v, ok := m[k]; ok {
		return &v
	}
	return nil
}

type master struct {
	rec MasterKey
	pub *hybridsig.PublicKey
	fp  string
}

// evaluate decides which of the recipients' devices may receive keys, from every batch of one
// lookup together (spec §3.1, §3.2 and §8). It changes nothing: the caller commits the result.
//
//  1. A master key must sign itself and be the same in every batch.
//  2. It must match its pin, with no change pending. A first sight is staged as a pin.
//  3. The newest signed device list wins; a rollback or a fork blocks the user.
//  4. A device needs its own signature, the master key's, and a place on that list. A device once
//     seen with an X-Wing key is never taken without it.
//  5. A bot's devices come from its pinned owner's newest signed list, by the same rules.
func evaluate(tenant string, recipients []string, batches []KeyBatch, state *Trust) (*evaluation, error) {
	ev := &evaluation{blocked: map[string]bool{}, allowed: map[string][]string{}, seen: map[string]string{}}
	ev.staged.init()
	masters := map[string]master{}
	lists := map[string][]MasterKey{}
	devices := map[string]map[string]DeviceKeys{}
	botLists := map[string][]BotDevices{}

	for _, b := range batches {
		if b.TenantID != tenant {
			return nil, errors.New("the key server answered for another organisation")
		}
		for uid, ds := range b.Devices {
			if devices[uid] == nil {
				devices[uid] = map[string]DeviceKeys{}
			}
			for _, d := range ds {
				devices[uid][d.DeviceID] = d
			}
		}
		for bot, l := range b.BotDevices {
			botLists[bot] = append(botLists[bot], l)
		}
		for uid, rec := range b.MasterKeys {
			if ev.blocked[uid] {
				continue
			}
			pub, err := parseMaster(rec.MasterKey)
			if err != nil || !signed(pub, e2eeid.DomainMaster, e2eeid.MasterSelfMessage(tenant, uid, pub), rec.SelfSignature) {
				ev.blocked[uid] = true
				delete(masters, uid)
				continue
			}
			m := master{rec, pub, fingerprintHex(pub)}
			prev, seen := masters[uid]
			if seen && prev.fp != m.fp {
				ev.blocked[uid] = true
				delete(masters, uid)
				if pinned := state.Pins[uid]; pinned != "" {
					other := m.fp
					if other == pinned {
						other = prev.fp
					}
					ev.staged.Pending[uid] = PendingChange{uid, pinned, other}
				}
				continue
			}
			if !seen || rec.Version > prev.rec.Version {
				masters[uid] = m
			}
			if rec.DeviceList != nil {
				lists[uid] = append(lists[uid], rec)
			}
		}
	}

	final := map[string]master{}
	for uid, m := range masters {
		if p, ok := state.Pending[uid]; ok {
			ev.blocked[uid] = true
			if m.fp != p.Pinned {
				p.Candidate = m.fp
				ev.staged.Pending[uid] = p
			}
			continue
		}
		if pinned := state.Pins[uid]; pinned == "" {
			ev.staged.Pins[uid] = m.fp
		} else if pinned != m.fp {
			ev.blocked[uid] = true
			ev.staged.Pending[uid] = PendingChange{uid, pinned, m.fp}
			continue
		}
		final[uid], ev.seen[uid] = m, m.fp

		key := markKey(tenant, uid, m.fp, m.rec.Version)
		mark := lookup(state.ListMarks, key)
		var best *DeviceList
		for _, rec := range lists[uid] {
			if rec.Version != m.rec.Version || !validList(tenant, uid, rec.Version, rec.DeviceList, m.pub) {
				continue
			}
			mark = advance(mark, rec.DeviceList.Epoch, e2eeid.DeviceListDigest(rec.DeviceList.DeviceIDs))
			if best == nil || rec.DeviceList.Epoch > best.Epoch {
				best = rec.DeviceList
			}
		}
		if mark != nil {
			ev.staged.ListMarks[key] = *mark
		}
		if mark == nil || mark.Forked || best == nil || best.Epoch < mark.Epoch {
			ev.blocked[uid] = true
			continue
		}
		ev.allowed[uid] = best.DeviceIDs
	}

	done := map[string]bool{}
	for _, uid := range recipients {
		if done[uid] {
			continue
		}
		done[uid] = true
		if strings.HasPrefix(uid, "bot_") {
			ev.targets = append(ev.targets, evaluateBot(tenant, uid, botLists[uid], final, state, ev)...)
			continue
		}
		if ev.blocked[uid] {
			continue
		}
		for _, id := range ev.allowed[uid] {
			d, ok := devices[uid][id]
			if !ok || !crossSigned(tenant, uid, d, final[uid].pub, state.PQ[devKey(uid, id)]) {
				continue
			}
			if d.XWingKey != "" {
				ev.staged.PQ[devKey(uid, id)] = d.XWingKey
			}
			ev.targets = append(ev.targets, Target{uid, id, d.Curve25519, d.Ed25519, d.XWingKey, false})
		}
	}
	return ev, nil
}

func markKey(tenant, user, fp string, version int64) string {
	return tenant + "\n" + user + "\n" + fp + "\n" + itoa(version)
}

// crossSigned checks a device's own signature and its master key's. knownPQ is the X-Wing key the
// device was seen with before ("" if none). It is also how mail from a device that has since been
// removed is judged: by the cross-signature it held when it sent.
func crossSigned(tenant, user string, d DeviceKeys, pub *hybridsig.PublicKey, knownPQ string) bool {
	if !vodo.VerifyEd25519(d.Ed25519, deviceSelfText(user, d.DeviceID, d.Curve25519, d.Ed25519), d.Signature) {
		return false
	}
	if knownPQ != "" && knownPQ != d.XWingKey {
		return false
	}
	if d.XWingKey == "" {
		return signed(pub, e2eeid.DomainDevice, e2eeid.DeviceMessage(tenant, user, d.DeviceID, d.Curve25519, d.Ed25519), d.MasterSignature)
	}
	xw, err := parseXWing(d.XWingKey)
	return err == nil && signed(pub, e2eeid.DomainDeviceV3,
		e2eeid.DeviceMessageV3(tenant, user, d.DeviceID, d.Curve25519, d.Ed25519, xw.Bytes()), d.MasterSignature)
}

func evaluateBot(tenant, bot string, observed []BotDevices, final map[string]master, state *Trust, ev *evaluation) []Target {
	if len(observed) == 0 {
		return nil
	}
	owner := observed[0].OwnerID
	for _, l := range observed {
		if l.OwnerID != owner {
			return nil
		}
	}
	if pinned := state.BotOwners[bot]; (pinned != "" && pinned != owner) || ev.blocked[owner] {
		return nil
	}
	m, ok := final[owner]
	if !ok {
		return nil
	}
	key := tenant + "\n" + bot + "\n" + owner + "\n" + m.fp + "\n" + itoa(m.rec.Version)
	mark := lookup(state.BotMarks, key)
	var best *BotDevices
	for _, l := range observed {
		msg, err := e2eeid.BotDevicesMessage(tenant, owner, l.Version, bot, l.Epoch, l.Devices)
		if l.Version != m.rec.Version || err != nil || !signed(m.pub, e2eeid.BotDevicesDomain(l.Devices), msg, l.Signature) {
			continue
		}
		mark = advance(mark, l.Epoch, botDigest(l.Devices))
		if best == nil || l.Epoch > best.Epoch {
			best = &l
		}
	}
	if mark != nil {
		ev.staged.BotMarks[key] = *mark
	}
	if mark == nil || mark.Forked || best == nil || best.Epoch < mark.Epoch {
		return nil
	}
	ev.staged.BotOwners[bot] = owner
	var out []Target
	for _, d := range best.Devices {
		slot := devKey(bot, d.DeviceID)
		if known := state.PQ[slot]; known != "" && known != d.XWingKey {
			continue
		}
		if d.XWingKey != "" {
			ev.staged.PQ[slot] = d.XWingKey
		}
		out = append(out, Target{bot, d.DeviceID, d.Curve25519, d.Ed25519, d.XWingKey, true})
	}
	return out
}

func botDigest(ds []e2eeid.BotDevice) string {
	f := [][]byte{[]byte("kymessages.bot-devices")}
	for _, d := range ds {
		f = append(f, []byte(d.DeviceID), []byte(d.Curve25519), []byte(d.Ed25519), []byte(d.XWingKey))
	}
	h := sha256.Sum256(e2eeid.Fields(f...))
	return hex.EncodeToString(h[:])
}
