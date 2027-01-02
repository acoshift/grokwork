package bot

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/messages"
)

const (
	maxMessageSearch = 200 // characters
	messageMatchLen  = 160 // characters shown around a match
	messageMatchLead = 40  // of them before it
)

// MessageHit is a conversation that a search found.
type MessageHit struct {
	messages.Conversation
	// At is the newest of the messages that have the most of the words, or nil when only
	// the subject and the people have them.
	At *messages.Message
	// Text is a piece of that message around a match, or empty when only the name of its
	// file matches, which is then in File.
	Text, File string
}

// SearchMessages finds the conversations of actorID that have every word of query, in any
// case, somewhere: in the subject, a text, or the name of a person or a file. Newest
// first. It looks only at what Conversations gives, so at nothing that they cannot open.
func (b *Bot) SearchMessages(actorID, project, query string) ([]MessageHit, error) {
	if utf8.RuneCountInString(query) > maxMessageSearch {
		return nil, errors.New("that is too long to search for")
	}
	words := strings.Fields(strings.ToLower(query))
	slices.Sort(words)
	if words = slices.Compact(words); len(words) == 0 {
		return nil, errors.New("give something to search for")
	}
	names := map[string]string{}
	name := func(id string) string {
		if _, ok := names[id]; !ok {
			names[id] = strings.ToLower(b.PersonName(id))
		}
		return names[id]
	}
	var hits []MessageHit
	for _, c := range b.Conversations(actorID, project) {
		found := map[string]bool{}
		// look notes the words that s has, and says how many they are.
		look := func(s string) (n int) {
			for _, w := range words {
				if strings.Contains(s, w) {
					found[w] = true
					n++
				}
			}
			return n
		}
		look(strings.ToLower(c.Subject))
		for _, id := range c.People {
			if id != actorID { // they are in all of them
				look(name(id))
			}
		}
		hit, best := MessageHit{Conversation: c}, 0
		for i, m := range slices.Backward(c.Messages) {
			all := strings.ToLower(m.Text)
			for _, f := range m.Files {
				all += "\n" + strings.ToLower(f.Name)
			}
			if n := look(all); n > best {
				best, hit.At = n, &c.Messages[i]
			}
		}
		if len(found) < len(words) {
			continue
		}
		if hit.At != nil {
			if hit.Text = aroundMatch(hit.At.Text, words); hit.Text == "" {
				for _, f := range hit.At.Files {
					if hit.File == "" && aroundMatch(f.Name, words) != "" {
						hit.File = f.Name
					}
				}
			}
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// aroundMatch is the part of text around the first of words, in one line, or "" when it
// has none of them.
func aroundMatch(text string, words []string) string {
	text = strings.Join(strings.Fields(text), " ")
	low, at := strings.ToLower(text), -1
	for _, w := range words {
		if i := strings.Index(low, w); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		return ""
	}
	// Lower case can take more or fewer bytes, but never another number of characters.
	runes, from := []rune(text), max(0, utf8.RuneCountInString(low[:at])-messageMatchLead)
	if from > 0 {
		if i := slices.Index(runes[from:from+messageMatchLead], ' '); i >= 0 {
			from += i + 1
		}
		for from < len(runes) && unicode.IsMark(runes[from]) {
			from++
		}
	}
	piece := truncateRunes(string(runes[from:]), messageMatchLen)
	if from > 0 {
		piece = "…" + piece
	}
	return piece
}
