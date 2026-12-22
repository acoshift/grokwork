package bot

import (
	"fmt"
	"log"
	"strings"
)

// notePRMerged posts one Discord message to the project channel the first
// time this process (or a previous one that persisted the key) sees the
// pull request as merged. Duplicate observations from the web merge job,
// ApplyPRTerminalState, and the poller share this chokepoint.
func (b *Bot) notePRMerged(project, owner, repo string, number int, title, url string) {
	if b == nil || number <= 0 {
		return
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	project = strings.TrimSpace(project)
	if owner == "" || repo == "" {
		return
	}
	key := mergeRequestKey(owner, repo, number)
	b.mergeJobsMu.Lock()
	if b.mergeNotified == nil {
		b.mergeNotified = map[string]struct{}{}
	}
	if _, seen := b.mergeNotified[key]; seen {
		b.mergeJobsMu.Unlock()
		return
	}
	b.mergeNotified[key] = struct{}{}
	if len(b.mergeNotified) > mergeNotifyKeep {
		// Drop an arbitrary extra key rather than growing without bound.
		// A re-notify after eviction is rarer than leaking memory forever.
		for k := range b.mergeNotified {
			if k != key {
				delete(b.mergeNotified, k)
				break
			}
		}
	}
	b.mergeJobsMu.Unlock()
	b.persistMergeJobs()

	if project == "" {
		project = b.projectForPR(owner, repo, number)
	}
	if project == "" {
		log.Printf("pr-merged: no project for %s", key)
		return
	}
	msg := formatPRMergedMessage(owner, repo, number, title, url)
	if err := b.SendProjectMessage(project, msg); err != nil {
		log.Printf("pr-merged: discord project=%s %s: %v", project, key, err)
	}
}

func formatPRMergedMessage(owner, repo string, number int, title, url string) string {
	title = strings.TrimSpace(title)
	url = strings.TrimSpace(url)
	if url == "" && owner != "" && repo != "" && number > 0 {
		url = fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, number)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Merged %s/%s#%d", owner, repo, number)
	if title != "" {
		fmt.Fprintf(&b, " · %s", title)
	}
	if url != "" {
		b.WriteByte('\n')
		b.WriteString(url)
	}
	return b.String()
}

func (b *Bot) projectForPR(owner, repo string, number int) string {
	if b == nil || b.sessions == nil {
		return ""
	}
	for _, listed := range b.sessions.List() {
		e := listed.Entry
		e.NormalizePRs()
		for _, pr := range e.PRs {
			if prMatches(pr, owner, repo, number) {
				return strings.TrimSpace(listed.Project)
			}
		}
	}
	return ""
}
