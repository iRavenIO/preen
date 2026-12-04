package scan

import (
	"context"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/startup"
)

// MaxLoginItems is the most login items and app helpers one scan reads.
const MaxLoginItems = 5000

// loginItem is one login item or app helper, as the scan needs it. Program and
// Script are the paths as the item writes them: no link has been resolved.
type loginItem struct {
	Kind    string // startup.KindLoginHelper or startup.KindAppService
	Label   string
	Program string
	Script  string
	// Hidden says the item has a program that the reader would not name.
	Hidden bool
	// Enabled is startup.On, Off or Unknown.
	Enabled string
	// Gone says the app the item belongs to is not installed.
	Gone bool
	// Running says the item runs now, so the process part reads its program.
	Running bool
}

// loginSource lists the person's login items and app helpers. unread counts
// the records it could not read.
type loginSource func(ctx context.Context) (items []loginItem, unread int, err error)

// realLoginItems reads them with the reader of the Startup screen. The program
// is taken as written, never as the reader resolved it, so a link is met by the
// scan and refused there.
func realLoginItems(ctx context.Context) ([]loginItem, int, error) {
	snap, err := startup.Take(ctx)
	if err != nil {
		return nil, 0, err
	}
	var out []loginItem
	for _, r := range snap.Rows {
		if r.Kind != startup.KindLoginHelper && r.Kind != startup.KindAppService {
			continue
		}
		out = append(out, loginItem{Kind: r.Kind, Label: r.Label, Program: r.ProgramAsWritten, Script: r.ScriptAsWritten,
			Hidden: r.ProgramHidden, Enabled: r.Enabled, Gone: r.GoneApp != "", Running: r.Running == startup.Yes})
	}
	return out, snap.Notes.LoginRecordsUnread, nil
}

// scanLoginItems reads the person's login items. Each one names a program, and
// that program is scanned like a launch item's. If the list cannot be read,
// the scan says so and is never clean.
//
// An item with no program is listed as not read, with two quiet exceptions: one
// whose app is not installed (nothing can start), and one that runs now (the
// process part reads its program).
func (s *scanner) scanLoginItems() {
	if s.ctx.Err() != nil {
		return
	}
	s.progress("Login items")
	src := s.sm.LoginItems
	if src == nil {
		src = realLoginItems
	}
	items, unread, err := src(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.notes = append(s.notes, "Preen could not read the login items, so they were not checked.")
			s.addNotRead("login items", why(err))
		}
		return
	}
	if unread > 0 {
		s.addNotRead("login items", plural(unread, "record", "records")+" could not be read")
	}
	gone := 0
	for i, it := range items {
		if s.ctx.Err() != nil {
			return
		}
		if i >= MaxLoginItems {
			s.addNotRead("login items", "more than "+itoa(MaxLoginItems)+" items, the rest were not read")
			break
		}
		s.counts.LoginItems++
		kind := "Login item"
		if it.Kind == startup.KindAppService {
			kind = "App service"
		}
		label := it.Label
		if label == "" {
			label = "(no name)"
		}
		name := kind + " " + label
		if it.Hidden && it.Program == "" {
			s.addNotRead(name, "its program could not be named")
			continue
		}
		if it.Program == "" && it.Script == "" {
			switch {
			case it.Gone:
				gone++
			case it.Running:
			default:
				s.addNotRead(name, "its program could not be named")
			}
			continue
		}
		started := display(name)
		atLogin := it.Enabled != startup.Off
		seen := map[string]bool{}
		for _, prog := range []string{it.Program, it.Script} {
			if prog == "" || seen[prog] {
				continue
			}
			seen[prog] = true
			if !filepath.IsAbs(prog) {
				s.addNotRead(name, "its program could not be named")
				continue
			}
			c := s.program(prog, it.Label, "")
			if c == nil {
				continue
			}
			if c.info == nil && !c.gone {
				// A link, or a file that cannot be opened: it was not read.
				s.addNotRead(name, "its program is a link, not followed, or cannot be read")
			}
			c.startedBy = appendOnce(c.startedBy, started)
			c.atLogin = c.atLogin || atLogin
		}
	}
	if gone > 0 {
		s.notes = append(s.notes, plural(gone, "login item belongs", "login items belong")+
			" to an app that is not installed, so nothing was checked for it.")
	}
}
