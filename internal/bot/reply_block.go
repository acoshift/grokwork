package bot

import "strings"

// blockFilter drops the blocks that only grokwork reads from a reply that arrives in
// pieces. It holds back only what could be the start of one.
type blockFilter struct {
	fences  []string // the first line of each kind of block
	held    string
	midLine bool // what was passed on does not end with a line break
	inside  bool
}

// Feed returns what can be shown now.
func (f *blockFilter) Feed(delta string) string {
	f.held += delta
	var out strings.Builder
	pass := func(s string) {
		if s != "" {
			out.WriteString(s)
			f.midLine = !strings.HasSuffix(s, "\n")
		}
	}
	for {
		if f.inside {
			i := strings.Index(f.held, "\n```")
			if i < 0 {
				f.held = f.held[max(0, len(f.held)-len("\n``")):]
				return out.String()
			}
			f.held, f.inside = f.held[i+len("\n```"):], false
			f.midLine = true
			continue
		}
		at, whole := f.fence()
		pass(f.held[:at])
		f.held = f.held[at:]
		if !whole {
			return out.String()
		}
		// The rest of the line goes with the block.
		f.held, f.inside = f.held[len("```"):], true
	}
}

// fence finds the first line that is the start of a block, or may become one. It is the
// end of held when there is none.
func (f *blockFilter) fence() (at int, whole bool) {
	for i := 0; i < len(f.held); i++ {
		if i == 0 && f.midLine || i > 0 && f.held[i-1] != '\n' {
			continue
		}
		rest := f.held[i:]
		for _, fence := range f.fences {
			if strings.HasPrefix(rest, fence) {
				return i, true
			}
			if strings.HasPrefix(fence, rest) {
				return i, false
			}
		}
	}
	return len(f.held), false
}

// Rest returns what is held when the reply is over.
func (f *blockFilter) Rest() string {
	if f.inside {
		return ""
	}
	rest := f.held
	f.held = ""
	return rest
}
