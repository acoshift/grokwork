package agentapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/projmemory"
)

func TestMemoryIsBoundToTheTokensProject(t *testing.T) {
	svc, auth, _, _ := testService(t)
	dir := t.TempDir()
	mem, err := projmemory.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	al, err := audit.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	on := true
	svc.Memory, svc.Audit, svc.MemoryEnabled = mem, al, func(string) bool { return on }
	mint := func(thread, project string, caps agentauth.Caps) string {
		raw, _, err := auth.Mint(thread, project, "actor", "", caps, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	ship := mint("t1", "app", agentauth.DefaultShipCaps())
	other := mint("t2", "other", agentauth.DefaultShipCaps())
	reader := mint("t3", "app", agentauth.DefaultInvestigateCaps())

	n, err := svc.MemoryWrite(ship, "tests", "PRIVATE-DESC", "PRIVATE-BODY", 0)
	if err != nil || n.CreatedBy != (projmemory.By{ActorID: "actor", SessionID: "t1"}) {
		t.Fatalf("%+v %v", n, err)
	}
	if _, err := svc.MemoryRead(other, "tests"); err == nil {
		t.Fatal("another project read the note")
	}
	if got, err := svc.MemoryRead(reader, "tests"); err != nil || got.Body != "PRIVATE-BODY" {
		t.Fatalf("%+v %v", got, err)
	}
	if list, err := svc.MemoryList(reader); err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if _, err := svc.MemoryWrite(reader, "tests", "d", "b", n.Revision); err == nil {
		t.Fatal("a read-only token wrote")
	}
	if err := svc.MemoryDelete(reader, "tests", n.Revision); err == nil {
		t.Fatal("a read-only token deleted")
	}
	// Turning notes off also reaches a run in progress.
	on = false
	if _, err := svc.MemoryRead(ship, "tests"); err == nil {
		t.Fatal("read while off")
	}
	if _, err := svc.MemoryWrite(ship, "tests", "d", "PRIVATE-BODY", n.Revision); err == nil {
		t.Fatal("wrote while off")
	}
	on = true
	if err := svc.MemoryDelete(ship, "tests", n.Revision); err != nil {
		t.Fatal(err)
	}

	files, _ := filepath.Glob(filepath.Join(dir, "audit", "*"))
	var log strings.Builder
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		log.Write(raw)
	}
	if strings.Contains(log.String(), "PRIVATE") {
		t.Fatalf("the audit log holds a note's text: %s", log.String())
	}
	var ok, refused int
	for line := range strings.Lines(log.String()) {
		var ev audit.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Detail["name"] != "tests" {
			t.Errorf("row does not name the note: %s", line)
		}
		if ev.OK {
			ok++
		} else {
			refused++
		}
	}
	if ok != 2 || refused != 3 {
		t.Fatalf("ok=%d refused=%d\n%s", ok, refused, log.String())
	}
}
