package crypto

import (
	"encoding/json"
	"os"
	"testing"
)

// heldVersion is a version as testdata/edit_versions.json writes it.
type heldVersion struct {
	Revision int64  `json:"revision"`
	Hash     string `json:"hash"`
	Proven   bool   `json:"proven"`
}

func (h *heldVersion) version() *Version {
	if h == nil {
		return nil
	}
	return &Version{h.Revision, h.Hash}
}

func same(a, b *Version) bool { return a == b || (a != nil && b != nil && *a == *b) }

// The vectors every client runs (KyMessages-Native agent-skill/tests/edit_versions.json). Package
// chat runs its originals, opens, list and late.
func TestEditVersionVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/edit_versions.json")
	if err != nil {
		t.Fatal(err)
	}
	var all struct {
		Hashes    []struct{ Ciphertext, SHA256 string }
		Revisions []struct {
			JSON  string
			Valid bool
		}
		Next []struct {
			Kept  *int64
			Shown int64
			Next  *int64
		}
		Sequences []struct {
			Name  string
			Steps []struct {
				heldVersion
				Complete *bool
				Shown    bool
				Kept     *heldVersion
			}
		}
		Index []struct {
			Name       string
			Held, Kept *heldVersion
			Shown      bool
		}
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Hashes) == 0 || len(all.Revisions) == 0 || len(all.Next) == 0 || len(all.Sequences) == 0 || len(all.Index) == 0 {
		t.Fatal("a part of the vectors is missing")
	}
	for _, h := range all.Hashes {
		if v, err := versionOf(1, h.Ciphertext); err != nil || v.Hash != h.SHA256 {
			t.Errorf("hash of %s: %s, %v", h.Ciphertext, v.Hash, err)
		}
	}
	for _, r := range all.Revisions {
		text := `{"room_id":"r","type":"edit","message_id":"m","body":"b","revision":` + r.JSON + `}`
		if _, valid := parseInner(text); valid != r.Valid {
			t.Errorf("revision %s: valid %v", r.JSON, valid)
		}
	}
	for i, n := range all.Next {
		var kept *Version
		if n.Kept != nil {
			kept = &Version{N: *n.Kept}
		}
		got, err := nextVersion(kept, n.Shown)
		if (err != nil) != (n.Next == nil) || (err == nil && got != *n.Next) {
			t.Errorf("next %d: %d, %v", i, got, err)
		}
	}
	for _, s := range all.Sequences {
		var kept *Version
		for i, step := range s.Steps {
			v := *step.version()
			if v.N == 0 {
				v.Hash = ""
			}
			shown := MayShow(kept, v) && (step.Complete == nil || *step.Complete)
			if shown {
				kept = keptAfter(kept, v, step.Proven)
			}
			if shown != step.Shown || !same(kept, step.Kept.version()) {
				t.Errorf("%s, step %d: shown %v, kept %v", s.Name, i, shown, kept)
			}
		}
	}
	for _, x := range all.Index {
		var held Version
		if x.Held != nil {
			held = *x.Held.version()
		}
		if got := MayShow(x.Kept.version(), held); got != x.Shown {
			t.Errorf("index, %s: %v", x.Name, got)
		}
	}
}

func TestContentIsReadByExactNames(t *testing.T) {
	in, ok := parseInner(`{"room_id":"r","type":"text","body":"b","Body":"other","Revision":4,"REF":"x"}`)
	if !ok || *in.Body != "b" || in.Revision != 0 || in.Ref != "" {
		t.Errorf("read %+v, %v", in, ok)
	}
	for _, bad := range []string{`null`, `[]`, `"text"`, `{"type":"text","body":"b","revision":1}`} {
		if _, ok := parseInner(bad); ok {
			t.Errorf("took %s", bad)
		}
	}
}
