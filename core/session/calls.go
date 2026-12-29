package session

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Busnes-app/kymessages-desktop/core/api"
	"github.com/Busnes-app/kymessages-desktop/core/chat"
	"github.com/Busnes-app/kymessages-desktop/core/crypto"
)

// args is every argument any call takes.
type args struct {
	Server   string   `json:"server"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	Code     string   `json:"code"`
	Recovery bool     `json:"recovery"`
	Room     string   `json:"room"`
	Message  string   `json:"message"`
	Text     string   `json:"text"`
	Edited   int64    `json:"edited"`
	ReplyTo  string   `json:"reply_to"`
	Files    []string `json:"files"`
	Path     string   `json:"path"`
	Index    int      `json:"index"`
	Emoji    string   `json:"emoji"`
	On       bool     `json:"on"`
	Seq      int64    `json:"seq"`
	Name     string   `json:"name"`
	Topic    string   `json:"topic"`
	Private  bool     `json:"private"`
	Members  []string `json:"members"`
	User     string   `json:"user"`
	Query    string   `json:"query"`
	Key      string   `json:"key"`
	Reset    bool     `json:"reset"`

	Change crypto.PendingChange `json:"change"`
}

// Failure is an error as the UI gets it.
type Failure struct {
	Message string `json:"message"`
	// Code: "verify" (this device must be verified first), "signin" (the server wants a fresh
	// sign-in), "offline", "unchecked" (whether this device is verified could not be found out),
	// "nobody" (nobody else could read the message), "changed" (the edited message is not what it
	// was), or "".
	Code string `json:"code"`
	// Of a "changed" message: what it reads, if it can be read here, and what "edit" takes as
	// edited to replace that.
	Now    *string `json:"now,omitempty"`
	Edited int64   `json:"edited,omitempty"`
}

// Describe turns an error into what the UI shows.
func Describe(err error) Failure {
	f := Failure{Message: sentence(err.Error())}
	var refused *api.Error
	var net *api.NetworkError
	var unchecked *crypto.UncheckedError
	var nobody *crypto.NoReaderError
	var changed *chat.ChangedError
	switch {
	case errors.As(err, &changed):
		f.Code, f.Edited = "changed", changed.Edited
		if changed.Known {
			f.Now = &changed.Now
		}
	case errors.As(err, &nobody):
		f.Code = "nobody"
	case errors.Is(err, crypto.ErrNotVerified):
		f.Code = "verify"
	case errors.As(err, &refused) && refused.NeedsFreshSignIn():
		f.Code = "signin"
		f.Message = "The server wants a recent sign-in before this change. Sign out, sign in again and retry."
	case errors.As(err, &net):
		f.Code = "offline"
	case errors.As(err, &unchecked):
		f.Code = "unchecked"
	}
	return f
}

// sentence gives a Go error a capital and a full stop.
func sentence(s string) string {
	if s == "" {
		return "Something went wrong."
	}
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	if c := s[0]; c >= 'a' && c <= 'z' {
		s = string(c-32) + s[1:]
	}
	if !strings.ContainsAny(s[len(s)-1:], ".!?)") {
		s += "."
	}
	return s
}

// Call answers one call from the UI. It blocks; the caller runs it off the UI thread. It wipes raw.
func (a *App) Call(method string, raw []byte) (any, error) {
	var in args
	if len(raw) > 0 {
		err := json.Unmarshal(raw, &in)
		clear(raw) // it may hold a password or a recovery key
		if err != nil {
			return nil, fmt.Errorf("bad arguments for %s: %w", method, err)
		}
	}
	switch method {
	case "state":
		return a.State(), nil
	case "restore":
		return nil, a.Restore()
	case "demo":
		return nil, a.StartDemo()
	case "signOut":
		return nil, a.SignOut()
	case "checkServer":
		return a.checkServer(in)
	case "signIn":
		return a.signIn(in)
	case "mfa":
		return nil, a.signInMFA(in)
	case "cancelSignIn": // the user left the second step: forget the password it kept
		a.mu.Lock()
		a.mfa = nil
		a.mu.Unlock()
		return nil, nil
	case "pair":
		return nil, a.pair(in)
	}
	l, err := a.account()
	if err != nil {
		return nil, err
	}
	out, err := a.accountCall(l, method, in)
	if !a.isLive(l) {
		return nil, ErrSignedOut // the answer belongs to an account that is gone
	}
	return out, err
}

// --- Signing in to a self-hosted server ---

func (a *App) client(server, pin string) (*api.Client, error) {
	origin, ok := api.ParseOrigin(server)
	if Hosted && (api.IsKrotri(server) || api.IsKrotri(origin)) {
		return nil, ErrKrotri
	}
	if !ok {
		return nil, errors.New("enter your server's address, such as chat.example.com. It must use https")
	}
	return api.New(origin, pin)
}

// checkServer says how a server signs people in: "password", or "hosted" or "sso" for the ways
// this app cannot do (pairing still works for sso).
func (a *App) checkServer(in args) (any, error) {
	c, err := a.client(in.Server, "")
	if err != nil {
		return nil, err
	}
	s, err := c.Settings()
	if err != nil {
		return nil, err
	}
	method := "password"
	switch {
	case s.Hosted():
		method = "hosted"
	case s.SignInMode == "email" && in.Username != "":
		sso, err := c.UsesSSO(in.Username)
		if err != nil {
			return nil, err
		}
		if sso {
			method = "sso"
		}
	}
	return map[string]any{"server": c.Origin, "name": s.AppName, "method": method, "email": s.SignInMode == "email"}, nil
}

func (a *App) signIn(in args) (any, error) {
	a.flow.Lock()
	defer a.flow.Unlock()
	if _, err := a.account(); err == nil {
		return nil, errors.New("sign out first")
	}
	c, err := a.client(in.Server, "")
	if err != nil {
		return nil, err
	}
	if in.Username == "" || in.Password == "" {
		return nil, errors.New("enter your username and password")
	}
	got, token, err := c.SignIn(in.Username, in.Password)
	if err != nil {
		return nil, err
	}
	if token != "" {
		a.mu.Lock()
		a.mfa = &pendingMFA{c, token, in.Username, in.Password}
		a.mu.Unlock()
		return map[string]any{"mfa": true}, nil
	}
	return map[string]any{"mfa": false}, a.adopt(c, got)
}

func (a *App) signInMFA(in args) error {
	a.flow.Lock()
	defer a.flow.Unlock()
	a.mu.Lock()
	p := a.mfa
	a.mu.Unlock()
	if p == nil {
		return errors.New("start signing in again")
	}
	if strings.TrimSpace(in.Code) == "" {
		return errors.New("enter your verification code")
	}
	if p.token == "" {
		_, token, err := p.client.SignIn(p.username, p.password)
		if err != nil {
			return err
		}
		if token == "" {
			return errors.New("start signing in again")
		}
		p.token = token
	}
	got, err := p.client.SignInMFA(p.token, in.Code, in.Recovery)
	if err != nil {
		var refused *api.Error
		if errors.As(err, &refused) {
			p.token = "" // the server takes each token once, right code or wrong
		}
		return err
	}
	return a.adopt(p.client, got)
}

func (a *App) pair(in args) error {
	a.flow.Lock()
	defer a.flow.Unlock()
	if _, err := a.account(); err == nil {
		return errors.New("sign out first")
	}
	code, ok := api.ParsePairCode(in.Code)
	if !ok {
		return errors.New("this is not a pairing code. In the web app, open Settings, then Phones & apps, and copy the code from there")
	}
	c, err := a.client(code.Origin, code.Pin)
	if err != nil {
		return err
	}
	s, err := c.Settings()
	if err != nil {
		return err
	}
	if s.Hosted() {
		return ErrHosted
	}
	got, err := c.Pair(code, a.cfg.DeviceName)
	if err != nil {
		return err
	}
	return a.adopt(c, got)
}

// --- With an account ---

// Room is a room in the list.
type Room struct {
	api.Room
	Peer string `json:"peer,omitempty"`
	Last *Last  `json:"last,omitempty"`
}

// Last is what the list shows of a room's newest message.
type Last struct {
	Sender     string     `json:"sender"`
	SenderName string     `json:"sender_name"`
	Body       string     `json:"body"`
	State      chat.State `json:"state"`
	Created    int64      `json:"created"`
	Files      int        `json:"files"`
}

func (a *App) accountCall(l *account, method string, in args) (any, error) {
	c := l.chat
	switch method {
	case "rooms":
		rooms := []Room{}
		for _, r := range c.Rooms() {
			room := Room{Room: r, Peer: c.Peer(r.ID)}
			if m := c.Last(r.ID); m != nil {
				room.Last = &Last{m.SenderID, m.SenderName, m.Body, m.State, m.Created, len(m.Files)}
			}
			rooms = append(rooms, room)
		}
		newest := func(r Room) int64 {
			if r.Last == nil {
				return 0
			}
			return r.Last.Created
		}
		slices.SortStableFunc(rooms, func(a, b Room) int { return cmp.Compare(newest(b), newest(a)) })
		return rooms, nil
	case "open": // the room on screen, kept fresh; "" for none
		l.add(func(w *work) {
			w.open = in.Room
			if in.Room != "" {
				w.room[in.Room] = true
			}
		})
		return nil, nil
	case "messages":
		return c.Page(in.Room)
	case "refresh":
		l.add(func(w *work) { w.mail, w.rooms = true, true })
		return nil, nil
	case "older":
		return nil, c.Older(in.Room)
	case "read":
		if err := c.MarkRead(in.Room, in.Seq); err != nil {
			return nil, err
		}
		a.notify(l)
		return nil, nil
	case "send":
		m, err := l.send(in)
		return m, l.named(err)
	case "edit":
		m, err := c.Edit(in.Room, in.Message, in.Text, in.Edited)
		return m, l.named(err)
	case "delete":
		return nil, c.Delete(in.Room, in.Message)
	case "react":
		return nil, c.React(in.Room, in.Message, in.Emoji, in.On)
	case "saveFile":
		return a.saveFile(l, in)
	case "users":
		users, err := c.SyncUsers()
		if err != nil {
			return nil, err
		}
		others := slices.DeleteFunc(users, func(u api.User) bool { return u.ID == l.Account.ID })
		slices.SortFunc(others, func(a, b api.User) int { return cmp.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name())) })
		return others, nil
	case "createChannel":
		return c.CreateChannel(in.Name, in.Topic, in.Private, in.Members)
	case "openDM":
		return c.OpenDM(in.User)
	case "search":
		hits, err := c.Search(in.Query, 50)
		if hits == nil {
			hits = []chat.Hit{}
		}
		return hits, err
	case "contacts":
		return c.Contacts(in.Room)
	case "markVerified":
		return nil, l.crypto.MarkVerified(in.User, in.Key, in.On)
	}
	return a.cryptoCall(l, method, in)
}

// named says whose changed identity keeps everybody else from reading a message.
func (l *account) named(err error) error {
	var nobody *crypto.NoReaderError
	if !errors.As(err, &nobody) || nobody.Reason != crypto.ReaderChanged || len(nobody.Users) == 0 {
		return err
	}
	var names []string
	for _, id := range nobody.Users {
		name := id
		for _, u := range l.chat.Users() {
			if u.ID == id {
				name = u.Name()
			}
		}
		names = append(names, name)
	}
	return &namedError{nobody, "nobody else could read this: first accept the changed identity of " + strings.Join(names, ", ")}
}

type namedError struct {
	error
	text string
}

func (e *namedError) Error() string { return e.text }
func (e *namedError) Unwrap() error { return e.error }

func (l *account) send(in args) (any, error) {
	var files []chat.Upload
	limit := l.chat.MaxUpload()
	for _, path := range in.Files {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("%s cannot be read", filepath.Base(path))
		}
		if st.Size() > limit {
			return nil, fmt.Errorf("%s is too large. This server takes files up to %d MB", filepath.Base(path), limit>>20)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read", filepath.Base(path))
		}
		kind, _, _ := strings.Cut(mime.TypeByExtension(filepath.Ext(path)), ";")
		files = append(files, chat.Upload{Name: filepath.Base(path), MimeType: kind, Data: data})
	}
	return l.chat.Send(in.Room, in.Text, in.ReplyTo, files)
}

// saveFile writes a decrypted file where the user chose.
func (a *App) saveFile(l *account, in args) (any, error) {
	if !filepath.IsAbs(in.Path) {
		return nil, errors.New("choose where to save the file")
	}
	f, data, err := l.chat.Fetch(in.Room, in.Message, in.Index)
	if err != nil {
		return nil, err
	}
	if !a.isLive(l) {
		return nil, ErrSignedOut
	}
	// Written in place: a file portal gives access to this one path, not its folder.
	if err := os.WriteFile(in.Path, data, 0o600); err != nil {
		return nil, fmt.Errorf("%s could not be saved there", f.Name)
	}
	return map[string]string{"name": f.Name}, nil
}

func (a *App) cryptoCall(l *account, method string, in args) (any, error) {
	e := l.crypto
	changed := func(v any, err error) (any, error) {
		if err == nil {
			l.add(func(w *work) { w.mail, w.rooms, w.keys = true, true, true })
			a.emitFor(l, "crypto", nil)
		}
		return v, err
	}
	switch method {
	case "cryptoStatus":
		s, err := e.Status()
		if err != nil {
			return nil, err
		}
		again, err := e.Reregistered()
		if s.Problem != "" {
			s.Problem = sentence(s.Problem)
		}
		return map[string]any{"state": s.State, "device_id": s.DeviceID, "fingerprint": s.Fingerprint, "changes": append([]crypto.PendingChange{}, s.Pending...), "problem": s.Problem, "reregistered": again}, err
	case "dismissReregistered":
		return changed(nil, e.DismissReregistered())
	case "acceptChange":
		return changed(nil, e.AcceptChange(in.Change))
	case "cancelSetup":
		e.CancelSetup()
		return nil, nil
	}
	if l.demo {
		return nil, errors.New("the demo account is already set up")
	}
	switch method {
	case "setup": // shows the recovery key; confirmSetup publishes, once the user has saved it
		r, err := e.PrepareSetup(in.Reset)
		if err != nil {
			return nil, err
		}
		return map[string]string{"recovery_key": r.RecoveryKey}, nil
	case "confirmSetup":
		return changed(nil, e.ConfirmSetup())
	case "recover":
		n, err := e.Restore(in.Key)
		return changed(map[string]int{"restored": n}, err)
	case "offer":
		o, err := e.OfferVerification()
		if err != nil {
			return nil, err
		}
		l.mu.Lock()
		l.offer, l.peer = o, nil
		l.mu.Unlock()
		return o, nil
	case "pollOffer":
		o, _ := l.pairing()
		if o == nil {
			return nil, errors.New("start the verification again")
		}
		p, err := e.PollOffer(o)
		if err != nil || p == nil {
			return map[string]string{"code": ""}, err
		}
		l.mu.Lock()
		l.peer = p
		l.mu.Unlock()
		return p, nil
	case "approve":
		o, p := l.pairing()
		if o == nil || p == nil {
			return nil, errors.New("start the verification again")
		}
		// The user confirmed the code on screen; it must still be this peer's.
		if in.Code != p.Code {
			return nil, errors.New("the code changed. Start the verification again")
		}
		if err := e.Approve(o, p); err != nil {
			return nil, err
		}
		l.mu.Lock()
		if l.offer == o {
			l.offer, l.peer = nil, nil
		}
		l.approved = p.DeviceID
		l.mu.Unlock()
		return changed(nil, nil)
	case "pollApproved": // whether the approved device is verified by now
		l.mu.Lock()
		id := l.approved
		l.mu.Unlock()
		if id == "" {
			return nil, errors.New("start the verification again")
		}
		done, err := e.PeerVerified(id)
		return map[string]bool{"verified": done}, err
	case "cancelOffer":
		o, _ := l.pairing()
		l.mu.Lock()
		l.offer, l.peer = nil, nil
		l.mu.Unlock()
		if o == nil {
			return nil, nil
		}
		return nil, e.CancelOffer(o.PairingID)
	case "cancelJoin":
		l.mu.Lock()
		l.join = nil
		l.mu.Unlock()
		return nil, nil
	case "join":
		j, err := e.JoinVerification(in.Text)
		if err != nil {
			return nil, err
		}
		l.mu.Lock()
		l.join = j
		l.mu.Unlock()
		return j, nil
	case "finishJoin":
		l.mu.Lock()
		j := l.join
		l.mu.Unlock()
		if j == nil {
			return nil, errors.New("start the verification again")
		}
		done, n, err := e.FinishJoin(j)
		if err != nil || !done {
			return map[string]any{"done": false}, err
		}
		l.mu.Lock()
		l.join = nil
		l.mu.Unlock()
		return changed(map[string]any{"done": true, "restored": n}, nil)
	}
	return nil, fmt.Errorf("no such call: %s", method)
}

func (l *account) pairing() (*crypto.Offer, *crypto.Peer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.offer, l.peer
}
