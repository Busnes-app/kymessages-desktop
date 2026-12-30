package session

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/zalando/go-keyring"

	"github.com/Busnes-app/kymessages-desktop/core/api"
)

// keyringService is this app's name in the Secret Service. It never changes with the brand.
const (
	keyringService = "com.kysecurity.chat"
	keyringUser    = "account"
)

// saved is the one secret this app keeps: the session and the key to the account's local files.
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

func load(v Vault) (*saved, error) {
	raw, err := v.Load()
	if err != nil || raw == "" {
		return nil, err
	}
	var s saved
	if json.Unmarshal([]byte(raw), &s) != nil {
		return nil, nil // not ours to read: the user signs in again
	}
	return &s, nil
}

func save(v Vault, s saved) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return v.Save(string(raw))
}
