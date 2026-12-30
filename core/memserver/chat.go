package memserver

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

// Chat is the server's rooms and messages.
type Chat struct {
	mu       sync.Mutex
	Users    []api.User
	Rooms    map[string]*Room
	Files    map[string][]byte
	sent     map[string]string // idempotency key to message ID
	next     int
	Now      func() time.Time
	Requests int // how many calls were made, for tests
	Err      error
	Watch    func(room string) // told of each change, outside the lock
}

// Room is one room with everything in it.
type Room struct {
	api.Room
	Members  []string
	Messages []*api.Message
	Read     map[string]int64
}

// NewChat makes an empty server for users.
func NewChat(users ...api.User) *Chat {
	return &Chat{Users: users, Rooms: map[string]*Room{}, Files: map[string][]byte{}, sent: map[string]string{}, Now: time.Now}
}

// As is the server as one signed-in user sees it.
func (c *Chat) As(user string) *ChatSession { return &ChatSession{c, user} }

// Lock runs f with the server's state held.
func (c *Chat) Lock(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

// ChatSession implements chat.Server.
type ChatSession struct {
	c  *Chat
	me string
}

func missing() error { return &api.Error{Status: 404, Message: "Not found"} }

// do runs f under the lock; f names the room it changed, if any.
func (s *ChatSession) do(f func() (changed string, err error)) error {
	s.c.mu.Lock()
	s.c.Requests++
	err := s.c.Err
	var changed string
	if err == nil {
		changed, err = f()
	}
	watch := s.c.Watch
	s.c.mu.Unlock()
	if changed != "" && watch != nil {
		watch(changed)
	}
	return err
}

func (s *ChatSession) room(id string) (*Room, error) {
	r := s.c.Rooms[id]
	if r == nil || !slices.Contains(r.Members, s.me) {
		return nil, missing()
	}
	return r, nil
}

func (s *ChatSession) find(room, id string) (*Room, *api.Message, error) {
	r, err := s.room(room)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(r.Messages, func(m *api.Message) bool { return m.ID == id })
	if i < 0 {
		return r, nil, missing()
	}
	return r, r.Messages[i], nil
}

func (s *ChatSession) view(r *Room) api.Room {
	out := r.Room
	out.LastSeq = int64(len(r.Messages))
	out.LastReadSeq = r.Read[s.me]
	out.Unread = int(out.LastSeq - out.LastReadSeq)
	if r.Kind == "dm" {
		for _, m := range r.Members {
			for _, u := range s.c.Users {
				if u.ID == m && m != s.me {
					out.Name = u.Name()
				}
			}
		}
	}
	return out
}

func copied(m *api.Message) api.Message {
	out := *m
	out.Reactions = slices.Clone(m.Reactions)
	return out
}

// Bootstrap implements chat.Server.
func (s *ChatSession) Bootstrap() (b api.Bootstrap, err error) {
	err = s.do(func() (string, error) {
		for _, r := range s.c.Rooms {
			if slices.Contains(r.Members, s.me) {
				b.Rooms = append(b.Rooms, s.view(r))
			}
		}
		slices.SortFunc(b.Rooms, func(a, b api.Room) int { return cmp.Or(cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID)) })
		b.Attachments.Available, b.Attachments.MaxBytes = true, 25<<20
		return "", nil
	})
	return b, err
}

// Users implements chat.Server.
func (s *ChatSession) Users() (users []api.User, err error) {
	err = s.do(func() (string, error) { users = slices.Clone(s.c.Users); return "", nil })
	return users, err
}

// Room implements chat.Server.
func (s *ChatSession) Room(id string) (out api.Room, members []string, err error) {
	err = s.do(func() (string, error) {
		r, err := s.room(id)
		if err == nil {
			out, members = s.view(r), slices.Clone(r.Members)
		}
		return "", err
	})
	return out, members, err
}

func (s *ChatSession) make(kind, name, topic string, private bool, members []string) *Room {
	s.c.next++
	r := &Room{Room: api.Room{ID: fmt.Sprintf("room_%d", s.c.next), Kind: kind, Name: name, Topic: topic, Private: private},
		Members: slices.Compact(slices.Sorted(slices.Values(append([]string{s.me}, members...)))), Read: map[string]int64{}}
	s.c.Rooms[r.ID] = r
	return r
}

// CreateChannel implements chat.Server.
func (s *ChatSession) CreateChannel(name, topic string, private bool, members []string) (out api.Room, err error) {
	err = s.do(func() (string, error) {
		out = s.view(s.make("channel", name, topic, private, members))
		return out.ID, nil
	})
	return out, err
}

// OpenDM implements chat.Server.
func (s *ChatSession) OpenDM(user string) (out api.Room, err error) {
	err = s.do(func() (string, error) {
		if !slices.ContainsFunc(s.c.Users, func(u api.User) bool { return u.ID == user }) {
			return "", missing()
		}
		want := slices.Compact(slices.Sorted(slices.Values([]string{s.me, user})))
		for _, r := range s.c.Rooms {
			if r.Kind == "dm" && slices.Equal(r.Members, want) {
				out = s.view(r)
				return "", nil
			}
		}
		out = s.view(s.make("dm", "", "", true, []string{user}))
		return out.ID, nil
	})
	return out, err
}

// Messages implements chat.Server.
func (s *ChatSession) Messages(room string, before, after int64, limit int) (page []api.Message, more bool, err error) {
	err = s.do(func() (string, error) {
		r, err := s.room(room)
		if err != nil {
			return "", err
		}
		for _, m := range r.Messages {
			if (before == 0 || m.Seq < before) && m.Seq > after {
				page = append(page, copied(m))
			}
		}
		if more = len(page) > limit; more && after > 0 {
			page = page[:limit]
		} else if more {
			page = page[len(page)-limit:]
		}
		return "", nil
	})
	return page, more, err
}

// Message implements chat.Server.
func (s *ChatSession) Message(room, id string) (out api.Message, err error) {
	err = s.do(func() (string, error) {
		_, m, err := s.find(room, id)
		if err == nil {
			out = copied(m)
		}
		return "", err
	})
	return out, err
}

func (s *ChatSession) name() string {
	for _, u := range s.c.Users {
		if u.ID == s.me {
			return u.Name()
		}
	}
	return s.me
}

// Send implements chat.Server.
func (s *ChatSession) Send(room, ciphertext, replyTo, key string, attachments []string) (out api.Message, err error) {
	err = s.do(func() (string, error) {
		r, err := s.room(room)
		if err != nil {
			return "", err
		}
		if id := s.c.sent[key]; id != "" {
			_, m, err := s.find(room, id)
			if err == nil {
				out = copied(m)
			}
			return "", err
		}
		s.c.next++
		m := &api.Message{ID: fmt.Sprintf("msg_%d", s.c.next), RoomID: room, Seq: int64(len(r.Messages) + 1), SenderID: s.me, SenderName: s.name(),
			Encoding: "e2ee_room_v1", Body: ciphertext, ReplyToID: replyTo, CreatedAt: s.c.Now().UnixMilli()}
		for _, a := range attachments {
			if s.c.Files[a] == nil {
				return "", missing()
			}
			m.Attachments = append(m.Attachments, struct{ ID string }{a})
		}
		r.Messages = append(r.Messages, m)
		r.Read[s.me] = m.Seq
		s.c.sent[key] = m.ID
		out = copied(m)
		return room, nil
	})
	return out, err
}

// Edit implements chat.Server.
func (s *ChatSession) Edit(room, id, ciphertext string, expected int64) (out api.Message, err error) {
	err = s.do(func() (string, error) {
		_, m, err := s.find(room, id)
		if err != nil {
			return "", err
		}
		if m.SenderID != s.me || m.Gone() {
			return "", &api.Error{Status: 403, Message: "Not allowed"}
		}
		if m.EditedAt != expected {
			return "", &api.Error{Status: 409, Message: "This message has changed"}
		}
		if m.OriginalBody == "" && len(m.Attachments) > 0 {
			m.OriginalBody = m.Body
		}
		m.Body, m.EditedAt = ciphertext, max(m.EditedAt+1, s.c.Now().UnixMilli())
		out = copied(m)
		return room, nil
	})
	return out, err
}

// Delete implements chat.Server.
func (s *ChatSession) Delete(room, id string) error {
	return s.do(func() (string, error) {
		_, m, err := s.find(room, id)
		if err != nil {
			return "", err
		}
		if m.SenderID != s.me {
			return "", &api.Error{Status: 403, Message: "Not allowed to delete this message"}
		}
		for _, a := range m.Attachments {
			delete(s.c.Files, a.ID)
		}
		m.Body, m.OriginalBody, m.Attachments, m.Reactions, m.DeletedAt = "", "", nil, nil, s.c.Now().UnixMilli()
		return room, nil
	})
}

// React implements chat.Server.
func (s *ChatSession) React(room, id, emoji string, on bool) error {
	return s.do(func() (string, error) {
		_, m, err := s.find(room, id)
		if err != nil {
			return "", err
		}
		var next []api.Reaction
		found := false
		for _, r := range m.Reactions {
			who := slices.DeleteFunc(slices.Clone(r.UserIDs), func(u string) bool { return u == s.me })
			if r.Emoji == emoji {
				found = true
				if on {
					who = append(who, s.me)
				}
			} else {
				who = r.UserIDs
			}
			if len(who) > 0 {
				next = append(next, api.Reaction{Emoji: r.Emoji, UserIDs: who})
			}
		}
		if on && !found {
			next = append(next, api.Reaction{Emoji: emoji, UserIDs: []string{s.me}})
		}
		m.Reactions = next
		return room, nil
	})
}

// MarkRead implements chat.Server.
func (s *ChatSession) MarkRead(room string, seq int64) error {
	return s.do(func() (string, error) {
		r, err := s.room(room)
		if err == nil {
			r.Read[s.me] = max(r.Read[s.me], min(seq, int64(len(r.Messages))))
		}
		return "", err
	})
}

// States implements chat.Server.
func (s *ChatSession) States(ids []string) (out []api.MessageState, err error) {
	err = s.do(func() (string, error) {
		for id := range s.c.Rooms {
			if r, err := s.room(id); err == nil {
				for _, m := range r.Messages {
					if slices.Contains(ids, m.ID) {
						out = append(out, api.MessageState{ID: m.ID, RoomID: r.ID, EditedAt: m.EditedAt, Deleted: m.Gone()})
					}
				}
			}
		}
		return "", nil
	})
	return out, err
}

// Upload implements chat.Server.
func (s *ChatSession) Upload(room string, ciphertext []byte) (id string, err error) {
	err = s.do(func() (string, error) {
		s.c.next++
		id = fmt.Sprintf("att_%d", s.c.next)
		s.c.Files[id] = slices.Clone(ciphertext)
		_, err := s.room(room)
		return "", err
	})
	return id, err
}

// Download implements chat.Server.
func (s *ChatSession) Download(f crypto.File) (data []byte, err error) {
	err = s.do(func() (string, error) {
		if data = slices.Clone(s.c.Files[f.AttachmentID]); data == nil {
			return "", missing()
		}
		return "", nil
	})
	return data, err
}
