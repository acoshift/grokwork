// Package grokbuild is a thin client for the Cursor Cloud Agents API.
package grokbuild

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

const defaultEndpoint = "https://api.cursor.com"

var agentIDRE = regexp.MustCompile(`^bc-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ValidAgentID reports whether id looks like a cloud agent id (bc-<uuid>).
func ValidAgentID(id string) bool { return agentIDRE.MatchString(id) }

// Client messages cloud agents with an API key.
type Client struct {
	APIKey   string
	Endpoint string // empty means api.cursor.com
	HTTP     *http.Client
}

// Error is a refusal from the API. It never carries the request or the key.
type Error struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("grok build: HTTP %d", e.Status)
	}
	return fmt.Sprintf("grok build: HTTP %d %s", e.Status, e.Code)
}

// NotDelivered reports whether err proves the agent did not get the message, so
// sending again cannot deliver it twice. The API has no idempotency key, and a
// server error or a timeout may come after delivery.
func NotDelivered(err error) bool {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Status == http.StatusTooManyRequests
	}
	op, ok := errors.AsType[*net.OpError](err)
	return ok && op.Op == "dial"
}

type steerRequest struct {
	Prompt struct {
		Text string `json:"text"`
	} `json:"prompt"`
	Delivery string `json:"delivery"`
}

// Steer sends text to an agent whether or not it is working. delivery is
// "steered" when a running turn took it and "queued" when it starts the next one.
func (c *Client) Steer(ctx context.Context, agentID, text string) (delivery string, err error) {
	if !ValidAgentID(agentID) {
		return "", errors.New("grok build: invalid agent id")
	}
	in := steerRequest{Delivery: "steer"}
	in.Prompt.Text = text
	body, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		cmp.Or(c.Endpoint, defaultEndpoint)+"/v1/agents/"+url.PathEscape(agentID)+"/runs", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := cmp.Or(c.HTTP, http.DefaultClient).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := &Error{Status: resp.StatusCode}
		var out struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &out) == nil {
			e.Code = out.Error.Code
		}
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		}
		return "", e
	}
	// The message is delivered; an unreadable body must not look like a failure.
	var out struct {
		Delivery string `json:"delivery"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Delivery, nil
}
