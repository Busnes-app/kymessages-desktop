package crypto

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
)

// maxCount is the greatest whole number every client reads exactly (2^53 - 1).
const maxCount = 1<<53 - 1

// Version is one version of a message (spec §4, "Versions of an edited message"): the number its
// edit carries and the SHA-256 of its ciphertext. The original is the zero Version, and so is an
// edit from before versions.
type Version struct {
	N    int64  `json:"n"`
	Hash string `json:"h"`
}

// ErrLastVersion refuses an edit past the greatest number.
var ErrLastVersion = errors.New("This message cannot be edited any more.") //nolint:staticcheck // shown to the user

// ErrOlder reports a version older than one already shown.
var ErrOlder = &MessageError{"This is an older version of this message."}

// MayShow reports whether v may be shown as a message whose newest shown version is kept.
func MayShow(kept *Version, v Version) bool {
	return kept == nil || v.N > kept.N || (v.N == kept.N && v.Hash >= kept.Hash)
}

// keptAfter is what to keep of a message once v has been looked at.
func keptAfter(kept *Version, v Version, proven bool) *Version {
	if v.N > 0 && proven && MayShow(kept, v) {
		return &v
	}
	return kept
}

// nextVersion is the number of an edit made from version from.
func nextVersion(kept *Version, from int64) (int64, error) {
	if kept != nil {
		from = max(from, kept.N)
	}
	if from >= maxCount {
		return 0, ErrLastVersion
	}
	return from + 1, nil
}

// Replaces reports whether the opened copy next takes the place of the copy held on screen: a
// proven one stays before an unproven one, else the newer version does.
func Replaces(held Version, heldProven bool, next Version, nextProven bool) bool {
	if heldProven != nextProven {
		return nextProven
	}
	return MayShow(&held, next)
}

func versionOf(n int64, ciphertext string) (Version, error) {
	if n == 0 {
		return Version{}, nil
	}
	raw, err := e2eeid.DecodeB64(ciphertext)
	if err != nil {
		return Version{}, err
	}
	h := sha256.Sum256(raw)
	return Version{n, hex.EncodeToString(h[:])}, nil
}

func messageKey(room, sender, id string) string { return room + "\n" + sender + "\n" + id }

// parseInner reads a message's content by the exact names of its fields, as every other client
// does; encoding/json alone would also take "Revision" for revision.
func parseInner(text string) (Inner, bool) {
	var in Inner
	var all, named map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &all) != nil || all == nil {
		return in, false
	}
	named = map[string]json.RawMessage{}
	for _, k := range []string{"room_id", "type", "body", "reply_to_id", "message_id", "ref", "files", "original"} {
		if v, ok := all[k]; ok {
			named[k] = v
		}
	}
	raw, err := json.Marshal(named)
	if err != nil || json.Unmarshal(raw, &in) != nil {
		return in, false
	}
	if v, ok := all["revision"]; ok {
		if in.Revision, ok = parseRevision(v); !ok || in.Type != "edit" {
			return in, false
		}
	}
	return in, true
}

func parseRevision(raw json.RawMessage) (int64, bool) {
	var n *float64
	if json.Unmarshal(bytes.TrimSpace(raw), &n) != nil || n == nil ||
		*n < 1 || *n > maxCount || *n != math.Trunc(*n) {
		return 0, false
	}
	return int64(*n), true
}
