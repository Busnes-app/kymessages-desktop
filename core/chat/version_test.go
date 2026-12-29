package chat

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

type copyOf struct {
	Revision int64
	Hash     string
	Proven   bool
}

func (c copyOf) message() Message {
	return Message{ID: "m1", SenderID: "bob", State: Read, Vouched: c.Proven, Version: crypto.Version{N: c.Revision, Hash: c.Hash}}
}

// Package crypto runs the rest of the file; the opens are in edits_test.go.
func TestEditVersionVectors(t *testing.T) {
	raw, err := os.ReadFile("../crypto/testdata/edit_versions.json")
	if err != nil {
		t.Fatal(err)
	}
	type pair struct {
		Name           string
		Held, Incoming copyOf
		Stays          string
	}
	var all struct {
		Originals []struct {
			Original json.RawMessage
			Valid    bool
		}
		List, Late []pair
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Originals) < 27 || len(all.List) < 9 || len(all.Late) < 3 {
		t.Fatalf("only %d originals, %d and %d pairs", len(all.Originals), len(all.List), len(all.Late))
	}
	for _, o := range all.Originals {
		if _, _, err := parseProvenance(o.Original); (err == nil) != o.Valid {
			t.Errorf("%s: %v, want valid %v", o.Original, err, o.Valid)
		}
	}
	for _, p := range append(all.List, all.Late...) {
		if got := wins(p.Held.message(), p.Incoming.message()); got != (p.Stays == "incoming") {
			t.Errorf("%s: replaced %v, want %s to stay", p.Name, got, p.Stays)
		}
	}
}

func TestProvenanceGoesByExactNames(t *testing.T) {
	for _, raw := range []string{`{"Kind":"legacy"}`, `{"kind":"e5","Ref":"ref-m1-000001","files":0}`, `{"kind":null}`, `{"kind":"e5","ref":"ref-m1-000001","files":null}`} {
		if _, _, err := parseProvenance(json.RawMessage(raw)); err == nil {
			t.Errorf("took %s", raw)
		}
	}
	if _, known, err := parseProvenance(json.RawMessage(`{"kind":"legacy","Rows":["a"]}`)); err != nil || known {
		t.Errorf("rows known %v, %v", known, err)
	}
}
