package usermcp

import (
	"fmt"
	"slices"
	"strings"
)

// toolGroups names the parts of the catalog a client can ask for with
// ?tools=prs,issues. A tool is in the first group with a prefix of its name.
var toolGroups = []struct {
	name     string
	prefixes []string
}{
	{coreGroup, []string{"whoami", "project_", "projects_", "session", "search", "upload_", "models_", "inbox_"}},
	{"messages", []string{"people_", "message", "handover_"}},
	{"cases", []string{"case"}},
	{"issues", []string{"issue", "linear_", "clickup_"}},
	{"errors", []string{"error"}},
	{"prs", []string{"pr_", "ship_", "reviews_", "today_"}},
	{"code", []string{"code_", "commit", "cherrypick_"}},
	{"deploys", []string{"deploy", "actions_"}},
	{"files", []string{"files_"}},
	{"notes", []string{"memory_"}},
	{"schedules", []string{"schedule"}},
	{"admin", []string{"config_", "api_tokens_", "worktrees_", "spend_"}},
}

// coreGroup is always listed.
const coreGroup = "core"

func toolGroup(name string) string {
	for _, g := range toolGroups {
		if slices.ContainsFunc(g.prefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			return g.name
		}
	}
	return ""
}

// ParseGroups reads the tools query parameter. Nil means every group.
func ParseGroups(q string) ([]string, error) {
	if strings.TrimSpace(q) == "" {
		return nil, nil
	}
	var known []string
	for _, g := range toolGroups {
		known = append(known, g.name)
	}
	out := []string{coreGroup}
	for name := range strings.SplitSeq(q, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if !slices.Contains(known, name) {
			return nil, fmt.Errorf("unknown group in tools: use %s", strings.Join(known, ", "))
		}
		out = append(out, name)
	}
	return out, nil
}

// InGroups keeps the tools of groups. It only shortens the list a client loads
// and gives or takes no access: a call to a tool left out still works.
func InGroups(defs []ToolDef, groups []string) []ToolDef {
	if groups == nil {
		return defs
	}
	return slices.DeleteFunc(defs, func(d ToolDef) bool { return !slices.Contains(groups, toolGroup(d.Name)) })
}
