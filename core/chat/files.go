package chat

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

// MaxFiles is how many files one message can hold.
const MaxFiles = 10

// provenance is what an edit says the message it edits holds, as KyMessages-Native
// web/src/crypto/attachments.ts defines it: the sender's ID for the message and its number of
// files, or the plaintext uploads of a message from before encrypted files. An edit never repeats
// a file's key; the files come from the first envelope, which the server keeps and which must
// match. Anything missing or swapped reads as unavailable, never as fewer files.
type provenance struct {
	Kind  string   `json:"kind"` // e5 or legacy
	Ref   string   `json:"ref,omitempty"`
	Files *int     `json:"files,omitempty"`
	Rows  []string `json:"rows,omitempty"`
}

func (p provenance) MarshalJSON() ([]byte, error) {
	if p.Kind == "legacy" { // rows is written even when empty: absent means an older format
		return json.Marshal(map[string]any{"kind": p.Kind, "rows": append([]string{}, p.Rows...)})
	}
	return json.Marshal(map[string]any{"kind": p.Kind, "ref": p.Ref, "files": *p.Files})
}

const (
	filesWaiting    = "Waiting for the key to this message's files."
	filesGone       = "This message's files are not available."
	filesReplaced   = "This message's files were replaced or damaged, so they are not shown."
	filesUnverified = "This message was edited by an older version, so its files cannot be verified."
	filesPlain      = "This message has files from before file encryption. This app does not open them."
	filesUnproven   = "This message's files cannot be verified yet, so they are not shown."
	damagedMessage  = "This message is damaged."
)

var (
	errDamaged = crypto.Refuse(damagedMessage)
	refRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	rowRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// content is what a message holds besides its text.
type content struct {
	files []crypto.File
	note  string      // why files that exist are not shown
	prov  *provenance // nil: this message cannot be edited safely
}

func parseProvenance(raw json.RawMessage) (p provenance, rowsKnown bool, err error) {
	var all map[string]json.RawMessage // by exact name: encoding/json alone would take "Kind" too
	if json.Unmarshal(raw, &all) != nil {
		return p, false, errDamaged
	}
	get := func(name string, to any) bool {
		v, ok := all[name]
		return ok && string(v) != "null" && json.Unmarshal(v, to) == nil
	}
	if !get("kind", &p.Kind) {
		return p, false, errDamaged
	}
	switch p.Kind {
	case "legacy":
		if _, ok := all["rows"]; !ok {
			return p, false, nil
		}
		if !get("rows", &p.Rows) || len(p.Rows) > MaxFiles {
			return p, false, errDamaged
		}
		seen := map[string]bool{}
		for _, r := range p.Rows {
			if !rowRE.MatchString(r) || seen[r] {
				return p, false, errDamaged
			}
			seen[r] = true
		}
		return p, true, nil
	case "e5":
		var n float64
		if !get("ref", &p.Ref) || !refRE.MatchString(p.Ref) || !get("files", &n) || n < 0 || n > MaxFiles || n != math.Trunc(n) {
			return p, false, errDamaged
		}
		files := int(n)
		p.Files = &files
		return p, true, nil
	}
	return p, false, errDamaged
}

// errUnproven refuses an original no more proven than the server's word under an edit that is.
var errUnproven = crypto.Refuse(filesUnproven)

// needsOriginal says whether an edit's files must be read from the envelope the server kept, and
// what that envelope has to be. A proven edit takes files only from a proven original.
func needsOriginal(got crypto.Opened) (accept func(crypto.Opened) error, needed bool) {
	in := got.Inner
	if in.Type != "edit" || len(in.Original) == 0 {
		return nil, false
	}
	p, _, err := parseProvenance(in.Original)
	if err != nil || p.Kind != "e5" || *p.Files == 0 {
		return nil, false
	}
	return func(first crypto.Opened) error {
		if got.Proven() && !first.Proven() {
			return errUnproven
		}
		var files []json.RawMessage
		if first.Type == "edit" || first.Ref != p.Ref || json.Unmarshal(first.Files, &files) != nil || len(files) != *p.Files {
			return crypto.Refuse(filesReplaced)
		}
		return nil
	}, true
}

// openFiles reads a descriptor list. Every entry must be valid and name its own upload.
func openFiles(raw json.RawMessage, attached []struct{ ID string }) (content, error) {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil || len(list) > MaxFiles {
		return content{}, errDamaged
	}
	files := crypto.ParseFiles(raw)
	ids := map[string]bool{}
	for _, f := range files {
		ids[f.AttachmentID] = true
	}
	if len(files) != len(list) || len(ids) != len(files) {
		return content{}, errDamaged
	}
	c := content{files: files}
	for _, f := range files {
		if !slices.ContainsFunc(attached, func(a struct{ ID string }) bool { return a.ID == f.AttachmentID }) {
			c.note = filesGone
		}
	}
	if c.note != "" {
		c.files = nil
	}
	return c, nil
}

// readFiles works out a message's files. original is the opened first envelope of an edited
// message (nil with originalErr when it could not be opened).
func readFiles(in crypto.Inner, w api.Message, original *crypto.Inner, originalErr error) (content, error) {
	rows := func() (ids []string) {
		for _, a := range w.Attachments {
			ids = append(ids, a.ID)
		}
		return ids
	}
	if in.Type != "edit" {
		if len(in.Files) == 0 || string(in.Files) == "null" { // from before encrypted files
			c := content{}
			if len(w.Attachments) > 0 {
				c.note = filesPlain
			}
			if in.Type == "reply" && len(w.Attachments) > 0 || len(w.Attachments) > MaxFiles {
				return c, nil
			}
			c.prov = &provenance{Kind: "legacy"}
			if in.Type == "attachment" {
				c.prov.Rows = rows()
			}
			return c, nil
		}
		if !refRE.MatchString(in.Ref) {
			return content{}, errDamaged
		}
		var list []json.RawMessage
		_ = json.Unmarshal(in.Files, &list)
		n := len(list)
		c, err := openFiles(in.Files, w.Attachments)
		c.prov = &provenance{Kind: "e5", Ref: in.Ref, Files: &n}
		return c, err
	}
	if len(in.Original) == 0 {
		if len(w.Attachments) > 0 {
			return content{note: filesUnverified}, nil
		}
		return content{}, nil
	}
	p, known, err := parseProvenance(in.Original)
	if err != nil {
		return content{}, err
	}
	if p.Kind == "legacy" {
		switch {
		case !known && len(w.Attachments) > 0:
			return content{note: filesUnverified}, nil
		case !known:
			return content{}, nil
		case len(p.Rows) > 0:
			return content{note: filesPlain, prov: &p}, nil
		}
		return content{prov: &p}, nil
	}
	c := content{prov: &p}
	if *p.Files == 0 {
		return c, nil
	}
	if original == nil {
		var waiting *crypto.WaitingError
		var refused *crypto.MessageError
		switch {
		case errors.As(originalErr, &waiting):
			c.note = filesWaiting
		case errors.As(originalErr, &refused):
			c.note = refused.Error()
		default:
			c.note = filesGone
		}
		return c, nil
	}
	got, err := openFiles(original.Files, w.Attachments)
	if err != nil {
		got.note = filesReplaced
	}
	c.files, c.note = got.files, got.note
	return c, nil
}
