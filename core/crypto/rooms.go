package crypto

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Busnes-app/ky-primitives/hybridsig"
	"github.com/Busnes-app/ky-primitives/xwing"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
	"github.com/Busnes-app/kymessages-desktop/core/vodo"
)

// Inner is a room message's encrypted content.
type Inner struct {
	RoomID    string          `json:"room_id"`
	Type      string          `json:"type"` // text, reply, attachment or edit
	Body      *string         `json:"body"`
	ReplyToID string          `json:"reply_to_id,omitempty"`
	MessageID string          `json:"message_id,omitempty"` // the edited message
	Ref       string          `json:"ref,omitempty"`
	Files     json.RawMessage `json:"files,omitempty"`
	// Original is what an edit says the message it edits holds (package chat's provenance).
	Original json.RawMessage `json:"original,omitempty"`
}

type envelope struct {
	Alg        string `json:"alg"`
	SenderKey  string `json:"sender_key"`
	DeviceID   string `json:"device_id"`
	SessionID  string `json:"session_id"`
	Ciphertext string `json:"ciphertext"`
}

type olmMail struct {
	Algorithm string `json:"algorithm"`
	SenderKey string `json:"sender_key"`
	Type      *int   `json:"type"`
	Body      string `json:"body"`
}

type olmPlain struct {
	Type              string         `json:"type"`
	SenderUserID      string         `json:"sender_user_id"`
	SenderDeviceID    string         `json:"sender_device_id"`
	SenderEd25519     string         `json:"sender_ed25519"`
	RecipientUserID   string         `json:"recipient_user_id"`
	RecipientDeviceID string         `json:"recipient_device_id"`
	RecipientEd25519  string         `json:"recipient_ed25519"`
	Content           roomKeyContent `json:"content"`
}

type roomKeyContent struct {
	RoomID     string `json:"room_id"`
	SessionID  string `json:"session_id"`
	DeviceID   string `json:"device_id"`
	SessionKey string `json:"session_key,omitempty"`
	SealedKey  string `json:"sealed_session_key,omitempty"`
}

// MissingKeysError names verified devices no message can be sent to, so nothing was sent.
type MissingKeysError struct{ Devices []DeviceRef }

func (e *MissingKeysError) Error() string {
	return fmt.Sprintf("%d of the recipients' devices cannot be reached right now; try again", len(e.Devices))
}

func sharedTag(t Target) string {
	if t.XWingKey != "" {
		return t.Curve25519 + "+pq"
	}
	return t.Curve25519
}

// CanSend refuses with ErrNotVerified when Encrypt would, for work that must not start in vain.
func (e *Engine) CanSend() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return err
	}
	if st.Identity == nil {
		return ErrNotVerified
	}
	_, ev, _, err := e.judge(st, []string{e.userID})
	if err != nil {
		return err
	}
	if !slices.Contains(ev.targets, e.device) {
		return ErrNotVerified
	}
	return nil
}

// Encrypt encrypts in for the verified devices of members (and the user's own), starting a new
// Megolm session after 100 messages, 7 days, or when anyone who had the key left. It refuses
// unless this exact device is verified in the same look-up.
func (e *Engine) Encrypt(roomID string, members []string, in Inner) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return "", err
	}
	if st.Identity == nil {
		return "", ErrNotVerified
	}
	users := []string{e.userID}
	for _, m := range members {
		if !slices.Contains(users, m) {
			users = append(users, m)
		}
	}
	_, ev, _, err := e.judge(st, users)
	if err != nil {
		return "", err
	}
	if !slices.Contains(ev.targets, e.device) {
		return "", ErrNotVerified
	}
	ev.commit(&st.Trust)
	var targets []Target
	for _, t := range ev.targets {
		if _, waiting := st.Trust.Pending[t.UserID]; !waiting && t != e.device &&
			pinDevice(st, t.UserID, t.DeviceID, t.Curve25519, t.Ed25519) {
			targets = append(targets, t)
		}
	}

	out, group, ownKey, own, err := e.outbound(st, roomID, targets)
	if err != nil {
		return "", err
	}
	defer group.Close()
	need := slices.DeleteFunc(slices.Clone(targets), func(t Target) bool {
		return out.Shared[devKey(t.UserID, t.DeviceID)] == sharedTag(t)
	})
	if len(need) > 0 {
		if err := e.shareKey(st, roomID, group, need); err != nil {
			return "", err
		}
		for _, t := range need {
			out.Shared[devKey(t.UserID, t.DeviceID)] = sharedTag(t)
		}
	}
	in.RoomID = roomID
	plain, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	sid, err := group.ID()
	if err != nil {
		return "", err
	}
	ct, err := group.Encrypt(string(plain))
	if err != nil {
		return "", err
	}
	if own != nil {
		st.Inbound[ownKey] = own
		st.BackupQueue[ownKey] = true
	}
	if out.Pickle, err = group.Pickle(e.key); err != nil {
		return "", err
	}
	st.Outbound[roomID] = out
	// The ratchet is durable before the ciphertext leaves, so an index is never used twice.
	if err := e.save(st); err != nil {
		return "", err
	}
	b, err := json.Marshal(envelope{"megolm.v1", e.device.Curve25519, e.device.DeviceID, sid, ct})
	return string(b), err
}

// outbound returns the room's session, or a new one with this device's own copy to store.
func (e *Engine) outbound(st *State, roomID string, targets []Target) (*OutboundEntry, *vodo.Group, string, *InboundEntry, error) {
	if out := st.Outbound[roomID]; out != nil {
		g, err := vodo.UnpickleGroup(out.Pickle, e.key)
		if err != nil {
			return nil, nil, "", nil, err
		}
		if !e.mustRotate(out, g, targets) {
			return out, g, "", nil, nil
		}
		g.Close()
	}
	g, err := vodo.NewGroup()
	if err != nil {
		return nil, nil, "", nil, err
	}
	key, err := g.Key()
	if err != nil {
		g.Close()
		return nil, nil, "", nil, err
	}
	rec, sid, err := e.newInbound(key)
	if err != nil {
		g.Close()
		return nil, nil, "", nil, err
	}
	rec.RoomID, rec.SenderUser, rec.SenderDevice, rec.SenderKey = roomID, e.userID, e.device.DeviceID, e.device.Curve25519
	rec.Verified = true
	return &OutboundEntry{Created: e.now().UnixMilli(), Shared: map[string]string{}}, g, devKey(e.device.Curve25519, sid), rec, nil
}

func (e *Engine) mustRotate(out *OutboundEntry, g *vodo.Group, targets []Target) bool {
	if g.Index() >= rotateMessages || e.now().UnixMilli()-out.Created >= rotateAge.Milliseconds() {
		return true
	}
	current := map[string]string{}
	for _, t := range targets {
		current[devKey(t.UserID, t.DeviceID)] = sharedTag(t)
	}
	for k, tag := range out.Shared {
		if current[k] != tag {
			return true
		}
	}
	return false
}

func (e *Engine) newInbound(sessionKey string) (*InboundEntry, string, error) {
	s, err := vodo.NewInbound(sessionKey)
	if err != nil {
		return nil, "", err
	}
	defer s.Close()
	sid, err := s.ID()
	if err != nil {
		return nil, "", err
	}
	p, err := s.Pickle(e.key)
	return &InboundEntry{Pickle: p, FirstIndex: s.FirstIndex()}, sid, err
}

// shareKey sends the room's session key to targets over Olm, sealed again to each device's X-Wing
// key. It fails before anything is ratcheted if any of them cannot be reached.
func (e *Engine) shareKey(st *State, roomID string, g *vodo.Group, targets []Target) error {
	if err := e.openOlm(st, targets); err != nil {
		return err
	}
	var missing []DeviceRef
	for _, t := range targets {
		if latestOlm(st, t.Curve25519) == "" {
			missing = append(missing, DeviceRef{t.UserID, t.DeviceID})
		}
	}
	if missing != nil {
		return &MissingKeysError{missing}
	}
	sid, err := g.ID()
	if err != nil {
		return err
	}
	key, err := g.Key()
	if err != nil {
		return err
	}
	var mail []OutMail
	for _, t := range targets {
		p := olmPlain{
			Type: roomKeyV1, SenderUserID: e.userID, SenderDeviceID: e.device.DeviceID, SenderEd25519: e.device.Ed25519,
			RecipientUserID: t.UserID, RecipientDeviceID: t.DeviceID, RecipientEd25519: t.Ed25519,
			Content: roomKeyContent{RoomID: roomID, SessionID: sid, DeviceID: e.device.DeviceID},
		}
		if t.XWingKey == "" {
			p.Content.SessionKey = key
		} else {
			pub, err := parseXWing(t.XWingKey)
			if err != nil {
				return err
			}
			sealed, err := e2eeid.SealRoomKey(pub, e2eeid.RoomKeyRef{
				SenderUser: e.userID, SenderDevice: e.device.DeviceID, SenderKey: e.device.Curve25519,
				RecipientUser: t.UserID, RecipientDevice: t.DeviceID, RoomID: roomID, SessionID: sid,
			}, []byte(key))
			if err != nil {
				return err
			}
			p.Type, p.Content.SealedKey = roomKeyV2, b64(sealed)
		}
		content, err := e.olmEncrypt(st, t.Curve25519, p)
		if err != nil {
			return err
		}
		mail = append(mail, OutMail{t.UserID, t.DeviceID, roomKeyV1, content})
	}
	// The Olm ratchets are durable before the mail leaves, so a message key is never used twice.
	if err := e.save(st); err != nil {
		return err
	}
	for chunk := range slices.Chunk(mail, batchSize) {
		if err := e.server.SendToDevice(e.device.DeviceID, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) olmEncrypt(st *State, curve string, p olmPlain) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	id := latestOlm(st, curve)
	s, err := vodo.UnpickleSession(st.Olm[id].Pickle, e.key)
	if err != nil {
		return "", err
	}
	defer s.Close()
	kind, ct, err := s.Encrypt(string(raw))
	if err != nil {
		return "", err
	}
	if err := e.keepOlm(st, id, s); err != nil {
		return "", err
	}
	out, err := json.Marshal(olmMail{"olm.v1", e.device.Curve25519, &kind, ct})
	return string(out), err
}

func (e *Engine) keepOlm(st *State, id string, s *vodo.Session) error {
	p, err := s.Pickle(e.key)
	if err == nil {
		st.Olm[id] = &OlmEntry{p, e.now().UnixMilli()}
	}
	return err
}

func latestOlm(st *State, curve string) string {
	best := ""
	for _, id := range sortedKeys(st.Olm) {
		if strings.HasPrefix(id, curve+"\n") && (best == "" || st.Olm[id].Used > st.Olm[best].Used) {
			best = id
		}
	}
	return best
}

// openOlm claims a one-time key for every target without a session and starts one with it, if its
// device signed the key.
func (e *Engine) openOlm(st *State, targets []Target) error {
	byDevice := map[DeviceRef]Target{}
	var need []DeviceRef
	for _, t := range targets {
		if latestOlm(st, t.Curve25519) == "" {
			r := DeviceRef{t.UserID, t.DeviceID}
			byDevice[r] = t
			need = append(need, r)
		}
	}
	if need == nil {
		return nil
	}
	acct, err := vodo.UnpickleAccount(st.Account, e.key)
	if err != nil {
		return err
	}
	defer acct.Close()
	for chunk := range slices.Chunk(need, batchSize) {
		claimed, err := e.server.ClaimKeys(chunk)
		if err != nil {
			return err
		}
		for _, c := range claimed {
			t, ok := byDevice[c.DeviceRef]
			if !ok || !vodo.VerifyEd25519(t.Ed25519, oneTimeKeyText(t.UserID, t.DeviceID, c.KeyID, c.Key), c.Signature) {
				continue
			}
			delete(byDevice, c.DeviceRef)
			s, err := acct.Outbound(t.Curve25519, c.Key)
			if err != nil {
				continue // an unusable key counts as missing
			}
			id, err := s.ID()
			if err == nil {
				err = e.keepOlm(st, t.Curve25519+"\n"+id, s)
			}
			s.Close()
			if err != nil {
				return err
			}
		}
	}
	return e.save(st)
}

// olmDecrypt opens a message from curve. pre reports that it spent one of our one-time keys.
func (e *Engine) olmDecrypt(st *State, curve string, kind int, body string) (text string, pre bool, err error) {
	for _, id := range sortedKeys(st.Olm) {
		if !strings.HasPrefix(id, curve+"\n") {
			continue
		}
		s, err := vodo.UnpickleSession(st.Olm[id].Pickle, e.key)
		if err != nil {
			return "", false, err
		}
		pt, derr := s.Decrypt(kind, body)
		if derr == nil {
			err = e.keepOlm(st, id, s)
		}
		s.Close()
		if derr == nil {
			return pt, false, err
		}
	}
	if kind != 0 {
		return "", false, errors.New("no Olm session opens this message")
	}
	acct, err := vodo.UnpickleAccount(st.Account, e.key)
	if err != nil {
		return "", false, err
	}
	defer acct.Close()
	s, pt, err := acct.Inbound(curve, body)
	if s != nil {
		defer s.Close()
	}
	if err != nil {
		return "", false, err
	}
	id, err := s.ID()
	if err != nil {
		return "", false, err
	}
	if st.Account, err = acct.Pickle(e.key); err != nil {
		return "", false, err
	}
	return pt, true, e.keepOlm(st, curve+"\n"+id, s)
}

// Receive drains this device's mailbox and returns how many room keys arrived. Mail that is
// malformed or not its sender's is dropped; a failed look-up or save leaves the mail queued.
func (e *Engine) Receive() (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n, spent := 0, false
	for {
		st, err := e.load()
		if err != nil {
			return n, err
		}
		mail, err := e.server.FetchToDevice(e.device.DeviceID)
		if err != nil {
			return n, err
		}
		if len(mail) == 0 {
			break
		}
		judge, err := e.senders(st, mail)
		if err != nil {
			return n, err
		}
		var ids []int64
		for _, m := range mail {
			ids = append(ids, m.ID)
			// Mail works on a copy, so that refused mail leaves nothing behind.
			next := st.forMail()
			got, pre := e.openMail(next, m, judge)
			spent = spent || pre
			if got {
				st = next
				n++
			}
		}
		if err := e.save(st); err != nil {
			return n, err
		}
		if err := e.server.AckToDevice(e.device.DeviceID, ids); err != nil {
			return n, err
		}
		if len(mail) < mailboxPage {
			break
		}
	}
	if spent {
		_ = e.publish() // the next sync tops the one-time keys up again
	}
	return n, nil
}

type senders struct {
	tenant  string
	trusted []Target
	masters map[string]*hybridsig.PublicKey // pinned, with no change pending
}

func (e *Engine) senders(st *State, mail []InMail) (senders, error) {
	var out senders
	var users []string
	for _, m := range mail {
		if m.SenderUserID != "" && !slices.Contains(users, m.SenderUserID) {
			users = append(users, m.SenderUserID)
		}
	}
	tenant, ev, batches, err := e.judge(st, users)
	if err != nil {
		return out, err
	}
	// Only a verified device pins, so an unverified one keeps no first sight of anyone.
	if st.Identity == nil {
		return senders{}, nil
	}
	ev.commit(&st.Trust)
	out = senders{tenant, ev.targets, map[string]*hybridsig.PublicKey{}}
	for _, b := range batches {
		for uid, rec := range b.MasterKeys {
			if _, waiting := st.Trust.Pending[uid]; waiting {
				continue
			}
			if pub, err := parseMaster(rec.MasterKey); err == nil && fingerprintHex(pub) == st.Trust.Pins[uid] {
				out.masters[uid] = pub
			}
		}
	}
	return out, nil
}

func (s senders) vouchFor(st *State, user string, d DeviceKeys) bool {
	if _, waiting := st.Trust.Pending[user]; waiting {
		return false
	}
	for _, t := range s.trusted {
		if t.UserID == user && t.DeviceID == d.DeviceID && t.Curve25519 == d.Curve25519 && t.Ed25519 == d.Ed25519 {
			return true
		}
	}
	// A device removed since it sent this is judged by the cross-signature it had.
	pub := s.masters[user]
	return pub != nil && crossSigned(s.tenant, user, d, pub, st.Trust.PQ[devKey(user, d.DeviceID)])
}

// openMail stores the room key in m, if it is one from the device it names. The caller drops st
// unless it was stored. The server supplies the sender's keys, so they are pinned only when the
// sender's master key vouches for them; a key from any other device is kept as unverified.
func (e *Engine) openMail(st *State, m InMail, judge senders) (stored, pre bool) {
	var c olmMail
	d := m.SenderKeys
	if m.Type != roomKeyV1 || json.Unmarshal([]byte(m.Content), &c) != nil || c.Algorithm != "olm.v1" ||
		c.Type == nil || (*c.Type != 0 && *c.Type != 1) || c.Body == "" ||
		d.DeviceID != m.SenderDeviceID || d.Curve25519 != c.SenderKey ||
		!vodo.VerifyEd25519(d.Ed25519, deviceSelfText(m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519), d.Signature) ||
		!matchesPin(st, m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519) {
		return false, false
	}
	text, pre, err := e.olmDecrypt(st, d.Curve25519, *c.Type, c.Body)
	if err != nil {
		return false, pre
	}
	var p olmPlain
	if json.Unmarshal([]byte(text), &p) != nil ||
		p.SenderUserID != m.SenderUserID || p.SenderDeviceID != d.DeviceID || p.SenderEd25519 != d.Ed25519 ||
		p.RecipientUserID != e.userID || p.RecipientDeviceID != e.device.DeviceID || p.RecipientEd25519 != e.device.Ed25519 ||
		p.Content.RoomID == "" || p.Content.SessionID == "" || p.Content.DeviceID != d.DeviceID {
		return false, pre
	}
	key := p.Content.SessionKey
	if p.Type == roomKeyV2 {
		if key, err = e.openSealedKey(st, m.SenderUserID, d, p.Content); err != nil {
			return false, pre
		}
	} else if p.Type != roomKeyV1 {
		return false, pre
	}
	rec, sid, err := e.newInbound(key)
	if err != nil || sid != p.Content.SessionID {
		return false, pre
	}
	rec.RoomID, rec.SenderUser, rec.SenderDevice, rec.SenderKey = p.Content.RoomID, m.SenderUserID, d.DeviceID, d.Curve25519
	if rec.Verified = judge.vouchFor(st, m.SenderUserID, d); rec.Verified {
		pinDevice(st, m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519)
	}
	return storeInbound(st, devKey(d.Curve25519, sid), rec), pre
}

func (e *Engine) openSealedKey(st *State, user string, d DeviceKeys, c roomKeyContent) (string, error) {
	priv, err := xwing.FromSeed(st.XWingSeed)
	if err != nil {
		return "", err
	}
	raw, err := e2eeid.DecodeB64(c.SealedKey)
	if err != nil {
		return "", err
	}
	key, err := e2eeid.OpenRoomKey(priv, e2eeid.RoomKeyRef{
		SenderUser: user, SenderDevice: d.DeviceID, SenderKey: d.Curve25519,
		RecipientUser: e.userID, RecipientDevice: e.device.DeviceID, RoomID: c.RoomID, SessionID: c.SessionID,
	}, raw)
	return string(key), err
}

// storeInbound keeps the copy that authenticates as the primary, and the copy that reaches further
// back, if another, as its cover (spec §3.1, "Room key precedence").
func storeInbound(st *State, key string, c *InboundEntry) bool {
	have := st.Inbound[key]
	if have != nil && (have.SenderUser != c.SenderUser || have.SenderDevice != c.SenderDevice || have.RoomID != c.RoomID) {
		return false
	}
	switch {
	case have == nil || (!have.authenticates() && !c.Verified && c.FirstIndex < have.FirstIndex) ||
		(have.authenticates() && c.Verified && c.FirstIndex < have.FirstIndex):
		st.Inbound[key] = c
	case !have.authenticates() && c.Verified:
		if have.FirstIndex < c.FirstIndex && covers(st.Covers[key], have) {
			st.Covers[key] = have
		}
		st.Inbound[key] = c
	case have.authenticates() && c.FirstIndex < have.FirstIndex && covers(st.Covers[key], c):
		st.Covers[key] = c
	}
	if c.Verified && st.Inbound[key] == c {
		st.BackupQueue[key] = true
	}
	return true
}

// Opened is a decrypted message.
type Opened struct {
	Inner
	// Authenticated: the key came over Olm from a device its user's master key vouches for.
	Authenticated bool
	Restored      bool // read with a key from the backup
}

// WaitingError reports a message whose room key has not arrived.
type WaitingError struct{ SessionID string }

func (e *WaitingError) Error() string { return "waiting for the key to this message" }

// MessageError is a message that will never open; its text is for the user.
type MessageError struct{ msg string }

func (e *MessageError) Error() string { return e.msg }

// Refuse makes a MessageError with text for the user.
func Refuse(msg string) error { return &MessageError{msg} }

const damaged = "This message is damaged."

// Decrypt opens a room message the server says messageID, roomID and senderID about, and checks
// each against what the message itself is bound to.
func (e *Engine) Decrypt(messageID, roomID, senderID, body string) (Opened, error) {
	return e.DecryptIf(messageID, roomID, senderID, body, nil)
}

// DecryptIf is Decrypt for an envelope that must hold something particular: when accept refuses
// its content, the message is refused before it can claim a place in the replay journal.
func (e *Engine) DecryptIf(messageID, roomID, senderID, body string, accept func(Inner) error) (Opened, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.read()
	if err != nil {
		return Opened{}, err
	}
	var none Opened
	bad := func(msg string) (Opened, error) { return none, &MessageError{msg} }
	var env envelope
	if json.Unmarshal([]byte(body), &env) != nil || env.Alg != "megolm.v1" || env.SenderKey == "" ||
		env.DeviceID == "" || env.SessionID == "" || env.Ciphertext == "" {
		return bad(damaged)
	}
	key := devKey(env.SenderKey, env.SessionID)
	via := st.Inbound[key]
	if via == nil {
		return none, &WaitingError{env.SessionID}
	}
	if via.SenderKey != env.SenderKey || via.SenderDevice != env.DeviceID || via.SenderUser != senderID {
		return bad("This message did not come from the device it names.")
	}
	if via.RoomID != roomID {
		return bad("This message was encrypted for another room.")
	}
	text, index, err := e.openMegolm(via, env.Ciphertext)
	if cover := st.Covers[key]; err != nil && cover != nil &&
		cover.RoomID == via.RoomID && cover.SenderUser == via.SenderUser && cover.SenderDevice == via.SenderDevice {
		via = cover
		text, index, err = e.openMegolm(cover, env.Ciphertext)
	}
	if err != nil {
		return bad("This message was sent before this device could read the room.")
	}
	var in Inner
	if json.Unmarshal([]byte(text), &in) != nil || in.Body == nil ||
		!slices.Contains([]string{"text", "reply", "attachment", "edit"}, in.Type) {
		return bad(damaged)
	}
	if in.RoomID != roomID {
		return bad("This message was encrypted for another room.")
	}
	if in.Type == "edit" && in.MessageID != messageID {
		return bad("This edit belongs to another message.")
	}
	if accept != nil {
		if err := accept(in); err != nil {
			return none, err
		}
	}
	slot := key + "\n" + itoa(index)
	owner, err := e.store.SeenOwner(slot)
	if err != nil {
		return none, err
	}
	if owner == "" {
		if err := e.store.RecordSeen(slot, messageID); err != nil {
			return none, err
		}
	} else if owner != messageID {
		return bad("This message is a replay of another message.")
	}
	return Opened{in, via.authenticates(), via.FromBackup}, nil
}

func (e *Engine) openMegolm(rec *InboundEntry, ct string) (string, int64, error) {
	s, err := vodo.UnpickleInbound(rec.Pickle, e.key)
	if err != nil {
		return "", 0, err
	}
	defer s.Close()
	return s.Decrypt(ct)
}

// ForgetRoomSession makes the room's next message start a new session.
func (e *Engine) ForgetRoomSession(roomID string) error {
	return e.update(func(st *State) error { delete(st.Outbound, roomID); return nil })
}
