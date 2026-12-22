package store

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

const (
	stateName  = "crypto"
	pickleName = "pickle-key"
	seenName   = "seen"
)

// Crypto keeps the encryption engine's state in a KV.
type Crypto struct {
	KV
	mu   sync.Mutex
	seen map[string]string
}

var _ crypto.Store = (*Crypto)(nil)

// PickleKey implements crypto.Store.
func (c *Crypto) PickleKey() ([]byte, error) {
	k, err := c.Get(pickleName)
	if err != nil || k != nil {
		return k, err
	}
	if k, err = NewKey(); err != nil {
		return nil, err
	}
	return k, c.Put(pickleName, k)
}

// Load implements crypto.Store.
func (c *Crypto) Load() (*crypto.State, error) {
	st := &crypto.State{}
	raw, err := c.Get(stateName)
	if err != nil || raw == nil {
		return st, err
	}
	if json.Unmarshal(raw, st) != nil {
		return nil, ErrDamaged
	}
	return st, nil
}

// Save implements crypto.Store.
func (c *Crypto) Save(st *crypto.State) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return c.Put(stateName, raw)
}

func (c *Crypto) journal() error {
	if c.seen != nil {
		return nil
	}
	recs, err := c.Records(seenName)
	if err != nil {
		return err
	}
	c.seen = map[string]string{}
	for _, r := range recs {
		slot, id, ok := strings.Cut(string(r), "\x00")
		if !ok {
			return ErrDamaged
		}
		c.seen[slot] = id
	}
	return nil
}

// SeenOwner implements crypto.Store.
func (c *Crypto) SeenOwner(slot string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.journal()
	return c.seen[slot], err
}

// RecordSeen implements crypto.Store.
func (c *Crypto) RecordSeen(slot, messageID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.journal(); err != nil {
		return err
	}
	if err := c.Append(seenName, []byte(slot+"\x00"+messageID)); err != nil {
		return err
	}
	c.seen[slot] = messageID
	return nil
}
