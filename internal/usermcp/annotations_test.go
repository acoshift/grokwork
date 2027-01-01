package usermcp

import (
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func TestEveryToolIsClassified(t *testing.T) {
	inCatalog := map[string]bool{}
	for _, d := range ToolDefs() {
		inCatalog[d.Name] = true
		if d.Annotations == nil {
			t.Errorf("%s has no annotations: classify it in toolAnnotations", d.Name)
			continue
		}
		if d.Annotations.ReadOnlyHint == (d.Annotations.DestructiveHint != nil) {
			t.Errorf("%s: destructiveHint must be set on a write, and only there", d.Name)
		}
	}
	for name := range toolAnnotations {
		if !inCatalog[name] {
			t.Errorf("toolAnnotations names %q, which is not in the catalog", name)
		}
	}
}

func TestDestructiveTools(t *testing.T) {
	for _, name := range []string{
		ToolPRMerge, ToolPRClose, ToolPRUpdateBranch, ToolIssueClose, ToolCaseClose, ToolSessionReset,
		ToolDeployTrigger, ToolDeployRedeploy, ToolActionsDispatch, ToolCommitsCherryPick, ToolCommitRevert,
		ToolCherryPickContinue, ToolCommitForcePush, ToolFilesDelete, ToolAPITokensRevoke, ToolWorktreesPrune,
		ToolProjectAgentSend,
	} {
		if h := toolAnnotations[name].DestructiveHint; h == nil || !*h {
			t.Errorf("%s must be marked destructive", name)
		}
	}
}

// A viewer changes nothing, so what they may call must be a read. Marking their
// own inbox and messages is the exception.
func TestViewerToolsReadOnly(t *testing.T) {
	for _, d := range ToolsFor(Gates{Role: config.WebRoleViewer}) {
		if d.Name != ToolInboxRead && d.Name != ToolMessageUpdate && !d.Annotations.ReadOnlyHint {
			t.Errorf("%s is open to viewers but not marked read-only", d.Name)
		}
	}
}
