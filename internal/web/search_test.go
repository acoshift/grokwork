package web

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/sessionstore"
)

// TestSearchQueryIsClamped keeps a pathological needle from turning every field
// comparison into a long scan.
func TestSearchQueryIsClamped(t *testing.T) {
	long := strings.Repeat("a", searchMaxQuery+50)
	if got := normalizeSearchQuery("  " + long + "  "); len(got) != searchMaxQuery {
		t.Fatalf("clamped to %d, want %d", len(got), searchMaxQuery)
	}
	if got := normalizeSearchQuery("  spaced  "); got != "spaced" {
		t.Fatalf("normalize=%q", got)
	}
}

func TestTrackedIssueHref(t *testing.T) {
	t.Parallel()
	gh := sessionstore.TrackedIssue{Number: 7, Owner: "acme", Repo: "app"}
	if got := trackedIssueHref("proj", gh); got != "/projects/proj/issues/7?owner=acme&repo=app" {
		t.Fatalf("github=%q", got)
	}
	bare := sessionstore.TrackedIssue{Number: 7}
	if got := trackedIssueHref("proj", bare); got != "/projects/proj/issues/7" {
		t.Fatalf("bare=%q", got)
	}
	lin := sessionstore.TrackedIssue{Provider: sessionstore.ProviderLinear, Identifier: "ENG-9"}
	if got := trackedIssueHref("proj", lin); got != "/projects/proj/linear/ENG-9" {
		t.Fatalf("linear=%q", got)
	}
	cu := sessionstore.TrackedIssue{Provider: sessionstore.ProviderClickUp, CustomID: "dev-42", ClickUpID: "9hx"}
	if got := trackedIssueHref("proj", cu); got != "/projects/proj/clickup/DEV-42" {
		t.Fatalf("clickup custom=%q", got)
	}
	cuNative := sessionstore.TrackedIssue{Provider: sessionstore.ProviderClickUp, ClickUpID: "9hx"}
	if got := trackedIssueHref("proj", cuNative); got != "/projects/proj/clickup/9hx" {
		t.Fatalf("clickup native=%q", got)
	}
	if got := trackedIssueHref("", gh); got != "" {
		t.Fatalf("empty project=%q", got)
	}
	urlOnly := sessionstore.TrackedIssue{URL: "https://github.com/acme/app/issues/7"}
	href, ext := trackedIssueWebLink("proj", urlOnly)
	if href != urlOnly.URL || !ext {
		t.Fatalf("url-only href=%q ext=%v", href, ext)
	}
}

// TestSearchFindsARefInEveryForm keeps "webapp 128" working next to the
// "webapp#128" that the pages show.
func TestSearchFindsARefInEveryForm(t *testing.T) {
	t.Parallel()
	e := sessionstore.Entry{
		Project: "proj",
		PRs: []sessionstore.TrackedPR{
			{Owner: "acme", Repo: "webapp", Number: 128, Title: "Invoices"},
			{Owner: "acme", Repo: "webapp", Number: 12, Title: "Login"},
		},
		Issues: []sessionstore.TrackedIssue{{Owner: "acme", Repo: "webapp", Number: 128, Title: "Slow page"}},
	}
	for _, needle := range []string{"webapp#128", "webapp 128", "webapp #128", "acme/webapp#128", "acme/webapp 128"} {
		if got := prSearchHits(e, needle); len(got) != 1 || got[0].Title != "Invoices" || got[0].score != scoreExact {
			t.Errorf("pull requests for %q = %+v", needle, got)
		}
		if got := issueSearchHits(e, needle); len(got) != 1 || got[0].score != scoreExact {
			t.Errorf("issues for %q = %+v", needle, got)
		}
	}
	if got := prSearchHits(e, "other 128"); len(got) != 0 {
		t.Errorf("another repository matched: %+v", got)
	}
}
