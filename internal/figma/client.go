// Package figma is a thin REST client for read-only Figma file access.
// The token stays with the caller; errors never include it.
package figma

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"fmt"
	"image"
	_ "image/png" // register the PNG decoder for DecodeConfig
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	defaultAPI  = "https://api.figma.com"
	maxAPIBytes = 8 << 20
	maxPNGBytes = 1536 * 1024
	fileDepth   = "2"
	imageScale  = "1"
	httpTimeout = 20 * time.Second
)

// ErrRenderTooLarge means the PNG exceeded maxPNGBytes.
// Callers turn it into a text result telling the agent to narrow the node.
var ErrRenderTooLarge = fmt.Errorf("figma: render is too large; narrow the node")

var errRejectedURL = fmt.Errorf("figma: render URL rejected")

// Client talks to the Figma REST API with X-Figma-Token.
type Client struct {
	APIKey   string
	Endpoint string
	HTTP     *http.Client
}

// New returns a client for the given token (empty token → calls fail).
// HTTP is left nil so image fetches use the public-address dialer.
// Tests that point Endpoint at httptest set HTTP themselves.
func New(apiKey string) *Client {
	return &Client{
		APIKey:   strings.TrimSpace(apiKey),
		Endpoint: defaultAPI,
	}
}

func (c *Client) apiBase() string {
	if c != nil {
		if base := strings.TrimRight(strings.TrimSpace(c.Endpoint), "/"); base != "" {
			return base
		}
	}
	return defaultAPI
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: httpTimeout}
}

// Outline fetches a trimmed node tree. An empty nodeID lists pages via a
// depth-limited file read instead of the nodes endpoint.
func (c *Client) Outline(ctx context.Context, fileKey, nodeID string) (Outline, error) {
	if err := requireKey(c); err != nil {
		return Outline{}, err
	}
	fileKey, err := cleanFileKey(fileKey)
	if err != nil {
		return Outline{}, err
	}
	var raw []byte
	if nodeID == "" {
		q := url.Values{"depth": {fileDepth}}
		raw, err = c.get(ctx, "/v1/files/"+url.PathEscape(fileKey)+"?"+q.Encode())
	} else {
		q := url.Values{"ids": {nodeID}}
		raw, err = c.get(ctx, "/v1/files/"+url.PathEscape(fileKey)+"/nodes?"+q.Encode())
	}
	if err != nil {
		return Outline{}, err
	}
	out, err := decodeOutline(raw, fileKey, nodeID)
	if err != nil {
		return Outline{}, scrubErr(err, c.APIKey)
	}
	return out, nil
}

// RenderPNG downloads one node render. The Figma token is sent only to the
// API host, never to the short-lived image URL.
func (c *Client) RenderPNG(ctx context.Context, fileKey, nodeID string) ([]byte, int, int, error) {
	if err := requireKey(c); err != nil {
		return nil, 0, 0, err
	}
	fileKey, err := cleanFileKey(fileKey)
	if err != nil {
		return nil, 0, 0, err
	}
	if strings.TrimSpace(nodeID) == "" {
		return nil, 0, 0, fmt.Errorf("figma: node id is required to render")
	}
	q := url.Values{"ids": {nodeID}, "format": {"png"}, "scale": {imageScale}}
	raw, err := c.get(ctx, "/v1/images/"+url.PathEscape(fileKey)+"?"+q.Encode())
	if err != nil {
		return nil, 0, 0, err
	}
	var body struct {
		Err    *string            `json:"err"`
		Images map[string]*string `json:"images"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, 0, 0, fmt.Errorf("figma: decode images: %w", scrubErr(err, c.APIKey))
	}
	if body.Err != nil {
		if msg := strings.TrimSpace(*body.Err); msg != "" {
			return nil, 0, 0, scrubErr(fmt.Errorf("figma: %s", truncate(msg, 200)), c.APIKey)
		}
	}
	imageURL := ""
	if p := body.Images[nodeID]; p != nil {
		imageURL = *p
	}
	if imageURL == "" {
		for _, u := range body.Images {
			if u != nil && *u != "" {
				imageURL = *u
				break
			}
		}
	}
	if imageURL == "" {
		return nil, 0, 0, fmt.Errorf("figma: no render for node %s", nodeID)
	}
	png, err := c.fetchImage(ctx, imageURL)
	if err != nil {
		return nil, 0, 0, scrubErr(err, c.APIKey)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("figma: render was not a png")
	}
	return png, cfg.Width, cfg.Height, nil
}

func requireKey(c *Client) error {
	if c == nil || strings.TrimSpace(c.APIKey) == "" {
		return fmt.Errorf("figma: missing API token")
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Figma-Token", c.APIKey)
	// Refuse redirects. The default client forwards X-Figma-Token, which Go
	// does not treat as sensitive the way it treats Authorization.
	resp, err := c.apiClient().Do(req)
	if err != nil {
		return nil, scrubErr(err, c.APIKey)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBytes+1))
	if err != nil {
		return nil, scrubErr(err, c.APIKey)
	}
	if len(body) > maxAPIBytes {
		return nil, fmt.Errorf("figma: response too large; narrow the node")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("figma: rate limited (429); do not retry")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, scrubErr(fmt.Errorf("figma: HTTP %d: %s", resp.StatusCode, truncate(string(body), 200)), c.APIKey)
	}
	return body, nil
}

func (c *Client) fetchImage(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errRejectedURL
	}
	if err := c.allowImageURL(ctx, u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errRejectedURL
	}
	resp, err := c.imageClient().Do(req)
	if err != nil {
		return nil, scrubErr(err, c.APIKey)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("figma: render HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPNGBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPNGBytes {
		return nil, ErrRenderTooLarge
	}
	if !isPNG(body) {
		return nil, fmt.Errorf("figma: render was not a png")
	}
	return body, nil
}

func isPNG(b []byte) bool {
	return len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n"
}

func (c *Client) apiClient() *http.Client {
	base := c.httpClient()
	timeout := base.Timeout
	if timeout == 0 {
		timeout = httpTimeout
	}
	return &http.Client{
		Transport: base.Transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("figma: refused redirect")
		},
	}
}

func (c *Client) imageClient() *http.Client {
	base := c.httpClient()
	timeout := base.Timeout
	if timeout == 0 {
		timeout = httpTimeout
	}
	transport := base.Transport
	if c.HTTP == nil {
		transport = guardedTransport()
	}
	return &http.Client{
		Transport: transport,
		Jar:       base.Jar,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("figma: too many redirects")
			}
			return c.allowImageURL(req.Context(), req.URL)
		},
	}
}

func (c *Client) allowImageURL(ctx context.Context, u *url.URL) error {
	if u == nil || u.Hostname() == "" || u.User != nil {
		return errRejectedURL
	}
	api, err := url.Parse(c.apiBase())
	if err == nil && api != nil && strings.EqualFold(u.Host, api.Host) && (u.Scheme == "https" || u.Scheme == "http") {
		return nil
	}
	if u.Scheme != "https" {
		return errRejectedURL
	}
	return rejectNonPublic(ctx, u.Hostname())
}

func rejectNonPublic(ctx context.Context, host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicAddr(ip) {
			return errRejectedURL
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return errRejectedURL
	}
	for _, ip := range ips {
		if !isPublicAddr(ip) {
			return errRejectedURL
		}
	}
	return nil
}

func isPublicAddr(ip netip.Addr) bool {
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsUnspecified() && !ip.IsMulticast()
}

func guardedTransport() http.RoundTripper {
	var t *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		t = base.Clone()
	} else {
		t = &http.Transport{}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errRejectedURL
		}
		ips, err := resolvePublic(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, errRejectedURL
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
	return t
}

func resolvePublic(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicAddr(ip) {
			return nil, errRejectedURL
		}
		return []netip.Addr{ip}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !isPublicAddr(ip) {
			return nil, errRejectedURL
		}
	}
	return ips, nil
}

func scrubToken(msg, token string) string {
	token = strings.TrimSpace(token)
	if token == "" || msg == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "[token]")
}

func scrubErr(err error, token string) error {
	if err == nil {
		return nil
	}
	cleaned := scrubToken(err.Error(), token)
	if cleaned == err.Error() {
		return err
	}
	return fmt.Errorf("%s", cleaned)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
