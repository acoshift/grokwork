package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func attached(name string, data []byte) map[string]any {
	return map[string]any{"name": name, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data)}
}

func realPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// chatFilesFixture is agentFixture with a claude that keeps the last prompt it got.
func chatFilesFixture(t *testing.T) (f *authFixture, hold string, lastPrompt func() string) {
	t.Helper()
	f, hold = agentFixture(t)
	raw, err := os.ReadFile(f.cfg.ClaudeBin)
	if err != nil {
		t.Fatal(err)
	}
	got := filepath.Join(t.TempDir(), "prompt")
	script := strings.Replace(string(raw), "cat >/dev/null", "cat >'"+got+"'", 1)
	if err := os.WriteFile(f.cfg.ClaudeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return f, hold, func() string {
		b, _ := os.ReadFile(got)
		return string(b)
	}
}

func chatFileID(t *testing.T, f *authFixture, chat, name string) string {
	t.Helper()
	th, err := f.srv.history.Get(chat)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range th.Turns {
		for _, a := range turn.Attachments {
			if a.Name == name {
				return a.ID
			}
		}
	}
	t.Fatalf("no file %q in the chat", name)
	return ""
}

func TestChatFilesOnThePage(t *testing.T) {
	f, hold, lastPrompt := chatFilesFixture(t)
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	other := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	pic := realPNG(t)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.post(t, agentPath, map[string]any{"prompt": ""}).want(t, 400)
	c.post(t, agentPath, map[string]any{"prompt": "", "attachments": []any{attached("secret-plan.png", pic)}}).want(t, 200)
	c.post(t, agentPath, map[string]any{"prompt": "", "attachments": []any{attached("second.png", pic)}}).want(t, 200)
	c.post(t, agentPath, map[string]any{"prompt": "just words"}).want(t, 200)
	for deadline := time.Now().Add(10 * time.Second); len(c.get(t, agentPath).rows("runFiles")) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the running message shows no file")
		}
	}

	page := c.get(t, agentPath).want(t, 200)
	queue := page.rows("queue")
	if len(queue) != 2 || len(queue[0]["files"].([]any)) != 1 || len(queue[1]["files"].([]any)) != 0 {
		t.Fatalf("queue=%v", queue)
	}
	if got := c.get(t, agentPath+"/run/files/secret-plan.png"); got.code != 200 || got.raw != string(pic) {
		t.Fatalf("running file: %d", got.code)
	}
	// Text is optional where there is a file, and only there.
	edit := func(i int, text string) webAPIReply {
		return c.post(t, agentPath+"/queue/edit", map[string]any{"taskId": queue[i]["taskId"], "prompt": text})
	}
	edit(0, "look at this").want(t, 200)
	edit(0, "").want(t, 200)
	edit(1, "").want(t, 400)
	c.post(t, agentPath+"/queue/remove", map[string]any{"taskId": queue[0]["taskId"]}).want(t, 200)
	c.post(t, agentPath+"/queue/remove", map[string]any{"taskId": queue[1]["taskId"]}).want(t, 200)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)

	turns := c.get(t, agentPath).want(t, 200).rows("turns")
	files := jsonRows(turns[0]["files"])
	if len(turns) != 1 || len(files) != 1 || files[0]["name"] != "secret-plan.png" {
		t.Fatalf("turns=%v", turns)
	}
	at := agentPath + "/turns/1/files/secret-plan.png"
	if got := c.get(t, at).want(t, 200); got.raw != string(pic) {
		t.Fatal("another file came back")
	}
	w := webAPIReq(t, f.srv, http.MethodGet, at, c.sid, "", "")
	if h := w.Header(); !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers=%v", h)
	}
	// Nobody else gets it, and learns nothing from the answer.
	missing := c.get(t, agentPath+"/turns/1/files/nothing.png").want(t, 404).raw
	chat := f.srv.bot.FindProjectAgent("proj", "member-1")
	other.post(t, agentPath, map[string]any{"prompt": "hello"}).want(t, 200)
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	for _, path := range []string{at, agentPath + "/run/files/secret-plan.png", "/sessions/" + chat + "/turns/1/files/secret-plan.png"} {
		if got := other.get(t, path).want(t, 404); got.raw != missing {
			t.Errorf("%s: %s", path, got.raw)
		}
	}

	if p := lastPrompt(); strings.Contains(p, f.cfg.DataDir) {
		t.Error("the agent was told a path of this host")
	}
	if auditContains(t, f.srv, "secret-plan") || auditContains(t, f.srv, "second.png") {
		t.Error("the name of a file reached the audit log")
	}
	tooMany := slices.Repeat([]any{attached("secret-plan.png", pic)}, 11)
	c.post(t, agentPath, map[string]any{"prompt": "x", "attachments": tooMany}).want(t, 400)
	c.post(t, agentPath, map[string]any{"prompt": "x", "attachments": []any{attached("secret-plan.png", make([]byte, 26<<20))}}).want(t, 400)
	wantAuditRow(t, c, audit.ActionProjectAgentMessage, false)
	if auditContains(t, f.srv, "secret-plan") {
		t.Error("a refusal wrote the name of a file to the audit log")
	}
	if left, _ := filepath.Glob(filepath.Join(f.cfg.DataDir, "attachments", "web", "*")); len(left) != 0 {
		t.Errorf("staged files were left: %d", len(left))
	}
}

func TestChatFileRead(t *testing.T) {
	f, _, lastPrompt := chatFilesFixture(t)
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	other := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	long := strings.Repeat("é", chatTextMax/2) + "the end"
	c.post(t, agentPath, map[string]any{"prompt": "look", "attachments": []any{
		attached("shot.png", realPNG(t)), attached("notes.txt", []byte(long)), attached("doc.pdf", []byte("%PDF-1.7 text")), attached("broken.png", realPNG(t)[:50]),
	}}).want(t, 200)
	other.post(t, agentPath, map[string]any{"prompt": "mine", "attachments": []any{attached("private.txt", []byte("private"))}}).want(t, 200)
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	chat, theirs := f.srv.bot.FindProjectAgent("proj", "member-1"), f.srv.bot.FindProjectAgent("proj", "allow-user")
	cred := agentauth.Cred{ThreadID: chat, Project: "proj", ActorID: "member-1", Caps: agentauth.Caps{ProjectAgent: true}}
	read := func(cred agentauth.Cred, args map[string]any) ([]map[string]any, error) {
		t.Helper()
		out, err := f.srv.ProjectAgentCall(t.Context(), cred, toolChatFileRead, args)
		if err != nil {
			return nil, err
		}
		return out.(toolContent), nil
	}

	shot := chatFileID(t, f, chat, "shot.png")
	blocks, err := read(cred, map[string]any{"id": shot})
	if err != nil || len(blocks) != 2 || blocks[1]["type"] != "image" || blocks[1]["mimeType"] != "image/png" {
		t.Fatalf("blocks=%v err=%v", blocks, err)
	}
	notes := map[string]any{"id": chatFileID(t, f, chat, "notes.txt")}
	if blocks, err = read(cred, notes); err != nil || !strings.Contains(blocks[0]["text"].(string), "from 40000") {
		t.Fatalf("text=%v err=%v", blocks, err)
	}
	notes["from"] = float64(40000)
	if blocks, err = read(cred, notes); err != nil || blocks[1]["text"] != "the end" {
		t.Fatalf("rest=%v err=%v", blocks, err)
	}
	for _, name := range []string{"doc.pdf", "broken.png"} {
		if _, err := read(cred, map[string]any{"id": chatFileID(t, f, chat, name)}); err == nil || !strings.Contains(err.Error(), "do not guess") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A report turn reads too, and so does somebody who only asks questions.
	report := cred
	report.Caps.ProjectAgentReadOnly = true
	if _, err := read(report, map[string]any{"id": shot}); err != nil {
		t.Errorf("report turn: %v", err)
	}

	// A file of another chat is like one that does not exist.
	private := chatFileID(t, f, theirs, "private.txt")
	_, unknown := read(cred, map[string]any{"id": "f_nothing"})
	_, got := read(cred, map[string]any{"id": private})
	if unknown == nil || got == nil || got.Error() != unknown.Error() {
		t.Errorf("other chat %v, unknown %v", got, unknown)
	}

	// It is over the bridge that an agent gets the picture.
	svc := f.srv.bot.AgentAPI()
	tok, _, err := svc.Auth.Mint(chat, "proj", "member-1", "", cred.Caps, 0)
	if err != nil {
		t.Fatal(err)
	}
	br := &agentmcp.Bridge{Service: svc, ProjectAgent: f.srv}
	sock := agentmcp.ShortUnixPath(filepath.Join(t.TempDir(), "a.sock"))
	if err := br.ListenUnix(sock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Shutdown(context.Background()) })
	out, err := agentmcp.ClientCall(t.Context(), sock, tok, toolChatFileRead, map[string]any{"id": shot})
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := out.(interface{ ContentBlocks() []map[string]any }); !ok || len(b.ContentBlocks()) != 2 || b.ContentBlocks()[1]["type"] != "image" {
		t.Fatalf("over the bridge: %T", out)
	}

	// The message names the files. After New conversation the agent is not to know them.
	c.post(t, agentPath, map[string]any{"prompt": "and this", "attachments": []any{attached("more.txt", []byte("x"))}}).want(t, 200)
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	if p := lastPrompt(); !strings.Contains(p, chatFileID(t, f, chat, "more.txt")+`: "more.txt"`) {
		t.Error("the prompt does not name the file")
	}
	c.post(t, agentPath+"/new", nil).want(t, 200)
	if _, err := read(cred, map[string]any{"id": shot}); err == nil || err.Error() != unknown.Error() {
		t.Errorf("after a new conversation: %v", err)
	}
	c.get(t, agentPath+"/turns/1/files/shot.png").want(t, 200) // the person still sees it
}

func TestChatFilesGoAlong(t *testing.T) {
	f, _, _ := chatFilesFixture(t)
	f.cfg.Model = "claude-sonnet-5"
	c := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	other := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	c.post(t, agentPath, map[string]any{"prompt": "fix this", "attachments": []any{attached("shot.png", realPNG(t))}}).want(t, 200)
	other.post(t, agentPath, map[string]any{"prompt": "mine", "attachments": []any{attached("private.txt", []byte("private"))}}).want(t, 200)
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	chat := f.srv.bot.FindProjectAgent("proj", "allow-user")
	cred := agentauth.Cred{ThreadID: chat, Project: "proj", ActorID: "allow-user", Caps: agentauth.Caps{ProjectAgent: true}}
	shot := chatFileID(t, f, chat, "shot.png")
	private := chatFileID(t, f, f.srv.bot.FindProjectAgent("proj", "member-1"), "private.txt")
	call := func(tool string, args map[string]any) (map[string]any, error) {
		out, err := f.srv.ProjectAgentCall(t.Context(), cred, tool, args)
		res, _ := out.(map[string]any)
		return res, err
	}

	defs, err := f.srv.ProjectAgentTools(cred)
	if err != nil {
		t.Fatal(err)
	}
	var take []string
	for _, d := range defs {
		props, _ := d.InputSchema["properties"].(map[string]any)
		if _, ok := props[argChatFiles]; ok {
			take = append(take, d.Name)
		}
	}
	slices.Sort(take)
	if want := []string{usermcp.ToolCaseCreate, usermcp.ToolSessionContinue, usermcp.ToolSessionStart}; !slices.Equal(take, want) {
		t.Errorf("tools that take files: %v", take)
	}

	before := len(f.srv.sessions.List())
	for _, args := range []map[string]any{
		{"prompt": "x", argChatFiles: []any{private}},
		{"prompt": "x", argChatFiles: []any{shot, "f_nothing"}},
		{"prompt": "x", argChatFiles: shot},
	} {
		if _, err := call(usermcp.ToolSessionStart, args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if _, err := call(usermcp.ToolSessionGet, map[string]any{"sessionId": "x", argChatFiles: []any{shot}}); err == nil {
		t.Error("a tool that cannot take files accepted one")
	}
	if n := len(f.srv.sessions.List()); n != before {
		t.Errorf("a refused start left %d sessions", n-before)
	}

	res, err := call(usermcp.ToolSessionStart, map[string]any{"prompt": "fix what the screenshot shows", argChatFiles: []any{shot}})
	if err != nil {
		t.Fatal(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	id := argString(res, "sessionId")
	got := c.get(t, "/sessions/"+id+"/turns/1/files/shot.png").want(t, 200)
	if got.raw != string(realPNG(t)) {
		t.Error("the session got another file")
	}
	// The chat keeps its own.
	c.get(t, agentPath+"/turns/1/files/shot.png").want(t, 200)
	// The name of a file in a session means nothing in the chat.
	if th, _ := f.srv.history.Get(id); th.Turns[0].Attachments[0].ID != "" {
		t.Error("a session's file has the id of a chat's file")
	}
	if _, err := call(usermcp.ToolSessionContinue, map[string]any{"sessionId": id, "prompt": "again", argChatFiles: []any{shot}}); err != nil {
		t.Error(err)
	}
	bot.WaitIdleForTest(f.srv.bot, 10*time.Second)
	c.get(t, "/sessions/"+id+"/turns/2/files/shot.png").want(t, 200)
	if auditContains(t, f.srv, "shot.png") {
		t.Error("the name of a file reached the audit log")
	}
	if left, _ := filepath.Glob(filepath.Join(f.cfg.DataDir, "attachments", "web", "*")); len(left) != 0 {
		t.Errorf("staged files were left: %d", len(left))
	}
}
