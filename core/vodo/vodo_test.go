package vodo

import (
	"bytes"
	"testing"
)

func TestOlmAndMegolmRoundTripThroughPickles(t *testing.T) {
	key := bytes.Repeat([]byte{7}, KeyBytes)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	alice, err := NewAccount()
	must(err)
	defer alice.Close()
	bob, err := NewAccount()
	must(err)
	must(bob.GenerateOneTimeKeys(1))
	otks, err := bob.OneTimeKeys()
	must(err)
	var otk string
	for _, k := range otks {
		otk = k
	}
	ac, _ := alice.Curve25519()
	bc, _ := bob.Curve25519()
	be, _ := bob.Ed25519()
	sig, err := bob.Sign("hello")
	must(err)
	if !VerifyEd25519(be, "hello", sig) || VerifyEd25519(be, "hello!", sig) || VerifyEd25519(be, "hello\x00x", sig) {
		t.Fatal("signature check is wrong")
	}
	pickle, err := bob.Pickle(key)
	must(err)
	bob.Close()
	if _, err := bob.Sign("x"); err == nil {
		t.Fatal("a closed account signed")
	}
	if _, err := UnpickleAccount(pickle, bytes.Repeat([]byte{8}, KeyBytes)); err == nil {
		t.Fatal("the wrong pickle key opened the account")
	}
	if _, err := UnpickleAccount(pickle, key[:31]); err == nil {
		t.Fatal("a short pickle key was taken")
	}
	bob, err = UnpickleAccount(pickle, key)
	must(err)
	defer bob.Close()

	out, err := alice.Outbound(bc, otk)
	must(err)
	defer out.Close()
	kind, ct, err := out.Encrypt("héllo")
	must(err)
	in, pt, err := bob.Inbound(ac, ct)
	must(err)
	defer in.Close()
	if kind != 0 || pt != "héllo" {
		t.Fatalf("got kind %d, %q", kind, pt)
	}

	g, err := NewGroup()
	must(err)
	defer g.Close()
	sk, _ := g.Key()
	ig, err := NewInbound(sk)
	must(err)
	defer ig.Close()
	c0, _ := g.Encrypt("zero")
	c1, _ := g.Encrypt("one")
	if p, i, err := ig.Decrypt(c1); err != nil || p != "one" || i != 1 {
		t.Fatal(p, i, err)
	}
	if p, i, err := ig.Decrypt(c0); err != nil || p != "zero" || i != 0 {
		t.Fatal(p, i, err)
	}
	ex, _ := ig.Export()
	im, err := ImportInbound(ex)
	must(err)
	defer im.Close()
	a, _ := im.ID()
	b, _ := g.ID()
	if a != b || im.FirstIndex() != 0 || g.Index() != 2 {
		t.Fatal("the export differs from its session")
	}
}
