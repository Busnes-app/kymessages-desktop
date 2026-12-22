package chat_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// sealedDir fails if any file in dir, or its name, holds one of words.
func sealedDir(t *testing.T, dir string, words ...string) {
	t.Helper()
	files, err := filepath.Glob(dir + "/*")
	if err != nil || len(files) < 3 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		ok(t, err)
		for _, w := range words {
			if bytes.Contains(raw, []byte(w)) || bytes.Contains([]byte(f[len(dir):]), []byte(w)) {
				t.Errorf("%s holds %q", f, w)
			}
		}
	}
}
