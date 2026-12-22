// Package memserver is a KyMessages server held in memory, for the offline demo and for tests. Its key
// server checks list, pin and backup signatures as the real one does, and lets a test play a
// hostile server by editing what it holds.
package memserver

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Busnes-app/ky-primitives/hybridsig"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
)

// Tenant is the server's one organisation.
const Tenant = "org_test"

type reservation struct {
	digest string
	at     int64
}

// Keys is the server.
type Keys struct {
	mu       sync.Mutex
	Devices  map[string]map[string]*crypto.DeviceKeys // user, device
	OTKs     map[string][]crypto.SignedKey            // "user/device"
	Fallback map[string]crypto.SignedKey
	Mail     map[string][]crypto.InMail
	Masters  map[string]*crypto.OwnMaster
	Backups  map[string][]crypto.BackupSession
	Pairings map[string]*pairing
	reserved map[string]reservation
	nextID   int64
	// Refuse names backup sessions the server has no room for.
	Refuse map[string]bool
}

type pairing struct {
	crypto.Pairing
	user, sealed string
}

// NewKeys makes an empty server.
func NewKeys() *Keys {
	return &Keys{
		Devices: map[string]map[string]*crypto.DeviceKeys{}, OTKs: map[string][]crypto.SignedKey{},
		Fallback: map[string]crypto.SignedKey{}, Mail: map[string][]crypto.InMail{}, Masters: map[string]*crypto.OwnMaster{},
		Backups: map[string][]crypto.BackupSession{}, Pairings: map[string]*pairing{}, reserved: map[string]reservation{},
		Refuse: map[string]bool{},
	}
}

// As is the server as one signed-in user sees it.
func (k *Keys) As(user string) crypto.KeyServer { return &session{k, user} }

// Lock runs f with the server's state held, for a test's own edits.
func (k *Keys) Lock(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

type session struct {
	*Keys
	user string
}

func (s *session) slot(device string) string { return s.user + "/" + device }

func (s *session) UploadKeys(u crypto.Upload) (crypto.UploadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var none crypto.UploadResult
	if s.Devices[s.user] == nil {
		s.Devices[s.user] = map[string]*crypto.DeviceKeys{}
	}
	if d := u.DeviceKeys; d != nil {
		s.Devices[s.user][u.DeviceID] = &crypto.DeviceKeys{DeviceID: u.DeviceID, Curve25519: d.Curve25519, Ed25519: d.Ed25519, Signature: d.Signature}
	} else if s.Devices[s.user][u.DeviceID] == nil {
		return none, crypto.ErrUnknownDevice
	}
	slot := s.slot(u.DeviceID)
	s.OTKs[slot] = append(s.OTKs[slot], u.OneTimeKeys...)
	if u.Fallback != nil {
		s.Fallback[slot] = *u.Fallback
	}
	_, fb := s.Fallback[slot]
	return crypto.UploadResult{OneTimeKeyCount: len(s.OTKs[slot]), HasFallbackKey: fb}, nil
}

func (s *session) QueryKeys(users []string) (crypto.KeyBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := crypto.KeyBatch{TenantID: Tenant, Devices: map[string][]crypto.DeviceKeys{}, MasterKeys: map[string]crypto.MasterKey{}}
	for _, u := range users {
		for _, id := range slices.Sorted(maps.Keys(s.Devices[u])) {
			b.Devices[u] = append(b.Devices[u], *s.Devices[u][id])
		}
		if m := s.Masters[u]; m != nil {
			b.MasterKeys[u] = m.MasterKey
		}
	}
	return b, nil
}

func (s *session) ClaimKeys(refs []crypto.DeviceRef) ([]crypto.ClaimedKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []crypto.ClaimedKey
	for _, r := range refs {
		slot := r.UserID + "/" + r.DeviceID
		if q := s.OTKs[slot]; len(q) > 0 {
			out = append(out, crypto.ClaimedKey{DeviceRef: r, SignedKey: q[0]})
			s.OTKs[slot] = q[1:]
		} else if f, ok := s.Fallback[slot]; ok {
			out = append(out, crypto.ClaimedKey{DeviceRef: r, SignedKey: f})
		}
	}
	return out, nil
}

func (s *session) SendToDevice(from string, mail []crypto.OutMail) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range mail {
		s.nextID++
		slot := m.UserID + "/" + m.DeviceID
		s.Mail[slot] = append(s.Mail[slot], crypto.InMail{ID: s.nextID, SenderUserID: s.user, SenderDeviceID: from,
			SenderKeys: *s.Devices[s.user][from], Type: m.Type, Content: m.Content})
	}
	return nil
}

func (s *session) FetchToDevice(device string) ([]crypto.InMail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.Mail[s.slot(device)]
	return slices.Clone(m[:min(len(m), 100)]), nil
}

func (s *session) AckToDevice(device string, ids []int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Mail[s.slot(device)] = slices.DeleteFunc(s.Mail[s.slot(device)], func(m crypto.InMail) bool { return slices.Contains(ids, m.ID) })
	return nil
}

func (s *session) DeleteDevice(device string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Devices[s.user], device)
	return nil
}

func (s *session) Master() (crypto.MasterAnswer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := crypto.MasterAnswer{TenantID: Tenant}
	if m := s.Masters[s.user]; m != nil {
		c := *m
		a.Master = &c
	}
	return a, nil
}

func (s *session) PutMaster(w crypto.MasterWrite) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var have int64
	if m := s.Masters[s.user]; m != nil {
		have = m.Version
	}
	if have != w.ExpectedVersion {
		return 0, crypto.ErrConflict
	}
	m := &crypto.OwnMaster{MasterKey: crypto.MasterKey{Version: have + 1, MasterKey: w.MasterKey, SelfSignature: w.SelfSignature}}
	m.BackupKey, m.Recovery = w.BackupKey, w.Recovery
	s.Masters[s.user] = m
	delete(s.Backups, s.user)
	return have + 1, nil
}

func (s *session) verify(domain string, msg []byte, sig string) error {
	raw, err := e2eeid.DecodeB64(s.Masters[s.user].MasterKey.MasterKey)
	if err != nil {
		return err
	}
	pub, err := hybridsig.ParsePublicKey(raw)
	if err != nil {
		return err
	}
	b, err := e2eeid.DecodeB64(sig)
	if err != nil {
		return err
	}
	return pub.Verify(domain, msg, b)
}

func (s *session) PutPins(version, expected int64, sealed, sig string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.Masters[s.user]
	if m.Version != version || m.Pins.Counter != expected {
		return 0, crypto.ErrConflict
	}
	raw, err := e2eeid.DecodeB64(sealed)
	if err != nil {
		return 0, err
	}
	if err := s.verify(e2eeid.DomainPinsWrite, e2eeid.PinsWriteMessage(Tenant, s.user, version, expected+1, raw), sig); err != nil {
		return 0, err
	}
	m.Pins.Counter, m.Pins.Sealed = expected+1, sealed
	return expected + 1, nil
}

func (s *session) SignDevice(device string, version int64, sig, xw string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.Devices[s.user][device]
	raw, err := e2eeid.DecodeB64(xw)
	if err != nil || d == nil {
		return fmt.Errorf("no such device or key: %v", err)
	}
	if err := s.verify(e2eeid.DomainDeviceV3, e2eeid.DeviceMessageV3(Tenant, s.user, device, d.Curve25519, d.Ed25519, raw), sig); err != nil {
		return err
	}
	d.MasterSignature, d.XWingKey = sig, xw
	return nil
}

func (s *session) epoch() int64 {
	if l := s.Masters[s.user].DeviceList; l != nil {
		return l.Epoch
	}
	return 0
}

func (s *session) ReserveList(version, expected int64, digest, sig string) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch() != expected {
		return 0, 0, crypto.ErrConflict
	}
	if err := s.verify(e2eeid.DomainDeviceListReserve, e2eeid.DeviceListReserveMessage(Tenant, s.user, version, expected, digest), sig); err != nil {
		return 0, 0, err
	}
	s.reserved[s.user] = reservation{digest, expected + 1}
	return expected + 1, 30_000, nil
}

func (s *session) PutList(version, expected int64, l crypto.DeviceList) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch() != expected || s.reserved[s.user] != (reservation{e2eeid.DeviceListDigest(l.DeviceIDs), l.Epoch}) {
		return 0, crypto.ErrConflict
	}
	msg, err := e2eeid.DeviceListMessage(Tenant, s.user, version, l.Epoch, l.DeviceIDs)
	if err != nil {
		return 0, err
	}
	if err := s.verify(e2eeid.DomainDeviceList, msg, l.Signature); err != nil {
		return 0, err
	}
	s.Masters[s.user].DeviceList = &l
	return l.Epoch, nil
}

func backupKey(b crypto.BackupSession) string {
	return strings.Join([]string{b.RoomID, b.SenderKey, b.SessionID}, "\n")
}

func (s *session) Backup(_ int64, room, sender, sess string) (crypto.BackupPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	after := strings.Join([]string{room, sender, sess}, "\n")
	var p crypto.BackupPage
	for _, b := range s.Backups[s.user] {
		if backupKey(b) <= after && room != "" {
			continue
		}
		if len(p.Sessions) == 2 { // small pages, so tests page
			p.More = true
			break
		}
		p.Sessions = append(p.Sessions, b)
	}
	return p, nil
}

func (s *session) PutBackup(version, generation int64, in []crypto.BackupSession, sig string) (crypto.BackupResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r crypto.BackupResult
	if s.Masters[s.user].BackupGeneration != generation {
		return r, crypto.ErrConflict
	}
	var refs []e2eeid.BackupEntry
	var blobs [][]byte
	for _, b := range in {
		raw, err := e2eeid.DecodeB64(b.Sealed)
		if err != nil {
			return r, err
		}
		refs, blobs = append(refs, e2eeid.BackupEntry{RoomID: b.RoomID, SenderKey: b.SenderKey, SessionID: b.SessionID, FirstIndex: b.FirstIndex}), append(blobs, raw)
	}
	if err := s.verify(e2eeid.DomainBackupWrite, e2eeid.BackupWriteMessage(Tenant, s.user, version, generation, refs, blobs), sig); err != nil {
		return r, err
	}
	for i, b := range in {
		if s.Refuse[b.SessionID] {
			r.Refused = append(r.Refused, i)
			continue
		}
		r.Stored++
		have := s.Backups[s.user]
		have = slices.DeleteFunc(have, func(x crypto.BackupSession) bool { return backupKey(x) == backupKey(b) })
		have = append(have, b)
		slices.SortFunc(have, func(a, b crypto.BackupSession) int { return strings.Compare(backupKey(a), backupKey(b)) })
		s.Backups[s.user] = have
	}
	return r, nil
}

func (s *session) StartPairing(device string) (crypto.Pairing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := fmt.Sprintf("%021dA", s.nextID) // 16 bytes as unpadded base64url
	p := &pairing{Pairing: crypto.Pairing{PairingID: id, InitiatorDevice: device, ExpiresInMS: 180_000}, user: s.user}
	s.Pairings[id] = p
	return p.Pairing, nil
}

var errNoPairing = errors.New("no such pairing")

func (s *session) pair(id string) (*pairing, error) {
	if p := s.Pairings[id]; p != nil && p.user == s.user {
		return p, nil
	}
	return nil, errNoPairing
}

func (s *session) Pairing(id string) (crypto.Pairing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.pair(id)
	if err != nil {
		return crypto.Pairing{}, err
	}
	return p.Pairing, nil
}

func (s *session) JoinPairing(id, device, eph string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.pair(id)
	if err == nil {
		p.NewDevice, p.EphemeralKey = device, eph
	}
	return err
}

func (s *session) SealPairing(id, device, sealed string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.pair(id)
	if err == nil {
		p.Sealed, p.sealed = true, sealed
	}
	return err
}

func (s *session) ConsumePairing(id, device string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.pair(id)
	if err != nil {
		return "", "", err
	}
	delete(s.Pairings, id)
	return p.InitiatorDevice, p.sealed, nil
}

func (s *session) DeletePairing(id string, _ bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.Pairings, id)
	return nil
}
