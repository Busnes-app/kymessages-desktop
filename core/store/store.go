// Package store keeps an account's local data: in memory, or in files sealed with AES-256-GCM
// under a key that lives in the desktop's Secret Service. Nothing is ever written in the clear,
// and file names do not show what they hold.
package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
)

// KV holds named blobs and append-only journals.
type KV interface {
	Get(name string) ([]byte, error) // nil: never written
	Put(name string, data []byte) error
	Delete(name string) error
	Append(name string, record []byte) error
	Records(name string) ([][]byte, error)
	// Clear removes everything.
	Clear() error
}

// ErrDamaged reports a file that is not what this app wrote.
var ErrDamaged = errors.New("this account's saved data is damaged. Sign out and sign in again to reset it")

// Memory keeps everything only until the app closes.
type Memory struct {
	mu    sync.Mutex
	blobs map[string][]byte
	logs  map[string][][]byte
}

// NewMemory makes an empty Memory.
func NewMemory() *Memory {
	return &Memory{blobs: map[string][]byte{}, logs: map[string][][]byte{}}
}

// Get implements KV.
func (m *Memory) Get(name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return bytes.Clone(m.blobs[name]), nil
}

// Put implements KV.
func (m *Memory) Put(name string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs[name] = bytes.Clone(data)
	return nil
}

// Delete implements KV.
func (m *Memory) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, name)
	delete(m.logs, name)
	return nil
}

// Append implements KV.
func (m *Memory) Append(name string, record []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs[name] = append(m.logs[name], bytes.Clone(record))
	return nil
}

// Records implements KV.
func (m *Memory) Records(name string) ([][]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.logs[name]), nil
}

// Clear implements KV.
func (m *Memory) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.blobs)
	clear(m.logs)
	return nil
}

// Files is a KV of sealed files in one directory.
type Files struct {
	mu    sync.Mutex
	dir   string
	key   []byte
	aead  cipher.AEAD
	count map[string]int // journal lengths
}

// KeySize is the size of a Files key.
const KeySize = 32

// NewKey makes a random key.
func NewKey() ([]byte, error) {
	k := make([]byte, KeySize)
	_, err := rand.Read(k)
	return k, err
}

// Open opens (and makes) the directory. The key must be random and used for nothing else.
func Open(dir string, key []byte) (*Files, error) {
	if len(key) != KeySize {
		return nil, errors.New("store: bad key size")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Files{dir: dir, key: bytes.Clone(key), aead: aead, count: map[string]int{}}, nil
}

func (f *Files) path(name string) string {
	m := hmac.New(sha256.New, f.key)
	m.Write([]byte("name:" + name))
	return filepath.Join(f.dir, hex.EncodeToString(m.Sum(nil)[:16]))
}

func (f *Files) seal(ad string, plain []byte) ([]byte, error) {
	nonce := make([]byte, f.aead.NonceSize(), f.aead.NonceSize()+len(plain)+f.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return f.aead.Seal(nonce, nonce, plain, []byte(ad)), nil
}

func (f *Files) open(ad string, sealed []byte) ([]byte, error) {
	n := f.aead.NonceSize()
	if len(sealed) < n {
		return nil, ErrDamaged
	}
	plain, err := f.aead.Open(nil, sealed[:n], sealed[n:], []byte(ad))
	if err != nil {
		return nil, ErrDamaged
	}
	return plain, nil
}

// Get implements KV.
func (f *Files) Get(name string) ([]byte, error) {
	raw, err := os.ReadFile(f.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return f.open("blob:"+name, raw)
}

// Put implements KV. The file is replaced whole or not at all.
func (f *Files) Put(name string, data []byte) error {
	sealed, err := f.seal("blob:"+name, data)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, "tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(sealed)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), f.path(name)); err != nil {
		return err
	}
	return f.syncDir()
}

func (f *Files) syncDir() error {
	d, err := os.Open(f.dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Delete implements KV.
func (f *Files) Delete(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.count, name)
	if err := os.Remove(f.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func logAD(name string, i int) string { return "log:" + strconv.Itoa(i) + ":" + name }

// Append implements KV: each record is sealed with its place in the journal and synced.
func (f *Files) Append(name string, record []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, known := f.count[name]; !known {
		if _, err := f.records(name); err != nil {
			return err
		}
	}
	sealed, err := f.seal(logAD(name, f.count[name]), record)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(f.path(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(sealed))), sealed...))
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		delete(f.count, name) // read the journal again before the next record
		return err
	}
	f.count[name]++
	return nil
}

// Records implements KV. A record cut short by a crash at the end is dropped; any other damage
// is an error, and changes nothing.
func (f *Files) Records(name string) ([][]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.records(name)
}

func (f *Files) records(name string) ([][]byte, error) {
	raw, err := os.ReadFile(f.path(name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out [][]byte
	r := bytes.NewReader(raw)
	for {
		good := int64(len(raw) - r.Len())
		var head [4]byte
		if _, err := io.ReadFull(r, head[:]); err == io.EOF {
			f.count[name] = len(out)
			return out, nil
		} else if err != nil {
			return out, f.cut(name, good, len(out))
		}
		n := int(binary.BigEndian.Uint32(head[:]))
		if n > r.Len() {
			if !f.torn(name, len(out), raw[len(raw)-r.Len():]) {
				return nil, ErrDamaged
			}
			return out, f.cut(name, good, len(out))
		}
		sealed := make([]byte, n)
		_, _ = r.Read(sealed)
		plain, err := f.open(logAD(name, len(out)), sealed)
		if err != nil {
			return nil, err
		}
		out = append(out, plain)
	}
}

// maxTail is far more than a journal's record: a few IDs and a hash.
const maxTail = 16 << 10

// torn reports whether rest, which follows a length greater than its own, is what a crash left of
// record i. It is not if record i is whole, or if any later one is: then the length is damaged. Nor
// is it if it is longer than any record here gets, which also bounds the search.
func (f *Files) torn(name string, i int, rest []byte) bool {
	if len(rest) > maxTail {
		return false
	}
	least := f.aead.NonceSize() + f.aead.Overhead()
	for n := least; n <= len(rest); n++ {
		if _, err := f.open(logAD(name, i), rest[:n]); err == nil {
			return false
		}
	}
	for at := least; at+4+least <= len(rest); at++ {
		n, sealed := int(binary.BigEndian.Uint32(rest[at:])), rest[at+4:]
		if n < least || n > len(sealed) {
			continue
		}
		for later := i + 1; later <= i+1+at/(4+least); later++ {
			if _, err := f.open(logAD(name, later), sealed[:n]); err == nil {
				return false
			}
		}
	}
	return true
}

func (f *Files) cut(name string, size int64, count int) error {
	if err := os.Truncate(f.path(name), size); err != nil {
		return err
	}
	f.count[name] = count
	return nil
}

// Clear implements KV: it removes the directory. Files keeps working, empty.
func (f *Files) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.count)
	return errors.Join(os.RemoveAll(f.dir), os.MkdirAll(f.dir, 0o700))
}
