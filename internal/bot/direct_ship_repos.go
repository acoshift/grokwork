package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// shipSessionRepos ships every repository the session changed. Pushes to several
// repositories cannot be one step, so each is checked before the first push, and
// a push that fails leaves the session open and says which ones went out. The
// next try skips those.
//
// The checks of all of them run first, unless anyway is set.
func (b *Bot) shipSessionRepos(ctx context.Context, s *discordgo.Session, present bool, threadID, project string, by Actor, result grokrun.Result, anyway bool) bool {
	_, ok := b.sessions.Get(threadID)
	if !ok || result.Cancelled || result.Code != 0 || result.MaxTurnsReached {
		log.Printf("ship: skip thread=%s cancelled=%v code=%d maxTurns=%v", threadID, result.Cancelled, result.Code, result.MaxTurnsReached)
		if ok && result.MaxTurnsReached {
			b.shipNotice(s, present, threadID, "warn", "Direct ship skipped: the run used all its turns, and half-done work must not land. The worktrees are kept.")
		}
		return false
	}
	for range shipTries {
		if shipped, moved := b.shipSessionReposOnce(ctx, s, present, threadID, project, by, anyway); !moved {
			return shipped
		}
		log.Printf("ship: a primary branch moved during the checks thread=%s", threadID)
	}
	b.blockShip(s, present, threadID, by, "The primary branch keeps moving while the checks run.")
	return false
}

// shipSessionReposOnce is one try. moved says that a primary branch moved while the
// checks ran. What was pushed by then has nothing left to ship in the next try.
func (b *Bot) shipSessionReposOnce(run context.Context, s *discordgo.Session, present bool, threadID, project string, by Actor, anyway bool) (shipped, moved bool) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var ships []shipRepo
	var problems []string
	repos := liveRepos(e)
	for _, r := range repos {
		primary, changed, err := b.checkShip(ctx, project, r)
		if err != nil {
			problems = append(problems, fmt.Sprintf("**%s**: %v", r.Name, err))
			continue
		}
		if changed {
			ships = append(ships, shipRepo{r, primary})
		}
	}
	if len(problems) > 0 {
		b.failShip(s, present, threadID, "Could not ship. Nothing was pushed:\n"+strings.Join(problems, "\n")+
			"\nContinue in this session to fix it, and it ships again after that run.")
		return false, false
	}
	if len(ships) == 0 {
		if e.ShipBlocked != "" { // the work that was held back is gone
			_, _, _ = b.sessions.Patch(threadID, func(e *sessionstore.Entry) { e.ShipBlocked = "" })
		}
		return false, false // a question, or only project files: nothing ends the session
	}
	var tested []shipTested
	if !anyway {
		if tested, ok = b.passShipChecks(run, s, present, threadID, project, by, ships); !ok {
			return false, false
		}
		// They can take longer than the time for git.
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
	}

	var done []string
	var last gitworktree.DirectShipResult
	for i, r := range ships {
		mu := b.shipLockFor(r.MainCwd)
		mu.Lock()
		if b.shipMoved(ctx, tested, r.MainCwd) {
			mu.Unlock()
			return false, true
		}
		res, err := gitworktree.DirectShipFFCatchUp(ctx, r.MainCwd, r.Cwd, r.Branch, r.primary)
		mu.Unlock()
		if err != nil {
			log.Printf("ship: failed thread=%s repo=%s: %v", threadID, r.Name, err)
			msg := fmt.Sprintf("Could not ship **%s** (%v).", r.Name, err)
			if len(done) > 0 {
				msg += "\nAlready shipped: " + strings.Join(done, ", ") + "."
			}
			var rest []string
			for _, n := range ships[i+1:] {
				rest = append(rest, "**"+n.Name+"**")
			}
			if len(rest) > 0 {
				msg += "\nNot tried: " + strings.Join(rest, ", ") + "."
			}
			b.failShip(s, present, threadID, msg+"\nContinue in this session to fix it. The next run ships only what is left.")
			return false, false
		}
		last = res
		done = append(done, fmt.Sprintf("**%s** to %s (`%s`)", r.Name, res.PrimaryBranch, shortSHA(res.ToSHA)))
		b.recordRepoShip(threadID, r.Name, res)
		b.reportShipped(ctx, project, r.MainCwd, res.ToSHA, res.PrimaryBranch)
	}

	_, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		e.ShipMode = sessionstore.ShipModeDirect
		e.ShippedSHA = last.ToSHA
		e.ShipBlocked = ""
		e.ShippedAt = time.Now().UTC().Format(time.RFC3339)
		e.Label = sessionstore.LabelDone
		e.LabelManual = false
		e.StampTurn(e.LastUser)
	})
	if err != nil {
		log.Printf("ship: session patch thread=%s: %v", threadID, err)
	}
	b.shipNotice(s, present, threadID, "info", "Shipped with no pull request: "+strings.Join(done, ", ")+".")
	return true, false
}

// checkShip reports whether r has commits to ship, and any reason it cannot.
func (b *Bot) checkShip(ctx context.Context, project string, r sessionstore.SessionRepo) (primary string, changed bool, err error) {
	if !gitworktree.IsManagedBranch(r.Branch) {
		return "", false, errors.New("the session is not on its own branch there")
	}
	if cur := gitworktree.HeadBranchName(ctx, r.Cwd); cur != r.Branch {
		return "", false, fmt.Errorf("its worktree is on branch %q, not %q", cur, r.Branch)
	}
	g := b.cfg.GrokOriginSettingsForPath(r.MainCwd)
	if err := gitworktree.FetchOriginOpts(ctx, r.MainCwd, gitworktree.FetchOpts{PreferGrokOrigin: g.Prefer, GrokOriginRepo: g.Repo}); err != nil {
		log.Printf("ship: fetch repo=%s: %v", r.Name, err)
	}
	primary, _, err = gitworktree.ResolvePrimaryBranch(ctx, r.MainCwd, b.cfg.ProjectPrimaryBranch(project))
	if err != nil {
		return "", false, err
	}
	base, err := gitworktree.LocalBaseTip(ctx, r.MainCwd, primary)
	if err != nil {
		return "", false, fmt.Errorf("its primary branch %s is not on origin", primary)
	}
	head, err := gitworktree.HeadSHA(ctx, r.Cwd)
	if err != nil {
		return "", false, errors.New("could not read its commit")
	}
	diff, err := gitOutput(ctx, r.Cwd, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", false, errors.New("could not read its status")
	}
	if diff != "" {
		return "", false, errors.New("it has changes that are not committed")
	}
	if in, err := gitworktree.IsAncestor(ctx, r.Cwd, head, base); err == nil && in {
		return primary, false, nil
	}
	if st, err := gitworktree.CommitMergeStatus(ctx, r.Cwd, base, head); err == nil && st.Mergeable == "CONFLICTING" {
		return "", false, fmt.Errorf("it conflicts with %s: merge origin/%s and resolve it", primary, primary)
	}
	return primary, true, nil
}

func (b *Bot) recordRepoShip(threadID, name string, res gitworktree.DirectShipResult) {
	_, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		for i := range e.Repos {
			if e.Repos[i].Name == name {
				e.Repos[i].ShippedSHA = res.ToSHA
				return
			}
		}
		e.ShippedSHA = res.ToSHA
	})
	if err != nil {
		log.Printf("ship: session patch thread=%s repo=%s: %v", threadID, name, err)
	}
	log.Printf("ship: ok thread=%s repo=%s primary=%s sha=%s noop=%v", threadID, name, res.PrimaryBranch, shortSHA(res.ToSHA), res.Noop)
}

func (b *Bot) shipNotice(s *discordgo.Session, present bool, threadID, level, text string) {
	text = audit.ScrubPaths(text) // git can name the worktree in an error
	b.appendTimeline(threadID, timeline.KindNotice, timeline.Notice{Level: level, Text: text})
	if present && s != nil {
		if _, err := s.ChannelMessageSend(threadID, text); err != nil {
			log.Printf("ship: notify: %v", err)
		}
	}
}

// removeShippedRepos frees the worktrees after a direct ship. One with work
// that did not ship stays.
func (b *Bot) removeShippedRepos(threadID string, proj projectRef, runCwd, wtBranch string) {
	if b.queueLen(threadID) > 0 {
		return
	}
	if err := b.removeSessionRepos(threadID, true); err != nil {
		log.Printf("ship: repositories thread=%s: %v", threadID, err)
	}
	if e, ok := b.sessions.Get(threadID); ok && wtBranch != "" && !keepsPrimaryWork(b.bgContext(), e) {
		b.maybeRemoveDirectWorktree(threadID, proj, runCwd, wtBranch)
	}
}
