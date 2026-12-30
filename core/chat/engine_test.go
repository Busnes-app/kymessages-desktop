package chat_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

var _ chat.Server = (*memserver.ChatSession)(nil)
var _ chat.Server = api.Chat{}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type world struct {
	t    *testing.T
	keys *memserver.Keys
	chat *memserver.Chat
}

func newWorld(t *testing.T) world {
	users := []api.User{{ID: "alice", Username: "alice", DisplayName: "Alice"}, {ID: "bob", Username: "bob", DisplayName: "Bob"},
		{ID: "carol", Username: "carol", DisplayName: "Carol"}}
	return world{t, memserver.NewKeys(), memserver.NewChat(users...)}
}

func (w world) open(user string, kv store.KV) *chat.Engine {
	w.t.Helper()
	c, err := crypto.Open(user, w.keys.As(user), &store.Crypto{KV: kv})
	ok(w.t, err)
	ok(w.t, c.PublishKeys())
	if s, err := c.Status(); err != nil || s.State == crypto.NoIdentity {
		_, err = c.Setup(false)
		ok(w.t, err)
	}
	e, err := chat.Open(w.chat.As(user), c, kv, func(string) {})
	ok(w.t, err)
	ok(w.t, e.SyncRooms())
	return e
}

func (w world) pair() (alice, bob *chat.Engine, room string) {
	alice, bob = w.open("alice", store.NewMemory()), w.open("bob", store.NewMemory())
	r, err := alice.OpenDM("bob")
	ok(w.t, err)
	ok(w.t, bob.SyncRooms())
	return alice, bob, r.ID
}

func send(t *testing.T, e *chat.Engine, room, text string) chat.Message {
	t.Helper()
	m, err := e.Send(room, text, "", nil)
	ok(t, err)
	return m
}

func bodies(t *testing.T, e *chat.Engine, room string) (out []string) {
	t.Helper()
	p, err := e.Page(room)
	ok(t, err)
	for _, m := range p.Messages {
		if m.State == chat.Read {
			out = append(out, m.Body)
		} else {
			out = append(out, "<"+string(m.State)+">")
		}
	}
	return out
}

func expect(t *testing.T, e *chat.Engine, room string, want ...string) {
	t.Helper()
	if got := strings.Join(bodies(t, e, room), "|"); got != strings.Join(want, "|") {
		t.Errorf("room holds %q, want %q", got, strings.Join(want, "|"))
	}
}

func TestSendEditReplyDelete(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	one := send(t, alice, room, "one")
	ok(t, bob.Sync(room))
	expect(t, bob, room, "one")
	reply, err := bob.Send(room, "two", one.ID, nil)
	ok(t, err)
	if reply.ReplyTo != one.ID || !reply.Vouched {
		t.Errorf("reply %+v", reply)
	}
	_, err = alice.Edit(room, one.ID, "one, edited", 0)
	ok(t, err)
	if _, err := bob.Edit(room, one.ID, "mine", one.Edited); err == nil {
		t.Error("edited someone else's message")
	}
	ok(t, bob.Sync(room))
	expect(t, bob, room, "one, edited", "two")
	ok(t, bob.React(room, one.ID, "👍", true))
	ok(t, alice.Refetch(room, one.ID))
	p, _ := alice.Page(room)
	if r := p.Messages[0].Reactions; len(r) != 1 || r[0].UserIDs[0] != "bob" {
		t.Errorf("reactions %+v", r)
	}
	ok(t, alice.Delete(room, one.ID))
	ok(t, bob.Sync(room))
	expect(t, bob, room, "<deleted>", "two")
	ok(t, alice.Sync(room))
	expect(t, alice, room, "<deleted>", "two")
}

func TestReadMarksAndUnread(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	for range 3 {
		send(t, alice, room, "hi")
	}
	ok(t, bob.SyncRooms())
	if bob.Unread() != 3 || len(bob.Behind()) != 1 {
		t.Errorf("unread %d", bob.Unread())
	}
	ok(t, bob.MarkRead(room, 3)) // nothing fetched yet, so nothing was seen
	if bob.Unread() != 3 {
		t.Error("marked messages read that were never fetched")
	}
	ok(t, bob.Sync(room))
	ok(t, bob.MarkRead(room, 2))
	if bob.Unread() != 1 {
		t.Errorf("unread %d, want 1", bob.Unread())
	}
	ok(t, bob.SyncRooms())
	ok(t, bob.MarkRead(room, 99))
	if bob.Unread() != 0 {
		t.Errorf("unread %d, want 0", bob.Unread())
	}
}

func TestPagingAndCatchUp(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	for range 70 {
		send(t, alice, room, "old")
	}
	ok(t, bob.Sync(room))
	p, _ := bob.Page(room)
	if len(p.Messages) != 50 || !p.More {
		t.Fatalf("%d messages, more %v", len(p.Messages), p.More)
	}
	for range 60 {
		send(t, alice, room, "new")
	}
	// Bob's own message lands past a gap; the next sync still fills it.
	send(t, bob, room, "mine")
	ok(t, bob.Sync(room))
	if p, _ = bob.Page(room); len(p.Messages) != 111 || p.Synced != 131 {
		t.Errorf("%d messages, synced %d", len(p.Messages), p.Synced)
	}
	ok(t, bob.Older(room))
	if p, _ = bob.Page(room); len(p.Messages) != 131 || p.More {
		t.Errorf("%d messages, more %v", len(p.Messages), p.More)
	}
	// An edit far back is found within a few syncs, at a fixed cost each.
	_, err := alice.Edit(room, p.Messages[0].ID, "changed", 0)
	ok(t, err)
	for range 3 {
		ok(t, bob.Sync(room))
	}
	if got := bodies(t, bob, room)[0]; got != "changed" {
		t.Errorf("first message %q", got)
	}
}

func TestFilesSurviveEditsAndRefuseSwaps(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	data := bytes.Repeat([]byte("photo"), 30000)
	m, err := alice.Send(room, "look", "", []chat.Upload{{Name: "a.png", MimeType: "image/png", Data: data}})
	ok(t, err)
	other, err := alice.Send(room, "other", "", []chat.Upload{{Name: "b.png", MimeType: "image/png", Data: []byte("b")}})
	ok(t, err)
	w.chat.Lock(func() {
		for _, f := range w.chat.Files {
			if bytes.Contains(f, []byte("photophoto")) {
				t.Error("the server holds the plain file")
			}
		}
	})
	_, err = alice.Edit(room, m.ID, "look here", 0)
	ok(t, err)
	ok(t, bob.Sync(room))
	expect(t, bob, room, "look here", "other")
	f, got, err := bob.Fetch(room, m.ID, 0)
	ok(t, err)
	if f.Name != "a.png" || !bytes.Equal(got, data) {
		t.Errorf("fetched %q, %d bytes", f.Name, len(got))
	}
	if hits, err := bob.Search("a.png", 10); err != nil || len(hits) != 1 {
		t.Errorf("found %d by file name, %v", len(hits), err)
	}

	// A server that offers another message's envelope as the original shows no file, and the
	// other message stays readable.
	w.chat.Lock(func() {
		ms := w.chat.Rooms[room].Messages
		ms[0].OriginalBody = ms[1].Body
	})
	ok(t, bob.Refetch(room, m.ID))
	p, _ := bob.Page(room)
	if len(p.Messages[0].Files) != 0 || p.Messages[0].FilesNote == "" {
		t.Errorf("a swapped original was taken: %+v", p.Messages[0])
	}
	ok(t, bob.Refetch(room, other.ID))
	if p, _ = bob.Page(room); p.Messages[1].State != chat.Read {
		t.Errorf("the other message is now %s: %s", p.Messages[1].State, p.Messages[1].Reason)
	}
}

func TestDirectMessageMembersArePinned(t *testing.T) {
	w := newWorld(t)
	alice, _, room := w.pair()
	w.open("carol", store.NewMemory())
	send(t, alice, room, "for bob")
	for name, members := range map[string][]string{"added": {"alice", "bob", "carol"}, "swapped": {"alice", "carol"}, "alone": {"alice"}} {
		w.chat.Lock(func() { w.chat.Rooms[room].Members = members })
		if _, err := alice.Send(room, "secret", "", nil); err == nil {
			t.Errorf("%s: sent to a changed direct message", name)
		}
	}
	w.chat.Lock(func() { w.chat.Rooms[room].Members, w.chat.Rooms[room].Kind = []string{"alice", "carol"}, "channel" })
	if _, err := alice.Send(room, "secret", "", nil); err == nil {
		t.Error("sent after a direct message became a channel")
	}
	// Hiding the room and showing it again does not shed the pin.
	var kept *memserver.Room
	w.chat.Lock(func() { kept = w.chat.Rooms[room]; delete(w.chat.Rooms, room) })
	ok(t, alice.SyncRooms())
	w.chat.Lock(func() { kept.Kind = "dm"; w.chat.Rooms[room] = kept })
	ok(t, alice.SyncRooms())
	if _, err := alice.Send(room, "secret", "", nil); err == nil {
		t.Error("the pin was lost with the room")
	}
}

func TestWaitingMessageOpensWhenItsKeyArrives(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	var held []crypto.InMail
	send(t, alice, room, "wait for it")
	w.keys.Lock(func() {
		for slot, mail := range w.keys.Mail {
			if strings.HasPrefix(slot, "bob/") {
				held, w.keys.Mail[slot] = mail, nil
			}
		}
	})
	ok(t, bob.Sync(room))
	expect(t, bob, room, "<waiting>")
	w.keys.Lock(func() {
		for slot := range w.keys.Mail {
			if strings.HasPrefix(slot, "bob/") {
				w.keys.Mail[slot] = held
			}
		}
	})
	ok(t, bob.Receive())
	expect(t, bob, room, "wait for it")
	if p, _ := bob.Page(room); p.Messages[0].Wire != nil {
		t.Error("the envelope was kept after it opened")
	}
}

func TestSearchStaysLocalAndDropsStaleHits(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	a := send(t, alice, room, "Release Checklist is green")
	b := send(t, alice, room, "old checklist")
	send(t, alice, room, "nothing")
	ok(t, bob.Sync(room))
	hits, err := bob.Search("checklist  GREEN", 10)
	ok(t, err)
	if len(hits) != 1 || hits[0].Message.ID != a.ID || hits[0].Room != "Alice" {
		t.Errorf("hits %+v", hits)
	}
	ok(t, alice.Delete(room, b.ID))
	hits, err = bob.Search("checklist", 10)
	ok(t, err)
	if len(hits) != 1 {
		t.Errorf("%d hits after a deletion", len(hits))
	}
	expect(t, bob, room, "Release Checklist is green", "<deleted>", "nothing")
	w.chat.Lock(func() { w.chat.Err = &api.NetworkError{} })
	if hits, err = bob.Search("green", 10); err != nil || len(hits) != 1 {
		t.Errorf("offline search: %d hits, %v", len(hits), err)
	}
}

func TestLeavingARoomDropsItsMessages(t *testing.T) {
	w := newWorld(t)
	alice, bob, _ := w.pair()
	r, err := alice.CreateChannel(" team ", "", true, []string{"bob"})
	ok(t, err)
	send(t, alice, r.ID, "private")
	ok(t, bob.SyncRooms())
	ok(t, bob.Sync(r.ID))
	expect(t, bob, r.ID, "private")
	w.chat.Lock(func() { w.chat.Rooms[r.ID].Members = []string{"alice"} })
	ok(t, bob.SyncRooms())
	expect(t, bob, r.ID)
	if hits, _ := bob.Search("private", 10); len(hits) != 0 {
		t.Error("search still finds a room the user left")
	}
}

func TestCacheIsSealedAndSurvivesRestart(t *testing.T) {
	w := newWorld(t)
	dir := t.TempDir()
	key, err := store.NewKey()
	ok(t, err)
	kv, err := store.Open(dir, key)
	ok(t, err)
	alice := w.open("alice", store.NewMemory())
	bob := w.open("bob", kv)
	r, err := alice.OpenDM("bob")
	ok(t, err)
	send(t, alice, r.ID, "remember this sentence")
	ok(t, bob.SyncRooms())
	ok(t, bob.Sync(r.ID))
	bob.Close()
	if err := bob.Sync(r.ID); !errors.Is(err, crypto.ErrClosed) {
		t.Errorf("a closed engine synced: %v", err)
	}
	sealedDir(t, dir, "remember", "alice", r.ID, "pickle")
	kv, err = store.Open(dir, key)
	ok(t, err)
	bob = w.open("bob", kv)
	expect(t, bob, r.ID, "remember this sentence")
	send(t, alice, r.ID, "and this")
	ok(t, bob.Sync(r.ID))
	expect(t, bob, r.ID, "remember this sentence", "and this")
	wrong, _ := store.NewKey()
	if kv, err = store.Open(dir, wrong); err != nil {
		t.Fatal(err)
	}
	if raw, _ := kv.Get("chat"); raw != nil {
		t.Error("another key read the cache")
	}
}

// A new device has the messages before it has their keys, which then come from the backup and
// not by mail.
func TestWaitingMessagesOpenAfterARestore(t *testing.T) {
	w := newWorld(t)
	kv := store.NewMemory()
	c, err := crypto.Open("alice", w.keys.As("alice"), &store.Crypto{KV: kv})
	ok(t, err)
	ok(t, c.PublishKeys())
	set, err := c.Setup(false)
	ok(t, err)
	alice, err := chat.Open(w.chat.As("alice"), c, kv, func(string) {})
	ok(t, err)
	w.open("bob", store.NewMemory())
	r, err := alice.OpenDM("bob")
	ok(t, err)
	send(t, alice, r.ID, "from before")
	if sent, err := c.FlushBackup(); err != nil || sent == 0 {
		t.Fatalf("backed up %d keys, %v", sent, err)
	}

	kv = store.NewMemory()
	c, err = crypto.Open("alice", w.keys.As("alice"), &store.Crypto{KV: kv})
	ok(t, err)
	ok(t, c.PublishKeys())
	second, err := chat.Open(w.chat.As("alice"), c, kv, func(string) {})
	ok(t, err)
	ok(t, second.SyncRooms())
	ok(t, second.Sync(r.ID))
	expect(t, second, r.ID, "<waiting>")
	_, err = c.Restore(set.RecoveryKey)
	ok(t, err)
	ok(t, second.Receive())
	expect(t, second, r.ID, "<waiting>") // nothing came by mail
	ok(t, second.Retry())
	expect(t, second, r.ID, "from before")
}

func TestCallersCannotChangeTheCache(t *testing.T) {
	w := newWorld(t)
	alice, _, room := w.pair()
	m := send(t, alice, room, "hello")
	ok(t, alice.React(room, m.ID, "👍", true))
	var done sync.WaitGroup
	for range 4 {
		done.Go(func() {
			users, err := alice.SyncUsers()
			if err != nil || len(users) != 3 {
				t.Errorf("%d users, %v", len(users), err)
				return
			}
			slices.Reverse(slices.DeleteFunc(users, func(u api.User) bool { return u.ID == "alice" }))
			p, err := alice.Page(room)
			if err != nil {
				t.Error(err)
				return
			}
			for _, m := range append(p.Messages, *alice.Last(room)) {
				m.Reactions[0].UserIDs[0] = "changed"
				m.Reactions[0].Emoji = "changed"
			}
		})
	}
	done.Wait()
	if users := alice.Users(); len(users) != 3 || users[0].ID != "alice" || users[1].ID != "bob" || users[2].ID != "carol" {
		t.Errorf("the directory became %v", users)
	}
	if r := alice.Last(room).Reactions[0]; r.Emoji != "👍" || r.UserIDs[0] != "alice" {
		t.Errorf("the reaction became %v", r)
	}
}

func TestNothingIsUploadedInVain(t *testing.T) {
	w := newWorld(t)
	alice, _, room := w.pair()
	unverified := w.open("alice", store.NewMemory())
	file := chat.Upload{Name: "a.txt", MimeType: "text/plain", Data: []byte("a")}
	uploads := func() (n int) { w.chat.Lock(func() { n = len(w.chat.Files) }); return n }
	if _, err := unverified.Send(room, "", "", []chat.Upload{file, file}); !errors.Is(err, crypto.ErrNotVerified) {
		t.Errorf("sent from an unverified device: %v", err)
	}
	if _, err := alice.Send(room, strings.Repeat("x", 16<<10+1), "", []chat.Upload{file}); err == nil {
		t.Error("sent too long a text")
	}
	// Every quote doubles in JSON, so the text alone passes and the message does not.
	if _, err := alice.Send(room, strings.Repeat("\"", 16<<10), "", []chat.Upload{file}); err == nil {
		t.Error("sent too much at once")
	}
	large := chat.Upload{Name: "b", Data: make([]byte, alice.MaxUpload()+1)}
	if _, err := alice.Send(room, "", "", []chat.Upload{file, large}); err == nil {
		t.Error("sent too large a file")
	}
	if n := uploads(); n != 0 {
		t.Errorf("%d files were uploaded for messages that could not be sent", n)
	}
	if _, err := alice.Send(room, "", "", []chat.Upload{file, file}); err != nil || uploads() != 2 {
		t.Errorf("%d uploads, %v", uploads(), err)
	}
}

// racing answers two Room calls at once, the second with carol in alice's place.
type racing struct {
	chat.Server
	mu      sync.Mutex
	n       int
	arrived *sync.WaitGroup
}

func (s *racing) Room(id string) (api.Room, []string, error) {
	r, m, err := s.Server.Room(id)
	s.mu.Lock()
	second, arrived := s.n%2 == 1, s.arrived
	s.n++
	s.mu.Unlock()
	if second {
		m = []string{"bob", "carol"}
	}
	arrived.Done()
	arrived.Wait()
	return r, m, err
}

// Two sends that start before a direct message is pinned cannot pin two different people.
func TestDirectMessagePinIsTakenOnce(t *testing.T) {
	w := newWorld(t)
	alice := w.open("alice", store.NewMemory())
	w.open("carol", store.NewMemory())
	r, err := alice.OpenDM("bob")
	ok(t, err)
	c, err := crypto.Open("bob", w.keys.As("bob"), &store.Crypto{KV: store.NewMemory()})
	ok(t, err)
	ok(t, c.PublishKeys())
	_, err = c.Setup(false)
	ok(t, err)
	for i := range 200 {
		s := &racing{Server: w.chat.As("bob"), arrived: &sync.WaitGroup{}}
		bob, err := chat.Open(s, c, store.NewMemory(), func(string) {}) // a cache with nothing pinned
		ok(t, err)
		ok(t, bob.SyncRooms())
		s.arrived.Add(2)
		var sent sync.WaitGroup
		var mu sync.Mutex
		went := 0
		for range 2 {
			sent.Go(func() {
				if _, err := bob.Send(r.ID, "hi", "", nil); err == nil {
					mu.Lock()
					went++
					mu.Unlock()
				}
			})
		}
		sent.Wait()
		if went != 1 {
			t.Fatalf("round %d: %d sends went; pinned %q", i, went, bob.Peer(r.ID))
		}
	}
}

// full refuses to save room caches while on, like a full disk.
type full struct {
	store.KV
	on bool
}

func (f *full) Put(name string, data []byte) error {
	if f.on && strings.HasPrefix(name, "room:") {
		return errors.New("no space left on device")
	}
	return f.KV.Put(name, data)
}

// A sync whose messages could not be saved does not move the sync point, so the next one fetches
// them again.
func TestAFailedSaveDoesNotSkipMessages(t *testing.T) {
	w := newWorld(t)
	alice := w.open("alice", store.NewMemory())
	kv := &full{KV: store.NewMemory()}
	bob := w.open("bob", kv)
	r, err := alice.OpenDM("bob")
	ok(t, err)
	ok(t, bob.SyncRooms())
	send(t, alice, r.ID, "one")
	ok(t, bob.Sync(r.ID))
	send(t, alice, r.ID, "two")
	kv.on = true
	if err := bob.Sync(r.ID); err == nil {
		t.Fatal("a sync that saved nothing succeeded")
	}
	kv.on = false
	send(t, alice, r.ID, "three")
	ok(t, bob.Sync(r.ID))
	expect(t, bob, r.ID, "one", "two", "three")
}

// A direct message someone else started is pinned to the person its vouched messages came from,
// so the first reply cannot go to someone the server names instead.
func TestAReceivedDirectMessageKeepsItsSender(t *testing.T) {
	w := newWorld(t)
	alice, bob, room := w.pair()
	w.open("carol", store.NewMemory())
	send(t, alice, room, "for bob")
	ok(t, bob.Sync(room))
	expect(t, bob, room, "for bob")
	if p := bob.Peer(room); p != "alice" {
		t.Errorf("pinned %q after reading alice's message", p)
	}
	w.chat.Lock(func() { w.chat.Rooms[room].Members = []string{"bob", "carol"} })
	if _, err := bob.Send(room, "secret", "", nil); err == nil {
		t.Error("replied to someone the server put in alice's place")
	}
	if p := bob.Peer(room); p != "alice" {
		t.Errorf("pinned %q", p)
	}
	w.chat.Lock(func() { w.chat.Rooms[room].Members = []string{"alice", "bob"} })
	send(t, bob, room, "for alice")
}
