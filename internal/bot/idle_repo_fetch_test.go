package bot

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

func TestScheduleRepoFetchDoesNotBlock(t *testing.T) {
	orig := runRepoFetch
	t.Cleanup(func() { runRepoFetch = orig })

	started := make(chan struct{})
	release := make(chan struct{})
	var got string
	runRepoFetch = func(ctx context.Context, repo string, _ gitworktree.FetchOpts) (bool, error) {
		got = repo
		close(started)
		select {
		case <-release:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &Bot{bgCtx: ctx}
	cwd := t.TempDir()

	returned := make(chan struct{})
	go func() {
		b.ScheduleRepoFetch("", cwd, "project=proj acme/app")
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("ScheduleRepoFetch blocked on the fetch")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("fetch did not start")
	}
	if got != cwd {
		t.Fatalf("fetch path=%q want %q", got, cwd)
	}
	close(release)

	entered := make(chan struct{})
	finished := make(chan error, 1)
	runRepoFetch = func(ctx context.Context, repo string, _ gitworktree.FetchOpts) (bool, error) {
		close(entered)
		<-ctx.Done()
		finished <- ctx.Err()
		return false, ctx.Err()
	}
	b.ScheduleRepoFetch("", cwd, "project=proj acme/app")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("second fetch did not start")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight fetch was not cancelled with the bot")
	}
}

func TestStopWaitsForScheduledRepoFetch(t *testing.T) {
	orig := runRepoFetch
	t.Cleanup(func() { runRepoFetch = orig })
	started := make(chan struct{})
	var ended atomic.Bool
	runRepoFetch = func(ctx context.Context, _ string, _ gitworktree.FetchOpts) (bool, error) {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond) // git takes a moment to go away
		ended.Store(true)
		return false, ctx.Err()
	}
	bg, cancel := context.WithCancel(t.Context())
	b := &Bot{bgCtx: bg, bgCancel: cancel}
	b.ScheduleRepoFetch("", t.TempDir(), "project=proj acme/app")
	<-started
	b.Stop(t.Context())
	if !ended.Load() {
		t.Fatal("Stop returned while the fetch was still running")
	}
}

func TestScheduleRepoFetchRetries(t *testing.T) {
	orig := runRepoFetch
	t.Cleanup(func() { runRepoFetch = orig })

	done := make(chan struct{})
	var n atomic.Int32
	runRepoFetch = func(ctx context.Context, repo string, _ gitworktree.FetchOpts) (bool, error) {
		if n.Add(1) < int32(postMergeFetchAttempts) {
			return false, errors.New("unable to create lock")
		}
		close(done)
		return true, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	(&Bot{bgCtx: ctx}).ScheduleRepoFetch("", t.TempDir(), "project=proj acme/app")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("attempts=%d", n.Load())
	}
	if n.Load() != int32(postMergeFetchAttempts) {
		t.Fatalf("attempts=%d", n.Load())
	}
}

func TestScheduleRepoFetchNilAndEmpty(t *testing.T) {
	var b *Bot
	b.ScheduleRepoFetch("", t.TempDir(), "x") // nil receiver

	orig := runRepoFetch
	t.Cleanup(func() { runRepoFetch = orig })
	called := make(chan struct{}, 1)
	runRepoFetch = func(ctx context.Context, repo string, _ gitworktree.FetchOpts) (bool, error) {
		called <- struct{}{}
		return false, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	(&Bot{bgCtx: ctx}).ScheduleRepoFetch("proj", "  ", "project=proj acme/app")
	select {
	case <-called:
		t.Fatal("empty path must not fetch")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestScheduleRepoFetchPreferFollowsProject(t *testing.T) {
	orig := runRepoFetch
	t.Cleanup(func() { runRepoFetch = orig })

	parent := t.TempDir()
	child := filepath.Join(parent, "api")
	cfg := &config.Config{
		Model: "grok-4.5",
		Projects: config.ProjectsMap{
			"proj": {Path: parent, PreferGrokOrigin: true, GrokOriginRepo: "user/app"},
		},
	}
	done := make(chan gitworktree.FetchOpts, 1)
	runRepoFetch = func(ctx context.Context, repo string, opts gitworktree.FetchOpts) (bool, error) {
		if repo != child {
			t.Errorf("repo=%s want %s", repo, child)
		}
		done <- opts
		return true, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	(&Bot{bgCtx: ctx, cfg: cfg}).ScheduleRepoFetch("proj", child, "project=proj acme/api")
	select {
	case opts := <-done:
		if !opts.PreferGrokOrigin || opts.GrokOriginRepo != "user/app" {
			t.Fatalf("catalog subdirectory ignored project settings: %+v", opts)
		}
	case <-time.After(time.Second):
		t.Fatal("fetch did not start")
	}
}
