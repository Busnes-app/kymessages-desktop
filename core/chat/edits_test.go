package chat_test

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// one is a server that shows a single message, whatever it is asked for.
type one struct {
	chat.Server
	m api.Message
}

func (o one) Messages(string, int64, int64, int) ([]api.Message, bool, error) {
	return []api.Message{o.m}, false, nil
}

// The opens of the vectors every client runs. Each step looks at one message with an empty cache.
func TestEditVersionOpens(t *testing.T) {
	raw, err := os.ReadFile("../crypto/testdata/edit_versions.json")
	ok(t, err)
	var all struct {
		Opens []struct {
			Name      string
			Envelopes map[string]struct {
				Type, Message, Ref string
				Revision           int64
				Files              *int
				Original           json.RawMessage
			}
			Steps []struct {
				Message, Envelope string
				First             *string
				Result, Files     string
			}
		}
	}
	ok(t, json.Unmarshal(raw, &all))
	if len(all.Opens) < 2 {
		t.Fatalf("only %d opens", len(all.Opens))
	}
	for _, c := range all.Opens {
		t.Run(c.Name, func(t *testing.T) {
			w := newWorld(t)
			engine := func(user string) *crypto.Engine {
				e, err := crypto.Open(user, w.keys.As(user), &crypto.MemoryStore{})
				ok(t, err)
				ok(t, e.PublishKeys())
				_, err = e.Setup(false)
				ok(t, err)
				return e
			}
			alice, bob := engine("alice"), engine("bob")
			sealed := map[string]string{}
			var attached []struct{ ID string }
			for name, env := range c.Envelopes {
				text := name
				in := crypto.Inner{Type: env.Type, Body: &text, MessageID: env.Message, Ref: env.Ref, Original: env.Original}
				if env.Revision > 0 {
					in.Revision = env.Revision - 1
				}
				if env.Files != nil {
					files := []crypto.File{}
					for range *env.Files {
						_, f, err := crypto.SealFile([]byte("x"), "a.txt", "text/plain")
						ok(t, err)
						f.AttachmentID = "att_" + env.Ref
						files, attached = append(files, f), append(attached, struct{ ID string }{f.AttachmentID})
					}
					in.Files, err = json.Marshal(files)
					ok(t, err)
				}
				sealed[name], err = alice.Encrypt("r1", []string{"alice", "bob"}, in)
				ok(t, err)
			}
			for i, s := range c.Steps {
				m := api.Message{ID: s.Message, RoomID: "r1", Seq: 1, SenderID: "alice", Encoding: "e2ee_room_v1",
					Body: sealed[s.Envelope], Attachments: attached, EditedAt: c.Envelopes[s.Envelope].Revision}
				if s.First != nil {
					m.OriginalBody = sealed[*s.First]
				}
				e, err := chat.Open(one{w.chat.As("bob"), m}, bob, store.NewMemory(), func(string) {})
				ok(t, err)
				ok(t, e.Sync("r1"))
				got := *e.Last("r1")
				result := "replay"
				switch {
				case got.State == chat.Read:
					result = "shown"
				case got.Older && got.Reason == crypto.ErrOlder.Error():
					result = "older"
				case got.Reason != "This message is a replay of another message.":
					result = got.Reason
				}
				if result != s.Result || (result == "shown" && got.Body != s.Envelope) {
					t.Errorf("step %d: %s %q, want %s", i+1, result, got.Body, s.Result)
				}
				if s.Files != "" && (s.Files == "available") != (len(got.Files) == 1 && got.FilesNote == "") {
					t.Errorf("step %d: files %v %q, want %s", i+1, len(got.Files), got.FilesNote, s.Files)
				}
			}
		})
	}
}

func TestAnOlderVersionDoesNotReplaceANewerOne(t *testing.T) {
	w := newWorld(t)
	kv := store.NewMemory()
	alice, bob := w.open("alice", store.NewMemory()), w.open("bob", kv)
	r, err := alice.OpenDM("bob")
	ok(t, err)
	ok(t, bob.SyncRooms())
	room := r.ID
	m := send(t, alice, room, "first")
	wire := func() (out *api.Message) {
		w.chat.Lock(func() { out = w.chat.Rooms[room].Messages[0] })
		return out
	}
	first := wire().Body
	ok(t, bob.Sync(room))
	before, err := kv.Get("room:" + room)
	ok(t, err)
	before = slices.Clone(before)
	m, err = alice.Edit(room, m.ID, "second", 0)
	ok(t, err)
	if m.Version.N != 1 || m.Version.Hash == "" {
		t.Errorf("version %+v", m.Version)
	}
	ok(t, bob.Sync(room))
	expect(t, bob, room, "second")

	put := func(body string, edited int64) {
		w.chat.Lock(func() {
			now := w.chat.Rooms[room].Messages[0]
			now.Body, now.EditedAt = body, edited
		})
	}
	second := wire().Body
	for _, edited := range []int64{m.Edited + 1, 0} {
		put(first, edited)
		for range 2 {
			ok(t, bob.Sync(room))
		}
		expect(t, bob, room, "second")
	}

	// A cache behind the record shows no older text, and reads the message again.
	c, err := crypto.Open("bob", w.keys.As("bob"), &store.Crypto{KV: kv})
	ok(t, err)
	ok(t, kv.Put("room:"+room, before))
	again, err := chat.Open(w.chat.As("bob"), c, kv, func(string) {})
	ok(t, err)
	expect(t, again, room, "<failed>")
	if last := again.Last(room); last.Body != "" || !last.Older {
		t.Errorf("the last message is %+v", last)
	}
	if hits, err := again.Search("first", 9); err != nil || len(hits) != 0 {
		t.Errorf("found %d, %v", len(hits), err)
	}
	put(second, m.Edited)
	ok(t, again.Sync(room))
	expect(t, again, room, "second")

	// Another sender for the same message is ignored.
	w.chat.Lock(func() { w.chat.Rooms[room].Messages[0].SenderID = "carol" })
	put(second, m.Edited+5)
	ok(t, again.Sync(room))
	if last := again.Last(room); last.Body != "second" || last.SenderID != "alice" {
		t.Errorf("the message became %+v", last)
	}
}

// lossy loses the answer to an edit that the server took.
type lossy struct{ chat.Server }

func (l lossy) Edit(room, id, ciphertext string, expected int64) (api.Message, error) {
	if _, err := l.Server.Edit(room, id, ciphertext, expected); err != nil {
		return api.Message{}, err
	}
	return api.Message{}, &api.Error{Status: 409}
}

func TestAnEditNamesTheVersionItWasMadeFrom(t *testing.T) {
	w := newWorld(t)
	c, err := crypto.Open("alice", w.keys.As("alice"), &crypto.MemoryStore{})
	ok(t, err)
	ok(t, c.PublishKeys())
	_, err = c.Setup(false)
	ok(t, err)
	device := func(wrap func(chat.Server) chat.Server) *chat.Engine {
		e, err := chat.Open(wrap(w.chat.As("alice")), c, store.NewMemory(), func(string) {})
		ok(t, err)
		ok(t, e.SyncRooms())
		return e
	}
	plain := func(s chat.Server) chat.Server { return s }
	one := device(plain)
	w.open("bob", store.NewMemory())
	r, err := one.OpenDM("bob")
	ok(t, err)
	two := device(plain)
	m := send(t, one, r.ID, "start")
	ok(t, two.Sync(r.ID))
	first, err := two.Edit(r.ID, m.ID, "from two", 0)
	ok(t, err)

	var changed *chat.ChangedError
	_, err = one.Edit(r.ID, m.ID, "from one", 0)
	if !errors.As(err, &changed) || !changed.Known || changed.Now != "from two" || changed.Edited != first.Edited {
		t.Fatalf("a changed message was edited: %v %+v", err, changed)
	}
	expect(t, one, r.ID, "from two")
	// Known from an earlier sync, it takes no request.
	if _, err = one.Edit(r.ID, m.ID, "from one", 0); !errors.As(err, &changed) || changed.Edited != first.Edited {
		t.Errorf("a changed message was edited: %v", err)
	}
	if _, err = one.Edit(r.ID, m.ID, "from two", 0); err != nil {
		t.Errorf("what it reads already did not count as saved: %v", err)
	}
	// The user saw it and saves anyway.
	next, err := one.Edit(r.ID, m.ID, "from one", changed.Edited)
	ok(t, err)
	if next.Version.N != 2 {
		t.Errorf("version %+v", next.Version)
	}
	// A lost answer: the server holds exactly this text.
	three := device(func(s chat.Server) chat.Server { return lossy{s} })
	ok(t, three.Sync(r.ID))
	if got, err := three.Edit(r.ID, m.ID, "from three", next.Edited); err != nil || got.Body != "from three" {
		t.Errorf("%+v, %v", got, err)
	}

	// A server set back to an older copy: the user is told, and may save over it.
	w.chat.Lock(func() { w.chat.Rooms[r.ID].Messages[0].EditedAt = 0 })
	held := three.Last(r.ID)
	ok(t, two.Sync(r.ID))
	_, err = three.Edit(r.ID, m.ID, "from four", held.Edited)
	if !errors.As(err, &changed) {
		t.Fatalf("saved over an unseen copy: %v", err)
	}
	if _, err = three.Edit(r.ID, m.ID, "from four", changed.Edited); err != nil {
		t.Errorf("the copy the user was told about could not be saved over: %v", err)
	}
}
