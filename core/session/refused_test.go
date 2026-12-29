//go:build kylocaltest

package session

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/api"
)

// The server took a sign-out, but the keyring refused, so the messages stay "until you try again".
// Starting the app is not trying again, also when the keyring works by then.
func TestARestartKeepsWhatARefusedSignOutLeft(t *testing.T) {
	var out atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/logout":
			out.Store(true)
			_, _ = w.Write([]byte(`{"logged_out":true}`))
		case out.Load():
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"Session revoked","code":"session_revoked"}`))
		default:
			w.WriteHeader(503)
		}
	}))
	t.Cleanup(srv.Close)
	vault, dir := &brittle{}, t.TempDir()
	u := newUI(t, vault, dir)
	client, err := api.New(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	enter := func() {
		t.Helper()
		if err := u.app.adopt(client, api.SignedIn{Token: "a session token", Account: api.Account{ID: "alice", Username: "alice"}}); err != nil {
			t.Fatal(err)
		}
	}
	enter()
	vault.at = "refused"
	if err := u.try("signOut", nil, nil); err == nil || !out.Load() {
		t.Fatal("the keyring did not refuse, or the server was not told")
	}
	vault.at = ""
	u.app.Quit()

	u = newUI(t, vault, dir)
	u.call("restore", nil, nil)
	u.wait("the sign-in page", func() bool { return !u.app.State().SignedIn })
	folder := u.app.accountDir(srv.URL, "alice")
	if left, _ := os.ReadDir(folder); len(left) == 0 || u.app.State().Expired == nil || u.saw("ended") {
		t.Fatalf("after a restart: %d files, %+v, %v", len(left), u.app.State(), u.events)
	}

	out.Store(false)
	enter() // the same person signs in again, and the next start is an ordinary one
	u.app.Quit()
	u = newUI(t, vault, dir)
	u.call("restore", nil, nil)
	if s := u.app.State(); !s.SignedIn {
		t.Errorf("after signing in again: %+v", s)
	}
	u.call("signOut", nil, nil)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("signing out left the files: %v", err)
	}
}
