package web

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestStartKeysOnce(t *testing.T) {
	dir := t.TempDir()
	k := newStartKeys(dir)
	var calls int
	ok := func() (any, error) { calls++; return map[string]any{"sessionId": "w_1"}, nil }

	// A failed call frees its key.
	boom := errors.New("boom")
	if _, err := k.once(t.Context(), "id", "a", func() (any, error) { return nil, boom }); err != boom {
		t.Fatalf("err = %v", err)
	}
	if out, err := k.once(t.Context(), "id", "a", ok); err != nil || out.(map[string]any)["replayed"] != nil {
		t.Fatalf("first: %v %v", out, err)
	}
	// Also after a restart.
	for _, k := range []*startKeys{k, newStartKeys(dir)} {
		out, err := k.once(t.Context(), "id", "a", ok)
		m, _ := out.(map[string]any)
		if err != nil || m["sessionId"] != "w_1" || m["replayed"] != true {
			t.Errorf("replay: %v %v", out, err)
		}
		if _, err := k.once(t.Context(), "id", "b", ok); err != errStartKeyReused {
			t.Errorf("other call: %v", err)
		}
	}
	if calls != 1 {
		t.Errorf("ran %d times", calls)
	}
}

func TestStartKeysCutOff(t *testing.T) {
	dir := t.TempDir()
	k := newStartKeys(dir)
	_, _ = k.once(t.Context(), "id", "a", func() (any, error) {
		// What a process that starts now would find.
		if _, err := newStartKeys(dir).once(t.Context(), "id", "a", nil); err != errStartKeyUnknown {
			t.Errorf("after a restart: %v", err)
		}
		return nil, errors.New("x")
	})
	func() {
		defer func() { _ = recover() }()
		_, _ = k.once(t.Context(), "id", "a", func() (any, error) { panic("x") })
	}()
	if _, err := k.once(t.Context(), "id", "a", nil); err != errStartKeyUnknown {
		t.Errorf("after a panic: %v", err)
	}
}

func TestStartKeysExpire(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		k := newStartKeys(dir)
		calls := 0
		run := func() {
			_, _ = k.once(t.Context(), "id", "a", func() (any, error) { calls++; return map[string]any{}, nil })
		}
		run()
		time.Sleep(startKeyTTL - time.Second)
		run()
		time.Sleep(2 * time.Second)
		run()
		if calls != 2 {
			t.Errorf("ran %d times", calls)
		}
	})
}

func TestStartKeysAtOnce(t *testing.T) {
	k := newStartKeys(t.TempDir())
	var calls atomic.Int32
	release, started := make(chan struct{}), make(chan struct{})
	call := func() (any, error) {
		calls.Add(1)
		close(started)
		<-release
		return map[string]any{"sessionId": "w_1"}, nil
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if out, err := k.once(t.Context(), "id", "a", call); err != nil || out.(map[string]any)["sessionId"] != "w_1" {
				t.Errorf("%v %v", out, err)
			}
		})
	}
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := k.once(ctx, "id", "a", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a caller that left: %v", err)
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("ran %d times", calls.Load())
	}
}

func TestUserMCPIdempotencyKey(t *testing.T) {
	f, token := downloadFixture(t)
	var starts atomic.Int32
	bot.SetStartTaskHookForTest(f.srv.bot, func(bot.StartTaskOpts) { starts.Add(1) })
	start := func(key any, prompt string) (map[string]any, bool, string) {
		out, isErr, w := mcpTool(t, f.srv, token, usermcp.ToolSessionStart, map[string]any{"project": "proj", "prompt": prompt, "idempotencyKey": key})
		return out, isErr, w.Body.String()
	}
	first, isErr, body := start("k1", "do it")
	if isErr {
		t.Fatal(body)
	}
	again, isErr, body := start("k1", "do it")
	if isErr || again["sessionId"] != first["sessionId"] || again["replayed"] != true || starts.Load() != 1 {
		t.Errorf("retry started %d: %s", starts.Load(), body)
	}
	if _, isErr, body := start("k1", "something else"); !isErr || !strings.Contains(body, "different call") {
		t.Errorf("reused key: %s", body)
	}
	if _, isErr, body := start(7, "do it"); !isErr || !strings.Contains(body, "must be a string") {
		t.Errorf("number: %s", body)
	}
	for range 2 { // an empty key is no key
		if out, isErr, body := start("", "do it"); isErr || out["replayed"] != nil {
			t.Errorf("empty key: %s", body)
		}
	}
	if starts.Load() != 3 {
		t.Errorf("starts = %d", starts.Load())
	}
}
