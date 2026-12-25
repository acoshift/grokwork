package web

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const privateText = "is the retry bug my fault"

// seedPrivateUnit stores a PR ask owned by member-1 with one priced turn.
func seedPrivateUnit(t *testing.T, srv *Server, id string) {
	t.Helper()
	if err := srv.sessions.Set(id, sessionstore.Entry{
		Project: "proj", SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "acme/app#9",
		OwnerID: "member-1", Goal: "Ask acme/app#9",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.history.Append(id, history.Turn{
		At: time.Now().UTC().Format(time.RFC3339), Project: "proj", UserID: "member-1", User: "M",
		Prompt: privateText, Response: "no", Status: "done",
		Usage: &history.Usage{InputTokens: 10, OutputTokens: 5},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUserMCPSessionsListFilters(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)
	seedPrivateUnit(t, f.srv, "w_private")
	for id, e := range map[string]sessionstore.Entry{
		"t1": {Project: "proj", OwnerID: "member-1", Goal: "Fix the login retry", Label: sessionstore.LabelOpen},
		"t2": {Project: "proj", OwnerID: "allow-user", Goal: "Fix the upload retry", Label: sessionstore.LabelBlocked},
		"t3": {Project: "proj", OwnerID: "member-1", Goal: "Rename a flag", Label: sessionstore.LabelBlocked},
	} {
		if err := f.srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	list := func(args map[string]any) (ids []string, total float64) {
		t.Helper()
		out, isErr, w := mcpTool(t, f.srv, secret, "sessions_list", args)
		if isErr || w.Code != http.StatusOK {
			t.Fatalf("args=%v out=%v body=%s", args, out, w.Body.String())
		}
		for _, row := range out["sessions"].([]any) {
			ids = append(ids, row.(map[string]any)["sessionId"].(string))
		}
		slices.Sort(ids)
		return ids, out["total"].(float64)
	}
	for _, tt := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"no arguments lists every shared session", nil, []string{"t1", "t2", "t3"}},
		{"mine", map[string]any{"mine": true}, []string{"t1", "t3"}},
		{"label", map[string]any{"state": "blocked"}, []string{"t2", "t3"}},
		{"text", map[string]any{"q": "RETRY"}, []string{"t1", "t2"}},
		{"combined", map[string]any{"mine": true, "state": "blocked", "q": "flag", "project": "proj"}, []string{"t3"}},
		{"nothing running", map[string]any{"state": "running"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, total := list(tt.args)
			if !slices.Equal(got, tt.want) || int(total) != len(tt.want) {
				t.Fatalf("got %v total=%v, want %v", got, total, tt.want)
			}
		})
	}
	if got, total := list(map[string]any{"limit": 2}); len(got) != 2 || total != 3 {
		t.Fatalf("limit 2: got %v total=%v, want 2 rows of 3", got, total)
	}
	if out, isErr, _ := mcpTool(t, f.srv, secret, "sessions_list", map[string]any{"state": "in-flight"}); !isErr {
		t.Fatalf("unknown state must be an error, got %v", out)
	}
}
