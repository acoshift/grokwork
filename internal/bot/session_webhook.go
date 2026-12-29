package bot

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Headers of a session webhook. The signature is the hex HMAC-SHA256, keyed with
// the secret session_webhook returned, of the timestamp, a dot, and the body.
const (
	webhookTimestampHeader = "X-Grokwork-Timestamp"
	webhookSignatureHeader = "X-Grokwork-Signature"
)

// webhookEvent holds facts about the session and never its content: the
// receiver reads that through the MCP, with the access checks there.
type webhookEvent struct {
	ID        string `json:"id"` // the same on every attempt
	Event     string `json:"event"`
	At        string `json:"at"`
	SessionID string `json:"sessionId"`
	Project   string `json:"project"`
	Result    string `json:"result,omitempty"` // of session.idle: completed, failed, or stopped
	Label     string `json:"label"`
	URL       string `json:"url,omitempty"`

	PullRequest *webhookPR `json:"pullRequest,omitempty"` // of the pr. events
}

type webhookPR struct {
	Owner       string `json:"owner"`
	Repo        string `json:"repo"`
	Number      int    `json:"number"`
	URL         string `json:"url"`
	Environment string `json:"environment,omitempty"` // of pr.deployed
}

// SetSessionWebhook has grokwork POST to target each time the session goes idle,
// or stops that when target is empty. It returns the signing secret, new on
// every call. idle is as in SetGrokBuildWake. The caller has checked that
// actorID may see the session.
func (b *Bot) SetSessionWebhook(threadID, target, actorID string) (secret string, idle bool, err error) {
	if target == "" {
		actorID = ""
	} else {
		if err := b.cfg.CheckSessionWebhookURL(target); err != nil {
			return "", false, err
		}
		secret = rand.Text()
	}
	known := false
	_, ok, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		known = followed(*e)
		e.WebhookURL, e.WebhookSecret, e.WebhookActorID = target, secret, actorID
	})
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, errors.New("no session")
	}
	if !known {
		b.notePRsSeen(threadID)
	}
	return secret, !b.threadBusy(threadID), nil
}

// sendSessionWebhook reports an idle session in the background.
func (b *Bot) sendSessionWebhook(threadID string, outcome runOutcome) {
	if b == nil || b.sessions == nil || b.cfg == nil {
		return
	}
	if b.stopping.Load() && b.resumeEnabled() {
		return // the run goes on after the restart
	}
	e, ok := b.sessions.Get(threadID)
	if !ok || !b.webhookAllowed(threadID, e) {
		return
	}
	b.queueWebhook(threadID, e, webhookEvent{Event: "session.idle", Result: idleResult(outcome)})
}

// sendPRWebhooks reports news about pull requests, one request for each.
func (b *Bot) sendPRWebhooks(threadID string, e sessionstore.Entry, all []prNews) {
	if !b.webhookAllowed(threadID, e) {
		return
	}
	for _, n := range all {
		for _, x := range n.news {
			b.queueWebhook(threadID, e, webhookEvent{Event: "pr." + x.Kind, PullRequest: &webhookPR{
				Owner: n.pr.Owner, Repo: n.pr.Repo, Number: n.pr.Number, URL: n.pr.PRKey(), Environment: x.Env,
			}})
		}
	}
}

func (b *Bot) webhookAllowed(threadID string, e sessionstore.Entry) bool {
	if e.WebhookURL == "" {
		return false
	}
	// The allowlist and the person's access can both change after it was set.
	if err := b.cfg.CheckSessionWebhookURL(e.WebhookURL); err != nil {
		log.Printf("webhook: skip thread=%s: %v", threadID, err)
		return false
	}
	if !b.mayFollowSession(e, e.WebhookActorID) {
		log.Printf("webhook: skip thread=%s: its user lost access", threadID)
		return false
	}
	return true
}

func (b *Bot) queueWebhook(threadID string, e sessionstore.Entry, ev webhookEvent) {
	ev.ID, ev.At = rand.Text(), time.Now().UTC().Format(time.RFC3339)
	ev.SessionID, ev.Project, ev.Label, ev.URL = threadID, e.Project, e.EffectiveLabel(), b.sessionWebURL(threadID)
	body, err := json.Marshal(ev)
	if err != nil {
		log.Printf("error: webhook thread=%s: %v", threadID, err)
		return
	}
	b.drainWG.Go(func() { b.postSessionWebhook(threadID, e.WebhookURL, e.WebhookSecret, body) })
}

func (b *Bot) postSessionWebhook(threadID, target, secret string, body []byte) {
	for attempt := range wakeAttempts {
		retry, err := b.postWebhookOnce(target, secret, body)
		if err == nil {
			log.Printf("webhook: thread=%s sent", threadID)
			return
		}
		if !retry || attempt == wakeAttempts-1 {
			log.Printf("error: webhook thread=%s: %v", threadID, err)
			return
		}
		if !sleepCtx(b.bgContext(), min(cmp.Or(b.wakeBackoff, 2*time.Second)<<attempt, wakeMaxBackoff)) {
			log.Printf("error: webhook thread=%s: stopped before retry: %v", threadID, err)
			return
		}
		if b.threadBusy(threadID) {
			log.Printf("webhook: drop thread=%s: running again", threadID) // its next idle sends one
			return
		}
	}
}

// postWebhookOnce sends one attempt. Its errors never quote the URL.
func (b *Bot) postWebhookOnce(target, secret string, body []byte) (retry bool, err error) {
	// Not bgContext: a restart must not cut off a request being sent.
	ctx, cancel := context.WithTimeout(context.Background(), wakeSendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("bad url")
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "grokwork")
	req.Header.Set(webhookTimestampHeader, ts)
	req.Header.Set(webhookSignatureHeader, "sha256="+signWebhook(secret, ts, body))
	client := &http.Client{
		Transport: b.webhookTransport,
		// A redirect could lead to a host that is not on the list.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		return true, err
	}
	res.Body.Close()
	if res.StatusCode/100 == 2 {
		return false, nil
	}
	return res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500, fmt.Errorf("the receiver answered %d", res.StatusCode)
}

func signWebhook(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s.", timestamp)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
