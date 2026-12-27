package bot

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestStarterMessagesNameTheSurface(t *testing.T) {
	for _, tt := range []struct {
		actor Actor
		want  string
	}{
		{Actor{ID: "u1", DisplayName: "Alice"}, "by Alice (web)"},
		{Actor{ID: "u1", DisplayName: "Alice", Via: ViaMCP}, "by Alice (mcp)"},
		{Actor{ID: "u1", Via: ViaMCP}, "by u1 (mcp)"},
		{Actor{}, "by web (web)"},
	} {
		for name, got := range map[string]string{
			"task":  webTaskStarter(tt.actor),
			"case":  caseStarterContent(tt.actor, "medium", "", "Login broken"),
			"error": errorStarterContent(sessionstore.TrackedError{ShortID: "E-1"}, tt.actor, ErrorIntentFix),
			"fix":   fixStarterContent(sessionstore.TrackedIssue{Owner: "a", Repo: "b", Number: 1}, tt.actor, false),
		} {
			if first, _, _ := strings.Cut(got, "\n"); !strings.HasSuffix(first, tt.want) {
				t.Errorf("%s starter = %q, want suffix %q", name, first, tt.want)
			}
		}
	}
}
