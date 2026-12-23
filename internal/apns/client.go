// Package apns is a token-auth Apple Push Notification client (alert + Live Activity).
// Stdlib only: ES256 JWT from the operator's .p8, HTTP/2 to Apple.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	hostProd    = "https://api.push.apple.com"
	hostSandbox = "https://api.sandbox.push.apple.com"
	jwtTTL      = 50 * time.Minute
)

// Client sends APNs requests. Safe for concurrent use.
type Client struct {
	TeamID   string
	KeyID    string
	BundleID string
	Sandbox  bool
	Key      *ecdsa.PrivateKey
	HTTP     *http.Client
	Host     string // optional override for tests
	Now      func() time.Time

	mu     sync.Mutex
	jwt    string
	jwtExp time.Time
}

// LoadKey reads a PKCS#8 .p8 EC private key.
func LoadKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseKey(raw)
}

// ParseKey parses PEM PKCS#8 (Apple .p8) or SEC1 EC.
func ParseKey(raw []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("apns: no PEM block")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		ec, ok := key.(*ecdsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("apns: not an EC key")
		}
		return ec, nil
	}
	return x509.ParseECPrivateKey(block.Bytes)
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) http() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) host() string {
	if c != nil && strings.TrimSpace(c.Host) != "" {
		return strings.TrimRight(c.Host, "/")
	}
	if c != nil && c.Sandbox {
		return hostSandbox
	}
	return hostProd
}

func (c *Client) bearer() (string, error) {
	if c == nil || c.Key == nil {
		return "", fmt.Errorf("apns: missing key")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.jwt != "" && now.Before(c.jwtExp) {
		return c.jwt, nil
	}
	tok, err := signJWT(c.Key, c.KeyID, c.TeamID, now)
	if err != nil {
		return "", err
	}
	c.jwt = tok
	c.jwtExp = now.Add(jwtTTL)
	return tok, nil
}

func signJWT(key *ecdsa.PrivateKey, kid, iss string, now time.Time) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": kid})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": iss, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

// Alert is a user-visible notification. Title/body stay at inbox subject/body.
type Alert struct {
	Title    string
	Body     string
	Badge    int
	Kind     string
	URL      string
	UnitID   string
	Project  string
	ThreadID string
	Owner    string
	Repo     string
	Number   int
	RunID    string
}

// PushAlert sends an alert push to one device token.
func (c *Client) PushAlert(ctx context.Context, deviceToken string, a Alert) error {
	payload := map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{
				"title": a.Title,
				"body":  a.Body,
			},
			"sound": "default",
			"badge": a.Badge,
		},
		"kind":    a.Kind,
		"url":     a.URL,
		"unitId":  a.UnitID,
		"project": a.Project,
	}
	if a.Owner != "" {
		payload["owner"] = a.Owner
	}
	if a.Repo != "" {
		payload["repo"] = a.Repo
	}
	if a.Number > 0 {
		payload["number"] = a.Number
	}
	if a.RunID != "" {
		payload["runId"] = a.RunID
	}
	return c.push(ctx, deviceToken, "alert", c.BundleID, payload)
}

// LiveActivity is an ActivityKit content-state update.
type LiveActivity struct {
	Event        string // update | end
	ContentState map[string]any
	StaleDate    int64
	Timestamp    int64
}

// PushLiveActivity sends a Live Activity push. Topic is bundleId.push-type.liveactivity.
func (c *Client) PushLiveActivity(ctx context.Context, activityToken string, la LiveActivity) error {
	if la.Event == "" {
		la.Event = "update"
	}
	if la.Timestamp == 0 {
		la.Timestamp = c.now().Unix()
	}
	aps := map[string]any{
		"timestamp":     la.Timestamp,
		"event":         la.Event,
		"content-state": la.ContentState,
	}
	if la.StaleDate > 0 {
		aps["stale-date"] = la.StaleDate
	}
	topic := c.BundleID + ".push-type.liveactivity"
	return c.push(ctx, activityToken, "liveactivity", topic, map[string]any{"aps": aps})
}

// Error is a non-2xx APNs response. Gone means the token should be dropped.
type Error struct {
	Status int
	Reason string
}

func (e Error) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("apns: %d %s", e.Status, e.Reason)
	}
	return fmt.Sprintf("apns: %d", e.Status)
}

func (e Error) Gone() bool {
	return e.Status == http.StatusGone || e.Reason == "Unregistered" || e.Reason == "BadDeviceToken"
}

func (c *Client) push(ctx context.Context, deviceToken, pushType, topic string, payload any) error {
	if c == nil {
		return fmt.Errorf("apns: nil client")
	}
	deviceToken = strings.TrimSpace(deviceToken)
	if deviceToken == "" {
		return fmt.Errorf("apns: empty device token")
	}
	auth, err := c.bearer()
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := c.host() + "/3/device/" + deviceToken
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "bearer "+auth)
	req.Header.Set("apns-topic", topic)
	req.Header.Set("apns-push-type", pushType)
	req.Header.Set("apns-priority", "10")
	req.Header.Set("content-type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	reason := ""
	var parsed struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		reason = parsed.Reason
	}
	return Error{Status: resp.StatusCode, Reason: reason}
}
