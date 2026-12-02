package ghpr

import (
	"context"
	jsonv2 "encoding/json/v2"
	"fmt"
	"strings"
)

// prUpstreamFields is the fast head + base tip read. It does not ask GitHub
// to calculate mergeability.
const prUpstreamFields = "headRefOid,baseRefOid"

// prMergeStatusFields is the slow mergeability query. The oids in the same
// payload are the upstream state that calculation was answered against.
const prMergeStatusFields = "headRefOid,baseRefOid,mergeable,mergeStateStatus"

// UpstreamState is a PR's head commit and base-branch tip, without mergeability.
type UpstreamState struct {
	HeadSHA string
	BaseTip string
}

// MergeStatus is one mergeability calculation and the upstream state it used.
type MergeStatus struct {
	HeadSHA          string
	BaseTip          string
	Mergeable        string
	MergeStateStatus string
}

// Current reports whether m was calculated against head and baseTip.
// A blank side never matches: a missing tip is not an unchanged upstream.
func (m MergeStatus) Current(head, baseTip string) bool {
	return sameOID(m.HeadSHA, head) && sameOID(m.BaseTip, baseTip)
}

func sameOID(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	return a != "" && strings.EqualFold(a, b)
}

// ViewUpstreamWith reads the PR head and base tip without mergeability fields.
func ViewUpstreamWith(ctx context.Context, run Runner, repoDir, selector string) (UpstreamState, error) {
	raw, err := viewPRJSON(ctx, run, repoDir, selector, prUpstreamFields)
	if err != nil {
		return UpstreamState{}, err
	}
	var j struct {
		HeadRefOid string `json:"headRefOid"`
		BaseRefOid string `json:"baseRefOid"`
	}
	if err := jsonv2.Unmarshal(raw, &j); err != nil {
		return UpstreamState{}, fmt.Errorf("gh pr view upstream json: %w", err)
	}
	return UpstreamState{HeadSHA: j.HeadRefOid, BaseTip: j.BaseRefOid}, nil
}

// ViewMergeStatusWith asks GitHub for mergeable and mergeStateStatus and
// records the head and base tip in that same response.
func ViewMergeStatusWith(ctx context.Context, run Runner, repoDir, selector string) (MergeStatus, error) {
	raw, err := viewPRJSON(ctx, run, repoDir, selector, prMergeStatusFields)
	if err != nil {
		return MergeStatus{}, err
	}
	var j struct {
		HeadRefOid       string `json:"headRefOid"`
		BaseRefOid       string `json:"baseRefOid"`
		Mergeable        string `json:"mergeable"`
		MergeStateStatus string `json:"mergeStateStatus"`
	}
	if err := jsonv2.Unmarshal(raw, &j); err != nil {
		return MergeStatus{}, fmt.Errorf("gh pr view merge status json: %w", err)
	}
	return MergeStatus{
		HeadSHA:          j.HeadRefOid,
		BaseTip:          j.BaseRefOid,
		Mergeable:        j.Mergeable,
		MergeStateStatus: j.MergeStateStatus,
	}, nil
}

func viewPRJSON(ctx context.Context, run Runner, repoDir, selector, fields string) ([]byte, error) {
	if run == nil {
		run = defaultRunner
	}
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return nil, fmt.Errorf("empty PR selector")
	}
	raw, err := run(ctx, repoDir, "gh", "pr", "view", selector, "--json", fields)
	if err != nil {
		return nil, err
	}
	return raw, nil
}
