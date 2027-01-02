package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/redact"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// A project's secrets are for its tests: the address of a test database, the key of a
// test account. Runs that change code get them in their environment, and so do the
// checks (openPRChecks). An agent that can use one can read it, so what protects them
// is who gets any. Masking stops accidents.

const (
	secretsGitTimeout = 30 * time.Second
	secretsScanTime   = time.Minute
	// maxSecretFinds is how many places are kept. One is enough to act on.
	maxSecretFinds = 20
)

// projectSecrets are what one run or search works with.
type projectSecrets struct {
	env   []string
	names []string
	mask  *redact.Set
	each  map[string]*redact.Set
}

func (b *Bot) projectSecrets(project string) projectSecrets {
	s := b.cfg.ProjectSecrets(project)
	if s == nil || len(s.Items) == 0 {
		return projectSecrets{}
	}
	out := projectSecrets{env: s.Env(), names: s.Names(), mask: redact.New(s.Values()...), each: map[string]*redact.Set{}}
	for name, x := range s.Items {
		out.each[name] = redact.New(x.Value)
	}
	return out
}

// in returns the names of the secrets that text has.
func (s projectSecrets) in(text []byte) []string {
	if !s.mask.In(text) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(s.names), func(name string) bool { return !s.each[name].In(text) })
}

// secretMask is for text that an agent of the project writes, whether its run has the
// secrets or not.
func (b *Bot) secretMask(project string) *redact.Set { return b.projectSecrets(project).mask }

// MaskSecrets takes the project's secrets out of text that leaves the program.
func (b *Bot) MaskSecrets(project, text string) string { return b.secretMask(project).String(text) }

// secretsForRun returns the secrets that a run gets. Only one that changes code gets
// any. Reviews read what others wrote, and a pull request from a fork is code of
// somebody who cannot push here, so they could make the agent give a secret away.
func (b *Bot) secretsForRun(ctx context.Context, proj projectRef, threadID string, pol RunPolicy) projectSecrets {
	if !pol.AllowPR && !pol.AllowDirectShip {
		return projectSecrets{}
	}
	e, _ := b.sessions.Get(threadID)
	if noChecksFor(e) || e.SessionKind == sessionstore.SessionKindPRReview || e.NoSecrets {
		return projectSecrets{}
	}
	s := b.projectSecrets(proj.Name)
	if len(s.names) == 0 {
		return s
	}
	ctx, cancel := context.WithTimeout(ctx, secretsGitTimeout)
	defer cancel()
	if b.hasForkCode(ctx, proj, threadID, e) {
		log.Printf("task: thread=%s works on a pull request from a fork, so it gets no secrets", threadID)
		return projectSecrets{}
	}
	return s
}

// hasForkCode reports whether a session works on a pull request whose branch is not on
// origin. What cannot be told counts as one.
func (b *Bot) hasForkCode(ctx context.Context, proj projectRef, threadID string, e sessionstore.Entry) bool {
	root, ok := b.cfg.ProjectPath(proj.Name)
	if !ok {
		root = proj.Cwd
	}
	e.NormalizePRs()
	return slices.ContainsFunc(e.PRs, func(pr sessionstore.TrackedPR) bool {
		switch {
		case strings.EqualFold(pr.State, "MERGED"):
			return false // it is in the base branch now
		case pr.HeadRef == "":
			return e.IsImportedPR()
		case ghpr.IsTerminal(pr.State) && pr.HeadRef == gitworktree.BranchNameForUnit(threadID):
			return false // its own, and GitHub deletes the branch
		}
		repo, err := gitworktree.ResolveLocalRepo(ctx, root, pr.Owner, pr.Repo)
		if err != nil {
			return false // of a repository that is not here
		}
		if slug, ok := gitworktree.OriginSlug(ctx, repo); ok && !strings.EqualFold(slug, pr.Owner+"/"+pr.Repo) {
			return false
		}
		return !gitworktree.OnOrigin(ctx, repo, pr.HeadRef)
	})
}

// prompt tells the agent which secrets it has, by name.
func (s projectSecrets) prompt() string {
	if len(s.names) == 0 {
		return ""
	}
	return "Secrets for tests are set as environment variables: " + strings.Join(s.names, ", ") + ".\n" +
		"Use them by name in commands. Do not print them, and never write their values into a file, a commit, a pull request, a comment, or a reply.\n\n"
}

// refuseSecretsIn refuses a file that an agent wants to hand out.
func (b *Bot) refuseSecretsIn(project string, raw []byte) error {
	if names := b.projectSecrets(project).in(raw); len(names) > 0 {
		return fmt.Errorf("the file has the value of %s in it, which is a secret of this project: take it out first", strings.Join(names, ", "))
	}
	return nil
}

// findSecrets looks for the project's secrets in the commits of a session that the
// primary branch does not have.
func (b *Bot) findSecrets(ctx context.Context, project string, repos []sessionstore.SessionRepo) ([]sessionstore.SecretFind, error) {
	s := b.projectSecrets(project)
	if len(s.names) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, secretsScanTime)
	defer cancel()
	now := time.Now().UTC()
	var out []sessionstore.SecretFind
	var errs []error
	for _, r := range repos {
		// In the main checkout: without an origin it is the HEAD there, and that of the
		// worktree would compare the session with itself.
		main := cmp.Or(r.MainCwd, r.Cwd)
		base := gitworktree.CommitOf(ctx, main, gitworktree.PrimaryStartRef(ctx, main, b.cfg.ProjectPrimaryBranch(project)))
		err := gitworktree.AddedLines(ctx, r.Cwd, base, "HEAD", func(l gitworktree.AddedLine) {
			for _, name := range s.in(l.Text) {
				f := sessionstore.SecretFind{Name: name, Repo: r.Name, File: l.File, Commit: l.Commit, At: now}
				if len(out) < maxSecretFinds && !slices.ContainsFunc(out, f.Same) {
					out = append(out, f)
				}
			}
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Name, err))
		}
	}
	return out, errors.Join(errs...)
}

// noteSecretsInCommits runs after a run that changed code. The agent pushes by itself,
// so a secret in a commit can be on GitHub already, and only a new value helps.
func (b *Bot) noteSecretsInCommits(s *discordgo.Session, present bool, threadID, project string, by Actor) {
	e, ok := b.sessions.Get(threadID)
	if !ok {
		return
	}
	finds, err := b.findSecrets(b.bgContext(), project, liveRepos(e))
	if err != nil {
		log.Printf("warn: secrets: look at the commits of %s: %v", threadID, err)
		if len(finds) == 0 {
			return // what was found before still counts
		}
	}
	if len(finds) == 0 && len(e.SecretFinds) == 0 {
		return
	}
	fresh := slices.DeleteFunc(slices.Clone(finds), func(f sessionstore.SecretFind) bool { return slices.ContainsFunc(e.SecretFinds, f.Same) })
	for i, f := range finds {
		if j := slices.IndexFunc(e.SecretFinds, f.Same); j >= 0 {
			finds[i].At = e.SecretFinds[j].At
		}
	}
	if _, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) { e.SecretFinds = finds }); err != nil {
		log.Printf("warn: secrets: record what was found in %s: %v", threadID, err)
	}
	if len(fresh) == 0 {
		return
	}
	text := secretFindsText(fresh)
	b.shipNotice(s, present, threadID, "warn", "**A secret is in a commit.** "+text)
	for _, id := range slices.Compact(slices.Sorted(slices.Values([]string{e.OwnerID, by.ID}))) {
		if id == "" {
			continue
		}
		if err := b.QueueInbox(id, inbox.KindSecretFound, "A secret is in a commit · "+truncateRunes(strings.TrimSpace(e.Goal), 120), text, "/sessions/"+threadID, threadID, project); err != nil {
			log.Printf("warn: inbox secret found actor=%s: %v", id, err)
		}
	}
}

func secretFindsText(finds []sessionstore.SecretFind) string {
	var lines []string
	for _, f := range finds[:min(len(finds), 5)] {
		lines = append(lines, f.Where())
	}
	if n := len(finds) - len(lines); n > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", n))
	}
	return strings.Join(lines, "; ") + ". Give it a new value where it comes from and in the project's settings. To take the line out again is not enough, because the commit keeps it."
}

// SecretFindsNow are the finds that still matter: of a secret that is there and has not
// got a new value since.
func (b *Bot) SecretFindsNow(e sessionstore.Entry) []sessionstore.SecretFind {
	if len(e.SecretFinds) == 0 {
		return nil
	}
	s := b.cfg.ProjectSecrets(e.Project)
	if s == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(e.SecretFinds), func(f sessionstore.SecretFind) bool {
		x, ok := s.Items[f.Name]
		return !ok || x.ChangedAt.After(f.At)
	})
}
