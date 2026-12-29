package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

func TestKeyRefusals(t *testing.T) {
	_, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/keys/master" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"changed"}`))
			return
		}
		http.NotFound(w, r)
	})
	if _, err := (Keys{c}).Master(); !errors.Is(err, crypto.ErrConflict) {
		t.Errorf("409: %v", err)
	}
	if _, err := (Keys{c}).UploadKeys(crypto.Upload{}); !errors.Is(err, crypto.ErrUnknownDevice) {
		t.Errorf("404: %v", err)
	}
	if err := (Keys{c}).DeleteDevice("gone"); err != nil {
		t.Errorf("a device that is gone already: %v", err)
	}
}
