// Package vodo is the Go side of native/kymessages-crypto, the C ABI over vodozemac (Olm and
// Megolm). It adds no protocol logic. Each object has one owner, is not safe for concurrent use
// and must be closed.
package vodo

/*
#cgo CFLAGS: -I${SRCDIR}/../../native/kymessages-crypto/include
#cgo LDFLAGS: ${SRCDIR}/../../native/kymessages-crypto/target/release/libkymessages_crypto.a -lm -ldl -lpthread
#include <stdlib.h>
#include <string.h>
#include "kymessages_crypto.h"

static void memsetFree(char *p, size_t n) {
	explicit_bzero(p, n);
	free(p);
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"strings"
	"unsafe"
)

// KeyBytes is a pickle key's length.
const KeyBytes = 32

func cs(s string) (*C.char, func()) {
	p := C.CString(s)
	return p, func() {
		C.memsetFree(p, C.size_t(len(s)))
	}
}

func keyPtr(key []byte) *C.uint8_t {
	if len(key) != KeyBytes {
		return nil // the ABI refuses a null key
	}
	return (*C.uint8_t)(unsafe.Pointer(&key[0]))
}

func fail(e *C.char) error {
	if e == nil {
		return errors.New("vodozemac: failed")
	}
	defer C.kyv_string_free(e)
	return errors.New("vodozemac: " + C.GoString(e))
}

func str(p, e *C.char) (string, error) {
	if p == nil {
		return "", fail(e)
	}
	defer C.kyv_string_free(p)
	return C.GoString(p), nil
}

func keyMap(p, e *C.char) (map[string]string, error) {
	s, err := str(p, e)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	return m, json.Unmarshal([]byte(s), &m)
}

// VerifyEd25519 reports whether signature is key's over message (unpadded base64 key and signature).
func VerifyEd25519(key, message, signature string) bool {
	if strings.ContainsRune(message, 0) || strings.ContainsRune(key, 0) || strings.ContainsRune(signature, 0) {
		return false // a C string would end early and verify a prefix
	}
	k, fk := cs(key)
	defer fk()
	m, fm := cs(message)
	defer fm()
	s, fs := cs(signature)
	defer fs()
	return C.kyv_verify_ed25519(k, m, s) == 1
}

func noNUL(ss ...string) error {
	for _, s := range ss {
		if strings.ContainsRune(s, 0) {
			return errors.New("vodozemac: text with a NUL byte")
		}
	}
	return nil
}

// Account is a device's Olm account.
type Account struct{ p *C.kyv_account }

// NewAccount makes a fresh account.
func NewAccount() (*Account, error) {
	p := C.kyv_account_new()
	if p == nil {
		return nil, fail(nil)
	}
	return &Account{p}, nil
}

// UnpickleAccount opens an encrypted pickle.
func UnpickleAccount(pickle string, key []byte) (*Account, error) {
	c, f := cs(pickle)
	defer f()
	var e *C.char
	p := C.kyv_account_unpickle(c, keyPtr(key), &e)
	if p == nil {
		return nil, fail(e)
	}
	return &Account{p}, nil
}

// Close frees the account.
func (a *Account) Close() { C.kyv_account_free(a.p); a.p = nil }

// Pickle encrypts the account under a 32-byte key.
func (a *Account) Pickle(key []byte) (string, error) {
	var e *C.char
	return str(C.kyv_account_pickle(a.p, keyPtr(key), &e), e)
}

// Ed25519 is the device's signing key.
func (a *Account) Ed25519() (string, error) {
	var e *C.char
	return str(C.kyv_account_ed25519(a.p, &e), e)
}

// Curve25519 is the device's identity key.
func (a *Account) Curve25519() (string, error) {
	var e *C.char
	return str(C.kyv_account_curve25519(a.p, &e), e)
}

// Sign signs message with the device's Ed25519 key.
func (a *Account) Sign(message string) (string, error) {
	if err := noNUL(message); err != nil {
		return "", err
	}
	c, f := cs(message)
	defer f()
	var e *C.char
	return str(C.kyv_account_sign(a.p, c, &e), e)
}

// OneTimeKeys are the unpublished one-time keys, by key ID.
func (a *Account) OneTimeKeys() (map[string]string, error) {
	var e *C.char
	return keyMap(C.kyv_account_one_time_keys(a.p, &e), e)
}

// FallbackKey is the unpublished fallback key, by key ID (empty if none).
func (a *Account) FallbackKey() (map[string]string, error) {
	var e *C.char
	return keyMap(C.kyv_account_fallback_key(a.p, &e), e)
}

// MaxOneTimeKeys is how many one-time keys the account can hold.
func (a *Account) MaxOneTimeKeys() int { return int(C.kyv_account_max_one_time_keys(a.p)) }

// GenerateOneTimeKeys adds n one-time keys.
func (a *Account) GenerateOneTimeKeys(n int) error {
	return code(C.kyv_account_generate_one_time_keys(a.p, C.int(n)))
}

// GenerateFallbackKey replaces the fallback key.
func (a *Account) GenerateFallbackKey() error { return code(C.kyv_account_generate_fallback_key(a.p)) }

// MarkPublished marks every key as published.
func (a *Account) MarkPublished() error { return code(C.kyv_account_mark_published(a.p)) }

func code(r C.int) error {
	if r != 0 {
		return fail(nil)
	}
	return nil
}

// Outbound starts a session to a device with one of its one-time keys.
func (a *Account) Outbound(identityKey, oneTimeKey string) (*Session, error) {
	i, fi := cs(identityKey)
	defer fi()
	o, fo := cs(oneTimeKey)
	defer fo()
	var e *C.char
	p := C.kyv_account_outbound(a.p, i, o, &e)
	if p == nil {
		return nil, fail(e)
	}
	return &Session{p}, nil
}

// Inbound starts a session from a pre-key message and returns its plaintext.
func (a *Account) Inbound(identityKey, ciphertext string) (*Session, string, error) {
	i, fi := cs(identityKey)
	defer fi()
	c, fc := cs(ciphertext)
	defer fc()
	var e, pt *C.char
	p := C.kyv_account_inbound(a.p, i, c, &pt, &e)
	if p == nil {
		return nil, "", fail(e)
	}
	text, err := str(pt, nil)
	return &Session{p}, text, err
}

// Session is an Olm session with one device.
type Session struct{ p *C.kyv_session }

// UnpickleSession opens an encrypted pickle.
func UnpickleSession(pickle string, key []byte) (*Session, error) {
	c, f := cs(pickle)
	defer f()
	var e *C.char
	p := C.kyv_session_unpickle(c, keyPtr(key), &e)
	if p == nil {
		return nil, fail(e)
	}
	return &Session{p}, nil
}

// Close frees the session.
func (s *Session) Close() { C.kyv_session_free(s.p); s.p = nil }

// Pickle encrypts the session under a 32-byte key.
func (s *Session) Pickle(key []byte) (string, error) {
	var e *C.char
	return str(C.kyv_session_pickle(s.p, keyPtr(key), &e), e)
}

// ID is the session's ID.
func (s *Session) ID() (string, error) {
	var e *C.char
	return str(C.kyv_session_id(s.p, &e), e)
}

// Encrypt returns the message type (0 pre-key, 1 normal) and the ciphertext.
func (s *Session) Encrypt(plaintext string) (int, string, error) {
	if err := noNUL(plaintext); err != nil {
		return 0, "", err
	}
	c, f := cs(plaintext)
	defer f()
	var e *C.char
	var k C.int
	ct, err := str(C.kyv_session_encrypt(s.p, c, &k, &e), e)
	return int(k), ct, err
}

// Decrypt opens one message and advances the ratchet.
func (s *Session) Decrypt(kind int, ciphertext string) (string, error) {
	c, f := cs(ciphertext)
	defer f()
	var e *C.char
	return str(C.kyv_session_decrypt(s.p, C.int(kind), c, &e), e)
}

// Group is an outbound Megolm session.
type Group struct{ p *C.kyv_group }

// NewGroup makes a fresh outbound session.
func NewGroup() (*Group, error) {
	p := C.kyv_group_new()
	if p == nil {
		return nil, fail(nil)
	}
	return &Group{p}, nil
}

// UnpickleGroup opens an encrypted pickle.
func UnpickleGroup(pickle string, key []byte) (*Group, error) {
	c, f := cs(pickle)
	defer f()
	var e *C.char
	p := C.kyv_group_unpickle(c, keyPtr(key), &e)
	if p == nil {
		return nil, fail(e)
	}
	return &Group{p}, nil
}

// Close frees the session.
func (g *Group) Close() { C.kyv_group_free(g.p); g.p = nil }

// Pickle encrypts the session under a 32-byte key.
func (g *Group) Pickle(key []byte) (string, error) {
	var e *C.char
	return str(C.kyv_group_pickle(g.p, keyPtr(key), &e), e)
}

// ID is the session's ID.
func (g *Group) ID() (string, error) {
	var e *C.char
	return str(C.kyv_group_id(g.p, &e), e)
}

// Key is the session key at the current index, to share with recipients.
func (g *Group) Key() (string, error) {
	var e *C.char
	return str(C.kyv_group_key(g.p, &e), e)
}

// Index is the next message's ratchet index.
func (g *Group) Index() int64 { return int64(C.kyv_group_index(g.p)) }

// Encrypt encrypts one message and advances the ratchet.
func (g *Group) Encrypt(plaintext string) (string, error) {
	if err := noNUL(plaintext); err != nil {
		return "", err
	}
	c, f := cs(plaintext)
	defer f()
	var e *C.char
	return str(C.kyv_group_encrypt(g.p, c, &e), e)
}

// Inbound is an inbound Megolm session.
type Inbound struct{ p *C.kyv_inbound }

func inbound(p *C.kyv_inbound, e *C.char) (*Inbound, error) {
	if p == nil {
		return nil, fail(e)
	}
	return &Inbound{p}, nil
}

// NewInbound opens a shared session key.
func NewInbound(sessionKey string) (*Inbound, error) {
	c, f := cs(sessionKey)
	defer f()
	var e *C.char
	p := C.kyv_inbound_new(c, &e)
	return inbound(p, e)
}

// ImportInbound opens an exported session.
func ImportInbound(exported string) (*Inbound, error) {
	c, f := cs(exported)
	defer f()
	var e *C.char
	p := C.kyv_inbound_import(c, &e)
	return inbound(p, e)
}

// UnpickleInbound opens an encrypted pickle.
func UnpickleInbound(pickle string, key []byte) (*Inbound, error) {
	c, f := cs(pickle)
	defer f()
	var e *C.char
	p := C.kyv_inbound_unpickle(c, keyPtr(key), &e)
	return inbound(p, e)
}

// Close frees the session.
func (g *Inbound) Close() { C.kyv_inbound_free(g.p); g.p = nil }

// Pickle encrypts the session under a 32-byte key.
func (g *Inbound) Pickle(key []byte) (string, error) {
	var e *C.char
	return str(C.kyv_inbound_pickle(g.p, keyPtr(key), &e), e)
}

// ID is the session's ID.
func (g *Inbound) ID() (string, error) {
	var e *C.char
	return str(C.kyv_inbound_id(g.p, &e), e)
}

// Export exports the session at its first known index.
func (g *Inbound) Export() (string, error) {
	var e *C.char
	return str(C.kyv_inbound_export(g.p, &e), e)
}

// FirstIndex is the earliest ratchet index the session opens.
func (g *Inbound) FirstIndex() int64 { return int64(C.kyv_inbound_first_index(g.p)) }

// Decrypt opens one message and returns its ratchet index.
func (g *Inbound) Decrypt(ciphertext string) (string, int64, error) {
	c, f := cs(ciphertext)
	defer f()
	var e *C.char
	var i C.int64_t
	pt, err := str(C.kyv_inbound_decrypt(g.p, c, &i, &e), e)
	return pt, int64(i), err
}
