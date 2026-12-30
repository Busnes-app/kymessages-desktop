// Package demo is the offline demo: the real chat and encryption engines over a server that
// lives in this process's memory. It makes no request and writes nothing.
package demo

import (
	"fmt"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/memserver"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// UserID is the demo's own account.
const UserID = "demo-user"

// Demo is a running demo.
type Demo struct {
	Server chat.Server
	Crypto *crypto.Engine
	KV     store.KV
	chat   *memserver.Chat
}

// Watch tells f of each change on the demo server.
func (d *Demo) Watch(f func(room string)) { d.chat.Lock(func() { d.chat.Watch = f }) }

type person struct {
	*chat.Engine
	crypto *crypto.Engine
	kv     store.KV
}

// Start fills the demo with sample chats. appName names the app in them.
func Start(appName string) (*Demo, error) {
	keys := memserver.NewKeys()
	srv := memserver.NewChat(
		api.User{ID: UserID, Username: "demo", DisplayName: "Demo User", Role: "user"},
		api.User{ID: "demo-maya", Username: "maya", DisplayName: "Maya Chen", Role: "user"},
		api.User{ID: "demo-alex", Username: "alex", DisplayName: "Alex Rivera", Role: "user"},
		api.User{ID: "demo-jordan", Username: "jordan", DisplayName: "Jordan Patel", Role: "user"},
	)
	people := map[string]person{}
	for _, u := range srv.Users {
		kv := store.NewMemory()
		c, err := crypto.Open(u.ID, keys.As(u.ID), &store.Crypto{KV: kv})
		if err != nil {
			return nil, err
		}
		if err := c.PublishKeys(); err != nil {
			return nil, err
		}
		if _, err := c.Setup(false); err != nil {
			return nil, err
		}
		e, err := chat.Open(srv.As(u.ID), c, kv, func(string) {})
		if err != nil {
			return nil, err
		}
		people[u.ID] = person{e, c, kv}
	}
	me, maya, alex, jordan := people[UserID], people["demo-maya"], people["demo-alex"], people["demo-jordan"]

	now := time.Now()
	at := func(minutesAgo int) {
		srv.Lock(func() { srv.Now = func() time.Time { return now.Add(-time.Duration(minutesAgo) * time.Minute) } })
	}
	var failed error
	say := func(p person, room, replyTo string, minutesAgo int, text string, files ...chat.Upload) chat.Message {
		at(minutesAgo)
		m, err := p.Send(room, text, replyTo, files)
		if err != nil && failed == nil {
			failed = err
		}
		return m
	}
	all := []string{UserID, "demo-maya", "demo-alex", "demo-jordan"}
	general, err := maya.CreateChannel("general", "Team updates and encrypted coordination", false, all)
	if err != nil {
		return nil, err
	}
	design, err := maya.CreateChannel("product-design", "Mobile polish and accessibility checklists", false, all)
	if err != nil {
		return nil, err
	}
	dmMaya, err := me.OpenDM("demo-maya")
	if err != nil {
		return nil, err
	}
	dmAlex, err := me.OpenDM("demo-alex")
	if err != nil {
		return nil, err
	}

	say(maya, design.ID, "", 90, "Checked both light and dark themes, on a phone and on a wide window.")
	say(me, design.ID, "", 60, "Looks crisp! Nothing written in demo mode is saved to disk or uploaded.")
	say(alex, dmAlex.ID, "", 120, "All of these sample chats stay in memory. Closing the app forgets them.")
	hello := say(maya, general.ID, "", 42, fmt.Sprintf("Welcome to %s. This demo runs entirely on your device, with no network requests.", appName))
	say(alex, general.ID, hello.ID, 25, "Messages, replies and files work here as they do in a real account, so you can look around before signing in.")
	say(jordan, general.ID, "", 8, "The release checklist is green on phones and desktops. Notes attached.", chat.Upload{
		Name: "release-checklist.txt", MimeType: "text/plain", Data: []byte("Light theme: done\nDark theme: done\nPhone layout: done\nKeyboard only: done\n")})
	say(maya, dmMaya.ID, "", 15, "Hey! When you have a minute, open \"Verify keys\" above and compare the number with me.")
	say(maya, dmMaya.ID, "", 5, "Try searching for \"checklist\" to see search that never leaves your device.")
	if failed != nil {
		return nil, failed
	}
	// What the user has already seen.
	seen := srv.As(UserID)
	for room, seq := range map[string]int64{general.ID: 1, design.ID: 2, dmAlex.ID: 1, dmMaya.ID: 1} {
		if err := seen.MarkRead(room, seq); err != nil {
			return nil, err
		}
	}
	srv.Lock(func() { srv.Now = time.Now })
	for _, p := range people {
		if p.crypto != me.crypto {
			p.Close()
		}
	}
	return &Demo{Server: seen, Crypto: me.crypto, KV: me.kv, chat: srv}, nil
}
