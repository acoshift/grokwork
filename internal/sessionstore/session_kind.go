package sessionstore

import "strings"

// SessionKind values on Entry. Empty is ordinary work (Address/Fix reuse).
const (
	// SessionKindPRReview is an agentic PR review started from the PR detail
	// page. It binds the PR so the detail Sessions list can show it, but is
	// excluded from FindByPR (Address CI / Address review reuse).
	SessionKindPRReview = "pr_review"

	// SessionKindImportedPR is a web-native shell created by the background
	// importer for a GitHub PR grokwork did not open. It binds the PR so Ship
	// and Address reuse work, but has no worktree, agent session, or owner
	// until the first run — which checks out the PR head rather than minting a
	// grokwork branch. Auto-fix and auto-label skip these shells.
	SessionKindImportedPR = "imported_pr"

	// SessionKindPRAsk is a throwaway, per-viewer Q&A on a PR detail page.
	// It is not a workflow unit: excluded from /sessions, search, Address
	// reuse, and the PR Sessions table. Lookup is Entry.AskPRKey, not PRs[].
	SessionKindPRAsk = "pr_ask"

	// SessionKindProjectAgent is one person's lasting chat with a project's
	// agent. It starts and steers other sessions through tools and never works
	// itself: no worktree, no branch, no PRs[]. Lookup is Project + OwnerID.
	SessionKindProjectAgent = "project_agent"
)

// OwnerOnlyKind reports whether units of this kind are one person's private
// conversation rather than shared team work. Lists, search, and boards leave
// them out, and only the owner may open one by id.
func OwnerOnlyKind(kind string) bool {
	return kind == SessionKindPRAsk || kind == SessionKindProjectAgent
}

// OwnerOnly reports whether e is one person's private conversation.
func (e Entry) OwnerOnly() bool {
	return OwnerOnlyKind(e.SessionKind)
}

// ReadableBy reports whether actorID may open e, given that they may already
// see its project. It is true for every shared unit. Both ids are empty when web
// auth is off, which is one shared viewer, so that pair matches too. A web admin
// gets no exception.
func (e Entry) ReadableBy(actorID string) bool {
	return !e.OwnerOnly() || strings.TrimSpace(e.OwnerID) == strings.TrimSpace(actorID)
}

// IsPRReview reports whether e is an agentic PR-review unit.
func (e Entry) IsPRReview() bool {
	return e.SessionKind == SessionKindPRReview
}

// IsImportedPR reports whether e is an import shell that has not yet run.
func (e Entry) IsImportedPR() bool {
	return e.SessionKind == SessionKindImportedPR
}

// IsProjectAgent reports whether e is a chat with a project's agent.
func (e Entry) IsProjectAgent() bool {
	return e.SessionKind == SessionKindProjectAgent
}

// IsPRAsk reports whether e is a throwaway in-page PR ask.
func (e Entry) IsPRAsk() bool {
	return e.SessionKind == SessionKindPRAsk
}
