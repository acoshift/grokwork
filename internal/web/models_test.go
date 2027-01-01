package web

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/schedule"
)

func TestAddAndRemoveModels(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	bin := filepath.Join(t.TempDir(), "grok")
	script := `#!/bin/sh
if [ "$1" = models ]; then printf 'Available models:\n  - gpt-9\n'; exit 0; fi
case "$*" in
*"-m gpt-9 --effort low"*) echo '{"type":"text","data":"ok"}'; echo '{"type":"end","sessionId":"s","stopReason":"EndTurn","num_turns":1,"usage":{"input_tokens":5,"output_tokens":1,"total_tokens":6}}';;
*) echo 'Cannot use this model' >&2; exit 1;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg.GrokBin = bin
	admin, member := mintUserAPIAdminToken(t, f.srv), mintMemberLoginToken(t, f.srv)

	for _, action := range []string{"model-list", "model-test", "model-add", "model-remove"} {
		if code, _ := configAPI(t, f, member, action, `{"agent":"grok","model":"gpt-9","efforts":["low"]}`); code != http.StatusForbidden {
			t.Errorf("member %s: status=%d", action, code)
		}
	}
	code, out := configAPI(t, f, admin, "model-list", `{"agent":"grok"}`)
	if models, _ := out["models"].([]any); code != http.StatusOK || len(models) != 1 || models[0] != "gpt-9" {
		t.Fatalf("list: %d %v", code, out)
	}
	code, out = configAPI(t, f, admin, "model-test", `{"agent":"grok","model":"gpt-9","efforts":["low","high"]}`)
	results, _ := out["results"].([]any)
	if code != http.StatusOK || len(results) != 2 {
		t.Fatalf("test: %d %v", code, out)
	}
	low, high := results[0].(map[string]any), results[1].(map[string]any)
	if low["ok"] != true || low["name"] != "grok/gpt-9-low" || high["ok"] != false || !strings.Contains(high["error"].(string), "Cannot use this model") {
		t.Fatalf("results: %v", results)
	}
	if f.cfg.Models != nil {
		t.Fatalf("a test changed the list: %q", f.cfg.Models)
	}

	before := f.srv.fpConfig()
	if code, out := configAPI(t, f, admin, "model-add", `{"agent":"grok","model":"gpt-9","efforts":["low"]}`); code != http.StatusOK {
		t.Fatalf("add: %d %v", code, out)
	}
	if !f.cfg.KnownModel("grok/gpt-9-low") || f.srv.fpConfig() == before {
		t.Fatal("open pages do not hear of the new model")
	}
	evs, _ := f.srv.audit.ReadDay(time.Now())
	if ev := evs[len(evs)-1]; ev.Action != audit.ActionConfigSettings || ev.Detail["section"] != "model-add" || ev.Detail["model"] != "gpt-9" || ev.Detail["efforts"] != "low" {
		t.Fatalf("row=%+v", ev)
	}
	if !slices.ContainsFunc(f.srv.modelOptionsJSON(), func(o map[string]any) bool {
		return o["value"] == "grok/gpt-9-low" && o["priced"] == false && o["agent"] == "Grok"
	}) {
		t.Fatal("the settings page does not list it")
	}
	if code, _ := configAPI(t, f, admin, "model-add", `{"agent":"grok","model":"gpt-9","efforts":["low"]}`); code == http.StatusOK {
		t.Fatal("added twice")
	}
	for _, body := range []string{`{}`, `{"agent":"other","model":"x"}`, `{"agent":"grok","model":"--yolo"}`} {
		if code, _ := configAPI(t, f, admin, "model-test", body); code == http.StatusOK {
			t.Errorf("model-test took %s", body)
		}
	}

	x, err := f.srv.bot.Schedules().Save("proj", "", schedule.Draft{Name: "Nightly", Prompt: "Do it", Model: "grok/gpt-9-low", When: schedule.Cadence{Every: "day", Time: "09:00", Zone: "UTC"}}, "member-1", "Member", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if code, out := configAPI(t, f, admin, "model-remove", `{"model":"grok/gpt-9-low"}`); code == http.StatusOK || !f.cfg.KnownModel("grok/gpt-9-low") {
		t.Fatalf("removed under a schedule: %v", out)
	}
	code, out = configAPI(t, f, admin, "model-remove", `{"models":["grok/gpt-9-low","grok-4.6-low","claude-opus-4-8-high"]}`)
	if kept := jsonStringsOf(out["kept"]); code != http.StatusOK || len(jsonStringsOf(out["removed"])) != 2 || len(kept) != 1 || !strings.Contains(kept[0], "Nightly") || f.cfg.KnownModel("grok-4.6-low") {
		t.Fatalf("several: %d %v", code, out)
	}
	if err := f.srv.bot.Schedules().Delete("proj", x.ID); err != nil {
		t.Fatal(err)
	}
	if code, out := configAPI(t, f, admin, "model-remove", `{"model":"grok/gpt-9-low"}`); code != http.StatusOK || f.cfg.KnownModel("grok/gpt-9-low") {
		t.Fatalf("remove: %d %v", code, out)
	}
}

// Gemini's program offers Claude models too, under the names that Claude Code has here.
func TestModelListKnowsWhichProgramHasAModel(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	bin := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'gemini-4-neon-high\\tNeon\\nclaude-opus-5-5-high\\tOpus\\nclaude-sonnet-5-5-low\\tSonnet\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.cfg.AgyBin = bin
	admin := mintUserAPIAdminToken(t, f.srv)
	check := func(want ...string) {
		t.Helper()
		code, out := configAPI(t, f, admin, "model-list", `{"agent":"gemini"}`)
		models, _ := out["models"].([]any)
		if code != http.StatusOK || len(models) != 3 || !slices.Equal(jsonStringsOf(out["listed"]), want) {
			t.Fatalf("status=%d %v, want listed %q", code, out, want)
		}
	}
	check("gemini-4-neon-high")
	if code, out := configAPI(t, f, admin, "model-add", `{"agent":"gemini","model":"claude-opus-5-5-high"}`); code != http.StatusOK {
		t.Fatalf("add: %d %v", code, out)
	}
	check("gemini-4-neon-high", "claude-opus-5-5-high")
}

func jsonStringsOf(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
