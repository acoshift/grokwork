package gitworktree

import (
	"context"
	"log"
	"regexp"
	"slices"
	"strings"
)

// grokOriginHost is Grok Origin, the git forge formerly called Cursor Origin.
// The clone host did not change in the rename.
const grokOriginHost = "origin.cursor.com"

// A preferred fetch replaces origin/* with the mirror (force and prune).
// A rate-limit backup only fast-forwards, so a mirror that is behind GitHub
// cannot rewind a ref this checkout already has.
const (
	grokOriginForceRefspec = "+refs/heads/*:refs/remotes/origin/*"
	grokOriginFFRefspec    = "refs/heads/*:refs/remotes/origin/*"
)

// rateLimit429 matches an HTTP 429 that is not part of a longer number.
var rateLimit429 = regexp.MustCompile(`(?:^|[^0-9])429(?:[^0-9]|$)`)

// FetchOpts controls how a data fetch chooses between GitHub and Grok Origin.
// The zero value fetches GitHub and uses Grok Origin only after a rate limit.
type FetchOpts struct {
	// PreferGrokOrigin reads the Grok Origin mirror of this checkout's GitHub
	// origin first. GitHub is fetched only when that mirror fetch fails.
	// Pushes are not affected.
	PreferGrokOrigin bool
	// GrokOriginRepo is an optional "owner/repo" on Grok Origin. Empty keeps
	// the GitHub origin remote's owner and repo. The transport still follows
	// that remote.
	GrokOriginRepo string
}

// GitExec runs git in repo and returns stdout. A non-zero exit returns the
// stderr in err so rate-limit text is visible.
type GitExec func(ctx context.Context, repo string, args ...string) (stdout string, err error)

func outputExec(ctx context.Context, repo string, args ...string) (string, error) {
	return gitOutput(ctx, repo, args...)
}

// GrokOriginURL maps a github.com remote URL to the Grok Origin URL for the
// same owner/repo. SSH and HTTPS stay on the transport they arrived on.
// Anything that is not github.com, including a URL that already points at
// Grok Origin or one with embedded credentials, returns false.
func GrokOriginURL(remote string) (string, bool) {
	return GrokOriginURLFor(remote, "")
}

// GrokOriginURLFor is GrokOriginURL with an optional "owner/repo" override.
// An empty override keeps the GitHub remote's owner and repo. An invalid
// override returns false so the caller does not fetch a garbage path.
func GrokOriginURLFor(remote, ownerRepo string) (string, bool) {
	remote = strings.TrimSpace(remote)
	if remote == "" || strings.ContainsAny(remote, " \t\r\n") {
		return "", false
	}
	override, ok := NormalizeGrokOriginRepo(ownerRepo)
	if !ok {
		return "", false
	}
	low := strings.ToLower(remote)
	var transport string
	var rest string
	switch {
	case strings.HasPrefix(low, "git@github.com:"):
		transport = "scp"
		rest = remote[len("git@github.com:"):]
	case strings.HasPrefix(low, "ssh://git@github.com/"):
		transport = "ssh"
		rest = remote[len("ssh://git@github.com/"):]
	default:
		var cut bool
		rest, cut = cutGitHubWeb(low, remote)
		if !cut {
			return "", false
		}
		transport = "https"
	}
	owner, repo, ok := grokOwnerRepo(rest)
	if !ok {
		return "", false
	}
	if override != "" {
		owner, repo, _ = strings.Cut(override, "/")
	}
	switch transport {
	case "scp":
		return "git@" + grokOriginHost + ":" + owner + "/" + repo + ".git", true
	case "ssh":
		return "ssh://git@" + grokOriginHost + "/" + owner + "/" + repo + ".git", true
	default:
		return "https://" + grokOriginHost + "/" + owner + "/" + repo + ".git", true
	}
}

// NormalizeGrokOriginRepo canonicalizes "owner/repo". Empty input returns
// "", true. A trailing ".git" on the repo is stripped. Anything else, including
// a full URL or an extra path segment, returns false.
func NormalizeGrokOriginRepo(s string) (string, bool) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" {
		return "", true
	}
	if len(s) > 200 || strings.ContainsAny(s, " \t\r\n@:?#\\") || strings.Contains(s, "://") {
		return "", false
	}
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || owner == "" || repo == "" {
		return "", false
	}
	if _, _, extra := strings.Cut(repo, "/"); extra {
		return "", false
	}
	repo = strings.TrimSuffix(repo, ".git")
	if repo == "" || owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", false
	}
	if strings.Contains(owner, "..") || strings.Contains(repo, "..") {
		return "", false
	}
	return owner + "/" + repo, true
}

func cutGitHubWeb(low, remote string) (string, bool) {
	for _, prefix := range []string{
		"https://github.com/",
		"http://github.com/",
		"https://www.github.com/",
		"http://www.github.com/",
	} {
		if strings.HasPrefix(low, prefix) {
			return remote[len(prefix):], true
		}
	}
	return "", false
}

func grokOwnerRepo(rest string) (owner, repo string, ok bool) {
	rest = strings.TrimRight(rest, "/")
	owner, rest, ok = strings.Cut(rest, "/")
	if !ok || owner == "" || strings.Contains(owner, "@") {
		return "", "", false
	}
	repo, _, _ = strings.Cut(rest, "/")
	// Trim after the split: "app.git/extra" does not end in ".git".
	repo = strings.TrimSuffix(repo, ".git")
	if repo == "" || strings.Contains(repo, "@") {
		return "", "", false
	}
	return owner, repo, true
}

// GitHubRateLimited reports whether err is a GitHub git rate limit (HTTP 429
// or a rate-limit / abuse-detection message). A bare 403 is not a match:
// that is also how GitHub refuses credentials.
func GitHubRateLimited(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "rate-limit") || strings.Contains(msg, "abuse detection") {
		return true
	}
	return rateLimit429.MatchString(msg)
}

// RefreshTrackingRefs runs githubArgs (the full git argument list, starting
// with "fetch") and falls back to Grok Origin when GitHub rate-limits it.
// PreferGrokOrigin tries the mirror first and skips GitHub when that succeeds.
// The mirror's branches are written to refs/remotes/origin/* so the rest of
// grokwork keeps reading one set of remote-tracking refs.
func RefreshTrackingRefs(ctx context.Context, repo string, opts FetchOpts, githubArgs []string, run GitExec) error {
	if run == nil {
		run = outputExec
	}
	unshallow := slices.Contains(githubArgs, "--unshallow")
	triedMirror := false
	if opts.PreferGrokOrigin {
		if mirror, ok := grokOriginURLFrom(ctx, repo, opts.GrokOriginRepo, run); ok {
			triedMirror = true
			err := runGitArgs(ctx, repo, run, grokFetchArgs(mirror, true, unshallow))
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return err
			}
			log.Printf("gitworktree: grok origin fetch failed repo=%s: %v", repo, err)
		}
	}
	err := runGitArgs(ctx, repo, run, githubArgs)
	if err == nil || triedMirror || !GitHubRateLimited(err) || ctx.Err() != nil {
		return err
	}
	mirror, ok := grokOriginURLFrom(ctx, repo, opts.GrokOriginRepo, run)
	if !ok {
		return err
	}
	if ferr := runGitArgs(ctx, repo, run, grokFetchArgs(mirror, false, unshallow)); ferr != nil {
		return err
	}
	log.Printf("gitworktree: github rate limited; updated origin refs from grok origin repo=%s", repo)
	return nil
}

func grokOriginURLFrom(ctx context.Context, repo, ownerRepo string, run GitExec) (string, bool) {
	out, err := run(ctx, repo, "remote", "get-url", "origin")
	if err != nil {
		return "", false
	}
	return GrokOriginURLFor(strings.TrimSpace(out), ownerRepo)
}

func grokFetchArgs(remoteURL string, replace, unshallow bool) []string {
	args := []string{"fetch"}
	spec := grokOriginFFRefspec
	if replace {
		args = append(args, "--prune")
		spec = grokOriginForceRefspec
	}
	if unshallow {
		args = append(args, "--unshallow")
	}
	args = append(args, "--", remoteURL, spec)
	return args
}

func runGitArgs(ctx context.Context, repo string, run GitExec, args []string) error {
	if len(args) == 0 {
		return nil
	}
	_, err := run(ctx, repo, args...)
	return err
}
