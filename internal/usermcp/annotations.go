package usermcp

// Annotations are the MCP hints about what a tool does, for clients that ask a
// person before some calls. They are no gate, but for one: a read-only token may use
// only tools with ReadOnlyHint, on top of what its role allows (ToolAllowed).
type Annotations struct {
	ReadOnlyHint bool `json:"readOnlyHint"`
	// DestructiveHint is a pointer because leaving it out means true. It has no
	// meaning on a read.
	DestructiveHint *bool `json:"destructiveHint,omitzero"`
	IdempotentHint  bool  `json:"idempotentHint,omitzero"`
	// OpenWorldHint says the tool reaches past grokwork: GitHub, a tracker, an
	// error source, storage, or an agent that can.
	OpenWorldHint bool `json:"openWorldHint"`
}

var (
	readsLocal   = Annotations{ReadOnlyHint: true}
	readsOutside = Annotations{ReadOnlyHint: true, OpenWorldHint: true}
	addsLocal    = Annotations{DestructiveHint: new(false)}
	addsOutside  = Annotations{DestructiveHint: new(false), OpenWorldHint: true}
	// Calling a "sets" tool again with the same arguments changes nothing more.
	setsLocal       = Annotations{DestructiveHint: new(false), IdempotentHint: true}
	setsOutside     = Annotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: true}
	destroysLocal   = Annotations{DestructiveHint: new(true)}
	destroysOutside = Annotations{DestructiveHint: new(true), OpenWorldHint: true}
)

// toolAnnotations classifies every tool in the catalog. A test fails for a tool
// that is missing here.
var toolAnnotations = map[string]Annotations{

	// Reads of what grokwork itself holds, and of local checkouts.
	ToolWhoami:         readsLocal,
	ToolProjectsList:   readsLocal,
	ToolProjectGet:     readsLocal,
	ToolSessionsList:   readsLocal,
	ToolSessionGet:     readsLocal,
	ToolSessionDiff:    readsLocal,
	ToolSessionStatus:  readsLocal,
	ToolSessionWait:    readsLocal,
	ToolPRWait:         readsOutside,
	ToolSessionFileGet: readsLocal,
	ToolSearch:         readsLocal,
	ToolCasesList:      readsLocal,
	ToolCaseGet:        readsLocal,
	ToolCommitsList:    readsLocal,
	ToolCommitGet:      readsLocal,
	ToolCommitDiff:     readsLocal,
	ToolCodeList:       readsLocal,
	ToolCodeRead:       readsLocal,
	ToolCodeOverview:   readsLocal,
	ToolCodeSearch:     readsLocal,
	ToolInboxList:      readsLocal,
	ToolTodayList:      readsLocal,
	ToolShipList:       readsLocal,
	ToolReviewsList:    readsLocal,
	ToolDeployList:     readsLocal,
	ToolDeployGet:      readsLocal,
	ToolDeployLog:      readsLocal,
	ToolDeploysBoard:   readsLocal,
	ToolSpendGet:       readsLocal,
	ToolModelsList:     readsLocal,
	ToolCherryPickGet:  readsLocal,
	ToolConfigGet:      readsLocal,
	ToolMemoryList:     readsLocal,
	ToolMemoryRead:     readsLocal,
	ToolSchedulesList:  readsLocal,
	ToolWorktreesList:  readsLocal,
	ToolAPITokensList:  readsLocal,

	// Reads that ask GitHub, a tracker, an error source, or project storage.
	ToolIssuesList:    readsOutside,
	ToolIssueGet:      readsOutside,
	ToolLinearList:    readsOutside,
	ToolLinearGet:     readsOutside,
	ToolClickUpList:   readsOutside,
	ToolClickUpGet:    readsOutside,
	ToolErrorsList:    readsOutside,
	ToolErrorGet:      readsOutside,
	ToolPRGet:         readsOutside,
	ToolPRDiff:        readsOutside,
	ToolActionsList:   readsOutside,
	ToolActionsRun:    readsOutside,
	ToolFilesList:     readsOutside,
	ToolFilesDownload: readsOutside,

	// Starting or steering an agent, and commenting, add something and replace nothing.
	ToolSessionStart:       addsOutside,
	ToolSessionContinue:    addsOutside,
	ToolSessionAnswer:      addsOutside,
	ToolCaseCreate:         addsOutside,
	ToolIssueFix:           addsOutside,
	ToolIssueImplement:     addsOutside,
	ToolIssuePlan:          addsOutside,
	ToolIssueItemStart:     addsOutside,
	ToolIssuesBulkFix:      addsOutside,
	ToolLinearFix:          addsOutside,
	ToolClickUpFix:         addsOutside,
	ToolErrorInvestigate:   addsOutside,
	ToolErrorFix:           addsOutside,
	ToolPRAddressCI:        addsOutside,
	ToolPRAddressReview:    addsOutside,
	ToolPRAgentReview:      addsOutside,
	ToolPRQuickReview:      addsLocal,
	ToolPRFixFindings:      addsOutside,
	ToolPRAsk:              addsOutside,
	ToolPRResolveConflicts: addsOutside,
	ToolCommitReview:       addsOutside,
	ToolDeployGenerate:     addsOutside,
	ToolIssueCreate:        addsOutside,
	ToolIssueComment:       addsOutside,
	ToolPRComment:          addsOutside,
	ToolPRGitHubReview:     addsOutside,
	ToolPRTeamReview:       addsOutside,
	ToolErrorResolve:       setsOutside,
	ToolCommitsFetch:       setsOutside,
	ToolCodeFetch:          setsOutside,
	ToolSessionWake:        setsOutside,
	ToolSessionWebhook:     addsOutside, // a new secret each time
	ToolSessionSync:        setsOutside,
	ToolSessionVerify:      addsOutside,
	ToolCherryPickSuggest:  addsOutside,

	// Additions to grokwork's own records.
	ToolUploadCreate:               addsLocal,
	ToolCaseEscalate:               addsLocal,
	ToolCaseAnswer:                 addsLocal,
	ToolCaseReopen:                 addsLocal,
	ToolCaseCustomerUpdate:         addsLocal,
	ToolPRReviewRequest:            addsLocal,
	ToolProjectAgentNew:            addsLocal,
	ToolAPITokensMint:              addsLocal,
	ToolSessionClaim:               setsLocal,
	ToolSessionHandOff:             setsLocal,
	ToolSessionCheckpoint:          addsLocal,
	ToolSessionIssueLink:           setsOutside,
	ToolSessionLabel:               setsLocal,
	ToolSessionGoal:                setsLocal,
	ToolSessionWatch:               setsLocal,
	ToolSessionUnwatch:             setsLocal,
	ToolCaseLink:                   setsLocal,
	ToolInboxRead:                  setsLocal,
	ToolPeopleList:                 readsLocal,
	ToolMessagesList:               readsLocal,
	ToolMessageGet:                 readsLocal,
	ToolMessageSend:                addsLocal,
	ToolMessageUpdate:              setsLocal,
	ToolHandOverOffer:              addsLocal,
	ToolCherryPickResolve:          setsLocal,
	ToolConfigProjectMembersAdd:    setsLocal,
	ToolConfigProjectTeamMemberAdd: setsLocal,
	ToolConfigChannelAdd:           setsLocal,

	// Stopping, closing, removing, or replacing something grokwork holds.
	ToolSessionCancel:                 destroysLocal,
	ToolSessionReset:                  destroysLocal,
	ToolSessionRestore:                destroysLocal,
	ToolSessionIssueUnlink:            destroysLocal,
	ToolSessionDequeue:                destroysLocal,
	ToolCaseClose:                     destroysLocal,
	ToolCaseUnlink:                    destroysLocal,
	ToolPRReviewRequestCancel:         destroysLocal,
	ToolPRMergeCancel:                 destroysLocal,
	ToolCherryPickAbort:               destroysLocal,
	ToolConfigProjectDisabled:         destroysLocal,
	ToolConfigProjectMembersRemove:    destroysLocal,
	ToolConfigProjectTeamSet:          destroysLocal,
	ToolConfigProjectTeamRemove:       destroysLocal,
	ToolConfigProjectTeamMemberRemove: destroysLocal,
	ToolConfigProjectMode:             destroysLocal,
	ToolConfigProjectShip:             destroysLocal,
	ToolConfigProjectSafeTeam:         destroysLocal,
	ToolConfigChannelRemove:           destroysLocal,
	ToolConfigRun:                     destroysLocal,
	ToolConfigUserMCP:                 destroysLocal,
	ToolWorktreesPrune:                destroysLocal,
	ToolWorktreesPruneIdle:            destroysLocal,
	ToolAPITokensRevoke:               destroysLocal,

	// Pushing, merging, deploying, closing, or deleting outside grokwork. The project agent does any of these when a message asks for it.
	ToolProjectAgentSend:   destroysOutside,
	ToolIssueClose:         destroysOutside,
	ToolPRClose:            destroysOutside,
	ToolPRUpdateBranch:     destroysOutside,
	ToolPRMerge:            destroysOutside,
	ToolCommitsCherryPick:  destroysOutside,
	ToolCommitRevert:       destroysOutside,
	ToolCherryPickContinue: destroysOutside,
	ToolCommitForcePush:    destroysOutside,
	ToolDeployTrigger:      destroysOutside,
	ToolDeployCancel:       destroysOutside,
	ToolDeployRedeploy:     destroysOutside,
	ToolActionsDispatch:    destroysOutside,
	ToolFilesUpload:        destroysOutside,
	ToolFilesDelete:        destroysOutside,

	// Project notes. An edit replaces the text, and only a delete can be undone.
	ToolMemoryWrite:   destroysLocal,
	ToolMemoryDelete:  destroysLocal,
	ToolMemoryRestore: addsLocal,

	// Schedules. Saving replaces what was there, and each run is an agent.
	ToolScheduleSave:   destroysOutside,
	ToolScheduleRun:    addsOutside,
	ToolSchedulePause:  setsLocal,
	ToolScheduleResume: setsOutside,
	ToolScheduleDelete: destroysLocal,
}

func annotated(defs []ToolDef) []ToolDef {
	for i, d := range defs {
		if a, ok := toolAnnotations[d.Name]; ok {
			defs[i].Annotations = &a
		}
	}
	return defs
}
