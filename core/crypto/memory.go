package crypto

import (
	"crypto/rand"
	"encoding/json"
	"maps"
	"sync"
)

// MemoryStore keeps an account only in memory: for a session with no Secret Service, and tests.
type MemoryStore struct {
	mu    sync.Mutex
	key   []byte
	raw   []byte
	seen  map[string]string
	shown map[string]Version
}

// PickleKey implements Store.
func (m *MemoryStore) PickleKey() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key == nil {
		m.key = make([]byte, 32)
		if _, err := rand.Read(m.key); err != nil {
			return nil, err
		}
	}
	return m.key, nil
}

// Load implements Store.
func (m *MemoryStore) Load() (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := &State{}
	if m.raw == nil {
		return st, nil
	}
	return st, json.Unmarshal(m.raw, st)
}

// Save implements Store.
func (m *MemoryStore) Save(st *State) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.raw = raw
	return nil
}

// SeenOwner implements Store.
func (m *MemoryStore) SeenOwner(slot string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen[slot], nil
}

// Shown implements Store.
func (m *MemoryStore) Shown(message string) (*Version, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.shown[message]; ok {
		return &v, nil
	}
	return nil, nil
}

// RecordSeen implements Store.
func (m *MemoryStore) RecordSeen(slot, id, message string, v *Version) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mk(&m.seen)
	m.seen[slot] = id
	if v != nil {
		mk(&m.shown)
		m.shown[message] = *v
	}
	return nil
}

// Clear implements Store.
func (m *MemoryStore) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.raw, m.key, m.seen, m.shown = nil, nil, nil, nil
	return nil
}

// Clone copies the store, as a restored disk image would.
func (m *MemoryStore) Clone() *MemoryStore {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &MemoryStore{key: m.key, raw: m.raw, seen: maps.Clone(m.seen), shown: maps.Clone(m.shown)}
}
