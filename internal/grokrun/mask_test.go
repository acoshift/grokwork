package grokrun

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/redact"
)

// A program that prints a secret in every way it can.
func TestRunTakesSecretsOutOfEverything(t *testing.T) {
	const secret = "db-super-secret"
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	for name, script := range map[string]string{
		"ends well": `
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"I see db-super"}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"-secret here"}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"It is db-su"}}}'
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"psql db-super-secret"}}]}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"per-secret. Ends in db-super"}}}'
echo "warning: $TEST_DB_URL" >&2
printf '%s\n' '{"type":"result","subtype":"success","result":"x","num_turns":1}'`,
		"fails": `
echo "no login with $TEST_DB_URL" >&2
printf '%s\n' '{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["cannot reach db-super-secret"]}'
exit 3`,
		"says nothing":   `echo "$TEST_DB_URL" >&2; exit 4`,
		"prints no JSON": `echo "$TEST_DB_URL"; echo '{"type":"result","subtype":"success","result":"db-super-secret"}'`,
	} {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\n"+script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			var text, thought, activity strings.Builder
			res := Run(t.Context(), Options{
				Agent: AgentClaude, Bin: bin, Prompt: "use " + secret, Cwd: t.TempDir(), Timeout: 20 * time.Second,
				Env: append(os.Environ(), "TEST_DB_URL="+secret), Mask: redact.New(secret),
				OnTextDelta: func(s string) { text.WriteString(s) }, OnThought: func(s string) { thought.WriteString(s) },
				OnActivity: func(s string) { activity.WriteString(s + "\n") },
			})
			all := strings.Join([]string{text.String(), thought.String(), activity.String(), res.Text, res.Error, res.Stderr, logged.String()}, "\n")
			if strings.Contains(all, secret) {
				t.Fatalf("the secret got out:\n%s", all)
			}
			if !strings.Contains(all, "••••") {
				t.Fatalf("nothing was masked, so this proves nothing:\n%s", all)
			}
			if name == "ends well" {
				if want := "It is ••••. Ends in db-super"; text.String() != want || res.Text != want || thought.String() != "I see •••• here" || !strings.Contains(activity.String(), "psql ••••") {
					t.Fatalf("text=%q result=%q thought=%q activity=%q", text.String(), res.Text, thought.String(), activity.String())
				}
			}
		})
	}
}
