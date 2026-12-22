package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestDirectoryIsBounded(t *testing.T) {
	_, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", 3<<20) + `{"users":[]}`))
	})
	if _, err := (Chat{c}).Users(); err == nil {
		t.Error("read an endless answer")
	}
}
