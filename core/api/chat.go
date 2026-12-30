package api

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/url"
	"slices"
	"strconv"

	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

const encoding = "e2ee_room_v1"

// User is a person or bot in the organisation's directory.
type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// Name is the server's name for the user. It is not authenticated.
func (u User) Name() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

// Room is a channel or direct message as the server lists it.
type Room struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // channel or dm
	Name        string `json:"name"`
	Topic       string `json:"topic"`
	Private     bool   `json:"is_private"`
	LastSeq     int64  `json:"last_seq"`
	LastReadSeq int64  `json:"last_read_seq"`
	Unread      int    `json:"unread_count"`
	ClosedAt    int64  `json:"closed_at"`
}

// Reaction is one emoji on a message. The server sees reactions; they are not encrypted.
type Reaction struct {
	Emoji   string   `json:"emoji"`
	UserIDs []string `json:"user_ids"`
}

// Message is a message as the server holds it. Times are Unix milliseconds.
type Message struct {
	ID         string `json:"id"`
	RoomID     string `json:"room_id"`
	Seq        int64  `json:"seq"`
	SenderID   string `json:"sender_id"`
	SenderName string `json:"sender_name"`
	Encoding   string `json:"encoding"`
	Body       string `json:"body"`
	// OriginalBody is what an edited message with files was first sent as: it holds the files'
	// keys, which an edit does not repeat.
	OriginalBody string                `json:"original_body"`
	ReplyToID    string                `json:"reply_to_id"`
	CreatedAt    int64                 `json:"created_at"`
	EditedAt     int64                 `json:"edited_at"`
	DeletedAt    int64                 `json:"deleted_at"`
	Reactions    []Reaction            `json:"reactions"`
	Attachments  []struct{ ID string } `json:"attachments"`
}

// Gone reports a deleted message.
func (m Message) Gone() bool { return m.DeletedAt != 0 }

// Encrypted reports a message in the only encoding this app reads.
func (m Message) Encrypted() bool { return m.Encoding == encoding }

// MessageState is a message's current revision on the server.
type MessageState struct {
	ID       string `json:"id"`
	RoomID   string `json:"room_id"`
	EditedAt int64  `json:"edited_at"`
	Deleted  bool   `json:"deleted"`
}

// Bootstrap is the server's first answer after sign-in.
type Bootstrap struct {
	Rooms       []Room `json:"rooms"`
	Attachments struct {
		Available bool  `json:"available"`
		MaxBytes  int64 `json:"max_upload_bytes"`
	} `json:"attachments"`
}

// Chat is the server's chat API for the signed-in account.
type Chat struct{ *Client }

func roomPath(room string) string        { return "/api/v1/rooms/" + esc(room) }
func messagePath(room, id string) string { return roomPath(room) + "/messages/" + esc(id) }

// Bootstrap lists the rooms and the server's limits.
func (c Chat) Bootstrap() (b Bootstrap, err error) {
	err = c.call("GET", "/api/v1/bootstrap", nil, &b, 2*mib)
	return b, err
}

// Users lists the organisation's directory.
func (c Chat) Users() ([]User, error) {
	var out struct{ Users []User }
	err := c.call("GET", "/api/v1/users", nil, &out, 2*mib)
	return out.Users, err
}

// Room returns a room and its members' IDs.
func (c Chat) Room(id string) (Room, []string, error) {
	var out struct {
		Room    Room
		Members []struct {
			UserID string `json:"user_id"`
		}
	}
	if err := c.call("GET", roomPath(id), nil, &out, 2*mib); err != nil {
		return Room{}, nil, err
	}
	var members []string
	for _, m := range out.Members {
		if m.UserID != "" && !slices.Contains(members, m.UserID) {
			members = append(members, m.UserID)
		}
	}
	return out.Room, members, nil
}

func (c Chat) createRoom(in obj) (Room, error) {
	var out struct{ Room Room }
	err := c.call("POST", "/api/v1/rooms", in, &out, 2*mib)
	if err == nil && out.Room.ID == "" {
		err = errors.New("the server did not return the new chat")
	}
	return out.Room, err
}

// CreateChannel makes a channel.
func (c Chat) CreateChannel(name, topic string, private bool, members []string) (Room, error) {
	if members == nil {
		members = []string{}
	}
	return c.createRoom(obj{"kind": "channel", "name": name, "topic": topic, "is_private": private, "member_ids": members})
}

// OpenDM returns the direct message with user, making it if needed.
func (c Chat) OpenDM(user string) (Room, error) {
	return c.createRoom(obj{"kind": "dm", "dm_user_id": user})
}

// Messages returns one page, oldest first: after a sequence number, before one, or the newest.
func (c Chat) Messages(room string, before, after int64, limit int) ([]Message, bool, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if after > 0 {
		q.Set("after", strconv.FormatInt(after, 10))
	}
	var out struct {
		Messages []Message
		HasMore  bool `json:"has_more"`
	}
	err := c.call("GET", roomPath(room)+"/messages?"+q.Encode(), nil, &out, 16*mib)
	return out.Messages, out.HasMore, err
}

func (c Chat) message(method, path string, in any) (Message, error) {
	var out struct{ Message Message }
	err := c.call(method, path, in, &out, 2*mib)
	if err == nil && out.Message.ID == "" {
		err = errors.New("the server did not return the message")
	}
	return out.Message, err
}

// Message returns one message.
func (c Chat) Message(room, id string) (Message, error) {
	return c.message("GET", messagePath(room, id), nil)
}

// Send posts an encrypted message. The same key sent twice makes one message.
func (c Chat) Send(room, ciphertext, replyTo, key string, attachments []string) (Message, error) {
	in := obj{"encoding": encoding, "body": ciphertext, "idempotency_key": key}
	if replyTo != "" {
		in["reply_to_id"] = replyTo
	}
	if len(attachments) > 0 {
		in["attachment_ids"] = attachments
	}
	return c.message("POST", roomPath(room)+"/messages", in)
}

// Edit replaces a message's ciphertext if it was last edited at expected (0: never).
func (c Chat) Edit(room, id, ciphertext string, expected int64) (Message, error) {
	return c.message("PATCH", messagePath(room, id), obj{"encoding": encoding, "body": ciphertext, "expected_edited_at": expected})
}

// Delete deletes a message for everyone.
func (c Chat) Delete(room, id string) error {
	return c.call("DELETE", messagePath(room, id), nil, nil, smallAnswer)
}

// React adds or removes the user's reaction.
func (c Chat) React(room, id, emoji string, on bool) error {
	path := messagePath(room, id) + "/reactions/" + esc(emoji)
	if on {
		return c.call("PUT", path, obj{}, nil, 512*kib)
	}
	return c.call("DELETE", path, nil, nil, 512*kib)
}

// MarkRead moves the user's read mark.
func (c Chat) MarkRead(room string, seq int64) error {
	return c.call("POST", roomPath(room)+"/read", obj{"seq": seq}, nil, smallAnswer)
}

// States returns the current revision of each message the user can still see.
func (c Chat) States(ids []string) ([]MessageState, error) {
	var all []MessageState
	for part := range slices.Chunk(ids, 50) {
		var out struct{ Messages []MessageState }
		if err := c.call("POST", "/api/v1/messages/state", obj{"ids": part}, &out, 512*kib); err != nil {
			return nil, err
		}
		all = append(all, out.Messages...)
	}
	return all, nil
}

// Upload stores an encrypted file in a room and returns its ID.
func (c Chat) Upload(room string, ciphertext []byte) (string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", "encrypted.bin")
	if err != nil {
		return "", err
	}
	_, _ = part.Write(ciphertext) // a bytes.Buffer does not fail
	if err := w.Close(); err != nil {
		return "", err
	}
	a, err := c.do(request{method: "POST", path: roomPath(room) + "/attachments?encrypted=1", body: &body,
		contentType: w.FormDataContentType(), limit: smallAnswer, timeout: fileTimeout})
	if err != nil {
		return "", err
	}
	if !a.ok() {
		return "", a.err("The file could not be uploaded")
	}
	var out struct {
		Attachment struct{ ID string }
		ID         string
	}
	if err := unmarshal(a.body, &out); err != nil {
		return "", err
	}
	if out.Attachment.ID == "" {
		out.Attachment.ID = out.ID
	}
	if out.Attachment.ID == "" {
		return "", errors.New("the server did not store the file")
	}
	return out.Attachment.ID, nil
}

// Download returns an attachment's ciphertext.
func (c Chat) Download(f crypto.File) ([]byte, error) {
	a, err := c.do(request{method: "GET", path: "/api/v1/attachments/" + esc(f.AttachmentID), limit: int64(f.CiphertextSize) + kib, timeout: fileTimeout})
	if err != nil {
		return nil, err
	}
	if !a.ok() {
		return nil, a.err("The file could not be downloaded")
	}
	return a.body, nil
}
