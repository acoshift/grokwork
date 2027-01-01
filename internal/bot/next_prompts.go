package bot

import (
	"encoding/json"
	"log"
	"regexp"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
)

// A reply ends with what the person may want to send next, which the web app shows as
// buttons over the message box. The agent writes them in its reply, in a block that only
// grokwork reads, because it knows best what comes next and another call to a model would
// cost more. A button only fills the box: an agent reads text that others wrote, so what
// it suggests is sent by nobody but the person who read it.

const (
	nextPromptsFence = "```next-prompts"
	maxNextPrompts   = 3
	nextPromptRunes  = 160
)

var nextPromptsRe = regexp.MustCompile("(?ms)^```next-prompts[ \\t]*\\n(.*?)(?:^```[ \\t]*$|\\z)")

const nextPromptsPrompt = `At the very end of your reply, suggest what the person may want to send you next: one to three short messages, in exactly this form. Grok Work takes the block out of the reply and shows each as a button:

` + nextPromptsFence + `
["Merge it", "Add a test for an empty cart"]
` + "```" + `

- Write each one as they would write it to you, in their language, in at most 80 characters, and so that it is clear without the others. When you asked them something, the likely answers are good ones.
- Suggest only what you can do here and what makes sense after this reply. Leave the block out when nothing does.

`

// takeNextPrompts splits a reply into what people read and the suggestions in it.
func takeNextPrompts(reply string) (string, []string) {
	blocks := nextPromptsRe.FindAllStringSubmatch(reply, -1)
	if blocks == nil {
		return reply, nil
	}
	rest := strings.TrimSpace(nextPromptsRe.ReplaceAllString(reply, ""))
	raw := blocks[len(blocks)-1][1]
	var list []string
	if len(raw) > 8<<10 || strings.TrimSpace(raw) == "" {
		return rest, nil
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		log.Printf("warn: next prompts: %v", err)
		return rest, nil
	}
	var out []string
	for _, s := range list {
		s = strings.Join(strings.Fields(audit.ScrubPaths(s)), " ")
		// One that is cut off would be sent like that.
		if s == "" || len([]rune(s)) > nextPromptRunes || slices.Contains(out, s) {
			continue
		}
		if out = append(out, s); len(out) == maxNextPrompts {
			break
		}
	}
	return rest, out
}

// suggestsNext reports whether a run is asked for suggestions. Explain writes to
// customers, and a session that may only read files works on text of strangers that
// nobody here has seen yet.
func (b *Bot) suggestsNext(threadID string, pol RunPolicy) bool {
	if pol.PrefixKind == "explain" {
		return false
	}
	e, ok := b.sessions.Get(threadID)
	return !ok || !e.FilesOnly
}
