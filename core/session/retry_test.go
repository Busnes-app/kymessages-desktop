package session

import (
	"sync"
	"testing"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// flaky loses the network once, on the named call.
type flaky struct {
	chat.Server
	mu   sync.Mutex
	next string
}

func (f *flaky) lose(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next != call {
		return nil
	}
	f.next = ""
	return &api.NetworkError{}
}

func (f *flaky) set(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = call
}

func (f *flaky) lost() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.next == ""
}

func (f *flaky) Bootstrap() (api.Bootstrap, error) {
	if err := f.lose("Bootstrap"); err != nil {
		return api.Bootstrap{}, err
	}
	return f.Server.Bootstrap()
}

func (f *flaky) Messages(room string, before, after int64, limit int) ([]api.Message, bool, error) {
	if err := f.lose("Messages"); err != nil {
		return nil, false, err
	}
	return f.Server.Messages(room, before, after, limit)
}

func (f *flaky) States(ids []string) ([]api.MessageState, error) {
	if err := f.lose("States"); err != nil {
		return nil, err
	}
	return f.Server.States(ids)
}

func (f *flaky) Message(room, id string) (api.Message, error) {
	if err := f.lose("Message"); err != nil {
		return api.Message{}, err
	}
	return f.Server.Message(room, id)
}

// An edit, a deletion and a reaction in a room that is not open arrive although the network failed
// for a moment while they were fetched, and with no new event or poll to ask again.
func TestWorkSurvivesALostRequest(t *testing.T) {
	old := retryFirst
	retryFirst = 10 * time.Millisecond
	t.Cleanup(func() { retryFirst = old })
	for _, call := range []string{"Bootstrap", "Messages", "States", "Message"} {
		t.Run(call, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			srv := memserver.NewChat(api.User{ID: "alice", Username: "alice"}, api.User{ID: "bob", Username: "bob"})
			keys := memserver.NewKeys()
			engine := func(user string) *crypto.Engine {
				c, err := crypto.Open(user, keys.As(user), &crypto.MemoryStore{})
				check(err)
				check(c.PublishKeys())
				_, err = c.Setup(false)
				check(err)
				return c
			}
			mine, theirs := engine("alice"), engine("bob")
			bob, err := chat.Open(srv.As("bob"), theirs, store.NewMemory(), func(string) {})
			check(err)
			// Two rooms, so that one failing is not the only one waiting.
			var ids []string
			var sent []chat.Message
			for _, name := range []string{"one", "two"} {
				r, err := bob.CreateChannel(name, "", false, []string{"alice"})
				check(err)
				ids = append(ids, r.ID)
				for _, text := range []string{"to edit", "to delete", "to like"} {
					m, err := bob.Send(r.ID, text, "", nil)
					check(err)
					sent = append(sent, m)
				}
			}
			u := newUI(t, &MemoryVault{}, t.TempDir())
			f := &flaky{Server: srv.As("alice")}
			l := &account{demo: true, memory: true, kv: store.NewMemory(), crypto: mine, saved: saved{Account: api.Account{ID: "alice"}}}
			check(u.app.run(l, f))
			page := func(room string) []chat.Message {
				p, err := l.chat.Page(room)
				check(err)
				return p.Messages
			}
			u.wait("the first sync", func() bool { return len(page(ids[0])) == 3 && len(page(ids[1])) == 3 })

			for i, room := range ids {
				_, err := bob.Edit(room, sent[3*i].ID, "edited", 0)
				check(err)
				check(bob.Delete(room, sent[3*i+1].ID))
				check(bob.React(room, sent[3*i+2].ID, "👍", true))
			}
			f.set(call)
			l.add(func(w *work) { w.rooms, w.room[ids[0]], w.room[ids[1]] = true, true, true })
			u.wait("the changes", func() bool {
				for _, room := range ids {
					p := page(room)
					if p[0].Body != "edited" || p[1].State != chat.Deleted || len(p[2].Reactions) != 1 {
						return false
					}
				}
				return f.lost()
			})
		})
	}
}
