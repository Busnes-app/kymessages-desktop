package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"chat.example.com":           "https://chat.example.com",
		" https://Chat.Example.com/": "https://chat.example.com",
		"https://chat.example.com.":  "https://chat.example.com",
		"chat.example.com:8443":      "https://chat.example.com:8443",
		"https://[2001:DB8:0:0::1]":  "https://[2001:db8::1]",
		"https://192.0.2.7":          "https://192.0.2.7",
		"https://chat.123":           "https://chat.123",
	} {
		if got, ok := ParseOrigin(in); !ok || got != want {
			t.Errorf("%q: %q, %v", in, got, ok)
		}
	}
	bad := []string{"", "ftp://a", "https://a/b", "https://a?x", "https://a#x", "https://a#", "https://u@a", "https://a:0", "https://a:99999",
		"https://a:", "https://127.1", "https://0x7f.0.0.1", "https://2130706433", "https://[::ffff:1.2.3.4]", "https://[fe80::1%25eth0]",
		"https://bücher.example", "https://a_b.example", "https://-a.example", "javascript:alert(1)", strings.Repeat("a", 600)}
	if !loopbackHTTP {
		bad = append(bad, "http://127.0.0.1:8080", "http://localhost")
	}
	for _, in := range append(bad, "http://chat.example.com") {
		if got, ok := ParseOrigin(in); ok {
			t.Errorf("%q was taken as %q", in, got)
		}
	}
}

func TestIsKrotri(t *testing.T) {
	hosted := []string{"krotri.app", "KROTRI.APP", "krotri.app.", "krotri.app..", " chat.krotri.app ", "id.krotri.app:443", "https://chat.krotri.app/login?x#y",
		"http://a.b.krotri.app", "https://me:secret@chat.krotri.app", "a@b@krotri.app", "//krotri.app", "https:\\\\krotri.app", "krotri%2eapp",
		"chat.krotri\u3002app", "krotri\uff61app", "ｋｒｏｔｒｉ．ａｐｐ", "krotri\u200b.app", "\u212arotri.app", "krotr\u0130.app", "https://krotri.app:x"}
	for _, in := range hosted {
		if !IsKrotri(in) {
			t.Errorf("%q was not recognised", in)
		}
		// Whatever ParseOrigin accepts is recognised in its canonical form too.
		if origin, ok := ParseOrigin(in); ok && !IsKrotri(origin) {
			t.Errorf("%q became %q", in, origin)
		}
	}
	// Somebody else's names.
	for _, in := range []string{"", "chat.example.com", "notkrotri.app", "krotri.app.example.com", "krotri-app.com", "krotri.apps", "krotri.com", "krotriapp",
		"https://krotri.app@chat.example.com", "https://chat.example.com/krotri.app", "https://chat.example.com?krotri.app", "xn--krtri-kye.app",
		"kr\u043etri.app", "k\u0433otri.app"} {
		if IsKrotri(in) {
			t.Errorf("%q was taken for Krotri", in)
		}
	}
	// Foreign letters and dots are never an address here, so none of these can be reached at all.
	for _, in := range []string{"kr\u043etri.app", "k\u0433otri.app", "ｋｒｏｔｒｉ．ａｐｐ", "krotri\u3002app", "krotri%2eapp", "krotri\u200b.app"} {
		if origin, ok := ParseOrigin(in); ok {
			t.Errorf("%q was taken as %q", in, origin)
		}
	}
}

func TestParsePairCode(t *testing.T) {
	secret, pin := strings.Repeat("0a", 24), "sha256/"+base64.StdEncoding.EncodeToString(make([]byte, 32))
	qr := `{"action":"ky_pair","app_name":"X","app_url":"https://chat.example.com","secret":"` + secret + `","expires":1700000000}`
	if p, ok := ParsePairCode(qr); !ok || p.Origin != "https://chat.example.com" || p.Secret != secret || p.Expires.Unix() != 1700000000 {
		t.Errorf("QR payload: %+v, %v", p, ok)
	}
	link := "kymessages://pair?host=https%3A%2F%2Fchat.example.com&secret=" + secret
	if p, ok := ParsePairCode(link + "&pin=" + strings.NewReplacer("+", "%2B", "=", "%3D").Replace(pin)); !ok || p.Pin != pin {
		t.Errorf("link: %+v, %v", p, ok)
	}
	for _, bad := range []string{"", "{}", strings.Replace(qr, "ky_pair", "other", 1), strings.Replace(qr, `"action"`, `"extra":1,"action"`, 1),
		strings.Replace(qr, "https:", "http:", 1), strings.Replace(qr, "0a0a", "0A0A", 1), qr + "{}", qr + "}", qr + "]", strings.Replace(qr, "1700000000", "-1", 1),
		link + "&secret=" + secret, link + "&x=1", link + "&pin=x", link + "&pin=", strings.Replace(link, "//pair", "//other", 1), link + "#f"} {
		if _, ok := ParsePairCode(bad); ok {
			t.Errorf("taken: %s", bad)
		}
	}
}

// server starts a TLS server that c trusts, as if a system CA had signed it.
func server(t *testing.T, h http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cert := selfSigned(t, key, &key.PublicKey, x509.ECDSAWithSHA256)
	s := httptest.NewUnstartedServer(h)
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert.Raw}, PrivateKey: key}}}
	s.StartTLS()
	t.Cleanup(s.Close)
	c, err := New(s.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	c.tls.RootCAs = x509.NewCertPool()
	c.tls.RootCAs.AddCert(cert)
	return s, c
}

// A pairing code's secret goes only to the server the code names, over connections held to its pin.
func TestPairingStaysWithTheCodesServer(t *testing.T) {
	var asked []string
	s, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/api/devices/pair/verify":
			_, _ = w.Write([]byte(`{"paired":true,"session_token":"tok"}`))
		case "/api/auth/me":
			_, _ = w.Write([]byte(`{"authenticated":true,"user":{"id":"u","username":"n"}}`))
		}
	})
	sum := sha256.Sum256(s.Certificate().Raw)
	pin := "sha256/" + base64.StdEncoding.EncodeToString(sum[:])
	other := "sha256/" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	pinned, err := New(s.URL, pin)
	if err != nil {
		t.Fatal(err)
	}
	pinned.tls.RootCAs = c.tls.RootCAs
	relabelled := *c // says it has the pin, but its connections are not held to it
	relabelled.Pin = pin
	secret := strings.Repeat("0a", 24)
	for name, x := range map[string]struct {
		client      *Client
		origin, pin string
	}{
		"another origin":           {c, "https://chat.example.com", ""},
		"another origin, same pin": {pinned, "https://chat.example.com", pin},
		"no pin":                   {c, s.URL, pin},
		"another pin":              {pinned, s.URL, other},
		"a pin the code lacks":     {pinned, s.URL, ""},
		"a pin that is not used":   {&relabelled, s.URL, pin},
	} {
		asked = nil
		in, err := x.client.Pair(PairCode{Origin: x.origin, Pin: x.pin, Secret: secret}, "test")
		if !errors.Is(err, ErrOtherServer) || in.Token != "" || len(asked) != 0 {
			t.Errorf("%s: %+v, %v, asked for %v", name, in, err, asked)
		}
	}
	for pin, client := range map[string]*Client{"": c, pin: pinned} {
		if in, err := client.Pair(PairCode{Origin: s.URL, Pin: pin, Secret: secret}, "test"); err != nil || in.Token != "tok" || in.Account.ID != "u" {
			t.Errorf("the code's own server, pin %q: %+v, %v", pin, in, err)
		}
	}
}

func selfSigned(t *testing.T, priv, pub any, alg x509.SignatureAlgorithm) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, SignatureAlgorithm: alg, DNSNames: []string{"localhost"}}
	tmpl.IPAddresses = append(tmpl.IPAddresses, []byte{127, 0, 0, 1})
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c
}

func TestCertificateFloorAndPin(t *testing.T) {
	leafOf := func(c *x509.Certificate) []*x509.Certificate { // as a leaf, its signature is measured
		root := *c
		d := *c
		d.RawIssuer = []byte("someone else")
		return []*x509.Certificate{&d, &root}
	}
	p256, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	p224, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	rsa2048, _ := rsa.GenerateKey(rand.Reader, 2048)
	good := selfSigned(t, p256, &p256.PublicKey, x509.ECDSAWithSHA256)
	small := *selfSigned(t, rsa2048, &rsa2048.PublicKey, x509.SHA256WithRSA)
	small.PublicKey = &rsa.PublicKey{N: new(big.Int).Rsh(rsa2048.N, 1024), E: 65537}
	sha1 := *good
	sha1.SignatureAlgorithm = x509.ECDSAWithSHA1
	for name, c := range map[string]struct {
		cert *x509.Certificate
		ok   bool
	}{
		"P-256": {good, true}, "RSA 2048": {selfSigned(t, rsa2048, &rsa2048.PublicKey, x509.SHA384WithRSA), true},
		"P-224": {selfSigned(t, p224, &p224.PublicKey, x509.ECDSAWithSHA256), false}, "RSA 1024": {&small, false}, "SHA-1": {&sha1, false},
	} {
		if err := checkFloor(leafOf(c.cert)); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	sum := sha256.Sum256(good.Raw)
	pin := "sha256/" + base64.StdEncoding.EncodeToString(sum[:])
	if err := checkChains([][]*x509.Certificate{{good}}, pin); err != nil {
		t.Error(err)
	}
	sum[0] ^= 1
	if checkChains([][]*x509.Certificate{{good}}, "sha256/"+base64.StdEncoding.EncodeToString(sum[:])) == nil || checkChains(nil, "") == nil {
		t.Error("a wrong pin or an empty chain was taken")
	}
}

func TestClientRefusesUntrustedAndRedirectsAndFloods(t *testing.T) {
	var sawToken string
	s, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/settings":
			http.Redirect(w, r, "/api/auth/me", http.StatusFound)
		case "/api/auth/me":
			sawToken = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"authenticated":true,"user":{"id":"u","username":"n"}}`))
		case "/api/v1/users":
			_, _ = w.Write([]byte(strings.Repeat(" ", 3<<20)))
		}
	})
	if _, err := c.Settings(); err == nil || sawToken != "" {
		t.Errorf("followed a redirect: %v", err)
	}
	me, err := c.WithToken("secret").Me()
	if err != nil || me.DisplayName != "n" || sawToken != "Bearer secret" {
		t.Errorf("%+v, %v", me, err)
	}
	if err := c.call("GET", "/api/v1/users", nil, &struct{}{}, 2<<20); err == nil {
		t.Error("read an endless answer")
	}
	stranger, _ := New(s.URL, "")
	var net *NetworkError
	if _, err := stranger.Settings(); !errors.As(err, &net) || !strings.Contains(err.Error(), "trusted") {
		t.Errorf("an unknown CA: %v", err)
	}
}

func TestSignInWithProofOfWorkAndSecondStep(t *testing.T) {
	sum := sha256.Sum256([]byte("salt1234"))
	_, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/api/settings":
			_, _ = w.Write([]byte(`{"sign_in_mode":"password","captcha_provider":"pow","keyring":null}`))
		case "/api/auth/pow-challenge":
			_, _ = w.Write([]byte(`{"algorithm":"SHA-256","salt":"salt","challenge":"` + hex.EncodeToString(sum[:]) + `","maxnumber":5000,"expires_at":9,"signature":"s"}`))
		case "/api/auth/login":
			raw, _ := base64.StdEncoding.DecodeString(in["captcha_token"])
			if !strings.Contains(string(raw), `"number":1234`) || in["password"] != "pw" {
				w.WriteHeader(400)
				return
			}
			_, _ = w.Write([]byte(`{"mfa_required":true,"mfa_token":"step"}`))
		case "/api/auth/mfa/totp":
			http.SetCookie(w, &http.Cookie{Name: "__Host-ky_session", Value: "tok", Path: "/", Secure: true})
			_, _ = w.Write([]byte(`{"authenticated":true,"user":{"id":"u","username":"n"}}`))
		}
	})
	_, step, err := c.SignIn("n", "pw")
	if err != nil || step != "step" {
		t.Fatal(step, err)
	}
	in, err := c.SignInMFA(step, " 123456 ", false)
	if err != nil || in.Token != "tok" || in.Account.ID != "u" {
		t.Errorf("%+v, %v", in, err)
	}
	for _, bad := range []powChallenge{{Algorithm: "SHA-256", Salt: "s", Challenge: hex.EncodeToString(sum[:]), MaxNumber: 50_000_000, Signature: "s"},
		{Algorithm: "MD5", Salt: "s", Challenge: hex.EncodeToString(sum[:]), MaxNumber: 5, Signature: "s"},
		{Algorithm: "SHA-256", Salt: "s", Challenge: hex.EncodeToString(sum[:]), MaxNumber: 5, Signature: "s"}} {
		if _, err := bad.solve(); err == nil {
			t.Errorf("solved %+v", bad)
		}
	}
}

func TestHostedServersAreRecognised(t *testing.T) {
	for raw, want := range map[string]bool{`{"sign_in_mode":"hosted"}`: true, `{"sign_in_mode":"password","keyring":{"issuer":"x"}}`: true,
		`{"sign_in_mode":"password","keyring":null}`: false, `{"sign_in_mode":"email"}`: false} {
		var s Settings
		if err := json.Unmarshal([]byte(raw), &s); err != nil || s.Hosted() != want {
			t.Errorf("%s: %v, %v", raw, s.Hosted(), err)
		}
	}
}

func TestRejectedSessionIsReportedOnce(t *testing.T) {
	code := "session_revoked"
	_, c := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(map[bool]int{true: 403, false: 401}[code == "reauthentication_required"])
		_, _ = w.Write([]byte(`{"error":"no","code":"` + code + `"}`))
	})
	n := 0
	c = c.WithToken("t")
	c.OnRejected = func(*Error) { n++ }
	users := func() error { return c.call("GET", "/api/v1/users", nil, nil, smallAnswer) }
	_ = users()
	if n != 1 || c.CheckSession() != SessionRevoked || n != 1 {
		t.Errorf("reported %d times", n)
	}
	code = "session_expired"
	if c.CheckSession() != SessionEnded {
		t.Error("expired session")
	}
	code = "reauthentication_required"
	err := users()
	var e *Error
	if !errors.As(err, &e) || !e.NeedsFreshSignIn() || n != 1 {
		t.Errorf("a step-up ended the session: %v, %d", err, n)
	}
}
