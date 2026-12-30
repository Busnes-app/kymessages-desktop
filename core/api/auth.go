package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

const userAgent = "kymessages-desktop"

// Settings is what a server says about itself before sign-in.
type Settings struct {
	AppName    string          `json:"app_name"`
	AppURL     string          `json:"app_url"`
	SignInMode string          `json:"sign_in_mode"` // hosted, email or password
	SSO        bool            `json:"sso_enabled"`
	Captcha    string          `json:"captcha_provider"`
	Keyring    json.RawMessage `json:"keyring"`
}

// Hosted reports a server whose accounts sign in through the hosted service, with a keyring.
// Opening one with an ordinary session would skip the keyring, so this app does not.
func (s Settings) Hosted() bool {
	return s.SignInMode == "hosted" || (len(s.Keyring) > 0 && string(s.Keyring) != "null")
}

// Account is the signed-in user.
type Account struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	OrgID       string `json:"org_id"`
}

// SignedIn is a new session.
type SignedIn struct {
	Token   string
	Account Account
}

// Settings asks the server how it signs people in.
func (c *Client) Settings() (s Settings, err error) {
	err = c.call("GET", "/api/settings", nil, &s, smallAnswer)
	return s, err
}

// UsesSSO asks whether this address signs in with single sign-on instead of a password.
func (c *Client) UsesSSO(email string) (bool, error) {
	var out struct{ Method string }
	err := c.call("POST", "/api/auth/sign-in-route", map[string]string{"email": email}, &out, smallAnswer)
	var e *Error
	if errors.As(err, &e) && e.Status == 404 {
		s, err := c.Settings()
		return s.SSO || s.Hosted(), err
	}
	return out.Method == "sso", err
}

type authAnswer struct {
	Authenticated bool `json:"authenticated"`
	User          struct {
		Account
		MustChangePassword bool `json:"must_change_password"`
	} `json:"user"`
	MFARequired bool   `json:"mfa_required"`
	MFAToken    string `json:"mfa_token"`
}

// SignIn signs in with a local password. mfaToken is set when a second step is needed.
func (c *Client) SignIn(username, password string) (in SignedIn, mfaToken string, err error) {
	s, err := c.Settings()
	if err != nil {
		return in, "", err
	}
	if s.Hosted() {
		return in, "", errors.New("accounts on this server sign in through the hosted service")
	}
	body := map[string]string{"username": strings.TrimSpace(username), "password": password}
	switch s.Captcha {
	case "", "none":
	case "pow":
		var p powChallenge
		if err := c.call("GET", "/api/auth/pow-challenge", nil, &p, smallAnswer); err != nil {
			return in, "", err
		}
		if body["captcha_token"], err = p.solve(); err != nil {
			return in, "", err
		}
	default:
		return in, "", errors.New("this server asks for a browser check when you sign in. Pair this device from the web app instead")
	}
	return c.authenticate("/api/auth/login", body)
}

// SignInMFA finishes SignIn with an authenticator or single-use recovery code.
func (c *Client) SignInMFA(mfaToken, code string, recovery bool) (SignedIn, error) {
	path := "/api/auth/mfa/totp"
	if recovery {
		path = "/api/auth/mfa/recovery-code"
	}
	in, again, err := c.authenticate(path, map[string]string{"mfa_token": mfaToken, "code": strings.TrimSpace(code)})
	if err == nil && again != "" {
		err = errors.New("the server did not accept the code")
	}
	return in, err
}

func (c *Client) authenticate(path string, body map[string]string) (in SignedIn, mfaToken string, err error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return in, "", err
	}
	a, err := c.do(request{method: "POST", path: path, body: bytes.NewReader(raw), contentType: "application/json", limit: smallAnswer})
	if err != nil {
		return in, "", err
	}
	if !a.ok() {
		return in, "", a.err("Sign-in failed")
	}
	var out authAnswer
	if json.Unmarshal(a.body, &out) != nil {
		return in, "", errors.New("the server's sign-in answer cannot be read")
	}
	if out.MFARequired && out.MFAToken != "" {
		return in, out.MFAToken, nil
	}
	cookies := map[string]string{}
	for _, k := range (&http.Response{Header: a.header}).Cookies() {
		cookies[k.Name] = k.Value
	}
	in = SignedIn{cookies["__Host-ky_session"], out.User.Account}
	if in.Token == "" {
		in.Token = cookies["ky_session"]
	}
	if !out.Authenticated || in.Token == "" || !in.Account.complete() {
		return SignedIn{}, "", errors.New("the server did not complete the sign-in")
	}
	if out.User.MustChangePassword {
		_ = c.WithToken(in.Token).SignOut() // the server refuses this session everything else
		return SignedIn{}, "", errors.New("your account needs a new password. Sign in to the web app to choose one, then sign in here with it")
	}
	return in, "", nil
}

func (a *Account) complete() bool {
	if a.DisplayName == "" {
		a.DisplayName = a.Username
	}
	return a.ID != "" && a.Username != ""
}

// ErrOtherServer refuses a pairing code that is for another server, or another certificate, than the
// client is.
var ErrOtherServer = errors.New("this pairing code is for another server")

// Pair redeems a device-pairing code. The client must be for the code's origin and pin; for any
// other, nothing is sent.
func (c *Client) Pair(p PairCode, deviceName string) (SignedIn, error) {
	if c.Origin != p.Origin || c.Pin != p.Pin || c.held != p.Pin {
		return SignedIn{}, ErrOtherServer
	}
	var out struct {
		Paired bool   `json:"paired"`
		Token  string `json:"session_token"`
	}
	err := c.call("POST", "/api/devices/pair/verify", map[string]string{
		"secret": p.Secret, "device_name": deviceName, "platform": "linux"}, &out, smallAnswer)
	if err != nil {
		return SignedIn{}, err
	}
	if !out.Paired || out.Token == "" {
		return SignedIn{}, errors.New("the server did not confirm the pairing")
	}
	me, err := c.WithToken(out.Token).Me()
	return SignedIn{out.Token, me}, err
}

// Me returns the signed-in account.
func (c *Client) Me() (Account, error) {
	var out authAnswer
	if err := c.call("GET", "/api/auth/me", nil, &out, smallAnswer); err != nil {
		return Account{}, err
	}
	if !out.Authenticated || !out.User.complete() {
		e := &Error{Status: 401, Message: "This session has ended. Sign in again."}
		if c.OnRejected != nil {
			c.OnRejected(e)
		}
		return Account{}, e
	}
	return out.User.Account, nil
}

// Session is what the server says about a refused token.
type Session int

// What a session check can find. Unknown means it could not be asked, so nothing is thrown away.
const (
	SessionUnknown Session = iota
	SessionValid
	SessionEnded   // expired or not recognised: sign in again, local data stays
	SessionRevoked // removed on purpose: local data goes
)

// CheckSession asks a route that tells a revoked session from an expired one.
func (c *Client) CheckSession() Session {
	a, err := c.do(request{method: "GET", path: "/api/v1/suite/apps", limit: 512 * kib, quiet: true})
	switch {
	case err != nil:
		return SessionUnknown
	case a.ok():
		return SessionValid
	case a.status == 401 || a.status == 403:
		if code := a.err("").Code; code == "session_revoked" || code == "device_revoked" {
			return SessionRevoked
		}
		return SessionEnded
	}
	return SessionUnknown
}

// SignOut ends the session on the server.
func (c *Client) SignOut() error {
	a, err := c.do(request{method: "POST", path: "/api/auth/logout", body: strings.NewReader("{}"),
		contentType: "application/json", limit: smallAnswer, quiet: true})
	if err == nil && !a.ok() && a.status != 401 {
		err = a.err("")
	}
	return err
}

type powChallenge struct {
	Algorithm string `json:"algorithm"`
	Salt      string `json:"salt"`
	Challenge string `json:"challenge"`
	Number    int    `json:"number"`
	MaxNumber int    `json:"maxnumber"`
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

// solve finds the number the server hid. The cap stops a hostile server from pinning the CPU.
func (p powChallenge) solve() (string, error) {
	want, err := hex.DecodeString(p.Challenge)
	if err != nil || len(want) != sha256.Size || p.Algorithm != "SHA-256" || p.Salt == "" || len(p.Salt) > 128 ||
		p.MaxNumber < 1 || p.MaxNumber > 2_000_000 || p.Signature == "" || len(p.Signature) > 256 {
		return "", errors.New("the server's sign-in challenge is not valid")
	}
	buf := []byte(p.Salt)
	for n := 0; n <= p.MaxNumber; n++ {
		if sum := sha256.Sum256(strconv.AppendInt(buf, int64(n), 10)); bytes.Equal(sum[:], want) {
			p.Number = n
			raw, err := json.Marshal(p)
			return base64.StdEncoding.EncodeToString(raw), err
		}
	}
	return "", errors.New("the server's sign-in challenge has no answer")
}
