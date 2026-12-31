package bot

import (
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/readynotice"
)

// A person can ask for the ready notice of every pull request in a project, also of
// those they did not work on. These people are its followers here.

// readyMarkKeep is how long a follower's record of a pull request that is no longer
// open stays, in case it opens again.
const readyMarkKeep = 30 * 24 * time.Hour

// ReadyNoticesAvailable reports whether people can ask for them. Without web auth
// there is nobody to name.
func (b *Bot) ReadyNoticesAvailable() bool {
	return b != nil && b.readyNotices != nil && b.inbox != nil && b.sessions != nil && b.cfg.WebAuthEnabled()
}

// ReadyNoticesOn reports whether the account follows the project.
func (b *Bot) ReadyNoticesOn(actorID, project string) bool {
	return b != nil && b.readyNotices.On(actorID, project)
}

// SetReadyNotices turns the account's own switch for a project on or off. The caller
// has checked that it may see the project. What is ready at that moment counts as
// known, so turning it on sends nothing.
func (b *Bot) SetReadyNotices(actorID, project string, on bool) error {
	id, name := readynotice.ActorKey(actorID), readynotice.ProjectKey(project)
	if !b.ReadyNoticesAvailable() || id == "" || name == "" {
		return errors.New("ready notices are not available here")
	}
	b.readyNotifyMu.Lock()
	defer b.readyNotifyMu.Unlock()
	marks := readynotice.Marks{}
	if on && !b.readyNotices.On(id, name) {
		marks = b.readyMarksNow(project)
	}
	return b.readyNotices.Update(func(p readynotice.People) bool {
		if _, was := p[id][name]; was == on {
			return false
		}
		if !on {
			delete(p[id], name)
			if len(p[id]) == 0 {
				delete(p, id)
			}
			return true
		}
		if p[id] == nil {
			p[id] = map[string]readynotice.Marks{}
		}
		p[id][name] = marks
		return true
	})
}

// readyMarksNow is what somebody who starts to follow the project knows already.
func (b *Bot) readyMarksNow(project string) readynotice.Marks {
	marks := readynotice.Marks{}
	now := time.Now().UTC()
	for _, r := range b.ListShipBoard(project, "open").Rows {
		if r.HeadSHA == "" {
			continue
		}
		ifMergeable := r
		ifMergeable.MergeState = "CLEAN"
		var state readynotice.State
		switch {
		case r.Ready:
			state = readynotice.Known
		case !mergeStateKnown(r) && shipRowReady(ifMergeable):
			state = readynotice.Unsure
		default:
			continue
		}
		marks[readynotice.Key(r.GHOwner, r.GHRepo, r.Number)] = readynotice.Mark{SHA: r.HeadSHA, State: state, At: now}
	}
	return marks
}

// RewriteReadyNotices moves a linked login's switches onto its account.
func (b *Bot) RewriteReadyNotices(alias, account string) error {
	if b == nil {
		return nil
	}
	b.readyNotifyMu.Lock()
	defer b.readyNotifyMu.Unlock()
	return b.readyNotices.RewriteActor(alias, account)
}

// mergeStateKnown reports whether GitHub has said if r can merge. It has not after a
// restart, after the base branch moved, or in an inactive project.
func mergeStateKnown(r ShipPRRow) bool {
	return r.MergeState != "" && r.MergeState != "calculating" && r.MergeState != "UNKNOWN"
}

// readyFollowers is one pass's view of the store. It and the store change together,
// under readyNotifyMu.
type readyFollowers struct{ people readynotice.People }

// followReady loads the followers, settles what was unsure when they asked, and
// forgets pull requests that closed long ago.
func (b *Bot) followReady(rows []ShipPRRow) readyFollowers {
	f := readyFollowers{b.readyNotices.All()}
	if len(f.people) == 0 {
		return f
	}
	open := make(map[[2]string]ShipPRRow, len(rows))
	for _, r := range rows {
		open[[2]string{readynotice.ProjectKey(r.Project), readynotice.Key(r.GHOwner, r.GHRepo, r.Number)}] = r
	}
	now := time.Now().UTC()
	changed := false
	for _, projects := range f.people {
		for project, marks := range projects {
			for key, m := range marks {
				r, ok := open[[2]string{project, key}]
				switch {
				case !ok:
					if now.Sub(m.At) < readyMarkKeep {
						continue
					}
					delete(marks, key)
				case m.State != readynotice.Unsure:
					continue
				case strings.EqualFold(m.SHA, r.HeadSHA) && r.Ready:
					m.State = readynotice.Known
					marks[key] = m
				case !strings.EqualFold(m.SHA, r.HeadSHA), mergeStateKnown(r) && !r.Running && r.Queue == 0:
					delete(marks, key) // it was not ready, so it will be news
				default:
					continue
				}
				changed = true
			}
		}
	}
	if changed {
		if err := b.saveFollowers(f); err != nil {
			log.Printf("error: ready notices: %v", err)
		}
	}
	return f
}

func (b *Bot) saveFollowers(f readyFollowers) error {
	return b.readyNotices.Update(func(p readynotice.People) bool {
		clear(p)
		maps.Copy(p, f.people.Clone()) // f changes further
		return true
	})
}

// heard reports whether the follower got the notice for r's commit, from any project
// that tracks the pull request.
func (f readyFollowers) heard(id string, r ShipPRRow) bool {
	key := readynotice.Key(r.GHOwner, r.GHRepo, r.Number)
	for _, marks := range f.people[readynotice.ActorKey(id)] {
		if m := marks[key]; m.State == readynotice.Sent && strings.EqualFold(m.SHA, r.HeadSHA) {
			return true
		}
	}
	return false
}

// notHeard returns the people without those who heard of r's commit as followers.
func (f readyFollowers) notHeard(r ShipPRRow, people []string) []string {
	return slices.DeleteFunc(slices.Clone(people), func(id string) bool { return f.heard(id, r) })
}

// due returns the followers of r's project who have no record of its commit.
func (f readyFollowers) due(r ShipPRRow) []string {
	project, key := readynotice.ProjectKey(r.Project), readynotice.Key(r.GHOwner, r.GHRepo, r.Number)
	var out []string
	for id, projects := range f.people {
		marks, on := projects[project]
		if on && !strings.EqualFold(marks[key].SHA, r.HeadSHA) {
			out = append(out, id)
		}
	}
	return out
}

func (f readyFollowers) waiting(r ShipPRRow) bool { return len(f.due(r)) > 0 }

// notifyReadyFollowers tells the followers who are not among the people who worked on
// r: those get the notice for that. Everyone's record is saved before anything is
// sent, so a crash in between can lose a notice and never repeat one.
func (b *Bot) notifyReadyFollowers(f readyFollowers, r ShipPRRow, people []string) bool {
	due := f.due(r)
	if len(due) == 0 {
		return false
	}
	told := strings.EqualFold(r.ReadyNotifiedSHA, r.HeadSHA)
	key := readynotice.Key(r.GHOwner, r.GHRepo, r.Number)
	var send []string
	for _, id := range due {
		m := readynotice.Mark{SHA: r.HeadSHA, State: readynotice.Sent, At: time.Now().UTC()}
		switch {
		case slices.ContainsFunc(people, func(p string) bool { return config.SameActor(p, id) }):
			if !told {
				continue // recorded on the next pass, once that notice is out
			}
		case f.heard(id, r):
		case !b.mayHearReady(id, r.Project):
			m.State = readynotice.Known // no burst when they get access back
		default:
			send = append(send, id)
		}
		f.people[id][readynotice.ProjectKey(r.Project)][key] = m
	}
	if err := b.saveFollowers(f); err != nil {
		log.Printf("error: ready notices: %v", err)
		return false
	}
	return b.sendReadyNotice(r, send)
}

// mayHearReady reads the account's access again, since it can be taken away after the
// switch was turned on.
func (b *Bot) mayHearReady(actorID, project string) bool {
	if !b.cfg.WebAuthEnabled() {
		return false
	}
	role, ok := b.cfg.ResolveWebRoleForConfig(actorID)
	return ok && b.cfg.CanAccessProject(project, actorID, role)
}
