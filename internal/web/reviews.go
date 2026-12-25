package web

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/reviewstore"
)

// reviewerOption is a Discord user pickable as reviewer.
type reviewerOption struct {
	ID   string
	Name string
}

func (s *Server) reviewsStore() *reviewstore.Store {
	if s == nil || s.bot == nil {
		return nil
	}
	return s.bot.Reviews()
}

// mirrorTeamReviewToGitHub posts the team review as a PR comment and stamps
// GHCommentURL / GHMirrorErr on the stored row. Uses Background — the request
// context is already cancelled by the time this runs.
func (s *Server) mirrorTeamReviewToGitHub(cwd, owner, repo string, n int, saved reviewstore.Review) {
	store := s.reviewsStore()
	if store == nil {
		return
	}
	commentBody := formatReviewMirrorComment(saved)
	url, mErr := ghpr.CommentPRWithURL(context.Background(), s.ghRun(), cwd, owner, repo, n, commentBody)
	if mErr != nil {
		_, _, _ = store.PatchReview(owner, repo, n, saved.ID, func(r *reviewstore.Review) {
			r.GHMirrorErr = mErr.Error()
		})
		log.Printf("web: team review GH mirror %s/%s#%d review=%s: %v", owner, repo, n, saved.ID, mErr)
		return
	}
	now := time.Now().UTC()
	_, _, _ = store.PatchReview(owner, repo, n, saved.ID, func(r *reviewstore.Review) {
		r.GHCommentURL = url
		r.GHMirroredAt = now
		r.GHMirrorErr = ""
	})
}

func formatReviewMirrorComment(r reviewstore.Review) string {
	title := "💬 Comment"
	switch r.Verdict {
	case reviewstore.VerdictApproved:
		title = "✅ Approved"
	case reviewstore.VerdictChangesRequested:
		title = "🔄 Changes requested"
	}
	name := strings.TrimSpace(r.ReviewerName)
	if name == "" {
		name = r.ReviewerID
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### %s · Grok Work review\n", title)
	fmt.Fprintf(&b, "**Reviewer:** %s (`discord:%s`)\n", name, r.ReviewerID)
	if r.HeadSHA != "" {
		sha := r.HeadSHA
		if len(sha) > 12 {
			sha = sha[:12]
		}
		fmt.Fprintf(&b, "**Commit:** `%s`\n", sha)
	}
	if body := strings.TrimSpace(r.Body); body != "" {
		b.WriteString("\n")
		b.WriteString(body)
		b.WriteString("\n")
	}
	b.WriteString("\n---\n")
	// Accurate now that a real `gh pr review` is one click away on the same page:
	// this comment is still only a mirror, and saying so has to keep working
	// whether or not the same person also filed a GitHub review.
	b.WriteString("_Team process review via Grok Work — an internal process verdict mirrored here as a comment. It is not a GitHub review; branch protection counts only a GitHub review, which is submitted separately._\n")
	return b.String()
}

func (s *Server) reviewerLookupIDs(userID string) []string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	ids := []string{userID}
	if s.identity != nil {
		if sub, ok := s.identity.DiscordSubjectFor(userID); ok && sub != "" && sub != userID {
			ids = append(ids, sub)
		}
	}
	return ids
}

// canRequestReviewer reports whether reviewerID may be assigned a team review.
// Requires project membership (or web admin) and builder-class caps (CanShip).
// Investigators and other non-builder templates are excluded from both the
// request-review dropdown and POST validation.
func (s *Server) canRequestReviewer(project, reviewerID string) bool {
	reviewerID = strings.TrimSpace(reviewerID)
	project = strings.TrimSpace(project)
	if reviewerID == "" || s.cfg == nil {
		return false
	}
	if project != "" {
		return s.eligibleReviewer(project, reviewerID)
	}
	for _, name := range s.cfg.ProjectNames() {
		if s.eligibleReviewer(name, reviewerID) {
			return true
		}
	}
	return false
}

// eligibleReviewer is true when the user is on the project (directly, via a
// team, or as a web admin) and resolves to builder-class capabilities
// (StartSessions + GithubWrites).
func (s *Server) eligibleReviewer(project, userID string) bool {
	if !s.reviewerOnProject(project, userID) {
		return false
	}
	return s.cfg.ResolveCapabilities(project, userID).CanShip()
}

func (s *Server) reviewerOnProject(project, userID string) bool {
	for _, id := range s.cfg.WebAuthAdminIDs() {
		// SameActor, not ==: an admin list written as "discord:123" has to match
		// a runtime snowflake, the same way containsID compares everywhere else.
		if config.SameActor(id, userID) {
			return true
		}
	}
	return s.cfg.CanAccessProject(project, userID, config.WebRoleMember)
}

func (s *Server) displayNameFor(actorID string) string {
	if s.webUsers == nil {
		return ""
	}
	names := s.webUsers.displayNames()
	if n := names[actorID]; n != "" {
		return n
	}
	if s.identity != nil {
		if sub, ok := s.identity.DiscordSubjectFor(actorID); ok {
			if n := names[sub]; n != "" {
				return n
			}
		}
	}
	return ""
}

func (s *Server) reviewerOptions(project string) []reviewerOption {
	project = strings.TrimSpace(project)
	ids := map[string]struct{}{}
	// MemberIDs, not AllowedUserIDs: a member who is on the project only through
	// a team is just as pickable, and reading the direct list alone made every
	// team-only builder invisible to the reviewer dropdown.
	//
	// Canonical actor ids, including Google/GitHub-only builders: inbox is how
	// they are told. Discord mention still uses DiscordSubjectFor at notify time.
	collect := func(p config.ProjectItem) {
		for _, id := range p.MemberIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			// Discord-first accounts are bare snowflakes at runtime; keep that
			// spelling so the dropdown value matches the session actor. Google/
			// GitHub-only builders stay namespaced — that is their account id.
			if config.IsDiscordActor(id) {
				id = config.ActorSubject(id)
			}
			ids[id] = struct{}{}
		}
	}
	if project != "" {
		for _, p := range s.cfg.Snapshot().Projects {
			if !strings.EqualFold(p.Name, project) {
				continue
			}
			collect(p)
		}
	} else {
		for _, name := range s.cfg.ProjectNames() {
			for _, p := range s.cfg.Snapshot().Projects {
				if p.Name != name {
					continue
				}
				collect(p)
			}
		}
	}
	names := map[string]string{}
	if s.webUsers != nil {
		names = s.webUsers.displayNames()
	}
	out := make([]reviewerOption, 0, len(ids))
	for id := range ids {
		// Builder-class only (builder / approver / admin templates via CanShip).
		if project != "" {
			if !s.cfg.ResolveCapabilities(project, id).CanShip() {
				continue
			}
		} else if !s.canRequestReviewer("", id) {
			continue
		}
		name := names[id]
		if name == "" {
			name = s.displayNameFor(id)
		}
		if name == "" {
			name = id
		}
		out = append(out, reviewerOption{ID: id, Name: name})
	}
	// Stable-ish sort by name.
	for i := range len(out) {
		for j := i + 1; j < len(out); j++ {
			if strings.ToLower(out[j].Name) < strings.ToLower(out[i].Name) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
