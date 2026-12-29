package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"

	"github.com/zalando/go-keyring"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// keyringService is this app's name in the Secret Service. It never changes with the brand.
const (
	keyringService = "com.kysecurity.chat"
	keyringUser    = "account"
)

// saved is the account in the keyring: the session and the key to the account's local files.
// Token is empty once the session has expired; the local files stay for the next sign-in.
type saved struct {
	Origin  string      `json:"origin"`
	Pin     string      `json:"pin,omitempty"`
	Token   string      `json:"token,omitempty"`
	Account api.Account `json:"account"`
	Key     []byte      `json:"key"`
}

func (s saved) sameAccount(origin, user string) bool {
	return s.Origin == origin && s.Account.ID == user
}

// Vault holds the secret. An error from Load means the Secret Service cannot be used, which is
// not the same as nothing being saved.
type Vault interface {
	Load() (raw string, err error) // "" when nothing is saved
	Save(raw string) error
	Clear() error
}

// SecretService is the desktop's keyring.
type SecretService struct{}

// Load implements Vault.
func (SecretService) Load() (string, error) {
	raw, err := keyring.Get(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return raw, err
}

// Save implements Vault.
func (SecretService) Save(raw string) error { return keyring.Set(keyringService, keyringUser, raw) }

// Clear implements Vault.
func (SecretService) Clear() error {
	if err := keyring.Delete(keyringService, keyringUser); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}

// MemoryVault is a Vault for tests.
type MemoryVault struct {
	mu   sync.Mutex
	raw  string
	Down error // set: the Secret Service is unavailable
}

// Load implements Vault.
func (m *MemoryVault) Load() (string, error) { m.mu.Lock(); defer m.mu.Unlock(); return m.raw, m.Down }

// Save implements Vault.
func (m *MemoryVault) Save(raw string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Down == nil {
		m.raw = raw
	}
	return m.Down
}

// Clear implements Vault.
func (m *MemoryVault) Clear() error { return m.Save("") }

// retirement is a device that signed out before it could be taken off its account's signed list and
// off the server. It outlives the account's local files, until a verified device of the same account
// has finished it.
type retirement struct {
	Origin string `json:"origin"`
	User   string `json:"user"`
	Device string `json:"device"`
}

// kept is all that is in the keyring. Without an account, its Origin is empty.
type kept struct {
	saved
	Retire []retirement `json:"retire,omitempty"`
}

// load reads the keyring: the account in it, or nil, and the removals to finish, which join those
// this app already knows. a.keyring is held.
func (a *App) load() (*saved, error) {
	raw, err := a.cfg.Vault.Load()
	if err != nil || raw == "" {
		return nil, err
	}
	var k kept
	if json.Unmarshal([]byte(raw), &k) != nil {
		return nil, nil // not ours to read: the user signs in again
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range k.Retire {
		a.addRetirement(r)
	}
	if k.Origin == "" {
		return nil, nil
	}
	return &k.saved, nil
}

// save writes the keyring: s, or nil for no account, and the removals to finish. a.keyring is held.
func (a *App) save(s *saved) error {
	var k kept
	if s != nil {
		k.saved = *s
	}
	a.mu.Lock()
	k.Retire = slices.Clone(a.retire)
	a.mu.Unlock()
	if s == nil && len(k.Retire) == 0 {
		return a.cfg.Vault.Clear()
	}
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return a.cfg.Vault.Save(string(raw))
}

// addRetirement notes a removal to finish. a.mu is held.
func (a *App) addRetirement(r retirement) {
	if r.Device != "" && !slices.Contains(a.retire, r) {
		a.retire = append(a.retire, r)
	}
}

// savedDevice reads the device of an account that is about to lose its files without a sign-out. It
// is "" when the files are damaged, as nothing can read them later either. After an error they stay.
func (a *App) savedDevice(s *saved) (string, error) {
	if len(s.Key) != store.KeySize {
		return "", nil
	}
	kv, err := store.Open(a.accountDir(s.Origin, s.Account.ID), s.Key)
	if err != nil {
		return "", err
	}
	st, err := (&store.Crypto{KV: kv}).Load()
	if errors.Is(err, store.ErrDamaged) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return st.DeviceID, nil
}

// forget takes s out of the keyring, noting device (unless "") in the same write, and only then
// removes the account's files. If the keyring refuses, everything stays, and s is an expired account
// that SignOut forgets. a.keyring is held.
func (a *App) forget(s saved, device string) error {
	a.mu.Lock()
	before := slices.Clone(a.retire)
	a.addRetirement(retirement{s.Origin, s.Account.ID, device})
	a.mu.Unlock()
	err := a.save(nil)
	a.mu.Lock()
	if a.expired = nil; err != nil {
		s.Token = ""
		a.retire, a.expired = before, &s
	}
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("this account's messages are still on this device, because the desktop's password store could not be changed. Try again: %w", err)
	}
	return os.RemoveAll(a.accountDir(s.Origin, s.Account.ID))
}

// finishRetirements removes the devices of l's account whose own sign-out could not. A device that
// is not verified yet leaves them for later.
func (a *App) finishRetirements(l *account) error {
	mine := func(r retirement) bool { return r.Origin == l.Origin && r.User == l.Account.ID }
	var ids []string
	a.mu.Lock()
	for _, r := range a.retire {
		if mine(r) {
			ids = append(ids, r.Device)
		}
	}
	a.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	if err := l.crypto.Retire(ids); errors.Is(err, crypto.ErrNotVerified) {
		return nil
	} else if err != nil {
		return err
	}
	a.keyring.Lock()
	defer a.keyring.Unlock()
	if !a.isLive(l) {
		return nil
	}
	s, err := a.load()
	a.mu.Lock()
	a.retire = slices.DeleteFunc(a.retire, func(r retirement) bool { return mine(r) && slices.Contains(ids, r.Device) })
	a.mu.Unlock()
	if err == nil {
		// If this fails, the next start does it once more, which changes nothing.
		_ = a.save(s)
	}
	return nil
}
