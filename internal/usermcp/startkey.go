package usermcp

// ArgIdempotencyKey makes a repeated call safe. The dispatcher handles it for
// every tool TakesIdempotencyKey names, so no handler reads it.
const ArgIdempotencyKey = "idempotencyKey"

// idempotentStarts are the tools that start or continue agent work.
var idempotentStarts = map[string]bool{
	ToolSessionStart:       true,
	ToolSessionContinue:    true,
	ToolSessionAnswer:      true,
	ToolProjectAgentSend:   true,
	ToolCaseCreate:         true,
	ToolIssueFix:           true,
	ToolIssueImplement:     true,
	ToolIssuePlan:          true,
	ToolIssueItemStart:     true,
	ToolIssuesBulkFix:      true,
	ToolLinearFix:          true,
	ToolClickUpFix:         true,
	ToolErrorInvestigate:   true,
	ToolErrorFix:           true,
	ToolPRAddressCI:        true,
	ToolPRAddressReview:    true,
	ToolPRAgentReview:      true,
	ToolPRAsk:              true,
	ToolPRResolveConflicts: true,
	ToolCommitReview:       true,
	ToolDeployGenerate:     true,
}

// TakesIdempotencyKey reports whether the tool accepts ArgIdempotencyKey.
func TakesIdempotencyKey(tool string) bool { return idempotentStarts[tool] }

func withStartKey(defs []ToolDef) []ToolDef {
	for _, d := range defs {
		if !TakesIdempotencyKey(d.Name) {
			continue
		}
		d.InputSchema["properties"].(map[string]any)[ArgIdempotencyKey] = map[string]any{
			"type": "string", "description": "Your own id for this call. Repeating the call with it does not run it twice.",
		}
	}
	return defs
}
