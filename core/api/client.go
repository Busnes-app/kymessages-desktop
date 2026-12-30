// Package api is the HTTP and WebSocket client for a KyMessages server. Every connection goes
// through one place, which holds the suite's TLS floor: system CAs, TLS 1.2 or later, RSA keys of
// 2048 bits and EC keys of 256 bits or more, SHA-2 signatures, no redirects, and bounded answers.
package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	kib = 1 << 10
	mib = 1 << 20

	smallAnswer = 64 * kib
	callTimeout = 30 * time.Second
	fileTimeout = 5 * time.Minute
)

// Error is a server's refusal.
type Error struct {
	Status  int
	Code    string // the server's machine-readable reason, or ""
	Message string // safe to show
}

func (e *Error) Error() string { return e.Message }

// NeedsFreshSignIn reports that the server wants a recent sign-in before this change.
func (e *Error) NeedsFreshSignIn() bool {
	return e.Status == http.StatusForbidden && e.Code == "reauthentication_required"
}

// Client talks to one server, with a session token once signed in.
type Client struct {
	Origin string
	Pin    string
	held   string // the pin that connections are held to: Pin as New got it
	token  string
	http   *http.Client
	tls    *tls.Config
	// OnRejected is called when the server refuses the session token (401, or 403 other than a
	// request for a fresh sign-in).
	OnRejected func(*Error)
}

// New makes a client for a canonical origin (see ParseOrigin). pin is "" or a leaf pin.
func New(origin, pin string) (*Client, error) {
	if canonical, ok := ParseOrigin(origin); !ok || canonical != origin {
		return nil, errors.New("enter a valid https:// server address")
	}
	if pin != "" && !validPin(pin) {
		return nil, errors.New("the certificate pin is not valid")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, VerifyConnection: func(cs tls.ConnectionState) error {
		return checkChains(cs.VerifiedChains, pin)
	}}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSClientConfig:       cfg,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	}
	return &Client{Origin: origin, Pin: pin, held: pin, tls: cfg, http: &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// WithToken returns the same client signed in with a session token.
func (c *Client) WithToken(token string) *Client {
	d := *c
	d.token = token
	return &d
}

// Close drops idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

var pinShape = regexp.MustCompile(`^sha256/[A-Za-z0-9+/]{43}=$`)

func validPin(p string) bool { return pinShape.MatchString(p) }

// checkChains takes the connection if one verified chain meets the floor and the pin.
func checkChains(chains [][]*x509.Certificate, pin string) error {
	err := errors.New("the server sent no trusted certificate")
	for _, chain := range chains {
		if len(chain) == 0 {
			continue
		}
		if err = checkFloor(chain); err != nil {
			continue
		}
		if pin == "" {
			return nil
		}
		want, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(pin, "sha256/"))
		sum := sha256.Sum256(chain[0].Raw)
		if subtle.ConstantTimeCompare(sum[:], want) == 1 {
			return nil
		}
		err = errors.New("the server's certificate is not the one its pairing code named")
	}
	return err
}

func checkFloor(chain []*x509.Certificate) error {
	for i, cert := range chain {
		weak := func(what string) error {
			return fmt.Errorf("refusing certificate %q: %s", cert.Subject.CommonName, what)
		}
		switch k := cert.PublicKey.(type) {
		case *rsa.PublicKey:
			if k.N.BitLen() < 2048 {
				return weak(fmt.Sprintf("RSA key of %d bits", k.N.BitLen()))
			}
		case *ecdsa.PublicKey:
			if k.Curve.Params().BitSize < 256 {
				return weak(fmt.Sprintf("elliptic-curve key of %d bits", k.Curve.Params().BitSize))
			}
		default:
			return weak("key type the certificate floor does not measure")
		}
		// A root's own signature proves nothing, so only the chain below it is measured.
		if i == len(chain)-1 && bytes.Equal(cert.RawSubject, cert.RawIssuer) {
			continue
		}
		switch cert.SignatureAlgorithm {
		case x509.SHA256WithRSA, x509.SHA384WithRSA, x509.SHA512WithRSA,
			x509.SHA256WithRSAPSS, x509.SHA384WithRSAPSS, x509.SHA512WithRSAPSS,
			x509.ECDSAWithSHA256, x509.ECDSAWithSHA384, x509.ECDSAWithSHA512:
		default:
			return weak("signature " + cert.SignatureAlgorithm.String())
		}
	}
	return nil
}

type request struct {
	method, path string
	body         io.Reader
	contentType  string
	limit        int64
	timeout      time.Duration
	quiet        bool // do not report a rejected session
}

type answer struct {
	status int
	body   []byte
	header http.Header
}

func (c *Client) do(r request) (answer, error) {
	if !strings.HasPrefix(r.path, "/") || strings.HasPrefix(r.path, "//") {
		return answer{}, errors.New("not a path on this server")
	}
	if r.timeout == 0 {
		r.timeout = callTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.method, c.Origin+r.path, r.body)
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return answer{}, unreachable(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, r.limit+1))
	if err != nil {
		return answer{}, unreachable(err)
	}
	if int64(len(body)) > r.limit {
		return answer{}, errors.New("the server's answer is too large")
	}
	a := answer{resp.StatusCode, body, resp.Header}
	if c.token != "" && !r.quiet && c.OnRejected != nil && (a.status == 401 || a.status == 403) {
		if e := a.err(""); a.status == 401 || !e.NeedsFreshSignIn() {
			c.OnRejected(e)
		}
	}
	return a, nil
}

// NetworkError is a failure to reach the server at all.
type NetworkError struct{ cause error }

func (e *NetworkError) Error() string {
	var ce *tls.CertificateVerificationError
	switch {
	case errors.As(e.cause, &ce):
		return "The server's certificate could not be trusted: " + ce.Err.Error()
	case strings.Contains(e.cause.Error(), "certificate"):
		return "The server's certificate could not be trusted: " + e.cause.Error()
	}
	return "Could not reach the server. Check your connection."
}

func (e *NetworkError) Unwrap() error { return e.cause }

func unreachable(err error) error { return &NetworkError{err} }

func (a answer) ok() bool { return a.status >= 200 && a.status < 300 }

// err reads the server's {"error","code"} answer. Its text is shown, so its length is bounded.
func (a answer) err(fallback string) *Error {
	var b struct {
		Error string `json:"error"`
		Code  string `json:"code"`
		Step  bool   `json:"step_up_required"`
	}
	_ = json.Unmarshal(a.body, &b)
	e := &Error{Status: a.status, Message: strings.TrimSpace(b.Error)}
	if len(b.Code) <= 64 {
		e.Code = b.Code
	}
	if b.Step {
		e.Code = "reauthentication_required"
	}
	if e.Message == "" || len(e.Message) > 240 {
		if fallback == "" {
			fallback = "The server refused the request"
		}
		e.Message = fallback + " (" + strconv.Itoa(a.status) + ")"
	}
	return e
}

// call sends in as JSON and reads the answer into out (nil: ignored).
func (c *Client) call(method, path string, in, out any, limit int64) error {
	r := request{method: method, path: path, limit: limit}
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		r.body, r.contentType = bytes.NewReader(raw), "application/json"
	}
	a, err := c.do(r)
	if err != nil {
		return err
	}
	if !a.ok() {
		return a.err("")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(a.body, out); err != nil {
		return fmt.Errorf("the server's answer cannot be read: %w", err)
	}
	return nil
}
