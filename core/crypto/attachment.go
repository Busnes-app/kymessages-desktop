package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/Busnes-app/kymessages-desktop/core/e2eeid"
)

// Attachment encryption, version 1 ("A256GCM-STREAM"), as KyMessages-Native
// web/src/crypto/attachments.ts writes it: AES-256-GCM over chunks with nonce prefix(7) ‖
// u32be(index) ‖ final and AAD label ‖ 0x00 ‖ kind ‖ u32be(index) ‖ final.
const (
	attachmentAlg   = "A256GCM-STREAM"
	attachmentLabel = "kymessages.attachment.v1\x00file"
	chunkBytes      = 64 << 10
	minChunk        = 4 << 10
	maxChunk        = 4 << 20
	tagBytes        = 16
	// MaxAttachment bounds a file, which is encrypted and decrypted in memory.
	MaxAttachment = 64 << 20
)

// ErrAttachment is any file that does not open as its message describes it.
var ErrAttachment = errors.New("this file is damaged or was changed after it was sent")

// File describes one encrypted file, inside its message.
type File struct {
	AttachmentID   string `json:"attachment_id"`
	V              int    `json:"v"`
	Alg            string `json:"alg"`
	Key            string `json:"key"`
	NoncePrefix    string `json:"nonce_prefix"`
	ChunkSize      int    `json:"chunk_size"`
	SHA256         string `json:"sha256"`
	CiphertextSize int    `json:"ciphertext_size"`
	Size           int    `json:"size"`
	Name           string `json:"name"`
	MimeType       string `json:"mime_type"`
	Width          int    `json:"width,omitempty"`
	Height         int    `json:"height,omitempty"`
}

var (
	mimeRE = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,126}/[a-z0-9][a-z0-9!#$&^_.+-]{0,126}$`)
	idRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

func chunks(size, chunk int) int { return max(1, (size+chunk-1)/chunk) }

func frame(index int, final bool) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(index))
	if final {
		return append(b, 1)
	}
	return append(b, 0)
}

func fileCipher(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// SealFile encrypts a file under a fresh key. The caller uploads the ciphertext and fills in the
// descriptor's AttachmentID.
func SealFile(plain []byte, name, mime string) ([]byte, File, error) {
	if len(plain) > MaxAttachment {
		return nil, File{}, errors.New("this file is too large to send")
	}
	key := make([]byte, 32)
	prefix := make([]byte, 7)
	if _, err := rand.Read(key); err != nil {
		return nil, File{}, err
	}
	if _, err := rand.Read(prefix); err != nil {
		return nil, File{}, err
	}
	out, f, err := sealWith(key, prefix, chunkBytes, plain)
	f.Name, f.MimeType = CleanName(name), cleanMime(mime)
	return out, f, err
}

func sealWith(key, prefix []byte, chunk int, plain []byte) ([]byte, File, error) {
	g, err := fileCipher(key)
	if err != nil {
		return nil, File{}, err
	}
	n := chunks(len(plain), chunk)
	out := make([]byte, 0, len(plain)+n*tagBytes)
	for i := range n {
		f := frame(i, i == n-1)
		part := plain[i*chunk : min((i+1)*chunk, len(plain))]
		out = g.Seal(out, append(prefix[:7:7], f...), part, append([]byte(attachmentLabel), f...))
	}
	sum := sha256.Sum256(out)
	return out, File{
		V: 1, Alg: attachmentAlg, Key: b64(key), NoncePrefix: b64(prefix), ChunkSize: chunk,
		SHA256: hex.EncodeToString(sum[:]), CiphertextSize: len(out), Size: len(plain),
	}, nil
}

// OpenFile checks the whole ciphertext against its digest, then decrypts it.
func OpenFile(ct []byte, f File) ([]byte, error) {
	if !f.valid() || len(ct) != f.CiphertextSize {
		return nil, ErrAttachment
	}
	if sum := sha256.Sum256(ct); hex.EncodeToString(sum[:]) != f.SHA256 {
		return nil, ErrAttachment
	}
	key, _ := e2eeid.DecodeB64(f.Key) // checked by valid
	prefix, _ := e2eeid.DecodeB64(f.NoncePrefix)
	g, err := fileCipher(key)
	if err != nil {
		return nil, err
	}
	n := chunks(f.Size, f.ChunkSize)
	out := make([]byte, 0, f.Size)
	full := f.ChunkSize + tagBytes
	for i := range n {
		fr := frame(i, i == n-1)
		part := ct[i*full : min((i+1)*full, len(ct))]
		if out, err = g.Open(out, append(prefix[:7:7], fr...), part, append([]byte(attachmentLabel), fr...)); err != nil {
			return nil, ErrAttachment
		}
	}
	return out, nil
}

func (f *File) valid() bool {
	key, err1 := e2eeid.DecodeB64(f.Key)
	prefix, err2 := e2eeid.DecodeB64(f.NoncePrefix)
	return f.V == 1 && f.Alg == attachmentAlg && err1 == nil && err2 == nil && len(key) == 32 && len(prefix) == 7 &&
		hex64.MatchString(f.SHA256) && f.ChunkSize >= minChunk && f.ChunkSize <= maxChunk &&
		f.Size >= 0 && f.Size <= MaxAttachment && f.CiphertextSize == f.Size+tagBytes*chunks(f.Size, f.ChunkSize)
}

// ParseFiles reads a message's file list and leaves out any that is not well formed.
func ParseFiles(raw json.RawMessage) []File {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []File
	for _, item := range items {
		var f File
		if json.Unmarshal(item, &f) != nil {
			continue
		}
		f.MimeType = strings.ToLower(f.MimeType)
		if !f.valid() || !idRE.MatchString(f.AttachmentID) || !mimeRE.MatchString(f.MimeType) || len(f.Name) > 4096 ||
			f.Width < 0 || f.Width > 65535 || f.Height < 0 || f.Height > 65535 {
			continue
		}
		f.Name = CleanName(f.Name)
		out = append(out, f)
	}
	return out
}

// CleanName makes a sender's file name safe to show and to save as: no separators, control or
// direction-changing characters, never "." or "..", at most 255 bytes.
func CleanName(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r == '/' || r == '\\' || r == unicode.ReplacementChar || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			r = '_'
		}
		if b.Len()+len(string(r)) > 255 {
			break
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	return name
}

func cleanMime(raw string) string {
	if m := strings.ToLower(trim(raw)); mimeRE.MatchString(m) {
		return m
	}
	return "application/octet-stream"
}
