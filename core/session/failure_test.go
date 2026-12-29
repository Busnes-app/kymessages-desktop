package session

import (
	"fmt"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

func TestFailuresTellTheUIWhatToDo(t *testing.T) {
	now := Describe(fmt.Errorf("x: %w", &chat.ChangedError{Now: "new text", Known: true, Edited: 7}))
	if now.Code != "changed" || now.Now == nil || *now.Now != "new text" || now.Edited != 7 {
		t.Errorf("%+v", now)
	}
	if f := Describe(&chat.ChangedError{Edited: 7}); f.Code != "changed" || f.Now != nil {
		t.Errorf("%+v", f)
	}
	srv := memserver.NewChat(api.User{ID: "alice", Username: "alice"}, api.User{ID: "bob", Username: "bob", DisplayName: "Bob B"})
	c, err := crypto.Open("alice", memserver.NewKeys().As("alice"), &crypto.MemoryStore{})
	if err != nil {
		t.Fatal(err)
	}
	e, err := chat.Open(srv.As("alice"), c, store.NewMemory(), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncUsers(); err != nil {
		t.Fatal(err)
	}
	l := &account{chat: e}
	f := Describe(l.named(&crypto.NoReaderError{Reason: crypto.ReaderChanged, Users: []string{"bob"}}))
	if f.Code != "nobody" || f.Message != "Nobody else could read this: first accept the changed identity of Bob B." {
		t.Errorf("%+v", f)
	}
	if err := l.named(nil); err != nil {
		t.Error(err)
	}
}
