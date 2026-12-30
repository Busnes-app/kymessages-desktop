package store

import (
	"encoding/json"
	"errors"
	"strconv"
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
	mu    sync.Mutex
	seen  map[string]string
	shown map[string]crypto.Version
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
	seen, shown := map[string]string{}, map[string]crypto.Version{}
	for _, r := range recs {
		// A slot and its message ID; with them, the message and its version's number and hash.
		f := strings.Split(string(r), "\x00")
		switch len(f) {
		case 5:
			n, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil {
				return ErrDamaged
			}
			shown[f[2]] = crypto.Version{N: n, Hash: f[4]}
		case 2:
		default:
			return ErrDamaged
		}
		seen[f[0]] = f[1]
	}
	c.seen, c.shown = seen, shown
	return nil
}

// SeenOwner implements crypto.Store.
func (c *Crypto) SeenOwner(slot string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.journal()
	return c.seen[slot], err
}

// Shown implements crypto.Store.
func (c *Crypto) Shown(message string) (*crypto.Version, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.journal()
	if v, ok := c.shown[message]; ok {
		return &v, err
	}
	return nil, err
}

// RecordSeen implements crypto.Store.
func (c *Crypto) RecordSeen(slot, messageID, message string, v *crypto.Version) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.journal(); err != nil {
		return err
	}
	fields := []string{slot, messageID}
	if v != nil {
		fields = append(fields, message, strconv.FormatInt(v.N, 10), v.Hash)
	}
	for _, f := range fields {
		if strings.Contains(f, "\x00") {
			return errors.New("a message ID holds a character it cannot")
		}
	}
	if err := c.Append(seenName, []byte(strings.Join(fields, "\x00"))); err != nil {
		return err
	}
	c.seen[slot] = messageID
	if v != nil {
		c.shown[message] = *v
	}
	return nil
}
