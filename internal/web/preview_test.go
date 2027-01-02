package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/errsrc/deploys"
	"github.com/acoshift/grokwork/internal/errwatch"
	"github.com/acoshift/grokwork/internal/filestore"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/quota"
	"github.com/acoshift/grokwork/internal/reviewstore"
	"github.com/acoshift/grokwork/internal/schedule"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/webpush"
	"github.com/acoshift/grokwork/internal/weekly"
)

// TestPreviewServer boots the web app with seeded demo data for visual review
// of UI changes. It never runs in CI: skipped unless
// GROKWORK_WEB_PREVIEW=1, then serves on 127.0.0.1:18787 until killed.
// GROKWORK_WEB_PREVIEW_DELAY_MS adds artificial latency to
// requests (not /static, not /events) so loading states are observable.
//
//	GROKWORK_WEB_PREVIEW=1 GROKWORK_WEB_PREVIEW_DELAY_MS=800 go test ./internal/web -run TestPreviewServer -timeout 0
func TestPreviewServer(t *testing.T) {
	if os.Getenv("GROKWORK_WEB_PREVIEW") != "1" {
		t.Skip("set GROKWORK_WEB_PREVIEW=1 to boot the preview server")
	}

	dir := t.TempDir()
	mkProj := func(name string) string {
		p := filepath.Join(dir, name)
		// .git marker so ResolveLocalRepo treats the project as a checkout and
		// the commits browser renders; every git call hits the fake runner.
		if err := os.MkdirAll(filepath.Join(p, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Real files, for the code page and for @ in a message.
	webapp := mkProj("webapp")
	commitFiles(t, webapp, map[string]string{
		"README.md": "# Webapp\n", "go.mod": "module example.com/webapp\n",
		"internal/payment/refund.go": "package payment\n", "internal/payment/refund_test.go": "package payment\n",
		"internal/queue/retry.go": "package queue\n", "web/cart.ts": "export const cart = [];\n", "web/order/refund.svelte": "<p>Refund</p>\n",
	})
	// A folder that is no repository, so its project has project files.
	specs := filepath.Join(dir, "specs")
	if err := os.MkdirAll(filepath.Join(specs, "design"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"README.md": "# Specs\n\nWhat every session should read first.\n", "design/checkout flow.txt": "cart -> pay -> settle\n"} {
		if err := os.WriteFile(filepath.Join(specs, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Agents work this repo in parallel worktrees, so a hardcoded port means the
	// second preview to boot dies on "address already in use" — or, worse, the
	// operator kills someone else's server to free it. GROKWORK_WEB_PREVIEW_PORT
	// gives each worktree its own.
	addr := "127.0.0.1:18787"
	if p := strings.TrimSpace(os.Getenv("GROKWORK_WEB_PREVIEW_PORT")); p != "" {
		addr = "127.0.0.1:" + p
	}
	cfg := &config.Config{
		Model:            "grok-4.5",
		QuickReviewModel: "claude-haiku-5-5-high",
		DiscordToken:     "tok",
		DiscordClientID:  "424242424242424242",
		Projects: config.ProjectsMap{
			// webapp exercises the full Access tab: safe team on, a builder team
			// and an access-only team, an explicit direct-member template, an
			// unmapped direct member on the default fallback, and an inert
			// capability map (no membership at all).
			"webapp": {
				Path:              webapp,
				AllowedUserIDs:    []string{"111111111111111111", "222222222222222222"},
				SafeTeamMode:      new(true),
				CherryPickTargets: []string{"staging", "production"},
				SpendLimit:        &config.ProjectSpendLimit{MonthlyUSD: new(2.0), AtLimit: config.SpendLimitStop},
				// SLA targets so the case board shows breached / on-hold chips
				// and the Workflow tab renders a filled-in form.
				SLA: map[string]config.SLATarget{
					"critical": {FirstResponseMinutes: previewMinutes(60), ResolutionMinutes: previewMinutes(480)},
					"high":     {FirstResponseMinutes: previewMinutes(240), ResolutionMinutes: previewMinutes(2880)},
					"medium":   {FirstResponseMinutes: previewMinutes(1440)},
				},
				CapabilityByUser: map[string]string{
					"111111111111111111": "admin",
					"444444444444444444": "approver",
				},
				Teams: map[string]config.TeamConfig{
					"eng": {
						Label:        "Engineering",
						Members:      []string{"discord:555555555555555555", "666666666666666666"},
						Capabilities: "builder",
					},
					"support": {
						Label:   "Support",
						Members: []string{"oidc:alice"},
					},
				},
			},
			"api": {
				Path:              mkProj("api"),
				AllowedUserIDs:    []string{"111111111111111111", "222222222222222222"},
				CherryPickTargets: []string{"staging"},
				ForcePushTargets:  new(true),
				Teams: map[string]config.TeamConfig{
					"eng": {Label: "Engineering", Members: []string{"discord:555555555555555555"}, Capabilities: "builder"},
				},
			},
			"specs": {
				Path:           specs,
				AllowedUserIDs: []string{"111111111111111111"},
				RepoWorktrees:  new(true),
			},
			"billing": {Path: mkProj("billing"), AllowedUserIDs: []string{"111111111111111111"}},
			"oldshop": {Path: mkProj("oldshop"), AllowedUserIDs: []string{"111111111111111111"}, Disabled: true},
		},
		Channels: map[string]string{
			"900000000000000001": "webapp",
			"900000000000000002": "api",
		},
		GrokBin: "grok",
		// Answers the Agent page slowly enough to watch a turn stream.
		ClaudeBin: writePreviewClaude(t, dir),
		// Only the claude models are priced, deliberately: the spend report has to
		// be reviewable in the mixed state a real deployment lives in, where some
		// runs show dollars and the rest show tokens with a "no rate" badge.
		ModelRates: map[string]config.ModelRate{
			"claude-opus-5":    previewRate(5, 25, 0.5, 6.25),
			"claude-sonnet-5":  previewRate(3, 15, 0.3, 3.75),
			"claude-haiku-4-5": previewRate(1, 5, 0.1, 1.25),
		},
		MaxTurns:   40,
		TimeoutMs:  1800000,
		HTTPListen: addr,
		ConfigPath: filepath.Join(dir, "config.json"),
		DataDir:    filepath.Join(dir, "data"),
	}
	// GROKWORK_WEB_PREVIEW_AUTH=1: turn on web auth + every write feature so
	// action surfaces (PR detail rail, merge/review forms) render; a ready-made
	// admin session cookie is printed at startup.
	previewAuth := os.Getenv("GROKWORK_WEB_PREVIEW_AUTH") == "1"
	if previewAuth {
		cfg.DiscordClientSecret = "preview-secret"
		cfg.WebPublicBaseURL = "http://" + addr
		cfg.WebAuth = &config.WebAuthConfig{
			Enabled:         true,
			SessionSecret:   "preview-secret",
			Providers:       &config.WebAuthProviders{GitHub: &config.OAuthProviderConfig{ClientID: "preview", ClientSecret: "preview-secret"}},
			AdminDiscordIDs: []string{"111111111111111111"},
			Features: config.WebAuthFeatures{
				GitHubWrites:  true,
				Merge:         true,
				StartSessions: true,
				PRReviews:     true,
				Storage:       true,
				ProjectAgent:  true,
			},
		}
	}
	if previewAuth {
		// The iOS app signs in to the same preview with the token printed below.
		cfg.UserAPI = &config.UserAPIConfig{Enabled: true}
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	store, err := sessionstore.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	seedSessions := map[string]sessionstore.Entry{
		"1390000000000000001": {
			SessionID:      "sess-a1",
			Agent:          "claude",
			Model:          "claude-opus-5-6-medium",
			AutoTier:       "standard",
			AutoReason:     "Standard task. Grok skipped: 92% of its weekly limit is used.",
			Project:        "webapp",
			LastUser:       "mint#0",
			OwnerName:      "mint",
			OwnerID:        "111111111111111111",
			Origin:         "discord",
			Goal:           "Fix flaky checkout test and stabilise the payment retry queue",
			WorktreeBranch: "grok/discord/1390000000000000001",
			Label:          "needs_review",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/webapp/pull/128", Number: 128, State: "OPEN",
				Title: "fix: debounce payment retry queue", Checks: "✓ 4 · ✗ 1",
				Review: "CHANGES_REQUESTED", Owner: "acme", Repo: "webapp",
			}},
		},
		// A second unit on #128 — the ship board must still show one row for it,
		// and the PR rail must offer both as dispatch targets.
		"1390000000000000009": {
			SessionID: "sess-a2", Project: "webapp", LastUser: "beam#0",
			OwnerName: "beam", Origin: "web", Label: "needs_review",
			Goal: "Review acme/webapp#128: fix: debounce payment retry queue",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/webapp/pull/128", Number: 128, State: "OPEN",
				Title: "fix: debounce payment retry queue", Checks: "✓ 4 · ✗ 1",
				Review: "CHANGES_REQUESTED", Owner: "acme", Repo: "webapp",
			}},
		},
		"1390000000000000002": {
			SessionID: "sess-b2", Project: "api", LastUser: "poon#0",
			OwnerName: "poon", Origin: "web",
			Goal:  "Add rate-limit headers to the public API",
			Label: "done",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/api/pull/86", Number: 86, State: "MERGED",
				Title: "feat: X-RateLimit headers", Checks: "✓ 6", Review: "APPROVED",
				Owner: "acme", Repo: "api",
			}},
		},
		"1390000000000000003": {
			SessionID: "sess-c3", Project: "webapp", LastUser: "mint#0",
			OwnerName: "mint", Origin: "discord",
			Goal:  "Migrate session cookies to SameSite=Lax",
			Label: "in_progress",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/webapp/pull/131", Number: 131, State: "OPEN",
				Title: "chore: SameSite=Lax rollout", Checks: "· 2 pending", IsDraft: true,
				Owner: "acme", Repo: "webapp",
			}},
		},
		// Imported GitHub PR grokwork did not open — ship board "imported" badge.
		"w_preview_imported": {
			Project: "webapp", SessionKind: sessionstore.SessionKindImportedPR,
			OwnerName: "kai", Goal: "Docs: mention the rate-limit headers",
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/webapp/pull/140", Number: 140, State: "OPEN",
				Title: "Docs: mention the rate-limit headers", Owner: "acme", Repo: "webapp",
			}},
		},
		"1390000000000000004": {
			SessionID: "sess-d4", Project: "api", LastUser: "beam#0",
			OwnerName: "beam", Origin: "discord",
			Mode: "investigate",
			Goal: "Investigate slow N+1 queries on /orders",
		},
		// Support cases (Mode=case) across the phase pipeline → /projects/webapp/cases.
		"1390000000000000021": {
			SessionID: "case-a", Project: "webapp", Mode: "case", Phase: "intake",
			CaseKey:  "WEBAPP-21",
			Severity: "critical", CustomerTitle: "Checkout 500s for EU Visa cards",
			CustomerRef: "ZD-4821", ReporterID: "333333333333333333", ReporterName: "beam", Origin: "discord",
			OwnerID: "222222222222222222", OwnerName: "poon",
			// Filed three hours ago and still unanswered: past the one-hour
			// critical first-response target, so this row wears the breach chip.
			OpenedAt: previewStamp(-3 * time.Hour),
		},
		"1390000000000000022": {
			SessionID: "case-b", Project: "webapp", Mode: "case", Phase: "investigate",
			CaseKey:  "WEBAPP-22",
			Severity: "high", CustomerTitle: "Webhook retries fire twice for one order",
			CustomerRef: "ZD-4780", ReporterID: "333333333333333333", ReporterName: "beam", Origin: "discord",
			OwnerID: "111111111111111111", OwnerName: "mint",
			// Cross-reference to the older duplicate-charge case: same root
			// cause, different module. Renders outbound here, inbound there.
			RelatedCases:    []string{"WEBAPP-25"},
			OpenedAt:        previewStamp(-6 * time.Hour),
			FirstResponseAt: previewStamp(-5 * time.Hour),
			CustomerUpdate:  "We reproduced the duplicate retries on staging and are tracing the debounce window now — next update within the hour.",
			Dossier: &sessionstore.Dossier{
				Summary: "Retry queue re-enqueues per webhook event instead of per order; burst of events → duplicate settle jobs.",
			},
		},
		"1390000000000000023": {
			SessionID: "case-c", Project: "webapp", Mode: "case", Phase: "answered",
			CaseKey:  "WEBAPP-23",
			Severity: "medium", CustomerTitle: "How do refunds settle across currencies?",
			CustomerRef: "ZD-4790", ReporterName: "beam", Origin: "web",
			OwnerName: "poon",
			// Answered two days ago: the resolution clock is frozen while the
			// customer has it, so this shows "on hold" rather than a breach.
			OpenedAt:        previewStamp(-50 * time.Hour),
			FirstResponseAt: previewStamp(-48 * time.Hour),
			AnsweredAt:      previewStamp(-48 * time.Hour),
			CustomerUpdate:  "Refunds settle in the original charge currency at the captured FX rate; a worked example is in the reply draft.",
			Label:           "blocked",
		},
		"1390000000000000024": {
			SessionID: "case-d", Project: "webapp", Mode: "case", Phase: "fixing",
			CaseKey:  "WEBAPP-24",
			Severity: "high", CustomerTitle: "Session cookies dropped on Safari 17",
			CustomerRef: "ZD-4711", ReporterName: "mint", Origin: "discord",
			OwnerName: "mint",
			Dossier: &sessionstore.Dossier{
				Summary: "SameSite=Lax rollout regressed the payment-redirect return leg on Safari 17; needs Secure+None on the return cookie only.",
			},
		},
		"1390000000000000025": {
			SessionID: "case-e", Project: "webapp", Mode: "case", Phase: "shipping",
			CaseKey:  "WEBAPP-25",
			Severity: "critical", CustomerTitle: "Duplicate charges on retried payments",
			CustomerRef: "ZD-4695", ReporterName: "beam", Origin: "discord",
			OwnerName: "mint",
			// Assigned to the preview's logged-in admin, so the board shows an "eng"
			// chip and a non-zero "Mine" count next to case-d's "needs an engineer".
			EngineerID: "111111111111111111", EngineerName: "mint",
			ReporterID: "222222222222222222", IntakeSource: "web",
			OpenedAt: previewStamp(-30 * time.Hour), FirstResponseAt: previewStamp(-29*time.Hour - 20*time.Minute),
			EscalatedAt: previewStamp(-26 * time.Hour), EscalatedBy: "222222222222222222",
			CustomerUpdate: "Engineering has a fix in review; charges are deduplicated by idempotency key once it ships.",
			Dossier: &sessionstore.Dossier{
				Summary:     "A retry after a timeout sends the same charge again, because the **idempotency key** is made new for each attempt.",
				Environment: "Production, card payments only",
				ReproSteps:  []string{"Pay with a card that needs 3-D Secure", "Lose the connection before the answer comes", "Press Pay again"},
				Evidence:    []string{"Order 9313 has two settled charges, 41 seconds apart"},
				NextActions: []string{"Escalate note: four customers so far, please look today", "Refund the second charge of the affected orders"},
			},
			Issues: []sessionstore.TrackedIssue{{
				Owner: "acme", Repo: "webapp", Number: 77, Title: "Payments: one idempotency key per order", Keyword: "Fixes",
				URL: "https://github.com/acme/webapp/issues/77",
			}},
			PRs: []sessionstore.TrackedPR{{
				URL: "https://github.com/acme/webapp/pull/133", Number: 133, State: "OPEN",
				Title: "fix: idempotent settle jobs", Checks: "✓ 3 · ✗ 1",
				Owner: "acme", Repo: "webapp", CreatedAt: time.Now().Add(-6 * time.Hour),
			}},
		},
		"1390000000000000026": {
			SessionID: "case-f", Project: "webapp", Mode: "case", Phase: "closed",
			CaseKey:  "WEBAPP-26",
			Severity: "low", CustomerTitle: "Typo on the invoice footer",
			CustomerRef: "ZD-4602", ReporterName: "beam", Origin: "web",
			Resolution: "fixed", ResolutionNote: "Shipped in the July invoice template refresh.",
			OpenedAt: previewStamp(-80 * time.Hour), ResolvedAt: previewStamp(-7 * time.Hour), ResolvedBy: "111111111111111111",
		},
		// Just filed, with nothing but a long title in Thai.
		"1390000000000000027": {
			SessionID: "case-g", Project: "webapp", Mode: "case", Phase: "intake",
			CaseKey:  "WEBAPP-27",
			Severity: "low", CustomerTitle: "ลูกค้าแจ้งว่าไม่สามารถดาวน์โหลดใบเสร็จรับเงินย้อนหลังของเดือนที่แล้วได้จากหน้าประวัติการสั่งซื้อ",
			ReporterName: "beam", Origin: "web", IntakeSource: "web",
			OpenedAt: previewStamp(-4 * time.Minute),
		},
	}
	// The signed-in admin's chat with webapp's agent, and two sessions it runs.
	seedSessions["w_preview_agent"] = sessionstore.Entry{
		SessionID: "sess-agent", Agent: "claude", Project: "webapp", Origin: "web", Goal: "Project agent",
		SessionKind: sessionstore.SessionKindProjectAgent, Mode: bot.ModeChat,
		OwnerID: "111111111111111111", OwnerName: "mint",
	}
	// More chats for the phone's first page: one with a new answer and one that was read.
	// specs has none.
	for project, read := range map[string]int{"api": 0, "billing": 1} {
		seedSessions["w_preview_agent_"+project] = sessionstore.Entry{
			SessionID: "sess-agent-" + project, Agent: "claude", Project: project, Origin: "web", Goal: "Project agent",
			SessionKind: sessionstore.SessionKindProjectAgent, Mode: bot.ModeChat,
			OwnerID: "111111111111111111", OwnerName: "mint", AgentRead: new(read),
		}
	}
	for id, at := range map[string]string{
		"1390000000000000001": previewStamp(-20 * time.Minute), "1390000000000000003": previewStamp(-3 * time.Hour),
		"1390000000000000024": previewStamp(-5 * time.Hour), "1390000000000000025": previewStamp(-6 * time.Hour), "1390000000000000026": previewStamp(-7 * time.Hour),
	} {
		e := seedSessions[id]
		e.AgentUnits, e.UpdatedAt = []string{"w_preview_agent"}, at
		seedSessions[id] = e
	}
	for id, e := range seedSessions {
		if err := store.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}

	hist, err := history.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	// Token usage on the seeded turns so the spend report has something to fold.
	// The shape matters for review: claude turns carry a big cache-read share (the
	// prefix is re-charged every call), grok-4.5 is left unpriced below so the
	// "tokens but no dollars" rendering is visible on the same page as real costs.
	// The six short turns are stamped across August–October so the by-month
	// table has more than one row; the long case stays "now".
	claudeUsage := func(in, cacheRead, cacheWrite, out, resident int) *history.Usage {
		return &history.Usage{
			InputTokens: in, CacheReadTokens: cacheRead, CacheCreationTokens: cacheWrite,
			OutputTokens: out, ContextTokens: resident, ContextWindowTokens: 1_000_000,
		}
	}
	turns := []struct {
		thread string
		turn   history.Turn
	}{
		{"1390000000000000025", history.Turn{At: previewStamp(-29 * time.Hour), User: "beam#0", Prompt: "Support case (severity critical, ref ZD-4695): Duplicate charges on retried payments\n\nIntake notes:\nลูกค้าถูกตัดเงินสองครั้งสำหรับคำสั่งซื้อเดียวกัน หลังจากกดจ่ายเงินซ้ำเพราะหน้าเว็บค้าง\n\nOrder 9313, paid twice with the same card. The customer wants the second charge back today.", Response: "The second charge comes from our own retry. `settle/queue.go` makes a new idempotency key for each attempt, so the provider cannot tell that it is the same payment.", Status: "done", Elapsed: "3m10s", Project: "webapp", SessionID: "case-e", Agent: "claude", Model: "claude-opus-5"}},
		{"1390000000000000025", history.Turn{At: previewStamp(-25 * time.Hour), User: "mint#0", Prompt: "Fix it with one key per order.", Status: "error", Error: "Reached max turns before a final reply", Elapsed: "14m02s", Project: "webapp", SessionID: "case-e", Agent: "claude", Model: "claude-opus-5"}},
		{"1390000000000000025", history.Turn{At: previewStamp(-6*time.Hour + 2*time.Minute), User: "mint#0", Prompt: "Go on.", Response: "## Done\n\nEach order now keeps one idempotency key, and a retry sends the same one.\n\n- `settle/key.go` makes the key from the order and the amount.\n- `settle/queue.go` reads it instead of making its own.\n- A migration adds the key to orders that are still open.\n\n| Test | Before | After |\n| --- | --- | --- |\n| Retry after a timeout | 2 charges | 1 charge |\n| Two tabs | 2 charges | 1 charge |\n\nOne check still fails: the end-to-end test waits for the old key name. I did not change that test, because the mobile app may read the same name.\n\nThe orders that were charged twice are **not** refunded by this change. Support has to do that in the payment console.", Status: "done", Elapsed: "9m40s", Project: "webapp", SessionID: "case-e", Agent: "claude", Model: "claude-opus-5"}},
		{"1390000000000000001", history.Turn{At: "2026-08-12T09:00:00Z", User: "mint#0", Prompt: "The checkout E2E test is flaky on CI — it fails roughly 1 in 5 runs with a timeout waiting for the payment webhook. Find the race and fix it.", Response: "Found it: the retry queue debounces per-order but the test asserts on the first attempt. I widened the webhook wait and debounced the queue flush.\n\nOpened PR: https://github.com/acme/webapp/pull/128", Status: "done", Elapsed: "4m12s", Project: "webapp", SessionID: "sess-a1", Agent: "claude", Model: "claude-opus-5", Usage: claudeUsage(1_240, 186_400, 41_900, 9_820, 62_300)}},
		{"1390000000000000001", history.Turn{At: "2026-08-18T11:00:00Z", User: "mint#0", Prompt: "CI is still red on the lint job — fix it and push.", Response: "Working…", Status: "error", ExitCode: 1, Error: "Reached max turns before a final reply", Elapsed: "12m40s", Project: "webapp", SessionID: "sess-a1", Agent: "claude", Model: "claude-opus-5", Usage: claudeUsage(3_100, 812_000, 96_400, 28_300, 141_800)}},
		{"1390000000000000001", history.Turn{At: "2026-09-02T08:00:00Z", User: "poon#0", Prompt: "/fix-ci", Response: "gofmt drift in payment_retry.go — formatted, pushed, checks green except the flaky E2E which is queued.", Next: []string{"Run the flaky E2E again", "Skip it and ask for a review"}, Status: "done", Elapsed: "2m03s", Project: "webapp", SessionID: "sess-a1", Agent: "claude", Model: "claude-haiku-4-5", Usage: claudeUsage(880, 42_100, 11_200, 3_400, 28_900)}},
		{"1390000000000000002", history.Turn{At: "2026-09-14T16:00:00Z", User: "poon#0", Prompt: "Add standard X-RateLimit-Limit / Remaining / Reset headers to all public endpoints, with tests.", Response: "Done — middleware emits the three headers from the token bucket state; added table-driven tests.\n\nPR: https://github.com/acme/api/pull/86 (merged)", Status: "done", Elapsed: "9m51s", Project: "api", SessionID: "sess-b2", Agent: "grok", Model: "grok-4.5", Usage: &history.Usage{TotalTokens: 318_400}}},
		{"1390000000000000003", history.Turn{At: "2026-10-01T04:00:00Z", User: "mint#0", Prompt: "Start the SameSite=Lax migration for session cookies behind a flag.", Response: "", Status: "cancelled", Error: "Cancelled by owner via /cancel", Elapsed: "0m48s", Project: "webapp", SessionID: "sess-c3", Agent: "claude", Model: "claude-opus-5", Usage: claudeUsage(410, 9_800, 6_100, 1_240, 17_500)}},
		{"1390000000000000003", history.Turn{At: "2026-10-03T07:00:00Z", User: "mint#0", Prompt: "Resume: SameSite=Lax behind GROK_COOKIE_LAX flag, draft PR is fine.", Response: "Draft PR up: https://github.com/acme/webapp/pull/131 — flag default off, e2e matrix added for both modes.", Status: "done", Elapsed: "6m22s", Project: "webapp", SessionID: "sess-c3", Agent: "claude", Model: "claude-opus-5", Usage: claudeUsage(1_020, 274_500, 33_800, 12_600, 84_200)}},
	}
	for _, turn := range []history.Turn{
		{At: previewStamp(-26 * time.Hour), Prompt: "What is open right now?", Response: "Two pull requests are open:\n\n- [#128](https://github.com/acme/webapp/pull/128) has one failing check and changes requested.\n- [#131](https://github.com/acme/webapp/pull/131) is a draft, waiting on 2 checks."},
		{At: previewStamp(-25 * time.Hour), RunKind: bot.RunKindNotice, Response: "New conversation. The agent does not remember the messages before this."},
		{At: previewStamp(-3 * time.Hour), Prompt: "Continue the SameSite cookie work and get it out of draft.", Response: "I continued **Migrate session cookies to SameSite=Lax** and asked it to finish the e2e matrix and mark #131 ready."},
		{At: previewStamp(-2 * time.Hour), RunKind: bot.RunKindNotice, Response: "Failed: [Migrate session cookies to SameSite=Lax](/sessions/1390000000000000003?project=webapp) · [#131](https://github.com/acme/webapp/pull/131) draft"},
		{At: previewStamp(-40 * time.Minute), Prompt: "Merge #131", Status: "error", Error: "Interrupted by a restart. Nothing was re-run. Send the message again if you still want it."},
		{At: previewStamp(-20 * time.Minute), Prompt: "Fix whatever is failing on 128", Response: "The lint job fails on `payment_retry.go`. A session already covers that pull request, so I continued it instead of starting another:\n\n1. Format the file.\n2. Answer the review about the retry limit."},
		{At: previewStamp(-10 * time.Minute), RunKind: bot.RunKindNotice, Response: "Finished: [Fix flaky checkout test and stabilise the payment retry queue](/sessions/1390000000000000001?project=webapp) · [#128](https://github.com/acme/webapp/pull/128) open"},
		{At: previewStamp(-9 * time.Minute), RunKind: bot.RunKindReport, Prompt: "Session 1390000000000000001 finished", Response: "The flaky checkout fix is done. [#128](https://github.com/acme/webapp/pull/128) is open and its checks pass. Do you want me to merge it?"},
		{At: previewStamp(-5 * time.Minute), Prompt: "What is the state of everything?", Response: "Most of it is **moving**:\n\n- [PR #133](https://github.com/acme/webapp/pull/133) fixes the slow search, and PR #128 adds the retry. PR #128 still fails.\n- [The cookie session](/projects/webapp/sessions/1390000000000000003) works on PR #131.\n- The customer's report is [WEBAPP-22](/c/WEBAPP-22), and the cause is in issue #12. It is the #3 problem of the week.\n- #77 is old, and [#9999](https://github.com/acme/webapp/pull/9999) was a mistake. PR #9999 too.\n\n| Pull request | What |\n| --- | --- |\n| #140 | Dark mode |\n| [#155](https://github.com/acme/webapp/pull/155) | Dependencies |\n\n`#128` in code stays. See [the repository](https://github.com/acme/webapp) and [run 30](https://github.com/acme/webapp/actions/runs/30).", Next: []string{"Fix the checks of PR #128", "Merge #140", "What changed in the cookie session?"}},
	} {
		turn.Project, turn.User, turn.UserID = "webapp", "mint", "111111111111111111"
		if err := hist.Append("w_preview_agent", turn); err != nil {
			t.Fatal(err)
		}
	}
	if err := hist.Append("w_preview_agent_api", history.Turn{
		At: previewStamp(-5 * time.Hour), Project: "api", User: "mint", UserID: "111111111111111111", Prompt: "Which endpoints have no rate limit?",
		Response: "## Without a limit\n\n| Endpoint | Calls a day |\n| --- | --- |\n| `/v1/export` | 1,200 |\n| `/v1/report` | 300 |\n\nI would start with `/v1/export`.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Append("w_preview_agent_billing", history.Turn{
		At: previewStamp(-6 * time.Hour), Project: "billing", User: "mint", UserID: "111111111111111111", Prompt: "Does the login page use the old cookie?",
		Response: "No, the login page does not use that cookie. It is only read in the checkout.",
	}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range turns {
		if err := hist.Append(tt.thread, tt.turn); err != nil {
			t.Fatal(err)
		}
	}
	// A case with a long investigation, so the phone layout can be reviewed in
	// the state it is actually hard in: the rail's actions (escalate, close)
	// sit past a screen-height of turns and are only reachable through the
	// action sheet.
	shotPath := filepath.Join(cfg.DataDir, "preview-shot.png")
	writePreviewShot(t, shotPath)
	logPath := filepath.Join(cfg.DataDir, "preview-webhook.log")
	if err := os.WriteFile(logPath, []byte("2026-08-28T09:12:04Z charge.updated order=9313 evt=evt_1\n2026-08-28T09:12:04Z charge.updated order=9313 evt=evt_2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A photo that somebody sent to the agent.
	if err := hist.AppendFiles("w_preview_agent", history.Turn{
		At: previewStamp(-2 * time.Minute), User: "mint#0", Prompt: "A customer sent this. Please file a case for it.",
		Response: "I filed [WEBAPP-22](/c/WEBAPP-22) and put the screenshot on it. The payment page shows a timeout after **30 seconds**.",
		Next:     []string{"Start a fix for it", "What else is open?"},
		Status:   "done", Project: "webapp", Agent: "claude", Model: "claude-opus-5",
	}, []history.File{{Path: shotPath, Name: "Photo 1.png", ContentType: "image/png", ID: "f_preview001"}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 14; i++ {
		turn := history.Turn{
			User: "mint#0",
			Prompt: fmt.Sprintf("Round %d: narrow the duplicate-settle window — check the debounce key, "+
				"the webhook dedupe table and the retry backoff for order #9313.", i),
			Response: fmt.Sprintf("Round %d findings: the debounce key is per *event id*, not per order, so a "+
				"burst of `charge.updated` webhooks for one order each open their own settle job.\n\n"+
				"- `webhook/dedupe.go:71` keys on `evt.ID`\n"+
				"- `settle/queue.go:184` enqueues unconditionally after dedupe\n"+
				"- reproduced locally with 6 events in a 200ms window\n\n"+
				"Next: confirm the same key is used on the invoicing path before proposing a fix.", i),
			Status: "done", Elapsed: "3m0" + strconv.Itoa(i%10) + "s",
			Project: "webapp", SessionID: "case-b",
			Agent: "claude", Model: "claude-sonnet-5",
			Usage: claudeUsage(700+i*40, 30_000+i*9_000, 8_000+i*400, 2_100+i*90, 24_000+i*7_000),
		}
		var files []history.File
		if i == 1 {
			files = []history.File{
				{Path: shotPath, Name: "checkout-timeout.png", ContentType: "image/png"},
				{Path: logPath, Name: "webhook-burst.log", ContentType: "text/plain"},
			}
		}
		if err := hist.AppendFiles("1390000000000000022", turn, files); err != nil {
			t.Fatal(err)
		}
	}
	xlsx := filepath.Join(cfg.DataDir, "preview-report.xlsx")
	if err := os.WriteFile(xlsx, []byte("xlsx-demo"), 0o600); err != nil {
		t.Fatal(err)
	}
	att, err := hist.PutArtifact("1390000000000000022", history.File{
		Path: xlsx, Name: "settle-dupes.xlsx", ContentType: "application/vnd.ms-excel", Rel: "notes/settle-dupes.xlsx",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Append("1390000000000000022", history.Turn{
		User: "mint#0", Prompt: "Export the duplicate-settle cases as a spreadsheet.",
		Response: "Wrote notes/settle-dupes.xlsx — download it from this session.",
		Status:   "done", Elapsed: "1m12s", Project: "webapp", SessionID: "case-b",
		Agent: "claude", Model: "claude-sonnet-5",
		Usage:     claudeUsage(640, 22_000, 6_400, 1_800, 31_000),
		Artifacts: []history.Attachment{att},
	}); err != nil {
		t.Fatal(err)
	}

	// Repo catalog so the commits browser and PR diff resolve without gh.
	if err := cfg.SetProjectGitHubRepos("webapp", []config.GitHubRepoRef{{Owner: "acme", Repo: "webapp"}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectGitHubRepos("api", []config.GitHubRepoRef{{Owner: "acme", Repo: "api"}}); err != nil {
		t.Fatal(err)
	}

	if err := cfg.SetAgentSettings(config.AgentSettings{Model: config.ModelAuto, ProjectAgentModel: "claude-opus-5-6-medium", QuickReviewModel: cfg.QuickReviewModel, GrokBin: cfg.GrokBin, ClaudeBin: cfg.ClaudeBin, Auto: &config.AutoModel{
		Light: []string{"claude-haiku-5-5-high"}, Standard: []string{"claude-opus-5-6-medium", "grok-4.7-high", "gemini-4-neon-high"},
	}}); err != nil {
		t.Fatal(err)
	}
	b := bot.New(cfg, store, hist)
	bot.RecordQuotaForTest(b, "grok", "", quota.Update{Windows: []quota.Window{{Name: "weekly", UsedPercent: 100, ResetsAt: time.Now().Add(20 * time.Hour)}}})
	bot.RecordQuotaForTest(b, "claude", "", quota.Update{Windows: []quota.Window{
		{Name: "five_hour", UsedPercent: 4, ResetsAt: time.Now().Add(3 * time.Hour)},
		{Name: "seven_day", UsedPercent: 61.5, ResetsAt: time.Now().Add(90 * time.Hour)},
	}})
	bot.RecordQuotaForTest(b, "antigravity", "", quota.Update{Windows: []quota.Window{{Name: "seven_day", UsedPercent: 38, ResetsAt: time.Now().Add(50 * time.Hour)}}})
	links, err := identity.New(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := links.Link("google:preview", "111111111111111111", ""); err != nil {
		t.Fatal(err)
	}
	b.SetIdentity(links)
	stopBotOnCleanup(t, b)
	srv := New(cfg, store, hist, b)
	// A live case run so the board shows the running chip on the investigate lane.
	if err := bot.SeedActiveRunForTest(srv.bot, "1390000000000000022", "webapp",
		"Trace the duplicate webhook retries",
		"Reproduced: two settle jobs enqueue for order #9313 when webhooks burst…"); err != nil {
		t.Fatal(err)
	}
	liveShot := filepath.Join(cfg.DataDir, "preview-live.png")
	writePreviewShot(t, liveShot)
	bot.PublishRunAttachmentsForTest(srv.bot, "1390000000000000022", []string{liveShot, logPath})
	if previewAuth {
		sid, _, err := srv.LoginAs("111111111111111111", "mint", config.WebRoleAdmin)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "preview: auth on — in devtools run: document.cookie = %q\n",
			sessionCookieName+"="+sid+"; path=/")
		token, _, err := srv.loginTokens.Mint(logintoken.MintOpts{OwnerID: "111111111111111111"})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "preview: iOS app login token (needs HTTPS in front of this server): %s\n", token)
	}
	// Team review history for acme/webapp#128 (PR detail card + ship rollup).
	if rev := srv.bot.Reviews(); rev != nil {
		const head = "4f2c9ae0b17d43c2e8a95f61b2d4c8e9a1f03b57"
		_, _ = rev.SubmitReview(reviewstore.Review{
			Owner: "acme", Repo: "webapp", Number: 128, Project: "webapp",
			HeadSHA:    "b7d21c3aa90f14e2d6c88b5f0a3e97d1c2f4a6b8",
			Verdict:    reviewstore.VerdictApproved,
			Body:       "Queue drain logic looks right — ship once e2e is green.",
			ReviewerID: "222222222222222222", ReviewerName: "poon",
			At: time.Date(2026, 7, 20, 16, 5, 0, 0, time.UTC),
		})
		_, _ = rev.SubmitReview(reviewstore.Review{
			Owner: "acme", Repo: "webapp", Number: 128, Project: "webapp",
			HeadSHA:    head,
			Verdict:    reviewstore.VerdictChangesRequested,
			Body:       "Debounce window swallows the first retry when the webhook lands mid-settle — needs a test for that path.",
			ReviewerID: "333333333333333333", ReviewerName: "beam",
			At: time.Date(2026, 7, 21, 10, 40, 0, 0, time.UTC),
		})
		_, _ = rev.RequestReview(reviewstore.Request{
			Owner: "acme", Repo: "webapp", Number: 128, Project: "webapp",
			HeadSHA:     head,
			RequesterID: "222222222222222222", RequesterName: "poon",
			ReviewerID: "111111111111111111", ReviewerName: "mint",
			Note: "Re-check the idempotency key change in the settle path.",
		})
	}
	seedPreviewDeploys(t, srv)
	seedPreviewFiles(t, srv, cfg)
	seedPreviewMemory(t, srv)
	seedPreviewSuggestedNotes(t, srv)
	seedPreviewReady(t, srv)
	seedPreviewWeekly(t, srv)
	if previewAuth {
		seedPreviewMessages(t, srv)
	}
	seedPreviewSchedules(t, srv)
	seedPreviewNextSteps(t, srv)
	seedPreviewErrors(t, srv)
	seedPreviewChecks(t, srv)
	seedPreviewAudit(t, srv)
	bot.SetOverlapsForTest(srv.bot, map[string][]bot.Overlap{"1390000000000000001": {
		{ThreadID: "w_preview_ready_149", State: bot.OverlapConflict, Files: []string{"internal/checkout/total.go", "internal/checkout/discount.go"}},
		{ThreadID: "1390000000000000022", State: bot.OverlapUnknown, Files: []string{"internal/checkout/total.go"}},
		{ThreadID: "w_preview_ready_152", State: bot.OverlapClean, Files: []string{"README.md"}},
	}})
	// Synthetic git/gh so the diff review UI can be exercised with a large
	// changeset: /projects/webapp/commits → commit detail (lazy per-file
	// hunks), /prs/acme/webapp/128/diff for the PR surface.
	srv.ghRunner = previewGitRunner()
	// Never the real push services.
	srv.webPush.client = webpush.NewClient(previewPush{})
	seedPreviewPictures(t, srv)
	// Nothing that the bot does here may reach GitHub.
	srv.bot.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "comment") {
			return []byte("https://github.com/acme/webapp/pull/128#issuecomment-9\n"), nil
		}
		return nil, errors.New("no GitHub in the preview")
	})
	// The chat and a session are at work, with messages that wait.
	for _, q := range [][4]string{
		{"w_preview_agent", "q1", "111111111111111111", "When that is done, merge #140 and tell me what is left for this week."},
		{"1390000000000000003", "q2", "111111111111111111", "Also add a test for Safari 17.\n\nIt is the one that customers use."},
		{"1390000000000000003", "q3", "222222222222222222", "Please keep the flag off by default."},
	} {
		if err := bot.SeedQueuedFollowupForTest(b, q[0], "webapp", q[1], q[2], map[string]string{"111111111111111111": "mint", "222222222222222222": "poon"}[q[2]], q[3]); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "preview: http://%s (kill the test to stop)\n", ln.Addr())
	if ms, _ := strconv.Atoi(os.Getenv("GROKWORK_WEB_PREVIEW_DELAY_MS")); ms > 0 {
		delay := time.Duration(ms) * time.Millisecond
		slow := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/static/") && r.URL.Path != "/events" {
				fmt.Fprintf(os.Stderr, "preview: %s %s\n", r.Method, r.URL.Path)
				time.Sleep(delay)
			}
			srv.Handler().ServeHTTP(w, r)
		})}
		if err := slow.Serve(ln); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := srv.App().Serve(ln); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewAudit fills three pages of the audit log, with every outcome, an action
// that has no label, a person nobody knows, and a damaged line.
func seedPreviewAudit(t *testing.T, srv *Server) {
	t.Helper()
	const mint, poon = "111111111111111111", "222222222222222222"
	rows := []audit.Event{
		{Action: audit.ActionPRMerge, Actor: mint, Role: "admin", OK: true, Detail: map[string]any{"project": "webapp", "owner": "acme", "repo": "webapp", "number": 128, "method": "squash", "source": "web-app"}},
		{Action: audit.ActionSessionReset, Actor: poon, Error: "forbidden: not thread owner, co-owner, or project admin", Detail: map[string]any{"project": "webapp", "threadId": "1390000000000000001", "source": "discord"}},
		{Action: "deploy.trigger", Actor: mint, Role: "admin", OK: true, Detail: map[string]any{"project": "api", "service": "api", "env": "production", "ref": "main", "source": "web-app"}},
		{Action: audit.ActionConfigAddTeamMember, Actor: mint, Role: "admin", OK: true, Detail: map[string]any{"project": "webapp", "key": "eng", "id": "discord:555555555555555555", "source": "web-app"}},
		{Action: audit.ActionLoginFail, Actor: "github:4815162342", Error: "not authorized"},
		{Action: audit.ActionGitCherryPick, Actor: poon, Role: "member", Error: "git push: remote rejected the branch staging, which moved while the commits were copied", Detail: map[string]any{"project": "webapp", "target": "staging", "shas": []string{"4f2c9ae", "b7d21c3"}, "source": "web-app"}},
		{Action: audit.ActionSessionStart, Actor: poon, Role: "member", OK: true, Detail: map[string]any{"project": "webapp", "kind": "fix", "threadId": "1390000000000000022", "source": "discord", "origin": "discord"}},
		{Action: audit.ActionAccessDeny, Actor: audit.ActorAnonymous, Error: "bad_token", Detail: map[string]any{"reason": "bad_token", "source": "user-api"}},
		{Action: "future.action", Actor: mint, Role: "admin", OK: true, Detail: map[string]any{"text": "<b>shown as text</b> [not a link](https://example.com)"}},
		{Action: audit.ActionAgentMemoryWrite, Actor: poon, OK: true, Detail: map[string]any{"project": "webapp", "name": "payment-retries", "source": "agent"}},
		{Action: audit.ActionConfigSettings, Actor: mint, Role: "admin", OK: true, Detail: map[string]any{"section": "notify", "longMs": 60000, "source": "web-app"}},
	}
	now := time.Now().UTC().Truncate(time.Second)
	for i := 129; i >= 0; i-- {
		ev := rows[i%len(rows)]
		ev.Time = now.Add(-time.Duration(i) * 47 * time.Minute)
		if err := srv.audit.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	torn := filepath.Join(srv.audit.Dir(), now.AddDate(0, 0, -30).Format("2006-01-02")+".jsonl")
	if err := os.WriteFile(torn, []byte(`{"time":"2026-01-01T10:00:00Z","action":"pr.me`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewErrors gives webapp a deploys.app with three errors that the error watch
// found: one with a cause, one that is investigated now, and one over the limit.
func seedPreviewErrors(t *testing.T, srv *Server) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	issue := func(id, title string, count int, ago time.Duration) map[string]any {
		return map[string]any{
			"id": id, "deployment": "api", "location": "gke-1", "title": title, "status": "open", "count": count,
			"firstSeen": now.Add(-ago), "lastSeen": now.Add(-time.Minute), "sampleMessage": "panic: " + title + "\n\ngoroutine 1 [running]:\nmain.checkout(0x0)\n\t/app/checkout.go:42 +0x1d",
		}
	}
	issues := []map[string]any{
		issue("iss_cart", "assignment to entry in nil map", 214, 40*time.Minute),
		issue("iss_mail", "smtp: connection refused", 12, 20*time.Minute),
		issue("iss_rare", "context deadline exceeded", 1, 15*time.Minute),
		issue("iss_old", "invalid coupon code", 9031, 90*24*time.Hour),
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := map[string]any{"issues": issues}
		if strings.HasSuffix(r.URL.Path, "error.get") {
			var req deploys.GetReq
			_ = json.NewDecoder(r.Body).Decode(&req)
			for _, is := range issues {
				if is["id"] == req.ID {
					result = map[string]any{"issue": is}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(api.Close)
	srv.deploysNew = func(opts deploys.Options) *deploys.Client {
		c := deploys.New(opts)
		c.Endpoint, c.HTTP = api.URL, api.Client()
		return c
	}
	if err := srv.cfg.SetProjectErrorsDeploys("webapp", true, "acme", "", "", "tok", false); err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.SetProjectErrorWatch("webapp", true, 5, "111111111111111111", "mint", now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	flows := []config.ActionsDeploy{
		{Repo: "acme/webapp", Workflow: "deploy.yml", Env: "production"},
		{Repo: "acme/webapp", Workflow: "deploy.yml", Env: "staging", Branches: []string{"release-*"}, Title: "to staging"},
	}
	for _, d := range flows {
		if err := srv.cfg.SetActionsDeploy("webapp", d); err != nil {
			t.Fatal(err)
		}
	}
	found := func(i int, f errwatch.Found) errwatch.Found {
		is := issues[i]
		f.Error = sessionstore.TrackedError{Provider: "deploys", ID: is["id"].(string), Title: is["title"].(string), Location: "gke-1", Resource: "api"}
		f.FirstSeen = is["firstSeen"].(time.Time)
		f.FoundAt = f.FirstSeen.Add(2 * time.Minute)
		if f.SessionID != "" {
			f.StartedAt = f.FoundAt
		}
		return f
	}
	deployed := &errwatch.Deploy{
		RunID: "d_0123456789abcdef0123456789abcdef", Service: "api", Env: "production", ShortSHA: "4f2c9ae",
		StartedAt: now.Add(-50 * time.Minute), EndedAt: now.Add(-45 * time.Minute),
		PRs: []errwatch.PR{{Owner: "acme", Repo: "webapp", Number: 151}, {Owner: "acme", Repo: "webapp", Number: 155}},
	}
	byActions := &errwatch.Deploy{
		RunID: "3017", Repo: "acme/webapp", Workflow: "deploy.yml", Service: "webapp", Env: "production", ShortSHA: "b7d21c3",
		StartedAt: now.Add(-30 * time.Minute), EndedAt: now.Add(-24 * time.Minute), PRs: []errwatch.PR{{Owner: "acme", Repo: "webapp", Number: 149}},
	}
	if err := srv.bot.ErrorWatch().Update("webapp", func(p *errwatch.Project) error {
		p.Workflows = map[string]*errwatch.Workflow{
			flows[0].Key(): {CheckedAt: now.Add(-3 * time.Minute), LastRunAt: byActions.StartedAt},
			flows[1].Key(): {CheckedAt: now.Add(-3 * time.Minute)},
		}
		p.Sources = map[string]*errwatch.Source{"deploys": {Target: "t", Since: now.Add(-48 * time.Hour), CheckedAt: now.Add(-3 * time.Minute)}}
		p.Found = []errwatch.Found{
			found(0, errwatch.Found{SessionID: "1390000000000000001", Reported: true, Deploy: deployed, Cause: "The checkout writes to the cart's map before anything makes it, when a guest has no cart yet. #151 removed the line that made it."}),
			found(1, errwatch.Found{SessionID: "1390000000000000022", Deploy: byActions}),
			found(2, errwatch.Found{Note: "the daily limit was reached"}),
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.bot.QueueInbox("111111111111111111", inbox.KindError, "New error · assignment to entry in nil map", "The checkout writes to the cart's map before anything makes it, when a guest has no cart yet.",
		bot.ErrorPath("webapp", "deploys", "iss_cart", "gke-1", "api"), "1390000000000000001", "webapp"); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewNextSteps leaves a chain in webapp's chat, with a step that is held, one that
// waits for something that may never come, and one that was cancelled.
func seedPreviewNextSteps(t *testing.T, srv *Server) {
	t.Helper()
	store, now := srv.bot.NextSteps(), time.Now()
	add := func(after nextstep.After, do nextstep.Do, edit func(*nextstep.Step)) string {
		t.Helper()
		s, err := store.Add(nextstep.Step{Project: "webapp", OwnerID: "111111111111111111", OwnerName: "mint", After: after, Do: do}, now.Add(-2*time.Hour))
		if err == nil && edit != nil {
			_, err = store.Update(s.ID, []nextstep.State{nextstep.Waiting}, edit)
		}
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	cookies := nextstep.After{Session: "1390000000000000003", Until: nextstep.UntilMerged}
	logout := add(cookies, nextstep.Do{Tool: nextstep.StartSession, Title: "Logout page", Mode: "fix", Prompt: "Build the **logout page** at `/logout`.\n\n- End the session on the server, not only the cookie.\n- Show a link back to the sign-in page.\n\nThe cookie change is in #131, which is merged when you start."}, nil)
	settings := add(nextstep.After{Step: logout, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.StartSession, Title: "Settings page", Prompt: "Build the settings page."}, nil)
	add(nextstep.After{Step: settings, Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.Deploy, Services: []string{"api"}, Env: "staging"}, nil)
	add(cookies, nextstep.Do{Tool: nextstep.Merge, PR: &nextstep.PR{Owner: "acme", Repo: "webapp", Number: 128, SHA: "4f2c9ae"}}, func(s *nextstep.Step) {
		s.State, s.SeenSHA, s.Why = nextstep.Held, "b7d21c3f00", "The pull request has commits that were not there when you asked for this."
	})
	add(nextstep.After{Session: "1390000000000000001", Until: nextstep.UntilMerged}, nextstep.Do{Tool: nextstep.ContinueSession, Session: "1390000000000000001", Prompt: "Remove the old queue."}, func(s *nextstep.Step) {
		s.Why = "The session ended without anything to merge."
	})
	gone := add(nextstep.After{PR: &nextstep.PR{Owner: "acme", Repo: "webapp", Number: 131}}, nextstep.Do{Tool: nextstep.StartSession, Title: "Remove the cookie flag after the migration has been live for a while", Prompt: "Remove it."}, nil)
	if _, err := store.Stop(gone, []nextstep.State{nextstep.Waiting}, nextstep.Cancelled, "Pull request #131 was closed without a merge.", now); err != nil {
		t.Fatal(err)
	}
}

func seedPreviewSchedules(t *testing.T, srv *Server) {
	t.Helper()
	now := time.Now()
	for _, x := range []struct {
		schedule.Draft
		edit func(*schedule.Schedule)
	}{
		{schedule.Draft{Name: "Weekly dependency update", Mode: "fix", LimitUSD: 20, Prompt: "Update the dependencies.\n\nRun the tests, and open one pull request with all of them.", When: schedule.Cadence{Every: schedule.Weekly, Days: []int{1}, Time: "09:00", Zone: "Asia/Bangkok"}}, func(s *schedule.Schedule) {
			s.Runs = []schedule.Run{
				{At: now.Add(-21 * 24 * time.Hour), SessionID: "1390000000000000001"},
				{At: now.Add(-14 * 24 * time.Hour), Skipped: "the last run is still going"},
				{At: now.Add(-7 * 24 * time.Hour), SessionID: "w_preview_ready_155"},
				{At: now.Add(-3 * time.Hour), SessionID: "1390000000000000022", By: "111111111111111111"},
			}
		}},
		{schedule.Draft{Name: "Monthly security review", Mode: "investigate", Prompt: "Look for security problems in what changed this month.", When: schedule.Cadence{Every: schedule.Monthly, Day: 1, Time: "02:00", Zone: "Asia/Bangkok"}}, nil},
		{schedule.Draft{Name: "Morning error report", Mode: "investigate", Prompt: "Summarize the new errors since yesterday.", When: schedule.Cadence{Every: schedule.Weekly, Days: []int{1, 2, 3, 4, 5}, Time: "08:30", Zone: "Asia/Bangkok"}}, func(s *schedule.Schedule) {
			s.Paused, s.Stopped, s.OwnerID, s.OwnerName = true, "its owner no longer has access to the project", "999999999999999999", "kai"
		}},
	} {
		s, err := srv.bot.Schedules().Save("webapp", "", x.Draft, "111111111111111111", "mint", now)
		if err != nil {
			t.Fatal(err)
		}
		if x.edit == nil {
			continue
		}
		if _, err := srv.bot.Schedules().Update("webapp", s.ID, func(s *schedule.Schedule) error { x.edit(s); return nil }); err != nil {
			t.Fatal(err)
		}
	}
}

// previewHeadSHA is the commit every pull request page of the preview shows.
const previewHeadSHA = "4f2c9ae0b17d43c2e8a95f61b2d4c8e9a1f03b57"

// seedPreviewReady fills Today's "Ready to merge" and the merge queue: #155 waits
// for checks, and the rest wait for a person.
// seedPreviewMessages has poon write to the signed-in admin, and hand a session over.
func seedPreviewMessages(t *testing.T, srv *Server) {
	t.Helper()
	const mint, poon = "111111111111111111", "222222222222222222"
	if _, _, err := srv.LoginAs(poon, "poon", config.WebRoleMember); err != nil {
		t.Fatal(err)
	}
	send := func(d bot.MessageDraft) messages.Conversation {
		c, _, err := srv.bot.SendMessage(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := send(bot.MessageDraft{Project: "webapp", From: bot.Actor{ID: mint}, To: []string{poon}, CaseKey: "WEBAPP-22", Via: messages.BySessionAgent, ViaSession: "1390000000000000022",
		Text: "The retry queue adds one job for each event, so one order can settle twice.\n\n- Should a job be unique per **order**, or per payment?\n- Is it safe to drop the extra jobs that wait now?"})
	send(bot.MessageDraft{ConversationID: c.ID, From: bot.Actor{ID: poon}, Text: "Per payment: an order can have two after a refund. Dropping them is safe, they do nothing the second time."})
	c = send(bot.MessageDraft{Project: "webapp", From: bot.Actor{ID: mint}, To: []string{poon}, PR: "acme/webapp#128", Subject: "Can you look before I merge?", Text: "Mostly the drain on shutdown."})
	if _, err := srv.bot.SetConversationRead(c.ID, mint, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.sessions.Patch("1390000000000000024", func(e *sessionstore.Entry) { e.OwnerID, e.OwnerName = poon, "poon" }); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	shot, doc := filepath.Join(dir, "checkout on a phone.png"), filepath.Join(dir, "refund rules 2027.pdf")
	writePreviewShot(t, shot)
	if err := os.WriteFile(doc, previewPDF, 0o600); err != nil {
		t.Fatal(err)
	}
	c = send(bot.MessageDraft{Project: "webapp", From: bot.Actor{ID: poon}, To: []string{mint}, SessionID: "w_preview_ready_152", Subject: "The refund text is cut off on small phones", Files: []string{shot, doc},
		Text: "The button covers the last line of the reason. The rules for the text are in the PDF."})
	send(bot.MessageDraft{ConversationID: c.ID, From: bot.Actor{ID: mint}, Text: "Thanks, I see it. Does it also happen in landscape?", RemindDays: 3})
	// The timer does not run in tests, so this one is told here.
	c = send(bot.MessageDraft{Project: "webapp", From: bot.Actor{ID: mint}, To: []string{poon}, Subject: "Which bank holidays do we skip?", Text: "I need the list before I can finish the payout dates.", RemindDays: 1})
	if _, err := srv.bot.Messages().Update(c.ID, func(c *messages.Conversation) error {
		c.SetReminder(mint, messages.Reminder{At: time.Now().UTC(), Sent: true})
		c.SetRead(mint, false)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.bot.QueueInbox(mint, inbox.KindMessage, "Nobody has answered: "+c.Subject, "", "/messages/"+c.ID, "", c.Project); err != nil {
		t.Fatal(err)
	}
	send(bot.MessageDraft{Project: "webapp", From: bot.Actor{ID: poon}, To: []string{mint}, CaseKey: "WEBAPP-24", HandOver: true,
		Text: "I am away from tomorrow. The cause is known, and the fix needs a test on Safari 17.\n\n**Next:** set `Secure` and `SameSite=None` on the return cookie only."})
}

// seedPreviewWeekly fills this week and the last one for the weekly summary.
func seedPreviewWeekly(t *testing.T, srv *Server) {
	t.Helper()
	now := time.Now().UTC()
	monday := weekly.Start(now)
	for i, title := range []string{
		"fix: round the tax on each line", "Show the delivery date in the cart", "feat: export orders as CSV, with a filter for the country and the day",
		"chore: update the image library", "fix: the search box loses focus", "Send the receipt again from the order page",
	} {
		for back := range 2 {
			n, project := 160+i+10*back, []string{"webapp", "api"}[i%2]
			id := fmt.Sprintf("w_preview_week_%d", n)
			end := monday.AddDate(0, 0, -7*back).Add(time.Duration(9+21*i) * time.Hour)
			if end.After(now) {
				continue
			}
			if err := srv.sessions.Set(id, sessionstore.Entry{
				Project: project, Goal: title, OwnerName: "mint", Label: sessionstore.LabelDone, UpdatedAt: end.Format(time.RFC3339),
				PRs: []sessionstore.TrackedPR{{
					URL: fmt.Sprintf("https://github.com/acme/%s/pull/%d", project, n), Number: n, State: "MERGED", Title: title,
					Owner: "acme", Repo: project, HeadSHA: "head", CreatedAt: end.Add(-8 * time.Hour), EndedAt: end,
					ReadySHA: "head", ReadyAt: end.Add(-time.Duration(25+70*i) * time.Minute),
				}},
			}); err != nil {
				t.Fatal(err)
			}
			for _, before := range []time.Duration{9 * time.Hour, time.Duration(5+i%3) * time.Hour} {
				if err := srv.history.Append(id, history.Turn{
					At: end.Add(-before).Format(time.RFC3339), User: "mint#0", UserID: "111111111111111111", Prompt: title, Response: "Done.",
					Status: "done", Elapsed: "14m 5s", Project: project, RunKind: "fix", Agent: "claude", Model: "claude-opus-5",
					Usage: &history.Usage{InputTokens: 2_400, CacheReadTokens: 640_000, CacheCreationTokens: 90_000, OutputTokens: 21_000},
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func seedPreviewReady(t *testing.T, srv *Server) {
	t.Helper()
	now := time.Now().UTC()
	for n, pr := range map[int]struct {
		title, owner, state string
		opened              time.Duration
	}{
		151: {"fix: keep the cart when the session expires", "mint", "CLEAN", 40 * time.Minute},
		152: {"Show the refund reason on the order page, and let support edit it before the customer sees it", "beam", "BEHIND", 26 * time.Hour},
		155: {"chore: update dependencies", "mint", "CLEAN", 3 * time.Hour},
		149: {"feat: gift cards at checkout", "kai", "DIRTY", 5 * time.Hour},
		97:  {"feat: try the new search index", "kai", "CLEAN", 40 * 24 * time.Hour},
	} {
		at := now.Add(-pr.opened)
		if err := srv.sessions.Set(fmt.Sprintf("w_preview_ready_%d", n), sessionstore.Entry{
			Project: "webapp", Goal: pr.title, OwnerName: pr.owner, UpdatedAt: at.Format(time.RFC3339),
			PRs: []sessionstore.TrackedPR{{
				URL: fmt.Sprintf("https://github.com/acme/webapp/pull/%d", n), Number: n, State: "OPEN",
				Title: pr.title, Owner: "acme", Repo: "webapp", Checks: "✓ 5",
				HeadSHA: "head", BaseSHA: "base", BaseRef: "main", CreatedAt: at,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		srv.bot.RememberMergeStatus("acme", "webapp", n, ghpr.MergeStatus{HeadSHA: "head", BaseTip: "base", MergeStateStatus: pr.state}, "head", "base")
	}
	for n, r := range map[int]quickreview.Record{
		151: {Review: quickreview.Review{Summary: "A cart now stays when the session expires, and is merged with the saved one after sign-in.", Check: []string{"Sign in on a second device while a cart is open."}}},
		152: {
			Review: quickreview.Review{
				Summary: "The order page shows why a refund was made, and support can change that text before the customer sees it.",
				Check:   []string{"Edit a reason and open the order as the customer."},
				Findings: []quickreview.Finding{
					{Severity: quickreview.High, File: "internal/payment/refund_reason_service.go", Line: 48, Title: "A second save refunds the order again", Detail: "saveReason calls Refund whenever the order is paid. After an edit the order is still paid until the job runs, so the refund is made twice."},
					{Severity: quickreview.Low, Title: "The reason has no length limit"},
				},
			},
			Sensitive: []string{"internal/payment/refund_reason_service.go"}, Unread: []string{"package-lock.json"},
		},
		128: {Review: quickreview.Review{Summary: "Payment webhooks are collected for two seconds, so one order starts one settle job.", Findings: []quickreview.Finding{{Severity: quickreview.Medium, File: "internal/queue/retry.go", Line: 91, Title: "The timer is not stopped on shutdown"}}}, FailedSHA: "x", FailedAt: now, Error: "exit 1: usage limit reached"},
	} {
		if err := srv.bot.QuickReviews().Update(quickreview.PR{Project: "webapp", Owner: "acme", Repo: "webapp", Number: n}, now, func(q *quickreview.Record) {
			pr := q.PR
			*q = r
			files := map[int][]quickreview.File{
				128: {{Path: "internal/queue/retry.go", Patch: "@@ -1 +1 @@\n+x"}},
				151: {{Path: "web/cart.ts", Patch: "@@ -1 +1 @@\n+x"}},
				152: {{Path: "internal/payment/refund_reason_service.go", Patch: "@@ -1 +1 @@\n" + strings.Repeat("+x\n", 240)}, {Path: "web/order/refund.svelte", Patch: "@@ -1 +1 @@\n+x"}},
			}[n]
			q.Rules = quickreview.Rate(quickreview.Change{Files: files}, quickreview.RuleInput{
				Sensitive: r.Sensitive, Unread: r.Unread, Jobs: []quickreview.TestJob{{Name: "ci", Dir: "."}},
			})
			q.Passed, q.Review.Person = []string{"ci"}, quickreview.NeedNone
			q.PR, q.HeadSHA, q.At, q.Model, q.Files = pr, "head", now.Add(-5*time.Minute), "claude-haiku-5-5-high", 9
			if n == 128 {
				q.HeadSHA = previewHeadSHA
			}
			deep := quickreview.DeepReview{Session: fmt.Sprintf("w_deep%d", n), State: quickreview.DeepDone, HeadSHA: previewHeadSHA, ByID: "222222222222222222", By: "poon", Model: "claude-opus-5-6-medium", StartedAt: now.Add(-40 * time.Minute), EndedAt: now.Add(-31 * time.Minute)}
			switch n {
			case 151:
				deep.Summary = "The cart is merged once, and a second sign-in changes nothing."
				q.Deeps = []quickreview.DeepReview{deep}
			case 152:
				deep.HeadSHA, deep.Summary = strings.Repeat("b8", 20), "The text can be changed, but each change refunds the order again."
				deep.Findings = []quickreview.Finding{{Severity: quickreview.Critical, File: "internal/payment/refund_reason_service.go", Line: 48, Title: "A second save refunds the order again", Detail: "Nothing marks the refund as made."}}
				deep.Comment, deep.CommentURL = quickreview.CommentPosted, "https://github.com/acme/webapp/pull/152#issuecomment-3"
				failed := deep
				failed.Session, failed.State, failed.HeadSHA, failed.Summary, failed.Findings, failed.Comment, failed.CommentURL = "w_deep152b", quickreview.DeepFailed, previewHeadSHA, "", nil, "", ""
				failed.Error, failed.StartedAt, failed.EndedAt = "the model did not answer: usage limit reached", now.Add(-12*time.Minute), now.Add(-9*time.Minute)
				q.Deeps = []quickreview.DeepReview{deep, failed}
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.cfg.SetProjectSecret("webapp", "STRIPE_TEST_KEY", "sk_test_preview_only"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.sessions.Patch("1390000000000000001", func(e *sessionstore.Entry) {
		e.SecretFinds = []sessionstore.SecretFind{{Name: "STRIPE_TEST_KEY", File: "internal/payment/refund_test.go", Commit: previewHeadSHA, At: time.Now().Add(time.Minute)}}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.bot.StartMerge(bot.StartMergeOpts{
		Project: "webapp", Owner: "acme", Repo: "webapp", Number: 155,
		Runner: func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "checks") {
				return []byte(`[{"name":"ci","state":"PENDING","bucket":"pending"}]`), nil
			}
			return []byte(`{"number":155,"title":"chore: update dependencies","state":"OPEN","headRefOid":"head","headRefName":"deps","baseRefName":"main"}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
}

// ── Synthetic large changeset for the diff review preview ──────────────────

type previewFile struct {
	path, status, old string
	adds, dels        int
	binary            bool
}

// previewChangeset builds a deterministic ~120-file commit: mostly small
// modifications, a new subsystem, fixtures, a few deletes, one rename, one
// binary, and big generated files — every diff review affordance on one page.
func previewChangeset() []previewFile {
	var fs []previewFile
	seed := uint32(20260721)
	rnd := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}
	add := func(dir string, names []string, status string) {
		for _, n := range names {
			total := 4 + rnd(56)
			switch r := rnd(10); {
			case r > 8:
				total = 250 + rnd(450)
			case r > 6:
				total = 60 + rnd(190)
			}
			f := previewFile{path: dir + "/" + n, status: status}
			switch status {
			case "A":
				f.adds = total
			case "D":
				f.dels = total
			default:
				f.adds = total * (35 + rnd(50)) / 100
				f.dels = total - f.adds
			}
			fs = append(fs, f)
		}
	}
	add("internal/billing", []string{"ledger.go", "ledger_test.go", "jobs.go", "jobs_test.go", "invoice.go", "invoice_test.go", "refund.go", "refund_test.go", "webhook.go", "webhook_test.go", "currency.go", "tax.go", "tax_test.go", "store.go", "store_test.go", "retry.go", "retry_test.go", "metrics.go", "doc.go"}, "A")
	add("internal/billing/ledgerstore", []string{"store.go", "store_test.go", "sqlite.go", "sqlite_test.go", "schema.go", "snapshot.go", "snapshot_test.go", "compact.go", "compact_test.go"}, "A")
	add("internal/billing/webhookq", []string{"queue.go", "queue_test.go", "dispatch.go", "dispatch_test.go", "backoff.go"}, "A")
	add("internal/web", []string{"invoices.go", "invoices_test.go", "webhooks.go", "webhooks_test.go", "web.go", "web_test.go", "live.go", "auth.go", "writes.go"}, "M")
	add("internal/web/templates", []string{"billing.tmpl", "invoice_detail.tmpl", "ledger.tmpl", "refunds.tmpl", "layout.tmpl", "config.tmpl"}, "M")
	add("internal/bot", []string{"bot.go", "bot_test.go", "completion.go", "prompt.go", "stream.go", "ci_triage.go", "brief.go"}, "M")
	add("internal/ghpr", []string{"ghpr.go", "diff.go", "diff_test.go", "issues.go", "timeline.go", "write.go"}, "M")
	add("internal/config", []string{"config.go", "config_test.go", "billing.go", "billing_test.go"}, "M")
	add("cmd/grokwork", []string{"main.go"}, "M")
	add("migrations", []string{"0041_ledger.sql", "0042_ledger_idx.sql", "0043_invoice_state.sql", "0044_webhook_queue.sql"}, "A")
	add("docs", []string{"billing.md", "ledger.md", "runbook.md", "webhooks.md"}, "M")
	for i := 1; i <= 24; i++ {
		add("testdata/billing", []string{fmt.Sprintf("ledger_case_%02d.json", i)}, "A")
	}
	add("internal/legacy", []string{"payments_v1.go", "payments_v1_test.go"}, "D")
	fs = append(fs,
		previewFile{path: "internal/web/billing.go", old: "internal/web/payments.go", status: "R", adds: 208, dels: 96},
		previewFile{path: "internal/billing/ledger.go", status: "A", adds: 934},
		previewFile{path: "docs/assets/billing-flow.png", status: "M", binary: true},
		previewFile{path: "package-lock.json", status: "M", adds: 1893, dels: 538},
		previewFile{path: "internal/billing/billingpb/billing.pb.go", status: "A", adds: 1204},
	)
	// Dedup hand-tuned overrides (ledger.go seeded twice), then git-sort.
	seen := map[string]int{}
	out := fs[:0]
	for _, f := range fs {
		if i, ok := seen[f.path]; ok {
			out[i] = f
			continue
		}
		seen[f.path] = len(out)
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b previewFile) int { return cmp.Compare(a.path, b.path) })
	return out
}

var previewLinePool = []string{
	`func (s *Store) ApplyEntry(ctx context.Context, e Entry) error {`,
	`	if err := s.validate(e); err != nil {`,
	`		return fmt.Errorf("apply ledger entry: %w", err)`,
	`	}`,
	`	s.mu.Lock()`,
	`	defer s.mu.Unlock()`,
	`	job := queue.NewJob(e.InvoiceID, queue.KindSettle)`,
	`	balance := s.balances[e.AccountID]`,
	`	s.balances[e.AccountID] = balance.Add(e.Amount)`,
	`	slog.Info("ledger entry applied", "account", e.AccountID, "seq", e.Seq)`,
	`	return nil`,
	`}`,
	`	case <-ctx.Done():`,
	`		return ctx.Err()`,
	`	got, err := store.Balance(ctx, "acct_9")`,
	`	if got.Cents != 1250 {`,
	`		t.Fatalf("balance = %d, want 1250", got.Cents)`,
}

// previewFilePatch synthesizes a plausible unified diff for one file.
func previewFilePatch(f previewFile) string {
	if f.binary {
		return fmt.Sprintf("diff --git a/%s b/%s\nBinary files a/%s and b/%s differ\n", f.path, f.path, f.path, f.path)
	}
	oldP := f.path
	if f.old != "" {
		oldP = f.old
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", oldP, f.path)
	switch f.status {
	case "A":
		b.WriteString("new file mode 100644\n--- /dev/null\n")
	case "D":
		fmt.Fprintf(&b, "deleted file mode 100644\n--- a/%s\n", oldP)
	default:
		if f.old != "" {
			fmt.Fprintf(&b, "similarity index 71%%\nrename from %s\nrename to %s\n", f.old, f.path)
		}
		fmt.Fprintf(&b, "--- a/%s\n", oldP)
	}
	if f.status == "D" {
		b.WriteString("+++ /dev/null\n")
	} else {
		fmt.Fprintf(&b, "+++ b/%s\n", f.path)
	}
	seed := uint32(len(f.path)) * 2654435761
	rnd := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}
	line := func() string { return previewLinePool[rnd(len(previewLinePool))] }
	adds, dels := f.adds, f.dels
	hunks := max(1, min(9, (adds+dels)/40))
	oldLn, newLn := 1+rnd(60), 0
	newLn = oldLn
	for h := range hunks {
		hA, hD := adds/(hunks-h), dels/(hunks-h)
		adds -= hA
		dels -= hD
		ctxN := 3
		if f.status == "A" || f.status == "D" {
			ctxN = 0
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@ func ApplyEntry\n", oldLn, hD+ctxN*2, newLn, hA+ctxN*2)
		for range ctxN {
			b.WriteString(" " + line() + "\n")
			oldLn++
			newLn++
		}
		for a, d := hA, hD; a > 0 || d > 0; {
			burst := 1 + rnd(6)
			for range min(burst, d) {
				b.WriteString("-" + line() + "\n")
				oldLn++
			}
			d -= min(burst, d)
			for range min(burst, a) {
				b.WriteString("+" + line() + "\n")
				newLn++
			}
			a -= min(burst, a)
			if rnd(10) < 4 && (a > 0 || d > 0) {
				b.WriteString(" " + line() + "\n")
				oldLn++
				newLn++
			}
		}
		for range ctxN {
			b.WriteString(" " + line() + "\n")
			oldLn++
			newLn++
		}
		oldLn += 8 + rnd(60)
		newLn = oldLn + hA - hD
	}
	return b.String()
}

// previewCommitRows returns a deterministic 137-commit history (newest first,
// git log \x1f-delimited format) so the commits browser shows 3 pages at the
// 50-row page size: full first pages plus a short tail.
func previewCommitRows(headSHA string) []string {
	rows := []string{
		headSHA + "\x1fRework billing pipeline into async ledger jobs\x1fGrok\x1fgrok@grokwork.local\x1f2026-07-21T09:14:00Z",
		"b7d21c3aa90f14e2d6c88b5f0a3e97d1c2f4a6b8\x1fweb: invoice detail drawer\x1fmint\x1fmint@acme.dev\x1f2026-07-20T17:41:00Z",
		"9e04f7d2c5b8a1e6f3d0c9b4a7e2f5d8c1b6a3e0\x1ffix: webhook retry off-by-one\x1fpoon\x1fpoon@acme.dev\x1f2026-07-20T11:08:00Z",
	}
	subjects := []string{
		"web: tighten invoice table spacing",
		"fix: ledger settle job idempotency key",
		"refactor: extract webhook signature check",
		"chore: bump payment SDK",
		"feat: per-order retry debounce window",
		"test: checkout webhook burst e2e",
		"docs: settlement flow runbook",
		"perf: batch ledger row inserts",
	}
	authors := [][2]string{
		{"Grok", "grok@grokwork.local"},
		{"mint", "mint@acme.dev"},
		{"poon", "poon@acme.dev"},
	}
	base := time.Date(2026, 7, 20, 8, 30, 0, 0, time.UTC)
	for i := 0; len(rows) < 137; i++ {
		h := uint64(i)*0x9E3779B97F4A7C15 + 0xC0FFEE
		sha := fmt.Sprintf("%016x%016x%08x", h, h*0xD1B54A32D192ED03, uint32(i)+0xabcde01)
		au := authors[i%len(authors)]
		rows = append(rows, fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s\x1f%s",
			sha,
			subjects[i%len(subjects)],
			au[0], au[1],
			base.Add(-time.Duration(i)*7*time.Hour).Format(time.RFC3339)))
	}
	return rows
}

// previewGitRunner fakes git/gh for the commits browser and diff review UI.
func previewGitRunner() func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	files := previewChangeset()
	const sha = previewHeadSHA
	const meta = sha + "\x1fRework billing pipeline into async ledger jobs\x1fGrok\x1fgrok@grokwork.local\x1f2026-07-21T09:14:00Z\x1f" +
		"Ledger entries now settle through idempotent queue jobs instead of inline webhook handlers.\n"
	return func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case name == "git" && strings.HasPrefix(joined, "log"):
			// Honor -n / --skip so the commits pager renders multiple pages.
			limit, skip := 50, 0
			for i, a := range args {
				if a == "-n" && i+1 < len(args) {
					limit, _ = strconv.Atoi(args[i+1])
				}
				if a == "--skip" && i+1 < len(args) {
					skip, _ = strconv.Atoi(args[i+1])
				}
			}
			rows := previewCommitRows(sha)
			if skip >= len(rows) {
				return []byte{}, nil
			}
			rows = rows[skip:]
			if limit > 0 && limit < len(rows) {
				rows = rows[:limit]
			}
			return []byte(strings.Join(rows, "\n") + "\n"), nil
		case name == "git" && strings.HasPrefix(joined, "rev-parse"):
			return []byte(sha + "\n"), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--numstat"):
			var b strings.Builder
			for _, f := range files {
				a, d := strconv.Itoa(f.adds), strconv.Itoa(f.dels)
				if f.binary {
					a, d = "-", "-"
				}
				if f.old != "" {
					fmt.Fprintf(&b, "%s\t%s\t\x00%s\x00%s\x00", a, d, f.old, f.path)
				} else {
					fmt.Fprintf(&b, "%s\t%s\t%s\x00", a, d, f.path)
				}
			}
			return []byte(b.String()), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "--name-status"):
			var b strings.Builder
			for _, f := range files {
				if f.old != "" {
					fmt.Fprintf(&b, "R071\x00%s\x00%s\x00", f.old, f.path)
				} else {
					fmt.Fprintf(&b, "%s\x00%s\x00", f.status, f.path)
				}
			}
			return []byte(b.String()), nil
		case name == "git" && len(args) > 0 && args[0] == "show" && strings.Contains(joined, "-s"):
			return []byte(meta), nil
		case name == "git" && len(args) > 0 && args[0] == "show":
			// Per-file patch: first pathspec after "--".
			for i, a := range args {
				if a == "--" && i+1 < len(args) {
					for _, f := range files {
						if f.path == args[i+1] || f.old == args[i+1] {
							return []byte(previewFilePatch(f)), nil
						}
					}
				}
			}
			return nil, nil
		case name == "gh" && strings.Contains(joined, "issueOrPullRequest"):
			var nodes, errs []string
			for _, n := range []string{"3", "12", "77", "9999"} {
				switch {
				case !strings.Contains(joined, " n"+n+":"):
				case n == "9999":
					nodes = append(nodes, `"n9999":null`)
					errs = append(errs, `{"type":"NOT_FOUND","path":["repository","n9999"]}`)
				default:
					nodes = append(nodes, `"n`+n+`":{"__typename":"Issue","title":"Checkout webhook duplicates settle jobs","issueState":"OPEN"}`)
				}
			}
			return []byte(`{"data":{"repository":{` + strings.Join(nodes, ",") + `}},"errors":[` + strings.Join(errs, ",") + `]}`), nil
		case name == "gh" && strings.Contains(joined, "/actions/runs/30"):
			return []byte(`{"status":"completed","conclusion":"success"}`), nil
		case name == "gh" && strings.HasPrefix(joined, "workflow list"):
			return []byte(`[{"id":1,"name":"Deploy","path":".github/workflows/deploy.yml","state":"active"},{"id":2,"name":"CI","path":".github/workflows/ci.yml","state":"active"}]`), nil
		case name == "gh" && strings.HasPrefix(joined, "run view 3017"):
			return []byte(`{"attempt":1,"status":"completed","conclusion":"success","displayTitle":"fix: debounce payment retry queue (#149)","workflowName":"Deploy","headBranch":"main","headSha":"` + sha + `","event":"push","url":"https://github.com/acme/webapp/actions/runs/3017","jobs":[{"databaseId":1,"name":"deploy","status":"completed","conclusion":"success"}]}`), nil
		case name == "gh" && strings.HasPrefix(joined, "issue list"):
			return []byte(`[
				{"number":12,"url":"https://github.com/acme/webapp/issues/12","title":"Checkout webhook duplicates settle jobs","state":"OPEN","author":{"login":"beam"},
				 "createdAt":"2026-07-18T09:00:00Z","updatedAt":"2026-07-21T11:05:00Z",
				 "closedByPullRequestsReferences":[{"number":128,"url":"https://github.com/acme/webapp/pull/128","repository":{"name":"webapp","owner":{"login":"acme"}}}]},
				{"number":19,"url":"https://github.com/acme/webapp/issues/19","title":"Rate limit headers missing on public API","state":"OPEN","author":{"login":"poon"},
				 "createdAt":"2026-07-19T14:20:00Z","updatedAt":"2026-07-20T08:11:00Z",
				 "closedByPullRequestsReferences":[]},
				{"number":24,"url":"https://github.com/acme/webapp/issues/24","title":"Safari 17 drops session cookie on payment return","state":"OPEN","author":{"login":"mint"},
				 "createdAt":"2026-07-20T16:40:00Z","updatedAt":"2026-07-21T09:02:00Z",
				 "closedByPullRequestsReferences":[{"number":131,"url":"https://github.com/acme/webapp/pull/131","repository":{"name":"webapp","owner":{"login":"acme"}}},
				  {"number":133,"url":"https://github.com/acme/webapp/pull/133","repository":{"name":"webapp","owner":{"login":"acme"}}}]}
			]`), nil
		case name == "gh" && strings.HasPrefix(joined, "pr view"):
			return []byte(`{
				"number":128,"url":"https://github.com/acme/webapp/pull/128",
				"title":"fix: debounce payment retry queue","state":"OPEN","isDraft":false,
				"reviewDecision":"CHANGES_REQUESTED",
				"headRefOid":"` + sha + `",
				"headRefName":"grok/discord/1390000000000000001","baseRefName":"main",
				"body":"## What\n\nPayment webhook retries were re-enqueuing per event, so a burst of webhooks for one order queued duplicate settle jobs. This debounces the queue flush per order and makes the settle job idempotent.\n\n## Why\n\nThe checkout E2E was flaky (~1 in 5 runs): the test asserted on the first settle attempt while a duplicate job raced it.\n\n## Testing\n\n- unit: retry queue debounce window\n- e2e: checkout happy path, webhook burst",
				"mergeable":"MERGEABLE","author":{"login":"grok-work"},
				"additions":214,"deletions":96,"changedFiles":9,
				"comments":[
					{"author":{"login":"beam"},"body":"The debounce window is 500ms — is that enough when the webhook lands twice in the same tick?","url":"https://github.com/acme/webapp/pull/128#issuecomment-1","createdAt":"2026-07-21T10:42:00Z"},
					{"author":{"login":"grok-work"},"body":"Widened to 2s and added a burst test. See ` + "`retry_queue_test.go`" + `.","url":"https://github.com/acme/webapp/pull/128#issuecomment-2","createdAt":"2026-07-21T11:05:00Z"},
					{"author":{"login":"poon"},"body":"Queue drain logic looks right to me now.","url":"https://github.com/acme/webapp/pull/128#issuecomment-3","createdAt":"2026-07-21T12:20:00Z"}
				]
			}`), nil
		case name == "gh" && strings.HasPrefix(joined, "pr checks"):
			return []byte(`[
				{"name":"build","state":"SUCCESS","bucket":"pass"},
				{"name":"lint","state":"SUCCESS","bucket":"pass"},
				{"name":"unit","state":"SUCCESS","bucket":"pass"},
				{"name":"vet","state":"SUCCESS","bucket":"pass"},
				{"name":"e2e-checkout","state":"FAILURE","bucket":"fail"}
			]`), nil
		case name == "gh" && strings.HasPrefix(joined, "pr diff"):
			var b strings.Builder
			for _, f := range files {
				b.WriteString(previewFilePatch(f))
			}
			return []byte(b.String()), nil
		}
		return nil, nil
	}
}

// previewRate builds one model's price row for the preview config (dollars per
// million tokens).
// writePreviewClaude is a stand-in CLI that streams a short reply over a few
// seconds, so no preview click reaches a real model.
func writePreviewClaude(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "preview-claude")
	script := strings.ReplaceAll(`#!/bin/sh
prompt=$(cat)
case "$prompt" in *'~~~review-findings'*)
printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-review"}'
sleep 8
printf '%s\n' '{"type":"result","subtype":"success","session_id":"sess-review","result":"I read all files.\n\n~~~review-findings\n{\"summary\":\"The new delay works for one server. After a restart it can charge a customer twice.\",\"findings\":[{\"severity\":\"high\",\"file\":\"internal/queue/retry.go\",\"line\":91,\"title\":\"An order can be settled twice after a restart\",\"detail\":\"The mark that says settled is kept in memory only. When the server restarts between the payment and the save, the next webhook settles the same order again.\"},{\"severity\":\"medium\",\"title\":\"The last webhooks are lost on shutdown\",\"detail\":\"Close drops the waiting batch.\"}],\"notCovered\":\"The browser tests were read, but not run.\"}\n~~~","num_turns":1,"usage":{"input_tokens":3,"output_tokens":3}}'
exit ;;
esac
delta() { printf '{"type":"stream_event","session_id":"sess-preview","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"%s "}}}\n' "$1"; }
for w in Looking at the open pull requests now. Two of them need work, and one is ready to merge.; do delta "$w"; sleep 0.4; done
printf '%s\n' '{"type":"result","subtype":"success","session_id":"sess-preview","result":"Looking at the open pull requests now. Two of them need work, and one is ready to merge.","num_turns":1,"usage":{"input_tokens":3,"output_tokens":3}}'
`, "~~~", "```")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func previewRate(in, out, cacheRead, cacheWrite float64) config.ModelRate {
	return config.ModelRate{
		InputPerMTok: &in, OutputPerMTok: &out,
		CacheReadPerMTok: &cacheRead, CacheWritePerMTok: &cacheWrite,
	}
}

// previewMinutes / previewStamp keep the seeded SLA data readable: minutes are
// pointers (unset must stay distinguishable from zero) and the case clocks are
// relative to now, so the preview shows a breach and a hold no matter when it
// runs.
func previewMinutes(n int) *int { return &n }

func previewStamp(d time.Duration) string {
	return time.Now().UTC().Add(d).Format(time.RFC3339)
}

func writePreviewShot(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 480, 270))
	for y := range 270 {
		for x := range 480 {
			if y < 36 {
				img.SetRGBA(x, y, color.RGBA{R: 28, G: 28, B: 32, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 246, G: 245, B: 242, A: 255})
			}
		}
	}
	for y := 88; y < 128; y++ {
		for x := 24; x < 456; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 196, G: 64, B: 64, A: 255})
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewPictures gives three people a picture. kai has a name only, and the last
// member of the team only an ID.
func seedPreviewPictures(t *testing.T, srv *Server) {
	t.Helper()
	srv.avatars.client = newAvatarClient(previewPictures{})
	for _, u := range []struct{ id, name, picture string }{
		{"111111111111111111", "mint", "https://cdn.discordapp.com/avatars/1/leaf.png?size=64"},
		{"222222222222222222", "poon", "https://avatars.githubusercontent.com/u/7002?v=4"},
		{"333333333333333333", "beam", "https://lh3.googleusercontent.com/a/ring=s96-c"},
		{"555555555555555555", "kai", ""},
	} {
		if err := srv.webUsers.Upsert(u.id, u.name, u.picture); err != nil {
			t.Fatal(err)
		}
		srv.avatars.refresh(u.id, u.picture)
	}
	for id, l := range map[string][2]string{"github:7002": {"222222222222222222", "poon"}, "github:7003": {"333333333333333333", "beam"}} {
		if err := srv.identity.Link(id, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	waitPictures(t, srv.avatars)
}

// previewPictures draws a picture for each address in place of the providers.
type previewPictures struct{}

func (previewPictures) RoundTrip(r *http.Request) (*http.Response, error) {
	disc := func(x, y, cx, cy, radius float64) bool { return (x-cx)*(x-cx)+(y-cy)*(y-cy) < radius*radius }
	// Each takes a place from 0 to 1, from the top left.
	paint := func(x, y float64) color.RGBA { // a ring
		switch {
		case disc(x, y, 0.5, 0.5, 0.14):
			return color.RGBA{44, 62, 92, 255}
		case disc(x, y, 0.5, 0.5, 0.3):
			return color.RGBA{246, 241, 231, 255}
		}
		return color.RGBA{143, 183, 217, 255}
	}
	switch {
	case strings.Contains(r.URL.Path, "leaf"):
		paint = func(x, y float64) color.RGBA {
			if disc(x, y, 0.2, 0.5, 0.45) && disc(x, y, 0.8, 0.5, 0.45) {
				return color.RGBA{60, 138, 93, 255}
			}
			return color.RGBA{207, 230, 214, 255}
		}
	case strings.Contains(r.URL.Path, "7002"):
		paint = func(x, y float64) color.RGBA { // hills and a sun
			switch {
			case disc(x, y, 0.75, 1.15, 0.5):
				return color.RGBA{58, 47, 87, 255}
			case disc(x, y, 0.25, 1.1, 0.55):
				return color.RGBA{91, 74, 125, 255}
			case disc(x, y, 0.66, 0.36, 0.14):
				return color.RGBA{255, 241, 214, 255}
			}
			return color.RGBA{243, 178, 122, 255}
		}
	}
	const size, fine = 256, 3
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			var red, green, blue int
			for i := range fine * fine {
				c := paint((float64(x)+float64(i%fine)/fine)/size, (float64(y)+float64(i/fine)/fine)/size)
				red, green, blue = red+int(c.R), green+int(c.G), blue+int(c.B)
			}
			img.SetRGBA(x, y, color.RGBA{uint8(red / (fine * fine)), uint8(green / (fine * fine)), uint8(blue / (fine * fine)), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	return pictureReply(http.StatusOK, b.Bytes())(r)
}

// seedPreviewMemory leaves notes from an agent and a person, and one in the trash.
func seedPreviewMemory(t *testing.T, srv *Server) {
	t.Helper()
	agent := projmemory.By{ActorID: "111111111111111111", SessionID: "w_preview_agent"}
	person := projmemory.By{ActorID: "222222222222222222"}
	for _, n := range []struct {
		name, description, body string
		by                      projmemory.By
	}{
		{"test-database-setup", "Tests need a local Postgres on port 5433", "Run `make testdb` first. It listens on **5433**, not 5432.\n\n- CI starts its own copy\n- `TEST_DB_URL` overrides the address", agent},
		{"checkout-flags", "Checkout reads its feature flags once, at boot", "Restart the service after changing a flag.", person},
		{"old-queue", "The email queue runs on Redis", "Moved to Postgres.", agent},
	} {
		got, err := srv.bot.Memory().Write("webapp", n.name, n.description, n.body, 0, n.by)
		if err != nil {
			t.Fatal(err)
		}
		if n.name == "old-queue" {
			if _, err := srv.bot.Memory().Delete("webapp", n.name, got.Revision, person); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func seedPreviewSuggestedNotes(t *testing.T, srv *Server) {
	t.Helper()
	if _, err := srv.bot.Memory().Suggest("webapp", []projmemory.Suggestion{
		{Name: "refund-amounts-in-satang", Description: "Money is stored in satang, as whole numbers, never as baht with decimals", Body: "People corrected this in three sessions. A float once rounded a refund wrong.\n\nFormat it only in the page.", Sessions: []string{"1390000000000000001", "w_preview_ready_152"}},
		{Name: "e2e-needs-webhook-tunnel", Description: "The checkout E2E test needs the webhook tunnel, or it times out after 30 seconds", Body: "Start `make tunnel` first. Without it the payment webhook never arrives.", Sessions: []string{"1390000000000000001"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewChecks turns checks on for webapp, with one run that failed and one that is
// going on.
func seedPreviewChecks(t *testing.T, srv *Server) {
	t.Helper()
	if err := srv.cfg.SetProjectChecks("webapp", true, true); err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.SetGlobalGitHubApp(config.GitHubAppConfig{AppID: "1234567", PrivateKey: "not a key", Name: "Grok Work Acme", URL: "https://github.com/apps/grok-work-acme"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	c := func(name, run string, s checks.Status, from, to time.Duration) checks.Check {
		x := checks.Check{Name: name, Run: run, Status: s, StartedAt: at(from), EndedAt: at(to)}
		switch s {
		case checks.Running:
			x.EndedAt = time.Time{}
		case checks.Skipped, checks.Queued:
			x.StartedAt, x.EndedAt = time.Time{}, time.Time{}
		case checks.Failed:
			x.ExitCode = 1
		}
		return x
	}
	for _, r := range []checks.Run{
		{PR: checks.PR{Project: "webapp", Owner: "acme", Repo: "webapp", Number: 151}, Title: "fix: keep the cart when the session expires", Branch: "keep-cart", Base: "main", SHA: "head", Status: checks.Passed, StartedAt: at(30 * time.Minute), EndedAt: at(26 * time.Minute),
			Checks: []checks.Check{c("api", "go build ./...", checks.Passed, 30*time.Minute, 26*time.Minute), c("web", "bun run build", checks.Passed, 30*time.Minute, 29*time.Minute)}},
		{PR: checks.PR{Project: "webapp", Owner: "acme", Repo: "webapp", Number: 128}, Title: "fix: debounce payment retry queue", Branch: "debounce", Base: "main", SHA: previewHeadSHA, Status: checks.Failed, StartedAt: at(12 * time.Minute), EndedAt: at(8 * time.Minute),
			Checks: []checks.Check{
				c("api", "go vet ./...\ngo test ./...", checks.Failed, 12*time.Minute, 8*time.Minute), c("docs", "bun run docs", checks.Skipped, 0, 0),
				c("web", "bun install --frozen-lockfile\nbun run build", checks.Passed, 12*time.Minute, 11*time.Minute),
			}},
	} {
		if err := srv.bot.PRChecks().Record(r); err != nil {
			t.Fatal(err)
		}
	}
	// The agent of a session ran them, and its pull request took over one result.
	if err := srv.bot.PRChecks().Record(checks.Run{PR: checks.PR{Project: "webapp", Owner: "acme", Repo: "webapp"}, Session: "w_preview_ready_155", Agent: true, Title: "chore: update dependencies", Branch: "deps", Base: "main", SHA: "snapshot",
		Status: checks.Passed, StartedAt: at(9 * time.Minute), EndedAt: at(5 * time.Minute), Checks: []checks.Check{c("api", "go build ./...", checks.Passed, 9*time.Minute, 5*time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	mine := srv.bot.PRChecks().Store().List(func(r checks.Run) bool { return r.Agent })[0]
	api := mine.Checks[0]
	api.From = mine.ID
	if err := srv.bot.PRChecks().Record(checks.Run{PR: checks.PR{Project: "webapp", Owner: "acme", Repo: "webapp", Number: 155}, Title: "chore: update dependencies", Branch: "deps", Base: "main", SHA: "head", Status: checks.Passed, StartedAt: at(2 * time.Minute), EndedAt: at(time.Minute),
		Checks: []checks.Check{api, c("web", "bun run build", checks.Passed, 2*time.Minute, time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	// A session without a pull request that was held back.
	if _, ok, err := srv.sessions.Patch("w_preview_ready_151", func(e *sessionstore.Entry) {
		e.ShipMode, e.ShipBlocked, e.Label = sessionstore.ShipModeDirect, "These checks fail: api.", sessionstore.LabelBlocked
	}); err != nil || !ok {
		t.Fatalf("held back session: %v %v", ok, err)
	}
	if err := srv.bot.PRChecks().Record(checks.Run{PR: checks.PR{Project: "webapp", Owner: "acme", Repo: "webapp"}, Ship: true, Title: "feat: gift cards at checkout", Branch: "main", SHA: "pushed", BaseSHA: "1234567890", Status: checks.Passed, StartedAt: at(9 * time.Minute), EndedAt: at(5 * time.Minute),
		Checks: []checks.Check{c("api", "go build ./...", checks.Passed, 9*time.Minute, 5*time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	r := srv.bot.PRChecks().Store().List(func(r checks.Run) bool { return r.Number == 128 })[0]
	dir := filepath.Join(srv.cfg.DataDir, "checks", "runs", r.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api.log"), []byte("ok  \tacme/webapp/internal/cart\t0.412s\n--- FAIL: TestRetryDebounce (0.31s)\n    retry_test.go:58: 2 jobs started, want 1\nFAIL\nFAIL\tacme/webapp/internal/queue\t0.533s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedPreviewDeploys fills the run store so /deploys (the cross-project board)
// and each project's own Deploys page have something to render. Every state the
// board can show is present: a settled lane, a lane with a failure sitting on
// top of a good deploy, a deploy in flight, and a lane that has never shipped.
func seedPreviewDeploys(t *testing.T, srv *Server) {
	t.Helper()
	store := srv.Deploys().Store()
	add := func(r deploy.Run) string {
		t.Helper()
		r.ID = deploy.NewRunID()
		r.ShortSHA = r.SHA[:7]
		if err := store.Create(r); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	// webapp/web: two quiet environments, prod one release behind stag.
	add(deploy.Run{
		Project: "webapp", Repo: "acme/webapp", Service: "web", Env: "stag",
		Ref: "main", SHA: "9f31c07ab4e25d18", Subject: "Debounce the settle retries",
		Status: deploy.StatusSucceeded, ActorName: "mint",
		QueuedAt: previewStamp(-3 * time.Hour), StartedAt: previewStamp(-3 * time.Hour),
		EndedAt: previewStamp(-170 * time.Minute),
	})
	add(deploy.Run{
		Project: "webapp", Repo: "acme/webapp", Service: "web", Env: "prod",
		Ref: "main", SHA: "4f2c9ae0b17d43c2", Subject: "Idempotency key on the settle path",
		Status: deploy.StatusSucceeded, ActorName: "poon",
		QueuedAt: previewStamp(-30 * time.Hour), StartedAt: previewStamp(-30 * time.Hour),
		EndedAt: previewStamp(-29 * time.Hour),
	})
	// webapp/api prod: live at an older commit, newest attempt failed.
	live := add(deploy.Run{
		Project: "webapp", Repo: "acme/webapp", Service: "api", Env: "prod",
		Ref: "main", SHA: "b7d21c3aa90f14e2", Subject: "Drain the webhook queue on boot",
		Status: deploy.StatusSucceeded, ActorName: "poon",
		QueuedAt: previewStamp(-52 * time.Hour), StartedAt: previewStamp(-52 * time.Hour),
		EndedAt: previewStamp(-51 * time.Hour),
	})
	_ = live
	add(deploy.Run{
		Project: "webapp", Repo: "acme/webapp", Service: "api", Env: "prod",
		Ref: "main", SHA: "c0ffee11d00d2233", Subject: "Bump the settle worker pool",
		Status: deploy.StatusFailed, ActorName: "beam",
		Error:    `step "rollout" failed (exit 1)`,
		QueuedAt: previewStamp(-40 * time.Minute), StartedAt: previewStamp(-40 * time.Minute),
		EndedAt: previewStamp(-38 * time.Minute),
	})
	// api project: one deploy in flight, one environment nobody has shipped to.
	add(deploy.Run{
		Project: "api", Repo: "acme/api", Service: "api", Env: "dev",
		Ref: "main", SHA: "3d5a81b6c9074fe0", Subject: "Split the ingest handler",
		Status: deploy.StatusRunning, ActorName: "beam",
		QueuedAt: previewStamp(-4 * time.Minute), StartedAt: previewStamp(-4 * time.Minute),
	})
	add(deploy.Run{
		Project: "api", Repo: "acme/api", Service: "worker", Env: "prod",
		Ref: "main", SHA: "aa17e930b2c4415f", Subject: "First cut of the worker chart",
		Status: deploy.StatusFailed, ActorName: "mint",
		Error:    `step "helm-upgrade" failed (exit 1)`,
		QueuedAt: previewStamp(-6 * 24 * time.Hour), StartedAt: previewStamp(-6 * 24 * time.Hour),
		EndedAt: previewStamp(-6*24*time.Hour + 3*time.Minute),
	})
}

// seedPreviewFiles links webapp to a bucket and serves a nested listing so
// /projects/webapp/files?path=Docs%20for%20Customer/CR%20AMB exercises the
// path trail (the screenshot that used to stack each crumb on its own line).
func seedPreviewFiles(t *testing.T, srv *Server, cfg *config.Config) {
	t.Helper()
	if err := cfg.SetProjectStorageGCS("webapp", "preview-files", "webapp", ""); err != nil {
		t.Fatal(err)
	}
	srv.filesBackendFn = func(filestore.Target) (filestore.Backend, error) {
		return previewFiles{}, nil
	}
}

type previewFiles struct{}

func (previewFiles) List(_ context.Context, _ filestore.Target, subPath string) (filestore.Listing, error) {
	stamp := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	switch strings.Trim(subPath, "/") {
	case "":
		return filestore.Listing{Entries: []filestore.Entry{{Name: "Docs for Customer", IsDir: true}}}, nil
	case "Docs for Customer":
		return filestore.Listing{Entries: []filestore.Entry{{Name: "CR AMB", IsDir: true}}}, nil
	case "Docs for Customer/CR AMB":
		return filestore.Listing{Entries: []filestore.Entry{
			{Name: "handoff.pdf", Size: int64(len(previewPDF)), Updated: stamp, ContentType: "application/pdf"},
			{Name: "photo.png", Size: int64(len(previewPNG)), Updated: stamp, ContentType: "image/png"},
			{Name: "notes [v2].txt", Size: int64(len(previewNotes)), Updated: stamp, ContentType: "text/plain"},
			{Name: "Sheet", Size: 0, Updated: stamp, ContentType: "application/vnd.google-apps.spreadsheet"},
		}}, nil
	default:
		return filestore.Listing{}, nil
	}
}

func previewFileByObject(object string) (filestore.Entry, []byte, bool) {
	stamp := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	switch strings.Trim(object, "/") {
	case "Docs for Customer/CR AMB/handoff.pdf":
		return filestore.Entry{Name: "handoff.pdf", Size: int64(len(previewPDF)), Updated: stamp, ContentType: "application/pdf"}, previewPDF, true
	case "Docs for Customer/CR AMB/photo.png":
		return filestore.Entry{Name: "photo.png", Size: int64(len(previewPNG)), Updated: stamp, ContentType: "image/png"}, previewPNG, true
	case "Docs for Customer/CR AMB/notes [v2].txt":
		return filestore.Entry{Name: "notes [v2].txt", Size: int64(len(previewNotes)), Updated: stamp, ContentType: "text/plain"}, previewNotes, true
	case "Docs for Customer/CR AMB/Sheet":
		return filestore.Entry{Name: "Sheet", Size: 0, Updated: stamp, ContentType: "application/vnd.google-apps.spreadsheet"}, previewPDF, true
	default:
		return filestore.Entry{}, nil, false
	}
}

func (previewFiles) Describe(_ context.Context, _ filestore.Target, object string) (filestore.Entry, bool, error) {
	e, _, ok := previewFileByObject(object)
	return e, ok, nil
}
func (previewFiles) Upload(context.Context, string, filestore.Target, string, bool) error {
	return nil
}
func (previewFiles) Download(_ context.Context, _ filestore.Target, object, destPath string) error {
	_, data, ok := previewFileByObject(object)
	if !ok {
		return fmt.Errorf("object not found")
	}
	if data == nil {
		return fmt.Errorf("object not found")
	}
	return os.WriteFile(destPath, data, 0o600)
}
func (previewFiles) Delete(context.Context, filestore.Target, string) error {
	return nil
}

// Minimal valid PDF / 1×1 PNG so the preview server can actually render them.
var previewPDF = []byte("%PDF-1.1\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/MediaBox[0 0 300 200]/Parent 2 0 R>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n")

var previewPNG = mustPreviewB64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")

var previewNotes = []byte("handoff notes\n")

func mustPreviewB64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// previewPush takes every notification and sends it nowhere.
type previewPush struct{}

func (previewPush) RoundTrip(r *http.Request) (*http.Response, error) {
	n, _ := io.Copy(io.Discard, r.Body)
	fmt.Fprintf(os.Stderr, "preview: push of %d bytes for %s\n", n, r.URL.Host)
	return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Header: http.Header{}, Request: r}, nil
}
