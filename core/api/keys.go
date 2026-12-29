package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

// Keys is the server's key API for the signed-in account.
type Keys struct{ *Client }

var _ crypto.KeyServer = Keys{}

// Is maps the key API's 409 to the engine's conflict error.
func (e *Error) Is(target error) bool {
	return target == crypto.ErrConflict && e.Status == http.StatusConflict
}

type obj = map[string]any

func esc(s string) string { return url.PathEscape(s) }

func (k Keys) get(path string, out any, limit int64) error {
	return k.call("GET", path, nil, out, limit)
}

// UploadKeys implements crypto.KeyServer.
func (k Keys) UploadKeys(u crypto.Upload) (r crypto.UploadResult, err error) {
	if u.OneTimeKeys == nil {
		u.OneTimeKeys = []crypto.SignedKey{}
	}
	err = k.call("POST", "/api/v1/keys/upload", u, &r, 512*kib)
	var e *Error
	if errors.As(err, &e) && e.Status == 404 {
		err = crypto.ErrUnknownDevice
	}
	return r, err
}

// QueryKeys implements crypto.KeyServer.
func (k Keys) QueryKeys(users []string) (b crypto.KeyBatch, err error) {
	err = k.call("POST", "/api/v1/keys/query", obj{"user_ids": users}, &b, 8*mib)
	return b, err
}

// ClaimKeys implements crypto.KeyServer.
func (k Keys) ClaimKeys(d []crypto.DeviceRef) ([]crypto.ClaimedKey, error) {
	var out struct{ Keys []crypto.ClaimedKey }
	err := k.call("POST", "/api/v1/keys/claim", obj{"devices": d}, &out, 2*mib)
	return out.Keys, err
}

// SendToDevice implements crypto.KeyServer.
func (k Keys) SendToDevice(device string, mail []crypto.OutMail) error {
	return k.call("PUT", "/api/v1/to-device", obj{"device_id": device, "messages": mail}, nil, 512*kib)
}

// FetchToDevice implements crypto.KeyServer.
func (k Keys) FetchToDevice(device string) ([]crypto.InMail, error) {
	var out struct{ Messages []crypto.InMail }
	err := k.get("/api/v1/to-device?device_id="+url.QueryEscape(device), &out, 4*mib)
	return out.Messages, err
}

// AckToDevice implements crypto.KeyServer.
func (k Keys) AckToDevice(device string, ids []int64) error {
	return k.call("POST", "/api/v1/to-device/ack", obj{"device_id": device, "ids": ids}, nil, 512*kib)
}

// DeleteDevice implements crypto.KeyServer.
func (k Keys) DeleteDevice(device string) error {
	err := k.call("DELETE", "/api/v1/keys/devices/"+esc(device), nil, nil, 512*kib)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return nil // it is gone already
	}
	return err
}

// Master implements crypto.KeyServer.
func (k Keys) Master() (a crypto.MasterAnswer, err error) {
	err = k.get("/api/v1/keys/master", &a, 2*mib)
	return a, err
}

// PutMaster implements crypto.KeyServer.
func (k Keys) PutMaster(w crypto.MasterWrite) (int64, error) {
	var out struct{ Version int64 }
	err := k.call("PUT", "/api/v1/keys/master", w, &out, 512*kib)
	return out.Version, err
}

// PutPins implements crypto.KeyServer.
func (k Keys) PutPins(version, expected int64, sealed, signature string) (int64, error) {
	var out struct{ Counter int64 }
	err := k.call("PUT", "/api/v1/keys/pins",
		obj{"version": version, "expected_counter": expected, "sealed": sealed, "signature": signature}, &out, 512*kib)
	return out.Counter, err
}

// SignDevice implements crypto.KeyServer.
func (k Keys) SignDevice(device string, version int64, signature, xwingKey string) error {
	in := obj{"version": version, "signature": signature}
	if xwingKey != "" {
		in["xwing_key"] = xwingKey
	}
	return k.call("POST", "/api/v1/keys/devices/"+esc(device)+"/signature", in, nil, 512*kib)
}

// ReserveList implements crypto.KeyServer.
func (k Keys) ReserveList(version, expected int64, digest, signature string) (int64, int64, error) {
	var out struct {
		Epoch   int64
		Expires int64 `json:"expires_in_ms"`
	}
	err := k.call("POST", "/api/v1/keys/devices/list/reserve",
		obj{"version": version, "expected_epoch": expected, "digest": digest, "signature": signature}, &out, 512*kib)
	return out.Epoch, out.Expires, err
}

// PutList implements crypto.KeyServer.
func (k Keys) PutList(version, expected int64, l crypto.DeviceList) (int64, error) {
	var out struct{ Epoch int64 }
	err := k.call("PUT", "/api/v1/keys/devices/list", obj{"version": version, "expected_epoch": expected,
		"epoch": l.Epoch, "device_ids": l.DeviceIDs, "signature": l.Signature}, &out, 512*kib)
	return out.Epoch, err
}

// Backup implements crypto.KeyServer.
func (k Keys) Backup(version int64, room, sender, session string) (p crypto.BackupPage, err error) {
	q := url.Values{"version": {strconv.FormatInt(version, 10)}}
	for name, v := range map[string]string{"after_room": room, "after_sender": sender, "after_session": session} {
		if v != "" {
			q.Set(name, v)
		}
	}
	err = k.get("/api/v1/keys/backup?"+q.Encode(), &p, 2*mib)
	return p, err
}

// PutBackup implements crypto.KeyServer.
func (k Keys) PutBackup(version, generation int64, s []crypto.BackupSession, signature string) (r crypto.BackupResult, err error) {
	err = k.call("PUT", "/api/v1/keys/backup",
		obj{"version": version, "generation": generation, "sessions": s, "signature": signature}, &r, 512*kib)
	return r, err
}

func pairingPath(id string) string { return "/api/v1/keys/pairings/" + esc(id) }

// StartPairing implements crypto.KeyServer.
func (k Keys) StartPairing(device string) (p crypto.Pairing, err error) {
	err = k.call("POST", "/api/v1/keys/pairings", obj{"device_id": device}, &p, 512*kib)
	return p, err
}

// Pairing implements crypto.KeyServer.
func (k Keys) Pairing(id string) (p crypto.Pairing, err error) {
	err = k.get(pairingPath(id), &p, 512*kib)
	return p, err
}

// JoinPairing implements crypto.KeyServer.
func (k Keys) JoinPairing(id, device, ephemeral string) error {
	return k.call("POST", pairingPath(id)+"/join", obj{"device_id": device, "ephemeral_key": ephemeral}, nil, 512*kib)
}

// SealPairing implements crypto.KeyServer.
func (k Keys) SealPairing(id, device, sealed string) error {
	return k.call("PUT", pairingPath(id)+"/sealed", obj{"device_id": device, "sealed": sealed}, nil, 512*kib)
}

// ConsumePairing implements crypto.KeyServer.
func (k Keys) ConsumePairing(id, device string) (string, string, error) {
	var out struct {
		Initiator string `json:"initiator_device"`
		Sealed    string
	}
	err := k.call("POST", pairingPath(id)+"/consume", obj{"device_id": device}, &out, 512*kib)
	return out.Initiator, out.Sealed, err
}

// DeletePairing implements crypto.KeyServer.
func (k Keys) DeletePairing(id string, unsealedOnly bool) error {
	path := pairingPath(id)
	if unsealedOnly {
		path += "?unsealed=1"
	}
	return k.call("DELETE", path, nil, nil, 512*kib)
}

// Refusal reports that the server took the request in and said no, unlike an outage or a limit.
func (e *Error) Refusal() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusTooManyRequests && e.Status != http.StatusRequestTimeout
}
