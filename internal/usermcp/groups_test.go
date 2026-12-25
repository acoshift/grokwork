package usermcp

import (
	"encoding/json"
	"testing"
)

func TestToolGroups(t *testing.T) {
	all := ToolDefs()
	seen := map[string]int{}
	for _, d := range all {
		g := toolGroup(d.Name)
		if g == "" {
			t.Errorf("%s is in no group", d.Name)
		}
		seen[g]++
	}
	for _, g := range toolGroups {
		if seen[g.name] == 0 {
			t.Errorf("group %s is empty", g.name)
		}
	}
	size := func(d []ToolDef) int { raw, _ := json.Marshal(d); return len(raw) }
	core, err := ParseGroups("core")
	if err != nil {
		t.Fatal(err)
	}
	if got, full := size(InGroups(ToolDefs(), core)), size(all); got*2 > full {
		t.Errorf("core is %d of %d bytes", got, full)
	} else {
		t.Logf("core %d, all %d bytes", got, full)
	}
	if g, err := ParseGroups(" "); g != nil || err != nil || len(InGroups(ToolDefs(), nil)) != len(all) {
		t.Error("no parameter must list everything")
	}
	if _, err := ParseGroups("prs,nope"); err == nil {
		t.Error("accepted an unknown group")
	}
}
