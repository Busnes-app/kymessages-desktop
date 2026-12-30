// Package chat keeps an account's rooms and messages in step with the server: it encrypts and
// decrypts on this device, and stores what it read in a sealed cache that search runs over.
package chat

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

const (
	pageSize     = 50
	maxCatchUp   = 20 // pages in one sync
	reconcileNew = 50 // the newest messages checked for edits and deletions on each sync
	reconcileOld = 50 // and a rotating slice of the older ones
	maxText      = 16 << 10
	maxInner     = 32 << 10
)

// Server is the chat API; api.Chat is the real one.
type Server interface {
	Bootstrap() (api.Bootstrap, error)
	Users() ([]api.User, error)
	Room(id string) (api.Room, []string, error)
	CreateChannel(name, topic string, private bool, members []string) (api.Room, error)
	OpenDM(user string) (api.Room, error)
	Messages(room string, before, after int64, limit int) ([]api.Message, bool, error)
	Message(room, id string) (api.Message, error)
	Send(room, ciphertext, replyTo, key string, attachments []string) (api.Message, error)
	// Edit replaces the version last edited at expected (0: never); 409 when another is there now.
	Edit(room, id, ciphertext string, expected int64) (api.Message, error)
	Delete(room, id string) error
	React(room, id, emoji string, on bool) error
	MarkRead(room string, seq int64) error
	States(ids []string) ([]api.MessageState, error)
	Upload(room string, ciphertext []byte) (string, error)
	Download(f crypto.File) ([]byte, error)
}

// State is whether a message could be read.
type State string

// The states of a message.
const (
	Read    State = "read"
	Waiting State = "waiting" // its key has not arrived
	Failed  State = "failed"
	Deleted State = "deleted"
)

// Message is a message as this device read it.
type Message struct {
	ID         string `json:"id"`
	RoomID     string `json:"room"`
	Seq        int64  `json:"seq"`
	SenderID   string `json:"sender"`
	SenderName string `json:"sender_name"` // the server's word, not authenticated
	Body       string `json:"body"`
	ReplyTo    string `json:"reply_to,omitempty"`
	Created    int64  `json:"created"`
	Edited     int64  `json:"edited,omitempty"`
	State      State  `json:"state"`
	Reason     string `json:"reason,omitempty"`
	Vouched    bool   `json:"vouched"` // its key came from a device its sender's identity vouches for
	Restored   bool   `json:"restored,omitempty"`
	// Version is what was read; text kept from before versions counts as the original.
	Version crypto.Version `json:"version,omitzero"`
	Older   bool           `json:"older,omitempty"` // Failed, because a newer version was shown before
	// Looked is when the server says a copy was edited that was read and not taken over this one,
	// so that it is not fetched again on every sync.
	Looked    *int64        `json:"looked,omitempty"`
	Files     []crypto.File `json:"files,omitempty"`
	FilesNote string        `json:"files_note,omitempty"`
	// Reactions are not encrypted: the server sees them.
	Reactions []api.Reaction `json:"reactions,omitempty"`
	// Provenance is what an edit of this message must carry; nil when it cannot be edited here.
	Provenance *provenance `json:"provenance,omitempty"`
	// Wire is kept only while something in the message still waits for a key.
	Wire *api.Message `json:"wire,omitempty"`

	stale bool // held text older than what was shown before: fetch it again
}

func (m Message) proven() bool { return m.Vouched || m.Restored }

// older is m without the content that must not be shown.
func (m Message) older() Message {
	return Message{ID: m.ID, RoomID: m.RoomID, Seq: m.Seq, SenderID: m.SenderID, SenderName: m.SenderName, Created: m.Created,
		Edited: m.Edited, Looked: m.Looked, Reactions: m.Reactions, State: Failed, Older: true, Reason: crypto.ErrOlder.Error()}
}

// view is a held message as it may be shown now, sharing nothing with the cache: the cache may
// be behind the record of versions shown.
func (e *Engine) view(m *Message) (Message, error) {
	if m.State == Read {
		kept, err := e.crypto.Shown(m.RoomID, m.SenderID, m.ID)
		if err != nil {
			return Message{}, err
		}
		if !crypto.MayShow(kept, m.Version) {
			old := m.older().clone()
			old.stale = true
			return old, nil
		}
	}
	return m.clone(), nil
}

// index is everything about the account but its messages.
type index struct {
	Rooms []api.Room        `json:"rooms"`
	Users []api.User        `json:"users"`
	Peers map[string]string `json:"peers"` // DM room: the one other member it may ever have
	// Synced and Oldest bound the unbroken run of messages held for a room; a message sent from
	// here before catching up lies outside it and never makes a sync skip others.
	Synced    map[string]int64 `json:"synced"`
	Oldest    map[string]int64 `json:"oldest"`
	More      map[string]bool  `json:"more"` // older messages remain on the server
	MaxUpload int64            `json:"max_upload"`
}

func (x index) clone() index {
	x.Rooms, x.Users = slices.Clone(x.Rooms), slices.Clone(x.Users)
	x.Peers, x.Synced, x.Oldest, x.More = maps.Clone(x.Peers), maps.Clone(x.Synced), maps.Clone(x.Oldest), maps.Clone(x.More)
	return x
}

// Engine is one account's chat.
type Engine struct {
	me      string
	server  Server
	crypto  *crypto.Engine
	kv      store.KV
	changed func(room string)

	mu     sync.Mutex // guards everything below; never held across a request
	closed bool
	idx    index
	rooms  map[string]map[string]*Message
	gone   map[string]bool // deleted while a fetch may still be under way
	turn   map[string]int  // where the next older slice to reconcile starts
	busy   map[string]*sync.Mutex
}

const indexName = "chat"

func roomName(id string) string { return "room:" + id }

// Open loads the account's cache. changed is told which room's messages changed ("" for the
// room list) and must not call back into the engine on the same goroutine.
func Open(server Server, c *crypto.Engine, kv store.KV, changed func(room string)) (*Engine, error) {
	e := &Engine{me: c.UserID(), server: server, crypto: c, kv: kv, changed: changed,
		rooms: map[string]map[string]*Message{}, gone: map[string]bool{}, turn: map[string]int{}, busy: map[string]*sync.Mutex{}}
	raw, err := kv.Get(indexName)
	if err != nil {
		return nil, err
	}
	if raw != nil && json.Unmarshal(raw, &e.idx) != nil {
		return nil, store.ErrDamaged
	}
	for _, m := range []*map[string]int64{&e.idx.Synced, &e.idx.Oldest} {
		if *m == nil {
			*m = map[string]int64{}
		}
	}
	if e.idx.Peers == nil {
		e.idx.Peers = map[string]string{}
	}
	if e.idx.More == nil {
		e.idx.More = map[string]bool{}
	}
	return e, nil
}

// Close stops every later write.
func (e *Engine) Close() {
	e.crypto.Close()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed, e.idx = true, index{}
	clear(e.rooms)
}

// messages returns a room's cache. The caller holds mu.
func (e *Engine) messages(room string) (map[string]*Message, error) {
	if e.closed {
		return nil, crypto.ErrClosed
	}
	if m := e.rooms[room]; m != nil {
		return m, nil
	}
	m := map[string]*Message{}
	raw, err := e.kv.Get(roomName(room))
	if err != nil {
		return nil, err
	}
	if raw != nil && json.Unmarshal(raw, &m) != nil {
		return nil, store.ErrDamaged
	}
	e.rooms[room] = m
	return m, nil
}

// write runs f under mu, saves what it says changed, and reports it. When saving fails, the
// changes in memory, the index included, are dropped so that memory never runs ahead of the disk.
// ponytail: a room is saved whole; split it by month if rooms of 100k messages turn up.
func (e *Engine) write(room string, f func(msgs map[string]*Message) (index, messages bool)) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return crypto.ErrClosed
	}
	var msgs map[string]*Message
	var err error
	if room != "" {
		msgs, err = e.messages(room)
	}
	var idx, changed bool
	if err == nil {
		was := e.idx.clone()
		idx, changed = f(msgs)
		if changed && e.pinFromHistory(room, msgs) {
			idx = true
		}
		if changed {
			err = e.put(roomName(room), msgs)
		}
		if idx && err == nil {
			err = e.put(indexName, e.idx)
		}
		if err != nil {
			e.idx = was // a sync point must not pass messages that were never saved
			if changed {
				delete(e.rooms, room)
			}
		}
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if changed {
		e.changed(room)
	}
	if idx {
		e.changed("")
	}
	return nil
}

func (e *Engine) put(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return e.kv.Put(name, raw)
}

// lockRoom serialises syncs of one room.
func (e *Engine) lockRoom(room string) func() {
	e.mu.Lock()
	l := e.busy[room]
	if l == nil {
		l = &sync.Mutex{}
		e.busy[room] = l
	}
	e.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Rooms lists the rooms, unread first, then by name.
func (e *Engine) Rooms() []api.Room {
	e.mu.Lock()
	defer e.mu.Unlock()
	rooms := slices.Clone(e.idx.Rooms)
	slices.SortStableFunc(rooms, func(a, b api.Room) int {
		return cmp.Or(cmp.Compare(btoi(b.Unread > 0), btoi(a.Unread > 0)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return rooms
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Unread counts unread messages in all rooms.
func (e *Engine) Unread() (n int) {
	for _, r := range e.Rooms() {
		n += max(0, r.Unread)
	}
	return n
}

// Peer is a direct message's other member ("" for a channel).
func (e *Engine) Peer(room string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.idx.Peers[room]
}

// Users is the directory as last fetched.
func (e *Engine) Users() []api.User {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.idx.Users)
}

// SyncUsers fetches the directory. The answer is the caller's own.
func (e *Engine) SyncUsers() ([]api.User, error) {
	users, err := e.server.Users()
	if err != nil {
		return nil, err
	}
	return users, e.write("", func(map[string]*Message) (bool, bool) {
		same := slices.Equal(e.idx.Users, users)
		e.idx.Users = slices.Clone(users)
		return !same, false
	})
}

// SyncRooms fetches the room list. Rooms the user left lose their messages here; the pinned
// other member of a direct message stays, so a server cannot shed it by hiding the room once.
func (e *Engine) SyncRooms() error {
	b, err := e.server.Bootstrap()
	if err != nil {
		return err
	}
	var left []string
	err = e.write("", func(map[string]*Message) (bool, bool) {
		in := map[string]bool{}
		for _, r := range b.Rooms {
			in[r.ID] = true
		}
		for _, r := range e.idx.Rooms {
			if !in[r.ID] {
				left = append(left, r.ID)
				delete(e.rooms, r.ID)
				delete(e.idx.Synced, r.ID)
				delete(e.idx.Oldest, r.ID)
				delete(e.idx.More, r.ID)
			}
		}
		same := slices.Equal(e.idx.Rooms, b.Rooms) && e.idx.MaxUpload == b.Attachments.MaxBytes
		e.idx.Rooms, e.idx.MaxUpload = b.Rooms, b.Attachments.MaxBytes
		return !same, false
	})
	for _, id := range left {
		err = errors.Join(err, e.kv.Delete(roomName(id)))
	}
	return err
}

// Behind lists rooms with messages this device has not fetched.
func (e *Engine) Behind() (ids []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.idx.Rooms {
		if r.LastSeq > e.idx.Synced[r.ID] {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// Page is what a room shows.
type Page struct {
	Messages []Message `json:"messages"`
	More     bool      `json:"more"`
	Synced   int64     `json:"synced"`
}

// clone shares nothing with m that a caller could change.
func (m Message) clone() Message {
	m.Files, m.Reactions = slices.Clone(m.Files), slices.Clone(m.Reactions)
	for i, r := range m.Reactions {
		m.Reactions[i].UserIDs = slices.Clone(r.UserIDs)
	}
	return m
}

// Page returns a room's messages held here, oldest first.
func (e *Engine) Page(room string) (Page, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	msgs, err := e.messages(room)
	if err != nil {
		return Page{}, err
	}
	p := Page{Messages: make([]Message, 0, len(msgs)), More: e.idx.More[room], Synced: e.idx.Synced[room]}
	for _, m := range msgs {
		now, err := e.view(m)
		if err != nil {
			return Page{}, err
		}
		p.Messages = append(p.Messages, now)
	}
	slices.SortFunc(p.Messages, func(a, b Message) int { return cmp.Or(cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.ID, b.ID)) })
	return p, nil
}

// Last is the newest message held of a room, or nil.
func (e *Engine) Last(room string) *Message {
	e.mu.Lock()
	defer e.mu.Unlock()
	msgs, err := e.messages(room)
	if err != nil {
		return nil
	}
	var last *Message
	for _, m := range msgs {
		if last == nil || m.Seq > last.Seq {
			last = m
		}
	}
	if last == nil {
		return nil
	}
	out, err := e.view(last)
	if err != nil {
		return nil
	}
	return &out
}

// Receive takes in delivered room keys and re-reads the messages that waited for them.
func (e *Engine) Receive() error {
	n, err := e.crypto.Receive()
	if err != nil || n == 0 {
		return err
	}
	return e.Retry()
}

// Retry re-reads the messages that wait for a key, for when keys came some other way than
// Receive, such as from a restored backup.
func (e *Engine) Retry() (err error) {
	for _, r := range e.Rooms() {
		err = errors.Join(err, e.retryWaiting(r.ID))
	}
	return err
}

func (e *Engine) retryWaiting(room string) error {
	p, err := e.Page(room)
	if err != nil {
		return err
	}
	var opened []Message
	for _, m := range p.Messages {
		if m.Wire != nil {
			if again := e.open(room, *m.Wire); again.State != Waiting {
				opened = append(opened, again)
			}
		}
	}
	if len(opened) == 0 {
		return nil
	}
	return e.write(room, func(msgs map[string]*Message) (bool, bool) { return false, e.merge(msgs, opened) })
}

// Sync fetches a room's new messages, and checks a bounded number of known ones for edits and
// deletions so that polling costs the same however much history is held.
func (e *Engine) Sync(room string) error {
	defer e.lockRoom(room)()
	if err := e.Receive(); err != nil && !errors.Is(err, crypto.ErrClosed) {
		// Keys that cannot be fetched now arrive later; the messages wait for them.
		var net *api.NetworkError
		if errors.As(err, &net) {
			return err
		}
	}
	before, err := e.Page(room)
	if err != nil {
		return err
	}
	var fetched []Message
	seen := map[string]bool{}
	take := func(page []api.Message) (last int64) {
		for _, w := range page {
			if w.RoomID == room && !seen[w.ID] {
				seen[w.ID] = true
				fetched = append(fetched, e.open(room, w))
				last = max(last, w.Seq)
			}
		}
		return last
	}
	first, more := before.Synced == 0, false
	if first {
		var page []api.Message
		if page, more, err = e.server.Messages(room, 0, 0, pageSize); err != nil {
			return err
		}
		take(page)
	} else {
		for cursor, i := before.Synced, 0; i < maxCatchUp; i++ {
			page, again, err := e.server.Messages(room, 0, cursor, pageSize)
			if err != nil {
				return err
			}
			last := take(page)
			if last <= cursor || !again {
				break
			}
			cursor = last
		}
	}
	known, missed := e.reconcile(room, before.Messages, seen)
	var reactions map[string][]api.Reaction
	if !first {
		if reactions, err = e.reactions(room); err != nil {
			missed = errors.Join(missed, err)
		}
	}
	updates := slices.Concat(fetched, known)
	err = e.write(room, func(msgs map[string]*Message) (idx, changed bool) {
		changed = e.merge(msgs, updates)
		for id, r := range reactions {
			if m := msgs[id]; m != nil && m.State != Deleted {
				// On its own, so that nothing else this device learnt meanwhile is undone.
				now := *m
				now.Reactions = r
				if !same(*m, now) {
					msgs[id], changed = &now, true
				}
			}
		}
		if len(fetched) == 0 {
			return false, changed
		}
		low, high := fetched[0].Seq, fetched[0].Seq
		for _, m := range fetched {
			low, high = min(low, m.Seq), max(high, m.Seq)
		}
		if first {
			e.idx.Oldest[room], e.idx.More[room] = low, more
		}
		e.idx.Synced[room] = max(e.idx.Synced[room], high)
		return true, changed
	})
	return errors.Join(err, missed) // what did arrive is kept, and the caller asks again for the rest
}

// reactions reads the newest page again for its reactions: a message's state does not name them.
func (e *Engine) reactions(room string) (map[string][]api.Reaction, error) {
	page, _, err := e.server.Messages(room, 0, 0, pageSize)
	if err != nil {
		return nil, err
	}
	out := map[string][]api.Reaction{}
	for _, w := range page {
		if w.RoomID == room {
			out[w.ID] = w.Reactions
		}
	}
	return out, nil
}

func (e *Engine) reconcile(room string, held []Message, skip map[string]bool) (updates []Message, err error) {
	var check []Message
	for _, m := range slices.Backward(held) {
		if m.State != Deleted && !skip[m.ID] {
			check = append(check, m)
		}
	}
	if len(check) > reconcileNew+reconcileOld {
		older := check[reconcileNew:]
		e.mu.Lock()
		start := e.turn[room] % len(older)
		e.turn[room] = start + reconcileOld
		e.mu.Unlock()
		check = check[:reconcileNew:reconcileNew]
		for i := range reconcileOld {
			check = append(check, older[(start+i)%len(older)])
		}
	}
	if len(check) == 0 {
		return nil, nil
	}
	states, err := e.states(check)
	if err != nil {
		return nil, err
	}
	for _, m := range check {
		u, ok, rerr := e.refresh(m, states)
		if ok {
			updates = append(updates, u)
		}
		err = errors.Join(err, rerr)
	}
	return updates, err
}

func (e *Engine) states(msgs []Message) (map[string]api.MessageState, error) {
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	list, err := e.server.States(ids)
	if err != nil {
		return nil, err
	}
	out := map[string]api.MessageState{}
	for _, s := range list {
		out[s.ID] = s
	}
	return out, nil
}

// refresh compares a held message with its state on the server. It fails only when the server
// could not be asked for the edited text.
func (e *Engine) refresh(m Message, states map[string]api.MessageState) (now Message, changed bool, err error) {
	s, known := states[m.ID]
	if !known || s.Deleted || s.RoomID != m.RoomID {
		return tombstone(m), true, nil
	}
	if m.stale || (s.EditedAt != m.Edited && (m.Looked == nil || s.EditedAt != *m.Looked)) {
		w, err := e.server.Message(m.RoomID, m.ID)
		var refused *api.Error
		if err != nil && !errors.As(err, &refused) {
			return m, false, err
		}
		if err == nil && w.ID == m.ID && w.RoomID == m.RoomID {
			return e.open(m.RoomID, w), true, nil
		}
	}
	return m, false, nil
}

func tombstone(m Message) Message {
	return Message{ID: m.ID, RoomID: m.RoomID, Seq: m.Seq, SenderID: m.SenderID, SenderName: m.SenderName, Created: m.Created, State: Deleted}
}

// wins reports whether the copy next takes the place of held.
func wins(held, next Message) bool {
	switch {
	case held.State == Deleted || next.SenderID != held.SenderID: // a message never changes its sender
		return false
	case next.State == Deleted:
		return true
	case held.State == Read && next.State == Read:
		if next.Version == held.Version {
			if next.proven() != held.proven() {
				return next.proven()
			}
			return next.Edited >= held.Edited
		}
		return crypto.Replaces(held.Version, held.proven(), next.Version, next.proven())
	case held.State == Read:
		return !next.Older && next.Edited > held.Edited
	case held.Older && next.State == Read:
		return true
	}
	return next.Edited >= held.Edited
}

// merge puts updates into msgs, never undoing a deletion or a newer version. The caller holds mu.
func (e *Engine) merge(msgs map[string]*Message, updates []Message) (changed bool) {
	for _, u := range updates {
		if e.gone[u.ID] {
			u = tombstone(u)
		}
		if old := msgs[u.ID]; old != nil {
			if shown, err := e.view(old); err != nil || !wins(shown, u) {
				if old.State == Deleted {
					continue
				}
				kept := *old
				if u.Edited != old.Edited {
					looked := u.Edited // u is overwritten below
					kept.Looked = &looked
				}
				if u.SenderID == old.SenderID && u.Edited >= old.Edited {
					kept.Reactions = u.Reactions
				}
				u = kept
			}
			if same(*old, u) {
				continue
			}
		}
		msgs[u.ID] = &u
		changed = true
	}
	return changed
}

func same(a, b Message) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// open decrypts a message from the server.
func (e *Engine) open(room string, w api.Message) Message {
	m := Message{ID: w.ID, RoomID: room, Seq: w.Seq, SenderID: w.SenderID, SenderName: w.SenderName,
		Created: w.CreatedAt, Edited: w.EditedAt, Reactions: w.Reactions}
	if m.SenderName == "" {
		m.SenderName = w.SenderID
	}
	if w.Gone() {
		return tombstone(m)
	}
	fail := func(reason string) Message { m.State, m.Reason = Failed, reason; return m }
	if !w.Encrypted() {
		if kept, err := e.crypto.Shown(room, w.SenderID, w.ID); err == nil && !crypto.MayShow(kept, crypto.Version{}) {
			return m.older()
		}
		return fail("This message is not encrypted, so it is not shown.")
	}
	var c content
	var waiting *crypto.WaitingError
	got, err := e.crypto.DecryptWhole(w.ID, room, w.SenderID, w.Body, func(got crypto.Opened) (err error) {
		var original *crypto.Inner
		var originalErr error
		if accept, needed := needsOriginal(got); needed && w.OriginalBody != "" {
			var o crypto.Opened
			if o, originalErr = e.crypto.DecryptFirst(w.ID, room, w.SenderID, w.OriginalBody, accept); originalErr == nil {
				original = &o.Inner
			}
		}
		c, err = readFiles(got.Inner, w, original, originalErr)
		if err == nil && (errors.As(originalErr, &waiting) || errors.Is(originalErr, errUnproven)) { // read again when a key arrives
			m.Wire = &w
		}
		return err
	})
	var refused *crypto.MessageError
	switch {
	case errors.Is(err, crypto.ErrOlder):
		return m.older()
	case errors.As(err, &refused):
		return fail(refused.Error())
	case err != nil: // a missing key, or storage that may work next time
		m.State, m.Wire = Waiting, &w
		return m
	}
	m.State, m.Body, m.ReplyTo = Read, *got.Body, got.ReplyToID
	m.Vouched, m.Restored, m.Version = got.Authenticated, got.Restored, got.Version
	m.Files, m.FilesNote, m.Provenance = c.files, c.note, c.prov
	return m
}

// Older fetches the page before the oldest message held.
func (e *Engine) Older(room string) error {
	defer e.lockRoom(room)()
	e.mu.Lock()
	from := e.idx.Oldest[room]
	e.mu.Unlock()
	if from <= 1 {
		return nil
	}
	page, more, err := e.server.Messages(room, from, 0, pageSize)
	if err != nil {
		return err
	}
	var got []Message
	for _, w := range page {
		if w.RoomID == room {
			got = append(got, e.open(room, w))
			from = min(from, w.Seq)
		}
	}
	return e.write(room, func(msgs map[string]*Message) (bool, bool) {
		e.idx.Oldest[room], e.idx.More[room] = from, more && len(got) > 0
		return true, e.merge(msgs, got)
	})
}

// MarkRead moves the read mark up to seq, but never past what this device has fetched.
func (e *Engine) MarkRead(room string, seq int64) error {
	e.mu.Lock()
	seq = min(seq, e.idx.Synced[room])
	i := slices.IndexFunc(e.idx.Rooms, func(r api.Room) bool { return r.ID == room })
	needed := i >= 0 && seq > e.idx.Rooms[i].LastReadSeq
	e.mu.Unlock()
	if !needed {
		return nil
	}
	if err := e.server.MarkRead(room, seq); err != nil {
		return err
	}
	return e.write("", func(map[string]*Message) (bool, bool) {
		for i := range e.idx.Rooms {
			if r := &e.idx.Rooms[i]; r.ID == room && seq > r.LastReadSeq {
				r.LastReadSeq = seq
				if seq >= r.LastSeq {
					r.Unread = 0
				} else {
					r.Unread = min(r.Unread, int(r.LastSeq-seq))
				}
				return true, false
			}
		}
		return false, false
	})
}

// members asks who may read a room now. A direct message's other member is pinned on first
// sight: a server that swaps them, or adds a third person, gets no key.
func (e *Engine) members(room string) ([]string, error) {
	r, members, err := e.server.Room(room)
	if err != nil {
		return nil, err
	}
	if r.ID != room || !slices.Contains(members, e.me) {
		return nil, errors.New("you are not a member of this chat")
	}
	e.mu.Lock()
	peer, pinned := e.idx.Peers[room]
	isDM := pinned || r.Kind == "dm" || slices.ContainsFunc(e.idx.Rooms, func(k api.Room) bool { return k.ID == room && k.Kind == "dm" })
	e.mu.Unlock()
	if !isDM {
		return members, nil
	}
	others := slices.DeleteFunc(slices.Clone(members), func(m string) bool { return m == e.me })
	now := e.me // a note to self
	if len(others) == 1 {
		now = others[0]
	}
	if r.Kind != "dm" || len(others) > 1 || (pinned && now != peer) {
		return nil, errPeerChanged
	}
	if err := e.pin(room, now); err != nil {
		return nil, err
	}
	return members, nil
}

var errPeerChanged = errors.New("the people in this direct message changed, so nothing was sent")

// pin sets a direct message's other member unless one is pinned already, in one step, so two
// calls that both found the room unpinned cannot pin two different people.
// It also refuses a peer that the room's vouched messages contradict.
func (e *Engine) pin(room, peer string) error {
	var was string
	err := e.write(room, func(msgs map[string]*Message) (bool, bool) {
		if was = e.idx.Peers[room]; was == "" {
			if senders := provenOthers(msgs, e.me); len(senders) > 1 || len(senders) == 1 && senders[0] != peer {
				was = senders[0]
				return false, false
			}
			e.idx.Peers[room] = peer
			return true, false
		}
		return false, false
	})
	if err == nil && was != "" && was != peer {
		return errPeerChanged
	}
	return err
}

// pinFromHistory pins an unpinned direct message to the one other person its vouched messages
// came from, so that a server cannot name someone else before the first reply. The caller holds mu.
func (e *Engine) pinFromHistory(room string, msgs map[string]*Message) bool {
	if room == "" || e.idx.Peers[room] != "" || !slices.ContainsFunc(e.idx.Rooms, func(k api.Room) bool { return k.ID == room && k.Kind == "dm" }) {
		return false
	}
	if senders := provenOthers(msgs, e.me); len(senders) == 1 {
		e.idx.Peers[room] = senders[0]
		return true
	}
	return false
}

// provenOthers lists, sorted, everyone but me whom msgs prove sent something.
func provenOthers(msgs map[string]*Message, me string) (senders []string) {
	for _, m := range msgs {
		if m.State == Read && m.proven() && m.SenderID != me && !slices.Contains(senders, m.SenderID) {
			senders = append(senders, m.SenderID)
		}
	}
	slices.Sort(senders)
	return senders
}

func newRef() (string, error) {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

// fits refuses what is too large for one message.
func fits(in crypto.Inner) error {
	if len(*in.Body) > maxText {
		return errors.New("the message is too long (16 KiB at most)")
	}
	if raw, err := json.Marshal(in); err != nil || len(raw) > maxInner-256 {
		return errors.New("too much for one message: send fewer files or less text")
	}
	return nil
}

func (e *Engine) seal(room string, in crypto.Inner) (string, error) {
	if err := fits(in); err != nil {
		return "", err
	}
	members, err := e.members(room)
	if err != nil {
		return "", err
	}
	return e.crypto.Encrypt(room, members, in)
}

// posted keeps a message the server accepted.
func (e *Engine) posted(room, id string, w api.Message, err error) (Message, error) {
	if err != nil {
		return Message{}, err
	}
	if w.RoomID != room || (id != "" && w.ID != id) {
		return Message{}, errors.New("the server answered about another message")
	}
	m := e.open(room, w)
	err = e.write(room, func(msgs map[string]*Message) (bool, bool) { return false, e.merge(msgs, []Message{m}) })
	return m, err
}

// Upload is a file to send.
type Upload struct {
	Name, MimeType string
	Data           []byte
}

// MaxUpload is the largest file this server and this app take, before encryption.
func (e *Engine) MaxUpload() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.idx.MaxUpload <= 0 {
		return crypto.MaxAttachment
	}
	// Encryption adds 16 bytes to every 64 KiB chunk.
	return min(crypto.MaxAttachment, e.idx.MaxUpload-e.idx.MaxUpload/(64<<10)*16-32)
}

// canUpload refuses, before the first upload, a message that could not be sent after the last one.
func (e *Engine) canUpload(members []string, in crypto.Inner, uploads []Upload) error {
	var files []crypto.File
	for _, u := range uploads {
		if int64(len(u.Data)) > e.MaxUpload() {
			return errors.New(u.Name + " is larger than this server takes")
		}
		_, f, err := crypto.SealFile(nil, u.Name, u.MimeType)
		if err != nil {
			return err
		}
		// As long as the real description will be, or a little longer.
		f.AttachmentID, f.Size, f.CiphertextSize = strings.Repeat("x", 40), crypto.MaxAttachment, crypto.MaxAttachment
		files = append(files, f)
	}
	var err error
	if in.Files, err = json.Marshal(files); err != nil {
		return err
	}
	if err := fits(in); err != nil {
		return err
	}
	return e.crypto.CanSend(members)
}

// Send encrypts and posts a message, with files if there are any.
func (e *Engine) Send(room, text, replyTo string, uploads []Upload) (Message, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(uploads) == 0 {
		return Message{}, errors.New("write a message first")
	}
	if len(uploads) > MaxFiles {
		return Message{}, errors.New("at most 10 files in one message")
	}
	ref, err := newRef()
	if err != nil {
		return Message{}, err
	}
	in := crypto.Inner{Type: "text", Body: &text, ReplyToID: replyTo, Ref: ref, Files: json.RawMessage("[]")}
	var ids []string
	if len(uploads) > 0 {
		in.Type = "attachment"
		members, err := e.members(room)
		if err != nil {
			return Message{}, err
		}
		if err := e.canUpload(members, in, uploads); err != nil {
			return Message{}, err
		}
		var files []crypto.File
		for _, u := range uploads {
			ct, f, err := crypto.SealFile(u.Data, u.Name, u.MimeType)
			if err != nil {
				return Message{}, err
			}
			if f.AttachmentID, err = e.server.Upload(room, ct); err != nil {
				return Message{}, err
			}
			files, ids = append(files, f), append(ids, f.AttachmentID)
		}
		if in.Files, err = json.Marshal(files); err != nil {
			return Message{}, err
		}
	}
	if replyTo != "" {
		in.Type = "reply"
	}
	ct, err := e.seal(room, in)
	if err != nil {
		return Message{}, err
	}
	w, err := e.server.Send(room, ct, replyTo, ref, ids)
	return e.posted(room, "", w, err)
}

func (e *Engine) held(room, id string) (Message, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	msgs, err := e.messages(room)
	if err != nil {
		return Message{}, err
	}
	if m := msgs[id]; m != nil {
		return e.view(m)
	}
	return Message{}, errors.New("this message is not on this device")
}

// ChangedError reports an edit of a message that is not what it was when the edit began. Nothing
// was saved; the user decides, and may edit again from Edited.
type ChangedError struct {
	Now    string // what the message reads
	Known  bool   // whether it can be read here
	Older  bool   // the server has an older version than this device shows
	Edited int64  // what the next Edit names as from
}

func (e *ChangedError) Error() string {
	switch {
	case e.Older:
		return "the server has an older version of this message, so your edit was not saved"
	case !e.Known:
		return "this message was changed in the meantime, and the change cannot be read here, so your edit was not saved"
	}
	return "this message was changed in the meantime, so your edit was not saved"
}

// Edit replaces the text of one of the user's own messages, as it was when last edited at from.
// Its files stay as they were. A message that already reads text counts as saved.
func (e *Engine) Edit(room, id, text string, from int64) (Message, error) {
	m, err := e.held(room, id)
	if err != nil {
		return Message{}, err
	}
	if m.stale { // a newer version was shown before, so it is there to be read
		w, err := e.server.Message(room, id)
		if m, err = e.posted(room, id, w, err); err != nil {
			return Message{}, err
		}
	}
	if text = strings.TrimSpace(text); text == "" && len(m.Files) == 0 {
		return Message{}, errors.New("write a message first")
	}
	if m.SenderID != e.me || m.State != Read || m.Provenance == nil {
		return Message{}, errors.New("this message cannot be edited here")
	}
	if from != m.Edited && (m.Looked == nil || from != *m.Looked) {
		return m, changedTo(m, text)
	}
	original, err := json.Marshal(m.Provenance)
	if err != nil {
		return Message{}, err
	}
	in := crypto.Inner{Type: "edit", Body: &text, ReplyToID: m.ReplyTo, MessageID: id, Original: original, Revision: m.Version.N}
	ct, err := e.seal(room, in)
	if err != nil {
		return Message{}, err
	}
	w, err := e.server.Edit(room, id, ct, from)
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Status != 409 {
		return e.posted(room, id, w, err)
	}
	if w, err = e.server.Message(room, id); err != nil {
		return Message{}, err
	}
	now, err := e.posted(room, id, w, nil)
	if err != nil {
		return Message{}, err
	}
	return now, changedTo(now, text)
}

func changedTo(now Message, text string) error {
	switch {
	case now.State == Read && now.Body == text: // only the answer was lost
		return nil
	case now.State == Deleted:
		return errors.New("this message was deleted")
	}
	return &ChangedError{Now: now.Body, Known: now.State == Read, Older: now.Older, Edited: now.Edited}
}

// Delete deletes a message for everyone, and its text and file keys here.
func (e *Engine) Delete(room, id string) error {
	if err := e.server.Delete(room, id); err != nil {
		return err
	}
	return e.write(room, func(msgs map[string]*Message) (bool, bool) {
		e.gone[id] = true
		m := msgs[id]
		return false, m != nil && e.merge(msgs, []Message{tombstone(*m)})
	})
}

// React adds or removes the user's reaction, which the server can see.
func (e *Engine) React(room, id, emoji string, on bool) error {
	if err := e.server.React(room, id, emoji, on); err != nil {
		return err
	}
	return e.Refetch(room, id)
}

// Refetch reads one message again, for changes that are not edits.
func (e *Engine) Refetch(room, id string) error {
	w, err := e.server.Message(room, id)
	if err != nil {
		return err
	}
	_, err = e.posted(room, id, w, nil)
	return err
}

// Fetch downloads and opens a message's file.
func (e *Engine) Fetch(room, id string, n int) (crypto.File, []byte, error) {
	m, err := e.held(room, id)
	if err != nil {
		return crypto.File{}, nil, err
	}
	if n < 0 || n >= len(m.Files) {
		return crypto.File{}, nil, errors.New(filesGone)
	}
	ct, err := e.server.Download(m.Files[n])
	if err != nil {
		return m.Files[n], nil, err
	}
	plain, err := crypto.OpenFile(ct, m.Files[n])
	return m.Files[n], plain, err
}

func (e *Engine) added(r api.Room, peer string) (api.Room, error) {
	if peer != "" {
		if err := e.pin(r.ID, peer); errors.Is(err, errPeerChanged) {
			return r, errors.New("the server opened a chat with someone else")
		} else if err != nil {
			return r, err
		}
	}
	return r, e.write("", func(map[string]*Message) (bool, bool) {
		if !slices.ContainsFunc(e.idx.Rooms, func(k api.Room) bool { return k.ID == r.ID }) {
			e.idx.Rooms = append(e.idx.Rooms, r)
		}
		return true, false
	})
}

// CreateChannel makes a channel with members.
func (e *Engine) CreateChannel(name, topic string, private bool, members []string) (api.Room, error) {
	if name = strings.TrimSpace(name); name == "" {
		return api.Room{}, errors.New("give the channel a name")
	}
	r, err := e.server.CreateChannel(name, strings.TrimSpace(topic), private, members)
	if err != nil {
		return r, err
	}
	return e.added(r, "")
}

// OpenDM opens the direct message with user and pins them as its other member.
func (e *Engine) OpenDM(user string) (api.Room, error) {
	r, err := e.server.OpenDM(user)
	if err != nil {
		return r, err
	}
	if pinned := e.Peer(r.ID); r.Kind != "dm" || (pinned != "" && pinned != user) {
		return r, errors.New("the server opened a chat with someone else")
	}
	return e.added(r, user)
}

// Hit is a search result.
type Hit struct {
	Room    string  `json:"room_name"`
	Message Message `json:"message"`
}

// Search looks for every word of query in the messages held here, newest first. The query never
// leaves the device. Results the server no longer has as they were read are dropped (offline,
// they are kept: this device's own copy is all there is).
func (e *Engine) Search(query string, limit int) ([]Hit, error) {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil, nil
	}
	var hits []Hit
	for _, r := range e.Rooms() {
		p, err := e.Page(r.ID)
		if err != nil {
			return nil, err
		}
		for _, m := range p.Messages {
			text := strings.ToLower(m.Body)
			for _, f := range m.Files {
				text += " " + strings.ToLower(f.Name)
			}
			if m.State == Read && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
				hits = append(hits, Hit{r.Name, m})
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return cmp.Compare(b.Message.Created, a.Message.Created) })
	hits = hits[:min(len(hits), limit)]
	if len(hits) == 0 {
		return nil, nil
	}
	msgs := make([]Message, len(hits))
	for i, h := range hits {
		msgs[i] = h.Message
	}
	states, err := e.states(msgs)
	var net *api.NetworkError
	if errors.As(err, &net) {
		return hits, nil
	}
	if err != nil {
		return nil, err
	}
	kept := hits[:0]
	for _, h := range hits {
		if u, stale, _ := e.refresh(h.Message, states); stale {
			if err := e.write(u.RoomID, func(msgs map[string]*Message) (bool, bool) { return false, e.merge(msgs, []Message{u}) }); err != nil {
				return nil, err
			}
			continue
		}
		kept = append(kept, h)
	}
	return kept, nil
}

// Contact is a room member and the key to compare with them (nil: none yet).
type Contact struct {
	ID   string             `json:"id"`
	Name string             `json:"name"`
	Key  *crypto.ContactKey `json:"key"`
}

// Contacts lists a room's other members with their keys.
func (e *Engine) Contacts(room string) ([]Contact, error) {
	members, err := e.members(room)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, u := range e.Users() {
		names[u.ID] = u.Name()
	}
	members = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(members))), func(m string) bool { return m == e.me })
	keys, err := e.crypto.ContactKeys(members)
	if err != nil {
		return nil, err
	}
	byID := map[string]*crypto.ContactKey{}
	for i := range keys {
		byID[keys[i].UserID] = &keys[i]
	}
	out := make([]Contact, 0, len(members))
	for _, id := range members {
		c := Contact{ID: id, Name: cmp.Or(names[id], id), Key: byID[id]}
		out = append(out, c)
	}
	return out, nil
}
