package crypto

import (
	"encoding/base64"
	"maps"
	"strconv"

	"github.com/Busnes-app/ky-primitives/hybridsig"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
)

// OlmEntry is one stored Olm session.
type OlmEntry struct {
	Pickle string `json:"pickle"`
	Used   int64  `json:"used"`
}

// OutboundEntry is a room's outbound Megolm session and the devices that hold its key.
type OutboundEntry struct {
	Pickle  string `json:"pickle"`
	Created int64  `json:"created"`
	// Shared maps devKey to the identity the key was shared with ("curve25519" or "curve25519+pq").
	Shared map[string]string `json:"shared"`
}

// InboundEntry is a received (or restored) Megolm session.
type InboundEntry struct {
	Pickle       string `json:"pickle"`
	RoomID       string `json:"room"`
	SenderUser   string `json:"user"`
	SenderDevice string `json:"device"`
	SenderKey    string `json:"key"`
	FirstIndex   int64  `json:"first"`
	Verified     bool   `json:"verified,omitempty"`
	FromBackup   bool   `json:"backup,omitempty"`
}

func (e *InboundEntry) authenticates() bool { return e.Verified && !e.FromBackup }

// Identity is the user's master identity as this verified device holds it.
type Identity struct {
	TenantID         string `json:"tenant"`
	Version          int64  `json:"version"`
	MasterKey        string `json:"master_key"`
	Fingerprint      string `json:"fingerprint"`
	MasterSeed       []byte `json:"master_seed"`
	BackupKey        string `json:"backup_key"`
	BackupSeed       []byte `json:"backup_seed"`
	BackupGeneration int64  `json:"backup_generation"`
	PinsCounter      int64  `json:"pins_counter"`
}

func (id *Identity) master() (*hybridsig.PrivateKey, error) {
	return e2eeid.MasterFromSeed(id.MasterSeed)
}

// PendingSetup holds a new identity's secrets. It is stored from when the user confirmed the
// recovery key, before the identity is published, until this device is listed, so a failure in
// between loses neither the identity nor its recovery key.
type PendingSetup struct {
	TenantID        string `json:"tenant"`
	ExpectedVersion int64  `json:"expected_version"`
	MasterSeed      []byte `json:"master_seed"`
	BackupSeed      []byte `json:"backup_seed"`
	RecoverySecret  []byte `json:"recovery_secret"`
}

// PendingAdoption holds seeds taken from a single-use pairing until they are adopted.
type PendingAdoption struct {
	PairingID   string `json:"pairing_id"`
	Fingerprint string `json:"fingerprint"`
	MasterSeed  []byte `json:"master_seed"`
	BackupSeed  []byte `json:"backup_seed"`
}

// Pin is a colleague's pinned key, in the record shape of the synced pin set. Verified says the
// user compared this fingerprint out of band; VN counts its changes, so the newest mark wins.
type Pin struct {
	Fingerprint string `json:"fingerprint"`
	N           int64  `json:"n"`
	Accepted    bool   `json:"accepted"`
	Prev        string `json:"prev,omitempty"`
	Verified    bool   `json:"verified,omitempty"`
	VN          int64  `json:"vn,omitempty"`
}

type devicePin struct {
	Curve string `json:"c"`
	Ed    string `json:"e"`
}

// State is everything the engine keeps for one account. It is stored whole and atomically, and
// only encrypted; the vodozemac pickles inside are also encrypted under the store's pickle key.
type State struct {
	DeviceID          string `json:"device_id"`
	Registered        bool   `json:"registered"`
	FallbackGenerated bool   `json:"fallback_generated"`
	Reregistered      bool   `json:"reregistered,omitempty"`
	PendingEnlistment bool   `json:"pending_enlistment,omitempty"`
	// Former is the device a pending enlistment stands in for: the new one is listed only if it was.
	Former string `json:"former,omitempty"`
	// SignedAgain is set while this device has signed its keys again and the server has not shown it.
	SignedAgain     string                    `json:"signed_again,omitempty"`
	Account         string                    `json:"account"`
	XWingSeed       []byte                    `json:"xwing_seed"`
	XWingPublic     string                    `json:"xwing_public"`
	Identity        *Identity                 `json:"identity,omitempty"`
	PendingSetup    *PendingSetup             `json:"pending_setup,omitempty"`
	PendingAdoption *PendingAdoption          `json:"pending_adoption,omitempty"`
	Olm             map[string]*OlmEntry      `json:"olm"`
	Outbound        map[string]*OutboundEntry `json:"outbound"`
	Inbound         map[string]*InboundEntry  `json:"inbound"`
	// Covers are copies that reach earlier messages than the primary session of the same key.
	Covers      map[string]*InboundEntry `json:"covers"`
	BackupQueue map[string]bool          `json:"backup_queue"`
	DevicePins  map[string]devicePin     `json:"device_pins"`
	Pins        map[string]Pin           `json:"pin_records"`
	PinsMarks   map[string]int64         `json:"pins_marks"`
	Trust       Trust                    `json:"trust"`
}

func (s *State) init() {
	mk(&s.Olm)
	mk(&s.Outbound)
	mk(&s.Inbound)
	mk(&s.Covers)
	mk(&s.BackupQueue)
	mk(&s.DevicePins)
	mk(&s.Pins)
	mk(&s.PinsMarks)
	s.Trust.init()
}

// forMail is a copy for opening one mail: what openMail changes is its own, the rest is shared.
// The maps' values are replaced, never written to.
func (s *State) forMail() *State {
	c := *s
	c.Olm, c.Inbound, c.Covers = maps.Clone(s.Olm), maps.Clone(s.Inbound), maps.Clone(s.Covers)
	c.BackupQueue, c.DevicePins = maps.Clone(s.BackupQueue), maps.Clone(s.DevicePins)
	return &c
}

// Store keeps one account's State. Every implementation encrypts it at rest or never writes it.
type Store interface {
	// PickleKey is the account's random 32-byte pickle key, made on first use.
	PickleKey() ([]byte, error)
	// Load returns the stored state, or an empty one.
	Load() (*State, error)
	Save(*State) error
	// SeenOwner is the message ID a Megolm ratchet slot was first opened for ("" if none).
	SeenOwner(slot string) (string, error)
	// Shown is the newest version shown of a message, by room, sender and ID (nil if none is kept).
	Shown(message string) (*Version, error)
	// RecordSeen gives slot to messageID and, unless v is nil, keeps v as the newest version shown
	// of message, both in one step.
	RecordSeen(slot, messageID, message string, v *Version) error
	Clear() error
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func b64(b []byte) string    { return base64.RawStdEncoding.EncodeToString(b) }
func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func unb64url(s string) ([]byte, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || b64url(b) != s {
		return nil, e2eeid.ErrBase64
	}
	return b, nil
}
