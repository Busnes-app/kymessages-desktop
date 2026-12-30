package crypto

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// The pinned v1 vectors of KyMessages-Native web/src/crypto/attachments.test.ts.
func TestAttachmentVectors(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	prefix := []byte{0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6}
	for name, c := range map[string]struct {
		plain, tail, sha string
		size             int
	}{
		"one chunk":  {"kymessages E5\n", "1c18247bcb7581a76616f86afa84b6456f84e4858733d855d93953ef10cf", "", 30},
		"empty":      {"", "fe8f4d8f2a70be445ccf44c61529c1a7", "", 16},
		"two chunks": {strings.Repeat("a", 4097), "88e30951e758972e0158b775caafcf1920", "222d3b03c6732738bb7e1389041ff20fa82dbb3e3fa702c9d5cf801c0b6ead52", 4129},
	} {
		ct, f, err := sealWith(key, prefix, 4096, []byte(c.plain))
		if err != nil || len(ct) != c.size || !strings.HasSuffix(hex.EncodeToString(ct), c.tail) || (c.sha != "" && f.SHA256 != c.sha) {
			t.Errorf("%s: %v, %d bytes, sha %s", name, err, len(ct), f.SHA256)
		}
		if got, err := OpenFile(ct, f); err != nil || string(got) != c.plain {
			t.Errorf("%s does not open: %v", name, err)
		}
	}
}

func TestAttachmentRefusesChanges(t *testing.T) {
	plain := bytes.Repeat([]byte("x"), 2*chunkBytes+5)
	ct, f, err := SealFile(plain, "../a\u202eb.png", "Image/PNG")
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != ".._a_b.png" || f.MimeType != "image/png" {
		t.Errorf("name %q, type %q", f.Name, f.MimeType)
	}
	rehash := func(b []byte, size int) File {
		_, g, _ := sealWith(make([]byte, 32), make([]byte, 7), chunkBytes, make([]byte, size))
		g.Key, g.NoncePrefix, g.AttachmentID = f.Key, f.NoncePrefix, "x"
		return g
	}
	flipped := bytes.Clone(ct)
	flipped[0] ^= 1
	if _, err := OpenFile(flipped, f); err == nil {
		t.Error("a flipped bit opened")
	}
	// Truncated at a chunk boundary, with a descriptor to match but for the digest and tags.
	cut := ct[:2*(chunkBytes+tagBytes)]
	if _, err := OpenFile(cut, rehash(cut, 2*chunkBytes)); err == nil {
		t.Error("a truncated file opened")
	}
	f.AttachmentID = "att_1"
	good, _ := json.Marshal(f)
	bad := strings.Replace(string(good), `"chunk_size":65536`, `"chunk_size":1`, 1)
	if got := ParseFiles(json.RawMessage("[" + string(good) + "," + bad + ",7]")); len(got) != 1 || got[0] != f {
		t.Errorf("parsed %+v", got)
	}
	for in, want := range map[string]string{"..": "file", " ": "file", "a/b\\c": "a_b_c", "ok.txt": "ok.txt"} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q", in, got)
		}
	}
}
