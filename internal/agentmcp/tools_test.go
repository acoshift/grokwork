package agentmcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/projstore"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

type nopBot struct{}

func (nopBot) SoftAbandonSession(string, string) (string, error) { return "ok", nil }
func (nopBot) SetSessionLabel(string, string) error              { return nil }

type fileSink struct {
	name    string
	payload []byte
}

func (f *fileSink) ReceiveSessionFileBytes(_ string, name, contentType, _ string, content []byte) (history.Attachment, error) {
	f.name = name
	f.payload = content
	return history.Attachment{Name: name, Size: int64(len(content)), ContentType: contentType}, nil
}

func (f *fileSink) ReceiveSessionFileFromWorktree(string, string) (history.Attachment, error) {
	return history.Attachment{}, fmt.Errorf("no worktree")
}

func TestCallSessionGetAndStorage(t *testing.T) {
	dir := t.TempDir()
	sessions, err := sessionstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = sessions.Set("t1", sessionstore.Entry{Project: "app", Goal: "g"})
	storage, err := projstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	auth := agentauth.NewStore()
	svc := &agentapi.Service{Auth: auth, Sessions: sessions, Storage: storage, Bot: nopBot{}}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Call(context.Background(), svc, raw, ToolSessionGet, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, ok := out.(agentapi.SessionInfo)
	if !ok || info.Goal != "g" {
		t.Fatalf("%T %+v", out, out)
	}
	_, err = Call(context.Background(), svc, raw, ToolStoragePut, map[string]any{
		"key": "k", "content": "v", "encoding": "text",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Call(context.Background(), svc, raw, ToolStorageGet, map[string]any{"key": "k"})
	if err != nil {
		t.Fatal(err)
	}
	m := got.(map[string]any)
	if m["content"] != "v" || m["encoding"] != "text" {
		t.Fatalf("%v", m)
	}
	bin := base64.StdEncoding.EncodeToString([]byte{0xff, 0, 1})
	if _, err = Call(t.Context(), svc, raw, ToolStoragePut, map[string]any{"key": "b", "content": bin, "encoding": "base64"}); err != nil {
		t.Fatal(err)
	}
	if got, err = Call(t.Context(), svc, raw, ToolStorageGet, map[string]any{"key": "b"}); err != nil {
		t.Fatal(err)
	}
	if m = got.(map[string]any); m["content"] != bin || m["encoding"] != "base64" {
		t.Fatalf("%v", m)
	}
}

func TestToolDefsNonEmpty(t *testing.T) {
	if len(ToolDefs()) < 5 {
		t.Fatal(ToolDefs())
	}
	var hasGet, hasList bool
	for _, d := range ToolDefs() {
		switch d.Name {
		case ToolClickUpGetTask:
			hasGet = true
		case ToolClickUpList:
			hasList = true
		}
	}
	if !hasGet || !hasList {
		t.Fatalf("missing clickup tools: %+v", ToolDefs())
	}
	var hasLinGet, hasLinList, hasReviewers bool
	for _, d := range ToolDefs() {
		switch d.Name {
		case ToolLinearGetIssue:
			hasLinGet = true
		case ToolLinearList:
			hasLinList = true
		case ToolReviewersList:
			hasReviewers = true
		}
	}
	if !hasLinGet || !hasLinList || !hasReviewers {
		t.Fatalf("missing linear/reviewers tools: %+v", ToolDefs())
	}
}

func TestCallReviewersListAndLinearDispatch(t *testing.T) {
	auth := agentauth.NewStore()
	svc := &agentapi.Service{
		Auth: auth,
		ListEligibleReviewers: func(project string) []agentapi.ReviewerRow {
			if project != "app" {
				t.Fatalf("project=%q", project)
			}
			return []agentapi.ReviewerRow{{ID: "eng-1", Name: "eng-1"}}
		},
	}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultShipCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Call(t.Context(), svc, raw, ToolReviewersList, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := out.([]agentapi.ReviewerRow)
	if !ok || len(rows) != 1 || rows[0].ID != "eng-1" {
		t.Fatalf("%T %+v", out, out)
	}
	if _, err := Call(t.Context(), svc, raw, ToolLinearGetIssue, map[string]any{"ref": "not-a-ticket"}); err == nil {
		t.Fatal("linear get must reject junk via shipped Call")
	}
}

func TestToolDefsForInvestigateOmitsWrites(t *testing.T) {
	t.Parallel()
	defs := ToolDefsFor(agentauth.DefaultInvestigateCaps())
	got := map[string]bool{}
	for _, d := range defs {
		got[d.Name] = true
	}
	for _, name := range []string{ToolSessionGet, ToolSessionSendFile, ToolPRsList, ToolIssuesList, ToolIssueGet, ToolPRGet, ToolPRDiff, ToolCIRuns, ToolCIRunGet, ToolCILog, ToolCaseGet, ToolStorageGet, ToolStorageList, ToolClickUpGetTask, ToolLinearGetIssue, ToolFigmaGet, ToolFigmaImage, ToolDeploysErrorsGet, ToolDeploysErrorsList} {
		if !got[name] {
			t.Fatalf("missing read tool %s: %+v", name, defs)
		}
	}
	for _, name := range []string{ToolSessionDone, ToolSessionAbandon, ToolReviewRequest, ToolReviewersList, ToolStoragePut, ToolStorageDelete, ToolOpsCatalog, ToolOpsDeploy, ToolOpsDeployGet, ToolOpsDeployLog, ToolOpsDispatch, ToolOpsCherryPick, ToolOpsFastForward, ToolOpsRevert} {
		if got[name] {
			t.Fatalf("investigate catalog must not list %s", name)
		}
	}
	ship := map[string]bool{}
	for _, d := range ToolDefsFor(agentauth.DefaultShipCaps()) {
		ship[d.Name] = true
	}
	if ship[ToolOpsDeploy] || ship[ToolOpsCherryPick] || ship[ToolOpsFastForward] || ship[ToolOpsRevert] {
		t.Fatal("ship catalog must not list ops tools")
	}
}

func TestCatalogForTokenUsesMintedCaps(t *testing.T) {
	auth := agentauth.NewStore()
	svc := &agentapi.Service{Auth: auth}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultInvestigateCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := CatalogForToken(svc, raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range defs {
		if d.Name == ToolSessionDone {
			t.Fatal("investigate token listed session_done")
		}
	}
	if _, err := CatalogForToken(svc, "nope"); err == nil {
		t.Fatal("invalid token")
	}
}

func TestCallSessionDoneForbiddenOnInvestigateCaps(t *testing.T) {
	dir := t.TempDir()
	sessions, err := sessionstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = sessions.Set("t1", sessionstore.Entry{Project: "app"})
	auth := agentauth.NewStore()
	svc := &agentapi.Service{Auth: auth, Sessions: sessions, Bot: nopBot{}}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultInvestigateCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Call(t.Context(), svc, raw, ToolSessionGet, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Call(t.Context(), svc, raw, ToolSessionDone, nil); err == nil {
		t.Fatal("session_done must be forbidden")
	}
}

func TestCallSessionSendFileOnInvestigateCaps(t *testing.T) {
	auth := agentauth.NewStore()
	sink := &fileSink{}
	svc := &agentapi.Service{Auth: auth, Files: sink}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.DefaultInvestigateCaps(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Call(t.Context(), svc, raw, ToolSessionSendFile, map[string]any{
		"name": "note.txt", "content": "hello", "encoding": "text", "contentType": "text/plain",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := out.(agentapi.SessionFile)
	if !ok || got.Name != "note.txt" || got.Size != 5 {
		t.Fatalf("%T %+v", out, out)
	}
	if sink.name != "note.txt" || string(sink.payload) != "hello" {
		t.Fatalf("sink=%q %q", sink.name, sink.payload)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("bin"))
	out, err = Call(t.Context(), svc, raw, ToolSessionSendFile, map[string]any{
		"name": "a.bin", "content": b64, "encoding": "base64",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok = out.(agentapi.SessionFile)
	if !ok || got.Name != "a.bin" || got.Size != 3 {
		t.Fatalf("b64 %+v", out)
	}
}

func TestToolDefsForWithoutDeploysErrorsReadOmitsDeploys(t *testing.T) {
	t.Parallel()
	caps := agentauth.Caps{SentryRead: true, SessionRead: true}
	defs := ToolDefsFor(caps)
	for _, d := range defs {
		if d.Name == ToolDeploysErrorsList || d.Name == ToolDeploysErrorsGet {
			t.Fatalf("deploys tool listed without cap: %+v", defs)
		}
		if strings.HasPrefix(d.Name, "gcp_errors") {
			t.Fatalf("gcp tool listed without cap: %s", d.Name)
		}
	}
	stripped := agentauth.DefaultShipCaps()
	stripped.DeploysErrorsRead = false
	for _, d := range ToolDefsFor(stripped) {
		if d.Name == ToolDeploysErrorsList || d.Name == ToolDeploysErrorsGet {
			t.Fatalf("deploys tool listed when cap stripped: %s", d.Name)
		}
	}
}

func TestToolDefsForSentryAndGCPCaps(t *testing.T) {
	t.Parallel()
	onlySentry := agentauth.Caps{SentryRead: true}
	names := map[string]bool{}
	for _, d := range ToolDefsFor(onlySentry) {
		names[d.Name] = true
	}
	if !names[ToolSentryGetIssue] || !names[ToolSentryListIssues] {
		t.Fatal("sentry tools missing")
	}
	if names[ToolGCPErrorsGet] || names[ToolDeploysErrorsGet] {
		t.Fatal("other providers leaked")
	}
}

type stubOperate struct {
	deploy   agentapi.OpsDeployRequest
	dispatch agentapi.OpsDispatchRequest
	cherry   agentapi.OpsCherryPickRequest
	ff       agentapi.OpsFastForwardRequest
	revert   agentapi.OpsRevertRequest
	logStep  *int
}

func (s *stubOperate) OpsDeployGet(_ context.Context, _ agentauth.Cred, runID string, _ int) (agentapi.OpsDeployRun, error) {
	return agentapi.OpsDeployRun{RunID: runID}, nil
}
func (s *stubOperate) OpsDeployLog(_ context.Context, _ agentauth.Cred, runID string, step *int) (agentapi.OpsDeployLogResult, error) {
	s.logStep = step
	return agentapi.OpsDeployLogResult{RunID: runID}, nil
}

func (s *stubOperate) OpsCatalog(context.Context, agentauth.Cred, string, string) (agentapi.OpsCatalogResult, error) {
	return agentapi.OpsCatalogResult{Project: "app"}, nil
}
func (s *stubOperate) OpsWorkflows(context.Context, agentauth.Cred, string, string) (agentapi.OpsWorkflowsResult, error) {
	return agentapi.OpsWorkflowsResult{}, nil
}
func (s *stubOperate) OpsLog(context.Context, agentauth.Cred, string, string, string, int) (agentapi.OpsLogResult, error) {
	return agentapi.OpsLogResult{}, nil
}
func (s *stubOperate) OpsDeploy(_ context.Context, _ agentauth.Cred, req agentapi.OpsDeployRequest) (agentapi.OpsDeployResult, error) {
	s.deploy = req
	return agentapi.OpsDeployResult{RunID: "r1", Service: req.Service, Env: req.Env}, nil
}
func (s *stubOperate) OpsDispatch(_ context.Context, _ agentauth.Cred, req agentapi.OpsDispatchRequest) (agentapi.OpsDispatchResult, error) {
	s.dispatch = req
	return agentapi.OpsDispatchResult{Status: "dispatched"}, nil
}
func (s *stubOperate) OpsCherryPick(_ context.Context, _ agentauth.Cred, req agentapi.OpsCherryPickRequest) (agentapi.OpsCherryPickResult, error) {
	s.cherry = req
	return agentapi.OpsCherryPickResult{Status: "pushed", Target: req.Target}, nil
}
func (s *stubOperate) OpsFastForward(_ context.Context, _ agentauth.Cred, req agentapi.OpsFastForwardRequest) (agentapi.OpsFastForwardResult, error) {
	s.ff = req
	return agentapi.OpsFastForwardResult{Status: "pushed", Target: req.Target}, nil
}

func (s *stubOperate) OpsRevert(_ context.Context, _ agentauth.Cred, req agentapi.OpsRevertRequest) (agentapi.OpsRevertResult, error) {
	s.revert = req
	return agentapi.OpsRevertResult{Status: "pr_opened", Target: req.Target}, nil
}

func TestOpsToolsRequireOperateCap(t *testing.T) {
	auth := agentauth.NewStore()
	host := &stubOperate{}
	svc := &agentapi.Service{Auth: auth, Operate: host}
	for _, caps := range []agentauth.Caps{agentauth.DefaultInvestigateCaps(), agentauth.DefaultShipCaps()} {
		raw, _, err := auth.Mint("t1", "app", "a", "", caps, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Call(t.Context(), svc, raw, ToolOpsDeploy, map[string]any{"service": "api", "env": "prod"})
		if err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Fatalf("caps %+v: %v", caps, err)
		}
	}
	if host.deploy.Service != "" {
		t.Fatal("forbidden call reached the host")
	}
	caps := agentauth.DefaultInvestigateCaps()
	caps.Operate = true
	raw, _, err := auth.Mint("t1", "app", "a", "", caps, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := CatalogForToken(svc, raw)
	if err != nil {
		t.Fatal(err)
	}
	var saw bool
	for _, d := range defs {
		if d.Name == ToolOpsDeploy {
			saw = true
		}
	}
	if !saw {
		t.Fatal("operate catalog missing ops_deploy")
	}
	out, err := Call(t.Context(), svc, raw, ToolOpsDeploy, map[string]any{"service": "api", "env": "prod", "expectSha": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	res, ok := out.(agentapi.OpsDeployResult)
	if !ok || res.RunID != "r1" || host.deploy.Service != "api" || host.deploy.ExpectSHA != "abc" {
		t.Fatalf("%T %+v host=%+v", out, out, host.deploy)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsCherryPick, map[string]any{"target": "staging", "shas": "aaa, bbb"}); err != nil {
		t.Fatal(err)
	}
	if host.cherry.Target != "staging" || len(host.cherry.SHAs) != 2 || host.cherry.SHAs[0] != "aaa" || host.cherry.SHAs[1] != "bbb" {
		t.Fatalf("shas=%v", host.cherry.SHAs)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsFastForward, map[string]any{"target": "staging", "sha": "aaa", "expectFrom": "bbb", "owner": "o", "repo": "r"}); err != nil {
		t.Fatal(err)
	}
	if want := (agentapi.OpsFastForwardRequest{Target: "staging", SHA: "aaa", ExpectFrom: "bbb", Owner: "o", Repo: "r"}); host.ff != want {
		t.Fatalf("ff=%+v", host.ff)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsRevert, map[string]any{"sha": "aaa", "target": "staging", "owner": "o", "repo": "r"}); err != nil {
		t.Fatal(err)
	}
	if want := (agentapi.OpsRevertRequest{SHA: "aaa", Target: "staging", Owner: "o", Repo: "r"}); host.revert != want {
		t.Fatalf("revert=%+v", host.revert)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsDispatch, map[string]any{
		"workflow": "deploy.yml", "ref": "main", "inputs": map[string]any{"env": "prod", "dry": true},
	}); err != nil {
		t.Fatal(err)
	}
	if host.dispatch.Workflow != "deploy.yml" || host.dispatch.Inputs["env"] != "prod" || host.dispatch.Inputs["dry"] != "true" {
		t.Fatalf("dispatch=%+v", host.dispatch)
	}
}

func TestOpsDeployLogStepIsOptional(t *testing.T) {
	auth := agentauth.NewStore()
	host := &stubOperate{}
	svc := &agentapi.Service{Auth: auth, Operate: host}
	raw, _, err := auth.Mint("t1", "app", "a", "", agentauth.Caps{Operate: true}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsDeployLog, map[string]any{"runId": "r"}); err != nil || host.logStep != nil {
		t.Fatalf("step=%v err=%v", host.logStep, err)
	}
	if _, err := Call(t.Context(), svc, raw, ToolOpsDeployLog, map[string]any{"runId": "r", "step": float64(0)}); err != nil || host.logStep == nil || *host.logStep != 0 {
		t.Fatalf("step=%v err=%v", host.logStep, err)
	}
}

// Every tool needs a cap rule and a dispatch case, or it is listed and fails.
func TestEveryToolIsAllowedAndDispatched(t *testing.T) {
	all := agentauth.DefaultShipCaps()
	all.Operate, all.RepoRead = true, true
	listed := map[string]bool{}
	for _, d := range ToolDefsFor(all) {
		listed[d.Name] = true
	}
	svc := &agentapi.Service{Auth: agentauth.NewStore()}
	for _, d := range ToolDefs() {
		if props, ok := d.InputSchema["properties"].(map[string]any); !ok || props == nil {
			t.Errorf("%s: agy drops a tool whose schema has no properties object", d.Name)
		}
		if !listed[d.Name] {
			t.Errorf("%s has no cap rule", d.Name)
		}
		if _, err := Call(t.Context(), svc, "bad-token", d.Name, nil); err == nil || strings.Contains(err.Error(), "unknown tool") {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
}
