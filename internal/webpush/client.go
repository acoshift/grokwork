package webpush

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sendTimeout = 10 * time.Second
	// Apple refuses a token that lasts more than a day, and asks not to make new
	// ones more often than once an hour.
	tokenLife  = 12 * time.Hour
	tokenRenew = time.Hour
	// messageTTL is how long a push service keeps a message for a device that is off.
	messageTTL = 24 * time.Hour
)

// services are the only hosts that a message goes to. The address comes from the
// browser, so without this list the server would call whatever it is given. A name
// that starts with a dot is for the hosts below it.
var services = []struct{ name, host string }{
	{"Apple", ".push.apple.com"},
	{"Google", "fcm.googleapis.com"},
	{"Mozilla", ".push.services.mozilla.com"},
	{"Microsoft", ".notify.windows.com"},
}

// CheckEndpoint names the push service of an endpoint, or refuses it. Its errors
// never hold the address, which is a credential.
func CheckEndpoint(raw string) (service string, err error) {
	bad := errors.New("the browser gave a push address that is not valid")
	if raw == "" || len(raw) > 2048 {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return "", bad
	}
	host := strings.ToLower(u.Hostname())
	for _, s := range services {
		ok := host == s.host
		if strings.HasPrefix(s.host, ".") {
			ok = strings.HasSuffix(host, s.host) && len(host) > len(s.host)
		}
		if ok {
			return s.name, nil
		}
	}
	return "", errors.New("this browser's push service is not supported")
}

// Error is an answer of a push service that is not a success, or no answer at all
// when Status is 0. It never holds the endpoint.
type Error struct {
	Status     int
	Reason     string
	RetryAfter time.Duration
}

func (e Error) Error() string {
	if e.Status == 0 {
		return "no answer from the push service: " + e.Reason
	}
	return strings.TrimSpace(fmt.Sprintf("the push service answered %d %s", e.Status, e.Reason))
}

// Gone reports that the subscription has ended and never works again.
func (e Error) Gone() bool { return e.Status == http.StatusNotFound || e.Status == http.StatusGone }

// Temporary reports that the same message may go through later.
func (e Error) Temporary() bool {
	return e.Status == 0 || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// Client sends messages. It is safe for concurrent use.
type Client struct {
	// HTTP is replaced in tests. Redirects are never followed.
	HTTP *http.Client

	mu     sync.Mutex
	tokens map[string]token
}

type token struct {
	value   string
	expires time.Time
}

// NewClient returns a client with a timeout that follows no redirect.
func NewClient(rt http.RoundTripper) *Client {
	return &Client{HTTP: &http.Client{
		Transport: rt,
		Timeout:   sendTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// Send encrypts payload for d and hands it to its push service. subject is the
// contact that VAPID asks for, an https address. Errors other than Error mean that
// nothing was sent.
func (c *Client) Send(ctx context.Context, key *ecdsa.PrivateKey, subject string, d Device, payload []byte) error {
	// Checked here too: the file may be older than the list, or edited by hand.
	if _, err := CheckEndpoint(d.Endpoint); err != nil {
		return err
	}
	body, err := Encrypt(payload, d.P256dh, d.Auth)
	if err != nil {
		return err
	}
	auth, err := c.authorization(key, subject, d.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("webpush: could not make the request")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(messageTTL.Seconds())))
	req.Header.Set("Urgency", "high")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// The text of a url.Error starts with the address.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return Error{Reason: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return Error{Status: resp.StatusCode, Reason: reason(raw), RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
}

var reasonRe = regexp.MustCompile(`^[A-Za-z]{1,40}$`)

// reason is Apple's word for what is wrong. Anything else in the answer is left
// out, since it may repeat the address.
func reason(raw []byte) string {
	var body struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(raw, &body) == nil && reasonRe.MatchString(body.Reason) {
		return body.Reason
	}
	return ""
}

func retryAfter(v string) time.Duration {
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(min(n, 3600)) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, min(time.Until(at), time.Hour))
	}
	return 0
}

// authorization is the VAPID header, with one token for each push service.
func (c *Client) authorization(key *ecdsa.PrivateKey, subject, endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", errors.New("webpush: bad endpoint")
	}
	pub, err := PublicKey(key)
	if err != nil {
		return "", err
	}
	aud := "https://" + strings.ToLower(u.Host)
	id := aud + " " + subject + " " + pub
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.tokens[id]
	if t.value == "" || !now.Before(t.expires.Add(-tokenRenew)) {
		t.expires = now.Add(tokenLife)
		if t.value, err = signToken(key, aud, subject, t.expires); err != nil {
			return "", err
		}
		if c.tokens == nil || len(c.tokens) > 100 {
			c.tokens = map[string]token{}
		}
		c.tokens[id] = t
	}
	return "vapid t=" + t.value + ", k=" + pub, nil
}

func signToken(key *ecdsa.PrivateKey, aud, subject string, expires time.Time) (string, error) {
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{aud, expires.Unix(), subject})
	if err != nil {
		return "", err
	}
	signing := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64.EncodeToString(sig), nil
}

// PublicKey is the half of the server's key that browsers subscribe with.
func PublicKey(key *ecdsa.PrivateKey) (string, error) {
	pub, err := key.PublicKey.ECDH()
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(pub.Bytes()), nil
}
