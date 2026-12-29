package crypto

import (
	"encoding/json"
	"errors"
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
	// Revision is an edit's number (see Version). To Encrypt it is the number of the version the
	// edit was made from.
	Revision int64 `json:"revision,omitempty"`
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

// Reasons for a NoReaderError.
const (
	ReaderChanged     = "changed"     // a changed identity waits to be accepted
	ReaderNone        = "nobody"      // nobody else has a verified device yet
	ReaderUnreachable = "unreachable" // the server has no key to reach their devices with
)

// NoReaderError reports that nobody else in the room could read a message, so nothing was sent.
type NoReaderError struct {
	Reason string
	Users  []string // whose identity changed
}

func (e *NoReaderError) Error() string {
	switch e.Reason {
	case ReaderChanged:
		return "nobody else could read this: accept the changed identity in this room first"
	case ReaderNone:
		return "nobody else in this room has set up encryption yet"
	}
	return "the others' devices cannot receive encrypted messages right now; try again later"
}

func sharedTag(t Target) string {
	if t.XWingKey != "" {
		return t.Curve25519 + "+pq"
	}
	return t.Curve25519
}

// CanSend refuses when Encrypt for the same members would, for work that must not start in vain.
func (e *Engine) CanSend(members []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return err
	}
	if _, _, err := e.readers(st, members); err != nil {
		return err
	}
	return e.save(st)
}

// readers are the verified devices of members, and the user's other ones, that can get a room key
// now. A device the server has no usable key for is left out until it has one. It refuses unless
// this exact device is verified in the same look-up and somebody else, if there is anyone, can read.
// It pins nobody: targets may rest on first sights in the verdict, which pinReaders takes on.
func (e *Engine) readers(st *State, members []string) ([]Target, *verdict, error) {
	if st.Identity == nil {
		return nil, nil, ErrNotVerified
	}
	v, err := e.judge(st, members)
	if err != nil {
		return nil, nil, err
	}
	v.commit(&st.Trust)
	if !v.trusted {
		return nil, nil, errors.Join(ErrNotVerified, e.save(st))
	}
	targets := e.keyTargets(st, v)
	if err := e.openOlm(st, targets); err != nil {
		return nil, nil, err
	}
	reached, err := e.someone(st, targets, members)
	return reached, v, err
}

// pinReaders pins everyone the check of a message that goes ahead saw for the first time, in one
// write, and then the devices that get its key. It returns the ones that still may.
func (e *Engine) pinReaders(st *State, v *verdict, targets []Target, members []string) ([]Target, error) {
	if err := e.pinSights(st, v, members); err != nil {
		return nil, err
	}
	if !v.trusted {
		return nil, errors.Join(ErrNotVerified, e.save(st))
	}
	still := e.keyTargets(st, v)
	targets, err := e.someone(st, slices.DeleteFunc(targets, func(t Target) bool { return !slices.Contains(still, t) }), members)
	for _, t := range targets {
		pinDevice(st, t.UserID, t.DeviceID, t.Curve25519, t.Ed25519)
	}
	return targets, err
}

// keyTargets are v's targets but this device, without any that show other keys than their pinned ones.
func (e *Engine) keyTargets(st *State, v *verdict) []Target {
	var out []Target
	for _, t := range v.targets {
		if _, waiting := st.Trust.Pending[t.UserID]; !waiting && t != e.device &&
			matchesPin(st, t.UserID, t.DeviceID, t.Curve25519, t.Ed25519) {
			out = append(out, t)
		}
	}
	return out
}

// someone returns the targets with an Olm session, or says why nobody else in the room is one.
func (e *Engine) someone(st *State, targets []Target, members []string) ([]Target, error) {
	another := func(t Target) bool { return t.UserID != e.userID }
	found := slices.ContainsFunc(targets, another)
	targets = slices.DeleteFunc(targets, func(t Target) bool { return latestOlm(st, t.Curve25519) == "" })
	if slices.ContainsFunc(targets, another) || !slices.ContainsFunc(members, func(u string) bool { return u != e.userID }) {
		return targets, nil
	}
	none := &NoReaderError{Reason: ReaderNone}
	if found {
		none.Reason = ReaderUnreachable
	}
	for _, u := range members {
		if _, waiting := st.Trust.Pending[u]; waiting && !slices.Contains(none.Users, u) {
			none.Reason, none.Users = ReaderChanged, append(none.Users, u)
		}
	}
	// Kept, so that the change can be shown and accepted.
	if err := e.save(st); err != nil {
		return nil, err
	}
	return nil, none
}

// Encrypt encrypts in for the verified devices of members (and the user's own), starting a new
// Megolm session after 100 messages, 7 days, or when anyone who had the key left. It refuses when
// readers does, and then pins nobody.
func (e *Engine) Encrypt(roomID string, members []string, in Inner) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, err := e.load()
	if err != nil {
		return "", err
	}
	targets, v, err := e.readers(st, members)
	if err != nil {
		return "", err
	}
	if in.Type != "edit" {
		in.Revision = 0
	} else {
		kept, err := e.store.Shown(messageKey(roomID, e.userID, in.MessageID))
		if err != nil {
			return "", err
		}
		if in.Revision, err = nextVersion(kept, in.Revision); err != nil {
			return "", err
		}
	}

	if targets, err = e.pinReaders(st, v, targets, members); err != nil {
		return "", err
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
// key. Every target has an Olm session.
func (e *Engine) shareKey(st *State, roomID string, g *vodo.Group, targets []Target) error {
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
				continue // an unusable key counts as none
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
		v, err := e.senders(st, mail)
		if err != nil {
			return n, err
		}
		b := e.openBatch(st, mail, v)
		if v != nil && len(b.vouched) > 0 {
			// Senders whose own mail opened may be pinned. The batch is then opened again from the
			// state before it, under what the pins say now.
			if err := e.pinSights(st, v, b.vouched); err != nil {
				return n, err
			}
			b = e.openBatch(st, mail, v)
		}
		n += b.stored
		spent = spent || b.spent
		if err := e.save(b.st); err != nil {
			return n, err
		}
		var ids []int64
		for _, m := range mail {
			ids = append(ids, m.ID)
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

// senders looks up who sent mail. Only a verified device pins, so an unverified one gets no verdict.
func (e *Engine) senders(st *State, mail []InMail) (*verdict, error) {
	if st.Identity == nil {
		return nil, nil
	}
	var users []string
	for _, m := range mail {
		if m.SenderUserID != "" && !slices.Contains(users, m.SenderUserID) {
			users = append(users, m.SenderUserID)
		}
	}
	v, err := e.judge(st, users)
	if err != nil {
		return nil, err
	}
	v.commit(&st.Trust)
	return v, nil
}

// batch is what opening one page of mail came to.
type batch struct {
	st     *State // with the mail's keys
	stored int
	spent  bool // one of our one-time keys was used
	// vouched are senders seen for the first time whose mail opened and came from a device of theirs.
	vouched []string
}

// openBatch opens mail on copies of st, so that refused mail, or a batch opened again, leaves
// nothing behind.
func (e *Engine) openBatch(st *State, mail []InMail, v *verdict) batch {
	b := batch{st: st}
	for _, m := range mail {
		next := b.st.forMail()
		got, vouched, pre := e.openMail(next, m, v)
		b.spent = b.spent || pre
		if !got {
			continue
		}
		b.st = next
		b.stored++
		if u := m.SenderUserID; vouched && !slices.Contains(b.vouched, u) && (v.sights[u] != "" || v.bots[u] != "") {
			b.vouched = append(b.vouched, u)
		}
	}
	return b
}

// vouchFor reports whether d is on its user's current signed list with the keys shown. Mail from a
// device that has been removed since stays readable, and its key is not a verified one.
func (v *verdict) vouchFor(st *State, user string, d DeviceKeys) bool {
	if _, waiting := st.Trust.Pending[user]; waiting || v == nil {
		return false
	}
	return slices.ContainsFunc(v.targets, func(t Target) bool {
		return t.UserID == user && t.DeviceID == d.DeviceID && t.Curve25519 == d.Curve25519 && t.Ed25519 == d.Ed25519
	})
}

// openMail stores the room key in m, if it is one from the device it names. The caller drops st
// unless it was stored. The server supplies the sender's keys, so they are pinned only when the
// sender's identity vouches for them now; a key from any other device is kept as unverified.
func (e *Engine) openMail(st *State, m InMail, v *verdict) (stored, vouched, pre bool) {
	var c olmMail
	d := m.SenderKeys
	if m.Type != roomKeyV1 || json.Unmarshal([]byte(m.Content), &c) != nil || c.Algorithm != "olm.v1" ||
		c.Type == nil || (*c.Type != 0 && *c.Type != 1) || c.Body == "" ||
		d.DeviceID != m.SenderDeviceID || d.Curve25519 != c.SenderKey ||
		!vodo.VerifyEd25519(d.Ed25519, deviceSelfText(m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519), d.Signature) ||
		!matchesPin(st, m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519) {
		return false, false, false
	}
	text, pre, err := e.olmDecrypt(st, d.Curve25519, *c.Type, c.Body)
	if err != nil {
		return false, false, pre
	}
	var p olmPlain
	if json.Unmarshal([]byte(text), &p) != nil ||
		p.SenderUserID != m.SenderUserID || p.SenderDeviceID != d.DeviceID || p.SenderEd25519 != d.Ed25519 ||
		p.RecipientUserID != e.userID || p.RecipientDeviceID != e.device.DeviceID || p.RecipientEd25519 != e.device.Ed25519 ||
		p.Content.RoomID == "" || p.Content.SessionID == "" || p.Content.DeviceID != d.DeviceID {
		return false, false, pre
	}
	key := p.Content.SessionKey
	if p.Type == roomKeyV2 {
		if key, err = e.openSealedKey(st, m.SenderUserID, d, p.Content); err != nil {
			return false, false, pre
		}
	} else if p.Type != roomKeyV1 {
		return false, false, pre
	}
	rec, sid, err := e.newInbound(key)
	if err != nil || sid != p.Content.SessionID {
		return false, false, pre
	}
	rec.RoomID, rec.SenderUser, rec.SenderDevice, rec.SenderKey = p.Content.RoomID, m.SenderUserID, d.DeviceID, d.Curve25519
	if rec.Verified = v.vouchFor(st, m.SenderUserID, d); rec.Verified {
		pinDevice(st, m.SenderUserID, d.DeviceID, d.Curve25519, d.Ed25519)
	}
	return storeInbound(st, devKey(d.Curve25519, sid), rec), rec.Verified, pre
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
	Version       Version
}

// Proven reports whether the message is its sender's beyond the server's word.
func (o *Opened) Proven() bool { return o.Authenticated || o.Restored }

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
	return e.DecryptWhole(messageID, roomID, senderID, body, nil)
}

// DecryptWhole is Decrypt for a message that is more than its envelope: whole checks the rest,
// without the engine's lock, before the message claims its place in the replay journal and its
// version is kept. What whole refuses leaves nothing behind.
func (e *Engine) DecryptWhole(messageID, roomID, senderID, body string, whole func(Opened) error) (Opened, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, slot, err := e.open(messageID, roomID, senderID, body)
	if err != nil {
		return Opened{}, err
	}
	message := messageKey(roomID, senderID, messageID)
	look := func() (owner string, kept *Version, err error) {
		if owner, err = e.owner(slot, messageID); err != nil {
			return "", nil, err
		}
		if kept, err = e.store.Shown(message); err == nil && !MayShow(kept, o.Version) {
			err = ErrOlder
		}
		return owner, kept, err
	}
	owner, kept, err := look()
	if err != nil {
		return Opened{}, err
	}
	if whole != nil {
		err := e.unlocked(func() error { return whole(o) })
		if err != nil {
			return Opened{}, err
		}
		if e.closed {
			return Opened{}, ErrClosed
		}
		if owner, kept, err = look(); err != nil {
			return Opened{}, err
		}
	}
	keep := keptAfter(kept, o.Version, o.Proven())
	if keep != nil && kept != nil && *keep == *kept {
		keep = nil
	}
	if owner == "" || keep != nil {
		if err := e.store.RecordSeen(slot, messageID, message, keep); err != nil {
			return Opened{}, err
		}
	}
	return o, nil
}

func (e *Engine) unlocked(f func() error) error {
	e.mu.Unlock()
	defer e.mu.Lock()
	return f()
}

// DecryptFirst opens the envelope a message was first sent in, which must hold something
// particular: what accept refuses claims no place in the replay journal. No version rule applies.
func (e *Engine) DecryptFirst(messageID, roomID, senderID, body string, accept func(Inner) error) (Opened, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, slot, err := e.open(messageID, roomID, senderID, body)
	if err == nil {
		err = accept(o.Inner)
	}
	if err != nil {
		return Opened{}, err
	}
	owner, err := e.owner(slot, messageID)
	if err == nil && owner == "" {
		err = e.store.RecordSeen(slot, messageID, "", nil)
	}
	if err != nil {
		return Opened{}, err
	}
	return o, nil
}

// Shown is the newest version of a message this device has shown, or nil. It does not wait for a
// request of this engine that is under way.
func (e *Engine) Shown(roomID, senderID, messageID string) (*Version, error) {
	return e.store.Shown(messageKey(roomID, senderID, messageID))
}

// owner is the message a ratchet slot was first opened for ("" if none), if not another than messageID.
func (e *Engine) owner(slot, messageID string) (string, error) {
	owner, err := e.store.SeenOwner(slot)
	if err == nil && owner != "" && owner != messageID {
		return "", &MessageError{"This message is a replay of another message."}
	}
	return owner, err
}

// open reads an envelope and checks what the server says about it. slot is its ratchet index.
func (e *Engine) open(messageID, roomID, senderID, body string) (o Opened, slot string, err error) {
	st, err := e.read()
	if err != nil {
		return Opened{}, "", err
	}
	bad := func(msg string) (Opened, string, error) { return Opened{}, "", &MessageError{msg} }
	var env envelope
	if json.Unmarshal([]byte(body), &env) != nil || env.Alg != "megolm.v1" || env.SenderKey == "" ||
		env.DeviceID == "" || env.SessionID == "" || env.Ciphertext == "" {
		return bad(damaged)
	}
	key := devKey(env.SenderKey, env.SessionID)
	via := st.Inbound[key]
	if via == nil {
		return Opened{}, "", &WaitingError{env.SessionID}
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
	in, ok := parseInner(text)
	if !ok || in.Body == nil || !slices.Contains([]string{"text", "reply", "attachment", "edit"}, in.Type) {
		return bad(damaged)
	}
	if in.RoomID != roomID {
		return bad("This message was encrypted for another room.")
	}
	if in.Type == "edit" && in.MessageID != messageID {
		return bad("This edit belongs to another message.")
	}
	version, err := versionOf(in.Revision, env.Ciphertext)
	if err != nil {
		return bad(damaged)
	}
	return Opened{in, via.authenticates(), via.FromBackup, version}, key + "\n" + itoa(index), nil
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
