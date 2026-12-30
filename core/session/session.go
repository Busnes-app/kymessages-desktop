// Package session is the app without its windows: it signs in and out, keeps one account
// connected, and answers the calls the UI makes (calls.go) with plain JSON values.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
	"github.com/Busnes-app/kymessages-desktop/core/demo"
	"github.com/Busnes-app/kymessages-desktop/core/store"
)

// Config is what the UI starts the app with.
type Config struct {
	AppID      string `json:"app_id"` // names its secret in the Secret Service
	AppName    string `json:"app_name"`
	DataDir    string `json:"data_dir"`
	DeviceName string `json:"device_name"`
	Vault      Vault  `json:"-"`
}

// ErrHosted refuses a server whose accounts sign in through the hosted service.
var ErrHosted = errors.New("this server uses hosted sign-in, which is not available on Linux yet")

// ErrKrotri refuses a Krotri address in the Krotri build's self-hosted sign-in, so that nobody types
// a Krotri password there.
var ErrKrotri = errors.New("this address belongs to Krotri, not to a self-hosted server. Never enter your Krotri password here. Go back and use Krotri Account")

// ErrSignedOut answers a call that needs an account.
var ErrSignedOut = errors.New("sign in first")

// App is the running app.
type App struct {
	cfg  Config
	emit func(event string, data any)

	flow sync.Mutex // one sign-in, sign-out or restore at a time
	// order keeps events in the order things happened: nothing about an account is said after
	// close, and no older state after a newer one. Taken before mu.
	order sync.Mutex
	// keyring is held from reading the vault to writing it. Taken before mu.
	keyring sync.Mutex

	mu      sync.Mutex // guards what follows; never held across a request
	live    *account
	expired *saved      // an account whose session ended but whose data is still here
	mfa     *pendingMFA // a sign-in waiting for its second step
	noVault bool        // the Secret Service cannot be used
	retire  []retirement
}

type pendingMFA struct {
	client             *api.Client
	token              string // "" once a wrong code has used it up
	username, password string // to ask for another, as each code entered costs one
}

// account is a signed-in account or the demo.
type account struct {
	saved
	demo      bool
	memory    bool // nothing about this account is written to disk
	client    *api.Client
	kv        store.KV
	crypto    *crypto.Engine
	chat      *chat.Engine
	stop      context.CancelFunc
	done      chan struct{}
	wake      chan struct{}
	work      work
	mu        sync.Mutex // guards the rest
	online    bool
	unread    int
	offer     *crypto.Offer
	peer      *crypto.Peer
	approved  string // the device last approved
	join      *crypto.Join
	rejection bool
}

// work is what the sync loop has to do next.
type work struct {
	mu    sync.Mutex
	mail  bool
	keys  bool // keys were restored: read the messages that waited for them
	rooms bool
	room  map[string]bool
	open  string // the room on screen
}

// New makes a signed-out app. emit is called from any goroutine.
func New(cfg Config, emit func(event string, data any)) *App {
	if cfg.Vault == nil {
		cfg.Vault = SecretService{Service: cfg.AppID}
	}
	if cfg.DeviceName = strings.TrimSpace(cfg.DeviceName); cfg.DeviceName == "" {
		cfg.DeviceName = "Linux"
	}
	return &App{cfg: cfg, emit: emit}
}

// State is what the UI shows about the account.
type State struct {
	Hosted   bool         `json:"hosted"`
	SignedIn bool         `json:"signed_in"`
	Demo     bool         `json:"demo"`
	Online   bool         `json:"online"`
	Server   string       `json:"server,omitempty"`
	Account  *api.Account `json:"account,omitempty"`
	// MemoryOnly: there is no usable Secret Service, so a sign-in lasts until the app closes.
	MemoryOnly bool `json:"memory_only"`
	// Expired names the account to sign in to again.
	Expired *Expired `json:"expired,omitempty"`
}

// Expired is an account whose session ended.
type Expired struct {
	Server   string `json:"server"`
	Username string `json:"username"`
}

// State reports the current state.
func (a *App) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := State{Hosted: Hosted, MemoryOnly: a.noVault}
	if a.expired != nil {
		s.Expired = &Expired{a.expired.Origin, a.expired.Account.Username}
	}
	if l := a.live; l != nil {
		l.mu.Lock()
		s.Online = l.online
		l.mu.Unlock()
		s.SignedIn, s.Demo, s.Server, s.Account = true, l.demo, l.Origin, &l.Account
		s.MemoryOnly = l.memory && !l.demo
	}
	return s
}

func (a *App) emitState() {
	a.order.Lock()
	defer a.order.Unlock()
	a.emit("state", a.State())
}

// emitFor emits an event about l, unless l has ended.
func (a *App) emitFor(l *account, event string, data any) {
	a.order.Lock()
	defer a.order.Unlock()
	if a.isLive(l) {
		a.emit(event, data)
	}
}

func (a *App) isLive(l *account) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.live == l
}

func (a *App) account() (*account, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.live == nil {
		return nil, ErrSignedOut
	}
	return a.live, nil
}

func (a *App) accountDir(origin, user string) string {
	sum := sha256.Sum256([]byte(origin + "\n" + user))
	return filepath.Join(a.cfg.DataDir, "accounts", hex.EncodeToString(sum[:16]))
}

// signedOut is an empty file beside the files of an account that signed out while the keyring refused.
// The keyring still has its session then, and nothing else says that it has ended.
func (a *App) signedOut(s *saved) string {
	return filepath.Join(a.accountDir(s.Origin, s.Account.ID), "signed-out")
}

// Restore opens the saved account, if there is one. It works offline.
func (a *App) Restore() error {
	a.flow.Lock()
	defer a.flow.Unlock()
	a.keyring.Lock()
	s, err := a.load()
	if s != nil {
		if _, gone := os.Stat(a.signedOut(s)); gone == nil {
			s.Token = "" // the server knows it no more, and would have the messages erased for it
		}
	}
	a.keyring.Unlock()
	a.mu.Lock()
	a.noVault = err != nil
	busy := a.live != nil
	if err == nil && s != nil && s.Token == "" {
		a.expired = s
	}
	a.mu.Unlock()
	defer a.emitState()
	if err != nil || s == nil || s.Token == "" || busy {
		return nil
	}
	kv, err := store.Open(a.accountDir(s.Origin, s.Account.ID), s.Key)
	if err != nil {
		return err
	}
	client, err := api.New(s.Origin, s.Pin)
	if err != nil {
		return err
	}
	return a.start(*s, client.WithToken(s.Token), kv, false)
}

// adopt starts a new session, keeping the account's local data if it was here before.
func (a *App) adopt(client *api.Client, in api.SignedIn) error {
	s := saved{Origin: client.Origin, Pin: client.Pin, Token: in.Token, Account: in.Account}
	kv, err := a.keep(&s)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.noVault, a.mfa = kv == nil, nil
	a.mu.Unlock()
	if kv == nil {
		return a.start(s, client.WithToken(s.Token), store.NewMemory(), true)
	}
	return a.start(s, client.WithToken(s.Token), kv, false)
}

// keep saves s with the key to its files, and opens them. Without a Secret Service there are none.
// Another account's files go only after one write has put s and the note of their device in the
// keyring. Until then that account stays as it was, so the app may end anywhere in between.
func (a *App) keep(s *saved) (store.KV, error) {
	a.keyring.Lock()
	defer a.keyring.Unlock()
	old, err := a.load()
	replaced := ""
	if err == nil {
		a.mu.Lock()
		before := slices.Clone(a.retire)
		a.mu.Unlock()
		if old != nil && old.sameAccount(s.Origin, s.Account.ID) && len(old.Key) == store.KeySize {
			s.Key = old.Key
		} else {
			// A folder left without its key can never be read again.
			if err = os.RemoveAll(a.accountDir(s.Origin, s.Account.ID)); err != nil {
				return nil, err
			}
			if s.Key, err = store.NewKey(); err != nil {
				return nil, err
			}
			if old != nil {
				var device string
				device, err = a.savedDevice(old)
				a.mu.Lock()
				a.addRetirement(retirement{old.Origin, old.Account.ID, device})
				a.mu.Unlock()
				replaced = a.accountDir(old.Origin, old.Account.ID)
			}
		}
		if err == nil {
			err = a.save(s)
		}
		if err != nil {
			// The old account is still the saved one, and its device is still in use.
			a.mu.Lock()
			a.retire = before
			a.mu.Unlock()
		}
	}
	if err != nil {
		return nil, nil
	}
	if replaced != "" {
		if err := os.RemoveAll(replaced); err != nil {
			return nil, err
		}
	}
	if err := os.Remove(a.signedOut(s)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return store.Open(a.accountDir(s.Origin, s.Account.ID), s.Key)
}

func (a *App) start(s saved, client *api.Client, kv store.KV, memory bool) error {
	l := &account{saved: s, client: client, kv: kv, memory: memory}
	client.OnRejected = func(*api.Error) { l.rejected() }
	var err error
	if l.crypto, err = crypto.Open(s.Account.ID, api.Keys{Client: client}, &store.Crypto{KV: kv}); err != nil {
		return err
	}
	return a.run(l, api.Chat{Client: client})
}

// StartDemo opens the offline demo.
func (a *App) StartDemo() error {
	a.flow.Lock()
	defer a.flow.Unlock()
	if _, err := a.account(); err == nil {
		return errors.New("sign out first")
	}
	d, err := demo.Start(a.cfg.AppName)
	if err != nil {
		return err
	}
	l := &account{demo: true, memory: true, kv: d.KV, crypto: d.Crypto,
		saved: saved{Account: api.Account{ID: demo.UserID, Username: "demo", DisplayName: "Demo User", Role: "user"}}}
	if err := a.run(l, d.Server); err != nil {
		return err
	}
	d.Watch(func(room string) {
		l.add(func(w *work) { w.rooms = true; w.room[room] = true })
	})
	return nil
}

func (a *App) run(l *account, server chat.Server) error {
	l.wake = make(chan struct{}, 1)
	l.done = make(chan struct{})
	l.work.room = map[string]bool{}
	l.unread = -1
	var err error
	l.chat, err = chat.Open(server, l.crypto, l.kv, func(room string) {
		if room == "" {
			a.emitFor(l, "rooms", nil)
		} else {
			a.emitFor(l, "messages", map[string]string{"room": room})
		}
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.stop = cancel
	a.mu.Lock()
	a.live, a.expired, a.mfa = l, nil, nil
	a.mu.Unlock()
	a.emitState()
	go a.loop(ctx, l)
	return nil
}

// close ends the running account without touching its data.
func (a *App) close() *account {
	a.order.Lock()
	a.mu.Lock()
	l := a.live
	a.live = nil
	a.mu.Unlock()
	a.order.Unlock()
	if l == nil {
		return nil
	}
	l.stop()
	l.chat.Close()
	if l.client != nil {
		l.client.Close()
	}
	select {
	case <-l.done:
	case <-time.After(5 * time.Second): // a request under way ends on its own, and can write nothing
	}
	return l
}

// SignOut ends the session, removes this device from the account and erases its data.
func (a *App) SignOut() error {
	a.flow.Lock()
	defer a.flow.Unlock()
	l, err := a.account()
	if err != nil {
		return a.forgetExpired()
	}
	removed := true
	if !l.demo {
		// Signing out must work offline too. What it cannot finish is noted.
		removed = l.crypto.DeleteDevice() == nil
		_ = l.client.SignOut()
	}
	a.close()
	defer a.emitState()
	err = a.erase(l, removed)
	if err != nil && !l.memory {
		// The keyring still has the session, which may have ended.
		_ = os.WriteFile(a.signedOut(&l.saved), nil, 0o600)
	}
	return err
}

// erase removes what is kept of l, which has ended. Unless its device was removed from the account,
// that is noted first, outside of what is erased, for the account's next verified device here. If that
// cannot be saved, nothing is removed (see forget).
func (a *App) erase(l *account, removed bool) error {
	if l.demo {
		return l.kv.Clear()
	}
	a.keyring.Lock()
	defer a.keyring.Unlock()
	device := ""
	if !removed {
		device = l.crypto.DeviceID()
	}
	if !l.memory {
		return a.forget(l.saved, device)
	}
	if !removed {
		a.mu.Lock()
		a.addRetirement(retirement{l.Origin, l.Account.ID, device})
		a.mu.Unlock()
		if s, err := a.load(); err == nil { // the Secret Service may be back
			_ = a.save(s)
		}
	}
	return l.kv.Clear()
}

// forgetExpired erases an account whose session had already ended.
func (a *App) forgetExpired() error {
	a.mu.Lock()
	s := a.expired
	a.mu.Unlock()
	if s == nil {
		return ErrSignedOut
	}
	defer a.emitState()
	a.keyring.Lock()
	defer a.keyring.Unlock()
	device, err := a.savedDevice(s)
	if err != nil {
		return err
	}
	return a.forget(*s, device)
}

// Quit stops the account and keeps its data.
func (a *App) Quit() {
	a.flow.Lock()
	defer a.flow.Unlock()
	a.close()
}

func (l *account) add(f func(*work)) {
	l.work.mu.Lock()
	f(&l.work)
	l.work.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *account) rejected() {
	l.mu.Lock()
	l.rejection = true
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// endIfRejected asks the server what a refused token means, and acts on it: a revoked session
// loses its local data, an expired one keeps it for the next sign-in, anything else changes
// nothing.
func (a *App) endIfRejected(l *account) (ended bool) {
	l.mu.Lock()
	asked := l.rejection
	l.rejection = false
	l.mu.Unlock()
	if !asked || l.demo {
		return false
	}
	verdict := l.client.CheckSession()
	if verdict != api.SessionEnded && verdict != api.SessionRevoked {
		return false
	}
	go a.end(l, verdict) // close waits for the loop this runs in
	return true
}

// end ends l, whose session the server ended or revoked.
func (a *App) end(l *account, verdict api.Session) {
	a.flow.Lock()
	defer a.flow.Unlock()
	if now, err := a.account(); err != nil || now != l {
		return
	}
	a.close()
	defer a.emitState()
	if verdict == api.SessionRevoked {
		if err := a.erase(l, false); err != nil {
			a.emit("ended", "This device was signed out from another device. "+Describe(err).Message)
		} else {
			a.emit("ended", "This device was signed out from another device, so its messages were removed.")
		}
		return
	}
	s := l.saved
	s.Token = ""
	if !l.memory {
		a.keyring.Lock()
		_ = a.save(&s) // if this fails, the next start finds the session ended once more
		a.keyring.Unlock()
		a.mu.Lock()
		a.expired = &s
		a.mu.Unlock()
	}
	a.emit("ended", "Your session ended. Sign in again to continue.")
}

const pollEvery = 60 * time.Second

// retryFirst is the wait after a failure, doubled up to pollEvery while it lasts. Tests shorten it.
var retryFirst = 5 * time.Second

// loop keeps the account in step: it syncs when the server says something changed, and once a
// minute in case it did not. After a failure it tries what is left again sooner.
func (a *App) loop(ctx context.Context, l *account) {
	defer close(l.done)
	all := func(w *work) { w.mail, w.rooms = true, true }
	l.add(all)
	if !l.demo {
		go l.listen(ctx, all)
	}
	published := l.demo
	said := "" // the last error shown, so that a lasting one is not shown again and again
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	wait := retryFirst
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			l.add(all)
			continue
		case <-again:
		case <-l.wake:
		}
		err := a.step(ctx, l, &published)
		if err == nil {
			again, wait = nil, retryFirst
		} else {
			again, wait = time.After(wait), min(2*wait, pollEvery)
		}
		if ctx.Err() != nil || a.endIfRejected(l) {
			return
		}
		var net *api.NetworkError
		l.setOnline(a, !errors.As(err, &net))
		text := ""
		if err != nil && !errors.As(err, &net) {
			text = Describe(err).Message
		}
		if text != "" && text != said {
			a.emitFor(l, "error", text)
		}
		said = text
	}
}

func (l *account) setOnline(a *App, on bool) {
	l.mu.Lock()
	changed := l.online != on
	l.online = on
	l.mu.Unlock()
	if changed {
		a.emitState()
	}
}

func (l *account) listen(ctx context.Context, all func(*work)) {
	wait := 2 * time.Second
	for ctx.Err() == nil {
		began := time.Now()
		_ = l.client.Listen(ctx, func() { l.add(all) }, func(ev api.Event) {
			l.add(func(w *work) {
				switch ev.Type {
				case "to_device":
					w.mail = true
				case "typing":
				case "message.new", "message.edit", "message.delete", "reaction.set":
					w.rooms = true
					if ev.RoomID != "" {
						w.room[ev.RoomID] = true
					}
				default:
					w.rooms = true
				}
			})
		})
		if time.Since(began) > time.Minute {
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}

// take empties the work, except for the room on screen, and returns it.
func (l *account) take() (mail, keys, rooms bool, dirty map[string]bool, open string) {
	w := &l.work
	w.mu.Lock()
	defer w.mu.Unlock()
	mail, keys, rooms, dirty, open = w.mail, w.keys, w.rooms, w.room, w.open
	w.mail, w.keys, w.rooms, w.room = false, false, false, map[string]bool{}
	return mail, keys, rooms, dirty, open
}

// step does the work collected since the last one. What it could not do goes back for the next,
// without waking the loop.
func (a *App) step(ctx context.Context, l *account, published *bool) (err error) {
	mail, keys, rooms, dirty, open := l.take()
	defer func() {
		w := &l.work
		w.mu.Lock()
		defer w.mu.Unlock()
		w.mail, w.keys, w.rooms = w.mail || mail, w.keys || keys, w.rooms || rooms
		for id := range dirty {
			w.room[id] = true
		}
	}()
	if !*published {
		if err := l.crypto.PublishKeys(); err != nil {
			return err
		}
		*published = true
		resumed, err := l.crypto.ResumeAdoption()
		keys = keys || resumed
		if err != nil {
			a.emitFor(l, "error", Describe(err).Message)
		}
		a.emitFor(l, "crypto", nil)
	}
	err = a.finishRetirements(l)
	if mail {
		rerr := l.chat.Receive()
		mail = rerr != nil
		err = errors.Join(err, rerr)
	}
	if keys {
		rerr := l.chat.Retry()
		keys = rerr != nil
		err = errors.Join(err, rerr)
	}
	if rooms {
		if serr := l.chat.SyncRooms(); serr != nil {
			return errors.Join(err, serr)
		}
		rooms = false
		if len(l.chat.Users()) == 0 {
			_, uerr := l.chat.SyncUsers()
			rooms = uerr != nil
			err = errors.Join(err, uerr)
		}
		for _, id := range l.chat.Behind() {
			dirty[id] = true
		}
		if open != "" {
			dirty[open] = true
		}
	}
	for id := range dirty {
		if ctx.Err() != nil {
			return nil
		}
		serr := l.chat.Sync(id)
		var refused *api.Error
		var net *api.NetworkError
		if serr == nil || (errors.As(serr, &refused) && refused.Status == 404) { // the room went away meanwhile
			delete(dirty, id)
			continue
		}
		err = errors.Join(err, serr)
		if errors.As(serr, &net) {
			return err
		}
	}
	a.notify(l)
	if n, berr := l.crypto.FlushBackup(); berr != nil && n == 0 {
		err = errors.Join(err, berr)
	}
	return err
}

// notify tells the UI how many messages are unread, and nothing about them.
func (a *App) notify(l *account) {
	n := l.chat.Unread()
	l.mu.Lock()
	before := l.unread
	l.unread = n
	l.mu.Unlock()
	if n != before {
		a.emitFor(l, "unread", map[string]any{"count": n, "new": before >= 0 && n > before})
	}
}
