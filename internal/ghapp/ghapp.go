// Package ghapp speaks to GitHub as a GitHub App. GitHub shows the name and logo of the
// app that sent a commit status, and those of the gh login otherwise.
package ghapp

import (
	"bytes"
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultBase = "https://api.github.com"
	callTimeout = 15 * time.Second
	// tokenSpare is how long before its end a token is replaced.
	tokenSpare = 5 * time.Minute
	// missingFor is how long a repository without the app is not asked about again.
	missingFor = 10 * time.Minute
	statuses   = "statuses"
)

var (
	// ErrNotInstalled means that the app cannot see the repository.
	ErrNotInstalled = errors.New("the GitHub App is not installed on this repository")
	// ErrPermission means that it is installed, but may not write commit statuses.
	ErrPermission = errors.New("the GitHub App may not write commit statuses there: give it that permission, and accept the change where it is installed")
	// ErrKey means that GitHub does not know the app by this ID and key.
	ErrKey = errors.New("GitHub does not accept this App ID with this private key")
)

// Cred is an app and its private key.
type Cred struct {
	AppID string
	Key   string // PEM
}

func (c Cred) hash() string {
	sum := sha256.Sum256([]byte(c.AppID + "\x00" + c.Key))
	return hex.EncodeToString(sum[:])
}

// NormalizeKey checks a private key and returns it as PEM. It takes one that lost its
// line breaks, which a one-line field does to a pasted key.
func NormalizeKey(raw string) (string, error) {
	key, err := parseKey(raw)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), nil
}

func parseKey(raw string) (*rsa.PrivateKey, error) {
	bad := errors.New("this is not a private key of a GitHub App: it is a .pem file that starts with -----BEGIN RSA PRIVATE KEY-----")
	_, rest, ok := strings.Cut(raw, "-----BEGIN ")
	if !ok {
		return nil, bad
	}
	_, rest, ok = strings.Cut(rest, "PRIVATE KEY-----")
	if !ok {
		return nil, bad
	}
	body, _, ok := strings.Cut(rest, "-----END ")
	if !ok {
		return nil, bad
	}
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(body), ""))
	if err != nil {
		return nil, bad
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if key, ok := key.(*rsa.PrivateKey); ok {
			return key, nil
		}
	}
	return nil, bad
}

// Client is safe for concurrent use.
type Client struct {
	// Base and HTTP are for tests.
	Base string
	HTTP *http.Client
	Now  func() time.Time

	mu      sync.Mutex
	tokens  map[string]token
	missing map[string]missing
}

type token struct {
	value string
	until time.Time
}

type missing struct {
	err   error
	until time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Info is what GitHub says about an app.
type Info struct {
	Name string
	URL  string
	// CanWrite says that it asks for the permission to write commit statuses.
	CanWrite bool
}

// App reads the app, which also shows that the ID and the key belong together.
func (c *Client) App(ctx context.Context, cred Cred) (Info, error) {
	var out struct {
		Name        string            `json:"name"`
		HTMLURL     string            `json:"html_url"`
		Permissions map[string]string `json:"permissions"`
	}
	if _, err := c.asApp(ctx, cred, http.MethodGet, "/app", nil, &out); err != nil {
		return Info{}, err
	}
	return Info{Name: out.Name, URL: out.HTMLURL, CanWrite: out.Permissions[statuses] == "write"}, nil
}

// Check reports whether the app can write commit statuses in a repository. It asks
// GitHub, and forgets what was known.
func (c *Client) Check(ctx context.Context, cred Cred, owner, repo string) error {
	c.forget(cacheKey(cred, owner, repo))
	_, err := c.token(ctx, cred, owner, repo)
	return err
}

// Status is a commit status.
type Status struct {
	State       string `json:"state"`
	Context     string `json:"context"`
	Description string `json:"description,omitempty"`
	TargetURL   string `json:"target_url,omitempty"`
}

// SetStatus posts a commit status as the app.
func (c *Client) SetStatus(ctx context.Context, cred Cred, owner, repo, sha string, st Status) error {
	path := fmt.Sprintf("/repos/%s/%s/statuses/%s", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	for try := range 2 {
		tok, err := c.token(ctx, cred, owner, repo)
		if err != nil {
			return err
		}
		code, err := c.call(ctx, http.MethodPost, path, tok, st, nil)
		if code == http.StatusUnauthorized && try == 0 {
			c.forget(cacheKey(cred, owner, repo)) // somebody took the token back
			continue
		}
		return err
	}
	return nil
}

func cacheKey(cred Cred, owner, repo string) string {
	return cred.hash() + " " + strings.ToLower(owner+"/"+repo)
}

func (c *Client) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.tokens, key)
	delete(c.missing, key)
}

// token gives one that can only write commit statuses, and only in this repository.
func (c *Client) token(ctx context.Context, cred Cred, owner, repo string) (string, error) {
	key := cacheKey(cred, owner, repo)
	now := c.now()
	c.mu.Lock()
	tok, gone := c.tokens[key], c.missing[key]
	c.mu.Unlock()
	if tok.value != "" && now.Before(tok.until) {
		return tok.value, nil
	}
	if gone.err != nil && now.Before(gone.until) {
		return "", gone.err
	}
	value, until, err := c.newToken(ctx, cred, owner, repo)
	c.mu.Lock()
	defer c.mu.Unlock()
	if errors.Is(err, ErrNotInstalled) || errors.Is(err, ErrPermission) || errors.Is(err, ErrKey) {
		if c.missing == nil {
			c.missing = map[string]missing{}
		}
		c.missing[key] = missing{err, now.Add(missingFor)}
	}
	if err != nil {
		return "", err
	}
	if c.tokens == nil {
		c.tokens = map[string]token{}
	}
	delete(c.missing, key)
	c.tokens[key] = token{value, until.Add(-tokenSpare)}
	return value, nil
}

func (c *Client) newToken(ctx context.Context, cred Cred, owner, repo string) (string, time.Time, error) {
	var at struct {
		ID          int64             `json:"id"`
		Permissions map[string]string `json:"permissions"`
		SuspendedAt string            `json:"suspended_at"`
	}
	code, err := c.asApp(ctx, cred, http.MethodGet, fmt.Sprintf("/repos/%s/%s/installation", url.PathEscape(owner), url.PathEscape(repo)), nil, &at)
	switch {
	case code == http.StatusNotFound:
		return "", time.Time{}, ErrNotInstalled
	case err != nil:
		return "", time.Time{}, err
	case at.SuspendedAt != "":
		return "", time.Time{}, ErrNotInstalled
	case at.Permissions[statuses] != "write":
		return "", time.Time{}, ErrPermission
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	in := map[string]any{"repositories": []string{repo}, "permissions": map[string]string{statuses: "write"}}
	if _, err := c.asApp(ctx, cred, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", at.ID), in, &out); err != nil {
		return "", time.Time{}, err
	}
	if out.Token == "" {
		return "", time.Time{}, errors.New("GitHub gave no token to the app")
	}
	return out.Token, out.ExpiresAt, nil
}

// asApp calls GitHub with a token that the app's own key signs.
func (c *Client) asApp(ctx context.Context, cred Cred, method, path string, in, out any) (int, error) {
	key, err := parseKey(cred.Key)
	if err != nil {
		return 0, err
	}
	now := c.now()
	// GitHub allows ten minutes, and its clock can be behind this one.
	claims, err := json.Marshal(map[string]any{"iss": cred.AppID, "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(8 * time.Minute).Unix()})
	if err != nil {
		return 0, err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return 0, err
	}
	code, err := c.call(ctx, method, path, signing+"."+enc.EncodeToString(sig), in, out)
	if code == http.StatusUnauthorized {
		err = ErrKey
	}
	return code, err
}

func (c *Client) call(ctx context.Context, method, path, bearer string, in, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, cmp.Or(c.Base, defaultBase)+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "grokwork")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cmp.Or(c.HTTP, http.DefaultClient).Do(req)
	if err != nil {
		return 0, errors.New("GitHub could not be reached")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, errors.New("GitHub's answer was cut off")
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return resp.StatusCode, fmt.Errorf("GitHub answered %d: %s", resp.StatusCode, cmp.Or(e.Message, "no reason given"))
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return resp.StatusCode, errors.New("GitHub's answer could not be read")
	}
	return resp.StatusCode, nil
}
