//go:build kylocaltest

package session

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/api"
)

// sessionServer knows one session, until it is revoked. Everything else on it is out of order.
type sessionServer struct {
	*httptest.Server
	revoked atomic.Bool
	silent  atomic.Bool // takes a sign-out, and drops the connection without an answer
}

func newSessionServer(t *testing.T) *sessionServer {
	s := &sessionServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/logout":
			s.revoked.Store(true)
			if s.silent.Load() {
				panic(http.ErrAbortHandler)
			}
			_, _ = w.Write([]byte(`{"logged_out":true}`))
		case s.revoked.Load():
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"Session revoked","code":"session_revoked"}`))
		default:
			w.WriteHeader(503)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// enter signs alice in, and returns the folder of the account's files.
func (s *sessionServer) enter(u *ui) string {
	u.t.Helper()
	client, err := api.New(s.URL, "")
	if err != nil {
		u.t.Fatal(err)
	}
	if err := u.app.adopt(client, api.SignedIn{Token: "a session token", Account: api.Account{ID: "alice", Username: "alice"}}); err != nil {
		u.t.Fatal(err)
	}
	return u.app.accountDir(s.URL, "alice")
}

// The keyring refused a sign-out, so the messages stay "until you try again". Starting the app is not
// trying again, also when the keyring works by then, and whatever the server made of the sign-out.
func TestARestartKeepsWhatARefusedSignOutLeft(t *testing.T) {
	for name, way := range map[string]struct {
		before func(*sessionServer)
		took   bool // the server took the sign-out
	}{
		"the server answered":        {func(*sessionServer) {}, true},
		"the answer was lost":        {func(s *sessionServer) { s.silent.Store(true) }, true},
		"the server was not reached": {func(s *sessionServer) { s.Close() }, false},
	} {
		for _, then := range []string{"remove", "sign in again"} {
			t.Run(name+", "+then, func(t *testing.T) {
				srv, vault, dir := newSessionServer(t), &brittle{}, t.TempDir()
				u := newUI(t, vault, dir)
				folder := srv.enter(u)
				way.before(srv)
				vault.at = "refused"
				if err := u.try("signOut", nil, nil); err == nil || srv.revoked.Load() != way.took {
					t.Fatalf("signing out said %v, the server took it: %v", err, srv.revoked.Load())
				}
				vault.at = ""
				u.app.Quit()

				u = newUI(t, vault, dir)
				u.call("restore", nil, nil)
				u.wait("the sign-in page", func() bool { return !u.app.State().SignedIn })
				if left, _ := os.ReadDir(folder); len(left) < 2 || u.app.State().Expired == nil || u.saw("ended") {
					t.Fatalf("after a restart: %d files, %+v, %v", len(left), u.app.State(), u.events)
				}

				if then == "sign in again" { // and the next start is an ordinary one
					srv.revoked.Store(false)
					srv.enter(u)
					u.app.Quit()
					u = newUI(t, vault, dir)
					u.call("restore", nil, nil)
					if s := u.app.State(); !s.SignedIn {
						t.Errorf("after signing in again: %+v", s)
					}
				}
				u.call("signOut", nil, nil) // what "Remove" on the sign-in page calls, too
				if _, err := os.Stat(folder); !os.IsNotExist(err) || u.app.State().Expired != nil {
					t.Errorf("the files: %v, %+v", err, u.app.State())
				}
			})
		}
	}
}

// Nobody signed out here: a session that was revoked from another device takes its messages with it.
func TestARevokedSessionIsErased(t *testing.T) {
	for _, restart := range []bool{false, true} {
		srv, vault, dir := newSessionServer(t), &brittle{}, t.TempDir()
		u := newUI(t, vault, dir)
		folder := srv.enter(u)
		if left, _ := os.ReadDir(folder); len(left) == 0 || slices.ContainsFunc(left, func(f os.DirEntry) bool { return f.Name() == "signed-out" }) {
			t.Fatalf("restart %v: the account has the files %v", restart, left)
		}
		if restart {
			u.app.Quit()
			u = newUI(t, vault, dir)
		}
		srv.revoked.Store(true)
		if restart {
			u.call("restore", nil, nil)
		} else {
			_ = u.try("refresh", nil, nil)
		}
		u.wait("the session to end", func() bool { return u.saw("ended") })
		if _, err := os.Stat(folder); !os.IsNotExist(err) || u.app.State().Expired != nil {
			t.Errorf("restart %v: the files: %v, %+v", restart, err, u.app.State())
		}
	}
}
