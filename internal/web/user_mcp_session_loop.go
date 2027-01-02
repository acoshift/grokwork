package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const (
	// Both are also stated in the session_wait description.
	userMCPWaitDefault = 45 * time.Second
	userMCPWaitMax     = 300 * time.Second

	userMCPWaitPoll    = time.Second
	userMCPWaitMaxOpen = 20 // per actor
)

func (s *Server) callUserMCPSessionLoop(ctx context.Context, p userMCPPrincipal, name string, args map[string]any) (any, error) {
	switch name {
	case usermcp.ToolSessionWait:
		return s.userMCPSessionWait(ctx, p, args)
	case usermcp.ToolSessionAnswer:
		return s.userAPIAnswerQuestion(p, argString(args, "sessionId"), argString(args, "questionId"), args)
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// userMCPWaits counts open session_wait and pr_wait calls per actor. The zero value is ready.
type userMCPWaits struct {
	mu sync.Mutex
	n  map[string]int
}

func (u *userMCPWaits) begin(actor string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.n[actor] >= userMCPWaitMaxOpen {
		return fmt.Errorf("you already have %d waits open; wait for one to return", userMCPWaitMaxOpen)
	}
	if u.n == nil {
		u.n = map[string]int{}
	}
	u.n[actor]++
	return nil
}

func (u *userMCPWaits) end(actor string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.n[actor]--; u.n[actor] <= 0 {
		delete(u.n, actor)
	}
}

func userMCPWaitTimeout(args map[string]any) (time.Duration, error) {
	if args["timeoutSeconds"] == nil {
		return userMCPWaitDefault, nil
	}
	n, ok := opsArgInt64(args, "timeoutSeconds")
	if !ok || n < 0 {
		return 0, errors.New("timeoutSeconds must be 0 or more")
	}
	return time.Duration(min(n, int64(userMCPWaitMax/time.Second))) * time.Second, nil
}

// userMCPPRWait blocks until something happens to a pull request. It reads what the
// poll of the bot has stored, so any number of waits costs GitHub nothing.
func (s *Server) userMCPPRWait(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	until := cmp.Or(strings.TrimSpace(argString(args, "until")), "any")
	if until != "any" && until != "checks" && until != "merged" {
		return nil, errors.New("until must be any, checks, or merged")
	}
	timeout, err := userMCPWaitTimeout(args)
	if err != nil {
		return nil, err
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		return nil, err
	}
	first, ok := s.bot.PRSignalFor(ref.Project, ref.Owner, ref.Repo, ref.Number)
	if !ok {
		return nil, errors.New("grokwork does not follow this pull request: it may be closed, or so new that it is seen in a few minutes. Read it with pr_get")
	}
	if err := s.mcpWaits.begin(p.ActorID); err != nil {
		return nil, err
	}
	defer s.mcpWaits.end(p.ActorID)

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(userMCPWaitPoll)
	defer poll.Stop()
	timedOut := timeout == 0
	told := first.PRTold
	for {
		if p, err = s.userMCPStillAllowed(p); err != nil {
			return nil, err
		}
		if s.stopping.Load() {
			return nil, errors.New("grokwork is restarting; call pr_wait again in a moment")
		}
		if !s.cfg.CanAccessProject(ref.Project, p.ActorID, p.Role) {
			return nil, errUserMCPNotFound
		}
		now, ok := s.bot.PRSignalFor(ref.Project, ref.Owner, ref.Repo, ref.Number)
		if !ok {
			// One that no session worked on is forgotten when it ends.
			return map[string]any{"project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "reason": "ended",
				"next": "It is merged or closed. pr_get says which."}, nil
		}
		var news []bot.PRNews
		news, told = now.Since(told)
		if reason := prWaitReason(until, now, news); reason != "" || timedOut {
			return map[string]any{
				"project": ref.Project, "owner": ref.Owner, "repo": ref.Repo, "number": ref.Number, "reason": cmp.Or(reason, "timeout"),
				"state": now.State, "headSha": now.SHA, "checks": cmp.Or(now.Checks, "unknown or running"), "review": now.Review, "conflict": now.Conflict, "merging": now.Merging,
			}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			timedOut = true
		case <-poll.C:
		}
	}
}

func prWaitReason(until string, now bot.PRSignal, news []bot.PRNews) string {
	switch {
	case now.State == "MERGED":
		return "merged"
	case now.State != "OPEN":
		return "closed"
	case until == "checks":
		if now.Checks != "" {
			return "checks_" + now.Checks
		}
		return ""
	}
	for _, n := range news {
		if until == "any" || n.Kind == "merge_failed" {
			return n.Kind
		}
	}
	return ""
}

// userMCPSessionWait blocks until the session is idle, asks something new, or the
// timeout passes. It polls: the live pages do too, as nothing announces a change,
// and each look reads memory only.
func (s *Server) userMCPSessionWait(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	id := strings.TrimSpace(argString(args, "sessionId"))
	timeout, err := userMCPWaitTimeout(args)
	if err != nil {
		return nil, err
	}
	first, _, err := s.userMCPLoadVisibleSession(p, id)
	if err != nil {
		return nil, err
	}
	if err := s.mcpWaits.begin(p.ActorID); err != nil {
		return nil, err
	}
	defer s.mcpWaits.end(p.ActorID)

	// Only a question that was not open yet ends the wait. Otherwise a caller that
	// leaves one unanswered would get every later wait back at once.
	known := map[string]bool{}
	for _, q := range first.OpenQuestions {
		if questionOpen(q) {
			known[questionKey(q)] = true
		}
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(userMCPWaitPoll)
	defer poll.Stop()
	timedOut := timeout == 0
	for {
		if p, err = s.userMCPStillAllowed(p); err != nil {
			return nil, err
		}
		// Until recovery is over, a run that goes on after a restart looks idle.
		ready := s.bot.Ready()
		// Read before the entry and the history: a run stores its turn and its
		// questions first and goes idle last.
		rt := s.bot.SessionRuntime(id)
		// After the runtime: Shutdown sets it before the bot drops its runs.
		if s.stopping.Load() {
			return nil, errors.New("grokwork is restarting; call session_wait again in a moment")
		}
		ent, err := s.userMCPWaitEntry(p, id)
		if err != nil {
			return nil, err
		}
		reason := ""
		switch {
		case hasNewQuestion(ent, known):
			reason = "question"
		case ready && !rt.Running && rt.QueueLen == 0:
			reason = "idle"
		case timedOut:
			reason = "timeout"
		}
		if reason != "" {
			return s.userMCPWaitResult(p, id, rt, ready, reason)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			timedOut = true
		case <-poll.C:
		}
	}
}

func (s *Server) userMCPWaitResult(p userMCPPrincipal, id string, rt bot.SessionRuntimeInfo, ready bool, reason string) (map[string]any, error) {
	ent, _, th, err := s.userMCPLoadSession(p, id)
	if err != nil {
		return nil, err
	}
	out := s.userMCPLiveStatusJSON(id, ent, rt)
	setUserMCPLastRun(out, th.Turns)
	s.addSessionDeepReview(out, id, ent)
	if !ready {
		out["idle"] = false
	}
	out["reason"] = reason
	return out, nil
}

// userMCPStillAllowed repeats the checks the request passed when it came in, for
// a call that stays open: the token, the feature, and the role can all go away.
func (s *Server) userMCPStillAllowed(p userMCPPrincipal) (userMCPPrincipal, error) {
	role, ok := s.userMCPRole(p)
	if !ok || !s.userMCPEnabled() || p.TokenID != "" && !s.loginTokens.Active(p.TokenID) {
		return p, errUserMCPForbidden
	}
	p.Role = role
	return p, nil
}

// userMCPWaitEntry is userMCPLoadVisibleSession without reading the transcript,
// except for a session that only the transcript is left of.
func (s *Server) userMCPWaitEntry(p userMCPPrincipal, id string) (sessionstore.Entry, error) {
	if ent, ok := s.sessions.Get(id); ok && strings.TrimSpace(ent.Project) != "" {
		if !s.userMCPCanSee(p, ent, strings.TrimSpace(ent.Project)) {
			return sessionstore.Entry{}, errUserMCPNotFound
		}
		return ent, nil
	}
	ent, _, err := s.userMCPLoadVisibleSession(p, id)
	return ent, err
}

func questionOpen(q sessionstore.OpenQuestion) bool {
	return strings.TrimSpace(q.Status) == "" || q.Status == "open"
}

// questionKey tells apart two questions asked under one id, which agents reuse.
func questionKey(q sessionstore.OpenQuestion) string {
	return q.ID + "\x00" + q.AskedAt + "\x00" + q.Text
}

func hasNewQuestion(ent sessionstore.Entry, known map[string]bool) bool {
	for _, q := range ent.OpenQuestions {
		if questionOpen(q) && !known[questionKey(q)] {
			return true
		}
	}
	return false
}
