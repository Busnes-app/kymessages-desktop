package crypto

import "errors"

// ErrConflict is the key server's 409: someone else changed what this write was based on.
var ErrConflict = errors.New("the encryption keys changed on the server; try again")

// ErrUnknownDevice is the key server's 404 for this device's own upload.
var ErrUnknownDevice = errors.New("the server does not know this device")

// SignedKey is a one-time or fallback key with its device's signature.
type SignedKey struct {
	KeyID     string `json:"key_id"`
	Key       string `json:"key"`
	Signature string `json:"signature"`
}

// SelfKeys are a new device's identity keys.
type SelfKeys struct {
	Curve25519 string `json:"curve25519"`
	Ed25519    string `json:"ed25519"`
	Signature  string `json:"signature"`
}

// Upload publishes device keys.
type Upload struct {
	DeviceID    string      `json:"device_id"`
	DeviceKeys  *SelfKeys   `json:"device_keys,omitempty"`
	OneTimeKeys []SignedKey `json:"one_time_keys"`
	Fallback    *SignedKey  `json:"fallback_key,omitempty"`
}

// UploadResult is what the server now holds for the device.
type UploadResult struct {
	OneTimeKeyCount int  `json:"one_time_key_count"`
	HasFallbackKey  bool `json:"has_fallback_key"`
}

// DeviceRef names a device.
type DeviceRef struct {
	UserID   string `json:"user_id"`
	DeviceID string `json:"device_id"`
}

// ClaimedKey is a one-time key claimed for a device.
type ClaimedKey struct {
	DeviceRef
	SignedKey
}

// OutMail is one to-device message to send.
type OutMail struct {
	UserID   string `json:"user_id"`
	DeviceID string `json:"device_id"`
	Type     string `json:"type"`
	Content  string `json:"content"`
}

// InMail is one received to-device message.
type InMail struct {
	ID             int64      `json:"id"`
	SenderUserID   string     `json:"sender_user_id"`
	SenderDeviceID string     `json:"sender_device_id"`
	SenderKeys     DeviceKeys `json:"sender_keys"`
	Type           string     `json:"type"`
	Content        string     `json:"content"`
}

// OwnMaster is the user's own identity as the server holds it.
type OwnMaster struct {
	MasterKey
	BackupKey struct {
		PublicKey string `json:"public_key"`
		Signature string `json:"signature"`
	} `json:"backup_key"`
	BackupGeneration int64 `json:"backup_generation"`
	Recovery         struct {
		WrappedMasterKey string `json:"wrapped_master_key"`
		WrappedBackupKey string `json:"wrapped_backup_key"`
	} `json:"recovery"`
	Pins struct {
		Counter int64  `json:"counter"`
		Sealed  string `json:"sealed"`
	} `json:"pins"`
}

// MasterAnswer names the org and the identity (nil if the user has none).
type MasterAnswer struct {
	TenantID string     `json:"tenant_id"`
	Master   *OwnMaster `json:"master"`
}

// MasterWrite publishes a new identity.
type MasterWrite struct {
	ExpectedVersion int64  `json:"expected_version"`
	MasterKey       string `json:"master_key"`
	SelfSignature   string `json:"self_signature"`
	BackupKey       struct {
		PublicKey string `json:"public_key"`
		Signature string `json:"signature"`
	} `json:"backup_key"`
	Recovery struct {
		WrappedMasterKey string `json:"wrapped_master_key"`
		WrappedBackupKey string `json:"wrapped_backup_key"`
	} `json:"recovery"`
}

// BackupSession is one sealed session of the key backup.
type BackupSession struct {
	RoomID     string `json:"room_id"`
	SenderKey  string `json:"sender_key"`
	SessionID  string `json:"session_id"`
	FirstIndex int64  `json:"first_index"`
	Sealed     string `json:"sealed"`
}

// BackupPage is one page of the key backup.
type BackupPage struct {
	Sessions []BackupSession `json:"sessions"`
	More     bool            `json:"more"`
}

// BackupResult names the entries (by index) the server refused.
type BackupResult struct {
	Stored  int   `json:"stored"`
	Refused []int `json:"refused"`
}

// Pairing is the state of one QR verification.
type Pairing struct {
	PairingID       string `json:"pairing_id"`
	InitiatorDevice string `json:"initiator_device"`
	NewDevice       string `json:"new_device"`
	EphemeralKey    string `json:"ephemeral_key"`
	Sealed          bool   `json:"sealed"`
	ExpiresInMS     int64  `json:"expires_in_ms"`
}

// KeyServer is the server's key API. A 409 answers ErrConflict.
type KeyServer interface {
	UploadKeys(Upload) (UploadResult, error)
	QueryKeys(users []string) (KeyBatch, error)
	ClaimKeys([]DeviceRef) ([]ClaimedKey, error)
	SendToDevice(deviceID string, mail []OutMail) error
	FetchToDevice(deviceID string) ([]InMail, error)
	AckToDevice(deviceID string, ids []int64) error
	DeleteDevice(deviceID string) error // no error if it is gone already

	Master() (MasterAnswer, error)
	PutMaster(MasterWrite) (version int64, err error)
	PutPins(version, expectedCounter int64, sealed, signature string) (counter int64, err error)
	SignDevice(deviceID string, version int64, signature, xwingKey string) error
	ReserveList(version, expectedEpoch int64, digest, signature string) (epoch, expiresInMS int64, err error)
	PutList(version, expectedEpoch int64, list DeviceList) (epoch int64, err error)

	Backup(version int64, afterRoom, afterSender, afterSession string) (BackupPage, error)
	PutBackup(version, generation int64, sessions []BackupSession, signature string) (BackupResult, error)

	StartPairing(deviceID string) (Pairing, error)
	Pairing(id string) (Pairing, error)
	JoinPairing(id, deviceID, ephemeralKey string) error
	SealPairing(id, deviceID, sealed string) error
	ConsumePairing(id, deviceID string) (initiator, sealed string, err error)
	DeletePairing(id string, unsealedOnly bool) error
}
