package gitworktree

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGrokOriginURL(t *testing.T) {
	t.Parallel()
	ok := []struct{ in, want string }{
		{"https://github.com/acme/app.git", "https://origin.cursor.com/acme/app.git"},
		{"https://github.com/acme/app", "https://origin.cursor.com/acme/app.git"},
		{"https://github.com/acme/app/", "https://origin.cursor.com/acme/app.git"},
		{"http://github.com/Acme/App.git", "https://origin.cursor.com/Acme/App.git"},
		{"https://www.github.com/acme/app.git", "https://origin.cursor.com/acme/app.git"},
		{"http://www.github.com/acme/app.git", "https://origin.cursor.com/acme/app.git"},
		{"https://github.com/acme/app.git/extra", "https://origin.cursor.com/acme/app.git"},
		{"git@github.com:acme/app.git", "git@origin.cursor.com:acme/app.git"},
		{"git@github.com:acme/app", "git@origin.cursor.com:acme/app.git"},
		{"ssh://git@github.com/acme/app.git", "ssh://git@origin.cursor.com/acme/app.git"},
	}
	for _, tc := range ok {
		got, mapped := GrokOriginURL(tc.in)
		if !mapped || got != tc.want {
			t.Errorf("GrokOriginURL(%q) = %q, %v; want %q", tc.in, got, mapped, tc.want)
		}
	}
	rejected := []string{
		"",
		"  ",
		"https://user:token@github.com/acme/app.git",
		"https://gitlab.com/acme/app.git",
		"https://origin.cursor.com/acme/app.git",
		"git@origin.cursor.com:acme/app.git",
		"git@github.example.com:acme/app.git",
		"not a url",
	}
	for _, in := range rejected {
		if got, mapped := GrokOriginURL(in); mapped {
			t.Errorf("GrokOriginURL(%q) = %q, want unmapped", in, got)
		}
	}
}

func TestGrokOriginURLFor(t *testing.T) {
	t.Parallel()
	cases := []struct{ remote, override, want string }{
		{"git@github.com:org/app.git", "user/app", "git@origin.cursor.com:user/app.git"},
		{"https://github.com/org/app.git", "user/app.git", "https://origin.cursor.com/user/app.git"},
		{"ssh://git@github.com/org/app.git", " User/App/ ", "ssh://git@origin.cursor.com/User/App.git"},
		{"git@github.com:org/app.git", "", "git@origin.cursor.com:org/app.git"},
	}
	for _, tc := range cases {
		got, ok := GrokOriginURLFor(tc.remote, tc.override)
		if !ok || got != tc.want {
			t.Errorf("GrokOriginURLFor(%q, %q) = %q, %v; want %q", tc.remote, tc.override, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"noslash", "user/repo/extra", "https://origin.cursor.com/user/app", "user:token/app"} {
		if _, ok := GrokOriginURLFor("git@github.com:org/app.git", bad); ok {
			t.Errorf("override %q was accepted", bad)
		}
	}
}

func TestGitHubRateLimited(t *testing.T) {
	t.Parallel()
	hits := []string{
		"git fetch origin --prune: The requested URL returned error: 429",
		"HTTP 429 curl 22",
		"You have exceeded a secondary rate limit",
		"your account is currently rate limited",
		"You have triggered an abuse detection mechanism",
	}
	for _, msg := range hits {
		if !GitHubRateLimited(errors.New(msg)) {
			t.Errorf("expected rate limit: %s", msg)
		}
	}
	misses := []error{
		nil,
		errors.New("The requested URL returned error: 403"),
		errors.New("authentication failed"),
		errors.New("could not read ref 14290"),
		errors.New("context canceled"),
	}
	for _, err := range misses {
		if GitHubRateLimited(err) {
			t.Errorf("unexpected rate limit: %v", err)
		}
	}
}

func TestRefreshTrackingRefs(t *testing.T) {
	t.Parallel()
	const github = "git@github.com:acme/app.git"
	const mirror = "git@origin.cursor.com:acme/app.git"
	rateErr := errors.New("git fetch --all --prune: The requested URL returned error: 429")

	t.Run("github success skips the mirror", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			return "", nil
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{}, []string{"fetch", "--all", "--prune"}, run)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || calls[0] != "fetch --all --prune" {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("rate limit falls back without rewind", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			if len(args) >= 2 && args[1] == "--all" {
				return "", rateErr
			}
			return "", nil
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{GrokOriginRepo: "acme/app"}, []string{"fetch", "--all", "--prune"}, run)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 3 {
			t.Fatalf("calls %v", calls)
		}
		want := "fetch -- " + mirror + " refs/heads/*:refs/remotes/origin/*"
		if calls[2] != want {
			t.Fatalf("backup %q", calls[2])
		}
	})

	t.Run("rate limit without a configured repo stays on github", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				t.Fatal("get-url called")
			}
			return "", rateErr
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{PreferGrokOrigin: true}, []string{"fetch", "origin", "--prune"}, run)
		if !errors.Is(err, rateErr) {
			t.Fatalf("err %v", err)
		}
		if len(calls) != 1 || calls[0] != "fetch origin --prune" {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("rate limit on a non-github origin keeps the error", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return "/local/repo.git", nil
			}
			return "", rateErr
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{GrokOriginRepo: "acme/app"}, []string{"fetch", "origin", "--prune"}, run)
		if !errors.Is(err, rateErr) {
			t.Fatalf("err %v", err)
		}
		if len(calls) != 2 {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("backup failure returns the github error", func(t *testing.T) {
		mirrorErr := errors.New("grok origin unreachable")
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			if args[0] == "fetch" && len(args) > 2 && args[1] == "--" {
				return "", mirrorErr
			}
			return "", rateErr
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{GrokOriginRepo: "acme/app"}, []string{"fetch", "origin", "--prune"}, run)
		if !errors.Is(err, rateErr) {
			t.Fatalf("err %v", err)
		}
		if len(calls) != 3 {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("other failures do not try the mirror", func(t *testing.T) {
		authErr := errors.New("authentication failed")
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			return "", authErr
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{}, []string{"fetch", "origin", "--prune"}, run)
		if !errors.Is(err, authErr) {
			t.Fatal(err)
		}
		if len(calls) != 1 {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("prefer reads the mirror and skips github", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return "https://github.com/acme/app.git", nil
			}
			return "", nil
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{PreferGrokOrigin: true, GrokOriginRepo: "acme/app"}, []string{"fetch", "--all", "--prune", "--unshallow"}, run)
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) != 2 {
			t.Fatalf("calls %v", calls)
		}
		want := "fetch --prune --unshallow -- https://origin.cursor.com/acme/app.git +refs/heads/*:refs/remotes/origin/*"
		if calls[1] != want {
			t.Fatalf("prefer %q", calls[1])
		}
	})

	t.Run("override replaces owner and repo", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return "git@github.com:org/app.git", nil
			}
			return "", nil
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{
			PreferGrokOrigin: true,
			GrokOriginRepo:   "user/app",
		}, []string{"fetch", "origin", "--prune"}, run)
		if err != nil {
			t.Fatal(err)
		}
		want := "fetch --prune -- git@origin.cursor.com:user/app.git +refs/heads/*:refs/remotes/origin/*"
		if len(calls) != 2 || calls[1] != want {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("prefer falls through to github", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			if len(args) > 1 && args[1] == "--prune" {
				return "", errors.New("mirror missing")
			}
			return "", nil
		})
		err := RefreshTrackingRefs(t.Context(), "/repo", FetchOpts{PreferGrokOrigin: true, GrokOriginRepo: "acme/app"}, []string{"fetch", "origin", "--prune"}, run)
		if err != nil {
			t.Fatal(err)
		}
		if calls[0] != "remote get-url origin" || calls[len(calls)-1] != "fetch origin --prune" {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("canceled prefer does not hit github", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			return "", ctx.Err()
		})
		err := RefreshTrackingRefs(ctx, "/repo", FetchOpts{PreferGrokOrigin: true, GrokOriginRepo: "acme/app"}, []string{"fetch", "origin", "--prune"}, run)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
		for _, call := range calls {
			if strings.HasPrefix(call, "fetch origin") {
				t.Fatalf("github fetch after cancel: %v", calls)
			}
		}
	})
}

func TestProbeGrokOrigin(t *testing.T) {
	t.Parallel()
	const github = "git@github.com:org/app.git"
	const mirror = "git@origin.cursor.com:user/app.git"

	t.Run("blank does not call git", func(t *testing.T) {
		run := func(context.Context, string, ...string) (string, error) {
			t.Fatal("git called")
			return "", nil
		}
		for _, repo := range []string{"", "  ", "not a repo"} {
			got := probeGrokOrigin(t.Context(), "/repo", repo, run)
			if got.State != GrokOriginUnconfigured || got.Detail != "" {
				t.Fatalf("repo %q → %+v", repo, got)
			}
		}
	})

	t.Run("origin missing", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			return "", errors.New("git remote get-url origin: fatal: not a git repository: /Users/secret/checkout")
		})
		got := probeGrokOrigin(t.Context(), "/repo", "user/app", run)
		if got.State != GrokOriginFailed || got.Detail != "origin remote is not available" {
			t.Fatalf("%+v", got)
		}
		if len(calls) != 1 {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("not github", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			return "git@gitlab.com:org/app.git", nil
		})
		got := probeGrokOrigin(t.Context(), "/repo", "user/app", run)
		if got.State != GrokOriginFailed || got.Detail != "origin is not a github.com remote" {
			t.Fatalf("%+v", got)
		}
		if len(calls) != 1 {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("connected", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			return "abc\n", nil
		})
		got := probeGrokOrigin(t.Context(), "/repo", "user/app.git", run)
		if got.State != GrokOriginConnected || got.Detail != "" {
			t.Fatalf("%+v", got)
		}
		if len(calls) != 2 || calls[1] != "ls-remote --exit-code "+mirror+" HEAD" {
			t.Fatalf("calls %v", calls)
		}
	})

	t.Run("ls-remote error is one line without the command", func(t *testing.T) {
		var calls []string
		run := scriptedGit(t, &calls, func(args []string) (string, error) {
			if args[0] == "remote" {
				return github, nil
			}
			return "", errors.New("git ls-remote --exit-code " + mirror + " HEAD: fatal: Could not read from remote repository.\nPlease make sure you have the correct access rights.")
		})
		got := probeGrokOrigin(t.Context(), "/repo", "user/app", run)
		want := "fatal: Could not read from remote repository. Please make sure you have the correct access rights."
		if got.State != GrokOriginFailed || got.Detail != want {
			t.Fatalf("%+v", got)
		}
	})

	t.Run("detail drops paths and credentials and stays short", func(t *testing.T) {
		long := strings.Repeat("x", 200)
		got := grokOriginProbeDetail(errors.New("git ls-remote --exit-code " + mirror + " HEAD: fatal: /Users/secret/checkout https://user:tok@origin.cursor.com/a/b.git " + long))
		if strings.Contains(got, "/Users/") || strings.Contains(got, "tok") || strings.Contains(got, "ls-remote") {
			t.Fatalf("detail leaked: %q", got)
		}
		if !strings.Contains(got, "[path]") || !strings.Contains(got, "[redacted]") {
			t.Fatalf("detail %q", got)
		}
		if len([]rune(got)) > 140 {
			t.Fatalf("len %d %q", len([]rune(got)), got)
		}
	})

	t.Run("canceled check times out", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		run := scriptedGit(t, new([]string), func(args []string) (string, error) {
			return "", ctx.Err()
		})
		got := probeGrokOrigin(ctx, "/repo", "user/app", run)
		if got.State != GrokOriginFailed || got.Detail != "check timed out" {
			t.Fatalf("%+v", got)
		}
	})
}

func scriptedGit(t *testing.T, calls *[]string, fn func(args []string) (string, error)) GitExec {
	t.Helper()
	return func(ctx context.Context, repo string, args ...string) (string, error) {
		if repo != "/repo" {
			t.Errorf("repo %q", repo)
		}
		*calls = append(*calls, strings.Join(args, " "))
		return fn(args)
	}
}
