package store

import (
	"errors"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

func TestSeenAndShownSurvive(t *testing.T) {
	dir := t.TempDir()
	key, _ := NewKey()
	fresh := func() *Crypto { return &Crypto{KV: open(t, dir, key)} }
	c := fresh()
	// A record from before versions.
	if err := c.Append(seenName, []byte("old\x00m0")); err != nil {
		t.Fatal(err)
	}
	one, two := crypto.Version{N: 1, Hash: "aa"}, crypto.Version{N: 2, Hash: "bb"}
	for _, err := range []error{
		c.RecordSeen("s1", "m1", "r\nu\nm1", nil),
		c.RecordSeen("s2", "m1", "r\nu\nm1", &one),
		c.RecordSeen("s3", "m1", "r\nu\nm1", &two),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c.RecordSeen("s4", "m\x001", "", nil) == nil {
		t.Error("took an ID that would split the record")
	}
	for _, c := range []*Crypto{c, fresh()} {
		for slot, want := range map[string]string{"old": "m0", "s1": "m1", "s2": "m1", "s3": "m1", "s4": ""} {
			if got, err := c.SeenOwner(slot); got != want || err != nil {
				t.Errorf("%s: %q, %v", slot, got, err)
			}
		}
		if v, err := c.Shown("r\nu\nm1"); v == nil || *v != two || err != nil {
			t.Errorf("shown %v, %v", v, err)
		}
		if v, err := c.Shown("r\nu\nm2"); v != nil || err != nil {
			t.Errorf("shown %v, %v", v, err)
		}
	}
	if err := c.Append(seenName, []byte("a\x00b\x00c")); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh().SeenOwner("old"); !errors.Is(err, ErrDamaged) {
		t.Errorf("a damaged record: %v", err)
	}
}
