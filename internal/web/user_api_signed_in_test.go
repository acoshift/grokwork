package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

var userAPITinyPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}

func userAPIAttachmentBody(prompt string) string {
	enc := base64.StdEncoding.EncodeToString(userAPITinyPNG)
	return `{"prompt":"` + prompt + `","attachments":[{"name":"shot.png","content":"` + enc + `","encoding":"base64"}]}`
}

func TestUserAPIStartAttachmentsAndModeGate(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	t.Cleanup(func() { bot.WaitIdleForTest(f.srv.bot, 5*time.Second) })
	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", viewer, "", userAPIAttachmentBody("nope"))
	if denied.Code != http.StatusForbidden && denied.Code != http.StatusNotFound {
		t.Fatalf("viewer start status=%d body=%s", denied.Code, denied.Body.String())
	}

	bad := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", member, "", `{"prompt":"hi","attachments":[{"name":"shot.png","content":"%%%","encoding":"base64"}]}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad attachment status=%d body=%s", bad.Code, bad.Body.String())
	}

	ok := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", member, "", userAPIAttachmentBody("attach me"))
	if ok.Code != http.StatusOK {
		t.Fatalf("start with attachment status=%d body=%s", ok.Code, ok.Body.String())
	}

	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	fix := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", member, "", `{"prompt":"ship it","mode":"fix"}`)
	if fix.Code == http.StatusOK {
		t.Fatalf("investigator must not start fix: %s", fix.Body.String())
	}
}

func TestUserAPIContinueIntentFixAndAttachments(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	t.Cleanup(func() { bot.WaitIdleForTest(f.srv.bot, 5*time.Second) })
	seedInvestigateSession(t, f.srv, "inv-api-fix", "member-1")
	member := mintMemberLoginToken(t, f.srv)

	var kinds []bot.Kind
	bot.SetStartTaskHookForTest(f.srv.bot, func(opts bot.StartTaskOpts) {
		kinds = append(kinds, opts.Kind)
	})
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/inv-api-fix/continue", member, "", `{"prompt":"fix the nil deref","intent":"fix"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("continue intent=fix status=%d body=%s", w.Code, w.Body.String())
	}
	if len(kinds) != 1 || kinds[0] != bot.KindStartFix {
		t.Fatalf("kinds=%v", kinds)
	}

	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	seedInvestigateSession(t, f.srv, "inv-api-403", "member-1")
	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/inv-api-403/continue", member, "", `{"prompt":"fix it","intent":"fix"}`)
	if denied.Code == http.StatusOK {
		t.Fatalf("investigator continue intent=fix must fail: %s", denied.Body.String())
	}

	seedInvestigateSession(t, f.srv, "inv-api-att", "member-1")
	att := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/inv-api-att/continue", member, "", userAPIAttachmentBody("see screenshot"))
	if att.Code != http.StatusOK {
		t.Fatalf("continue attachment status=%d body=%s", att.Code, att.Body.String())
	}
}

func TestUserAPICaseCreateAttachments(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	t.Cleanup(func() { bot.WaitIdleForTest(f.srv.bot, 5*time.Second) })
	member := mintMemberLoginToken(t, f.srv)
	enc := base64.StdEncoding.EncodeToString(userAPITinyPNG)
	body := `{"title":"Pay wall","attachments":[{"name":"shot.png","content":"` + enc + `","encoding":"base64"}]}`
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/cases", member, "", body)
	if w.Code != http.StatusOK {
		t.Fatalf("case create attachment status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["sessionId"] == nil || out["sessionId"] == "" {
		t.Fatalf("case create missing sessionId: %s", w.Body.String())
	}
}

func TestUserAPIIssuesBulkFixGates(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)

	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/issues/fix", viewer, "", `{"numbers":[1]}`)
	if denied.Code != http.StatusForbidden && denied.Code != http.StatusNotFound {
		t.Fatalf("viewer bulk fix status=%d body=%s", denied.Code, denied.Body.String())
	}
	empty := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/issues/fix", member, "", `{"numbers":[]}`)
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty bulk status=%d body=%s", empty.Code, empty.Body.String())
	}
	tooMany := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/issues/fix", member, "", `{"numbers":[1,2,3,4,5,6,7,8,9,10,11]}`)
	if tooMany.Code != http.StatusBadRequest {
		t.Fatalf("too many bulk status=%d body=%s", tooMany.Code, tooMany.Body.String())
	}
}

func TestUserAPIDeployListPipelineAndGenerateBody(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys?owner=acme&repo=app", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := out["rows"]; !ok {
		t.Fatalf("deploy list missing rows: %s", w.Body.String())
	}
	if _, ok := out["canGenerate"]; !ok {
		t.Fatalf("deploy list missing canGenerate: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), f.cfg.Projects["proj"].Path) {
		t.Fatalf("deploy list leaked path: %s", w.Body.String())
	}

	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
		t.Fatal(err)
	}
	denied := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/deploys/generate", member, "", `{"requirements":"need staging","model":"grok-4.6","owner":"acme","repo":"app"}`)
	if denied.Code == http.StatusOK {
		t.Fatalf("investigator generate must fail: %s", denied.Body.String())
	}
}

func TestUserAPISessionQueueItemsAndChosenDequeue(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_queue", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "queued work",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedQueuedFollowupForTest(f.srv.bot, "w_queue", "proj", "task-first", "member-1", "Member", "first"); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedQueuedFollowupForTest(f.srv.bot, "w_queue", "proj", "task-last", "member-1", "Member", "last"); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	get := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_queue", member, "", "")
	if get.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", get.Code, get.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	queue, _ := detail["queue"].([]any)
	if len(queue) != 2 {
		t.Fatalf("queue=%v", detail["queue"])
	}
	last, _ := queue[1].(map[string]any)
	if last["taskId"] != "task-last" {
		t.Fatalf("last item=%v", last)
	}

	rm := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_queue/dequeue", member, "", `{"taskId":"task-last"}`)
	if rm.Code != http.StatusOK {
		t.Fatalf("dequeue last status=%d body=%s", rm.Code, rm.Body.String())
	}
	left := f.srv.bot.QueueItems("w_queue")
	if len(left) != 1 || left[0].TaskID != "task-first" {
		t.Fatalf("remaining queue=%v", left)
	}
}

func TestUserAPISessionsListFiltersAndOwnerMine(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_mine", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "mine-needle-session", Label: "working",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("w_other", sessionstore.Entry{
		Project: "proj", OwnerID: "admin-1", Goal: "other-session", Label: "working",
	}); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	mine := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?mine=1&q=mine-needle-session", member, "", "")
	if mine.Code != http.StatusOK {
		t.Fatalf("mine list status=%d body=%s", mine.Code, mine.Body.String())
	}
	if !strings.Contains(mine.Body.String(), "w_mine") || strings.Contains(mine.Body.String(), "w_other") {
		t.Fatalf("mine filter leaked: %s", mine.Body.String())
	}
	owner := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions?owner=mine&q=mine-needle-session", member, "", "")
	if !strings.Contains(owner.Body.String(), "w_mine") || strings.Contains(owner.Body.String(), "w_other") {
		t.Fatalf("owner=mine filter leaked: %s", owner.Body.String())
	}
}

func TestUserAPIProjectGetIncludesReposAndDefaultMode(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "acme", Repo: "lib"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectDefaultMode("proj", "investigate"); err != nil {
		t.Fatal(err)
	}
	member := mintMemberLoginToken(t, f.srv)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj", member, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("project get status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["defaultMode"] != "investigate" {
		t.Fatalf("defaultMode=%v", out["defaultMode"])
	}
	repos, _ := out["githubRepos"].([]any)
	if len(repos) != 2 {
		t.Fatalf("githubRepos=%v", out["githubRepos"])
	}
}

func TestUserAPIBodyLimitRaisesForAttachmentStarts(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "/api/user/v1/projects/proj/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if userAPIBodyLimit(req) != userAPIUploadLimit {
		t.Fatalf("start limit=%d", userAPIBodyLimit(req))
	}
	cont, err := http.NewRequest(http.MethodPost, "/api/user/v1/sessions/w_1/continue", nil)
	if err != nil {
		t.Fatal(err)
	}
	if userAPIBodyLimit(cont) != userAPIUploadLimit {
		t.Fatalf("continue limit=%d", userAPIBodyLimit(cont))
	}
	for _, path := range []string{"/projects/proj/messages", "/messages/m_1/reply", "/sessions/w_1/handover", "/projects/proj/agent", "/prs/acme/app/1/ask"} {
		if got := userAPIBodyLimit(httptest.NewRequest(http.MethodPost, "/api/user/v1"+path, nil)); got != userAPIUploadLimit {
			t.Errorf("%s limit=%d", path, got)
		}
	}
	plain, err := http.NewRequest(http.MethodPost, "/api/user/v1/sessions/w_1/cancel", nil)
	if err != nil {
		t.Fatal(err)
	}
	if userAPIBodyLimit(plain) != userAPIJSONLimit {
		t.Fatalf("cancel limit=%d", userAPIBodyLimit(plain))
	}
}
