package api

import (
	"encoding/json"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	dnsLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	anyScheme  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:[/\\]`)
	numberLike = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)
	pairSecret = regexp.MustCompile(`^[0-9a-f]{48}$`)
)

// canonicalHost gives a host its one spelling: lowercase, no root dot, IPv6 in RFC 5952 form.
// It refuses every other way of naming the same server: non-ASCII names, IPv4 shorthands such
// as 127.1, zone IDs and IPv4 embedded in IPv6.
func canonicalHost(raw string) (string, bool) {
	host := strings.TrimSuffix(strings.ToLower(raw), ".")
	if strings.Contains(host, ":") {
		a, err := netip.ParseAddr(host)
		if err != nil || a.Zone() != "" || strings.Contains(host, ".") || a.Is4In6() {
			return "", false
		}
		return "[" + a.String() + "]", true
	}
	labels, numbers := strings.Split(host, "."), 0
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", false
		}
		if numberLike.MatchString(l) {
			numbers++
		}
	}
	if numbers == len(labels) { // the resolver reads this as an IPv4 address
		a, err := netip.ParseAddr(host)
		return host, err == nil && a.Is4()
	}
	return host, true
}

// ParseOrigin reads a server address a person typed ("chat.example.com" or "https://…") and
// returns its canonical origin. Only a bare HTTPS origin is accepted.
func ParseOrigin(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 512 {
		return "", false
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(text, "#") ||
		(u.Path != "" && u.Path != "/") {
		return "", false
	}
	host, ok := canonicalHost(u.Hostname())
	if !ok {
		return "", false
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && loopbackHTTP && slices.Contains([]string{"127.0.0.1", "localhost", "[::1]"}, host):
	default:
		return "", false
	}
	port := u.Port()
	if port == "" {
		return u.Scheme + "://" + host, !strings.HasSuffix(u.Host, ":")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return u.Scheme + "://" + host + ":" + strconv.Itoa(n), true
}

// IsKrotri reports an address at krotri.app or a name under it: the hosted service. It reads what a
// person typed more freely than ParseOrigin, which refuses most of these spellings, so that they
// can be told why. A name that only looks like it is somebody else's and gives false.
func IsKrotri(text string) bool {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\u3002' || r == '\uff61': // the other full stops IDNA reads as a dot
			return '.'
		case r >= '\uff01' && r <= '\uff5e': // full-width ASCII
			return r - 0xfee0
		case r <= ' ' || r == '\u00ad' || r >= '\u200b' && r <= '\u200d' || r == '\u2060' || r == '\ufeff': // unseen
			return -1
		}
		return r
	}, text)
	text = strings.TrimLeft(anyScheme.ReplaceAllString(text, ""), `/\`)
	if i := strings.IndexAny(text, `/\?#`); i >= 0 {
		text = text[:i]
	}
	text = text[strings.LastIndexByte(text, '@')+1:]
	host, _, _ := strings.Cut(text, ":")
	if plain, err := url.PathUnescape(host); err == nil {
		host = plain
	}
	host = strings.TrimRight(strings.ToLower(host), ".")
	return host == "krotri.app" || strings.HasSuffix(host, ".krotri.app")
}

// PairCode is a device-pairing code from a signed-in browser.
type PairCode struct {
	Origin  string
	Secret  string
	Pin     string
	Expires time.Time // zero: not said
}

// ParsePairCode reads the QR payload ({"action":"ky_pair",…}) or a kymessages://pair link.
func ParsePairCode(text string) (PairCode, bool) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2048 {
		return PairCode{}, false
	}
	var p PairCode
	var host string
	if strings.HasPrefix(text, "{") {
		var j struct {
			Action  string  `json:"action"`
			AppName string  `json:"app_name"`
			AppURL  string  `json:"app_url"`
			Secret  string  `json:"secret"`
			Expires *int64  `json:"expires"`
			Pin     *string `json:"pin"`
		}
		d := json.NewDecoder(strings.NewReader(text))
		d.DisallowUnknownFields()
		if d.Decode(&j) != nil || d.Decode(&struct{}{}) != io.EOF || j.Action != "ky_pair" {
			return PairCode{}, false
		}
		host, p.Secret = j.AppURL, j.Secret
		if j.Expires != nil {
			if *j.Expires <= 0 {
				return PairCode{}, false
			}
			p.Expires = time.Unix(*j.Expires, 0)
		}
		if j.Pin != nil {
			if p.Pin = *j.Pin; !validPin(p.Pin) {
				return PairCode{}, false
			}
		}
	} else {
		u, err := url.Parse(text)
		if err != nil || u.Scheme != "kymessages" || u.Host != "pair" || u.Path != "" || u.User != nil || u.Fragment != "" {
			return PairCode{}, false
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return PairCode{}, false
		}
		for k, v := range q {
			if len(v) != 1 || !slices.Contains([]string{"host", "secret", "pin"}, k) {
				return PairCode{}, false
			}
		}
		host, p.Secret, p.Pin = q.Get("host"), q.Get("secret"), q.Get("pin")
		if q.Has("pin") && !validPin(p.Pin) {
			return PairCode{}, false
		}
	}
	var ok bool
	p.Origin, ok = ParseOrigin(host)
	return p, ok && pairSecret.MatchString(p.Secret)
}
