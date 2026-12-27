package serve

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The Startup screen across both engines. With
// a ready helper the rows of /Library/LaunchDaemons and /Library/LaunchAgents
// come from the root engine and replace the person's own rows of those two
// folders. They get ids of serve's own (rt1, rt2, ...) and "by":"administrator".
// An agent of /Library/LaunchAgents keeps the person's own switch (ruling 19):
// one row, the facts and Remove of the root row, the switch of the person's.

const (
	maxRootStartups = 8
	// rootStartupLife is how long serve keeps what it knows of a root list: the
	// helper keeps its own for 15 minutes.
	rootStartupLife = 15 * time.Minute

	byAdmin = byAdministrator
)

// rootStartupRow is what serve remembers of one root row: the helper's own ids
// and the facts a change answer needs. No path of a plist is ever sent back.
type rootStartupRow struct {
	id       string // rt1, rt2, ...
	helperID string
	// personID is the person's own row of the same agent, when the two were
	// joined (ruling 19). A switch goes to it; a Remove goes to the helper.
	personID string
	kind     string
	scope    string
	label    string
	app      string
	appName  string
	program  string
	goneApp  string
	actions  []string
	// locks and lockWhy are the merged row's locks, for a joined agent; a switch
	// that the row did not offer is refused here, before the person's engine.
	locks   []string
	lockWhy string
	// used says a real change used the row up; inFlight says one goes on now. Both
	// are guarded by root.mu and set in the same step that reads them.
	used     bool
	inFlight bool
}

// rootStartup is one root list kept for a window snapshot (the person's id).
type rootStartup struct {
	helperSnap string
	made       time.Time
	rows       map[string]*rootStartupRow
}

// startupGrantsEngine is an engine that can join startup rows with the grants of
// a permissions snapshot taken in the same request.
type startupGrantsEngine interface {
	StartupGrants(ctx context.Context, q []engine.GrantQuery) map[string]engine.RowGrants
}

// appKnownEngine is an engine that can ask the person's own Launch Services
// about an app id (ruling 18).
type appKnownEngine interface {
	AppKnown(ctx context.Context, id string) (bool, error)
}

// systemFolder says which of the two system folders a plist lies directly in:
// "daemons", "agents" or "". In a release build the folders are where their names
// say; in a test build they are inside the fake system root, so both spellings
// count.
func systemFolder(plist string) string {
	if !path.IsAbs(plist) {
		return ""
	}
	dir := path.Dir(path.Clean(plist))
	for _, f := range []struct{ name, kind string }{{"/Library/LaunchDaemons", "daemons"}, {"/Library/LaunchAgents", "agents"}} {
		if dir == f.name {
			return f.kind
		}
		if mapped, err := paths.SystemPath(f.name); err == nil && dir == mapped {
			return f.kind
		}
	}
	return ""
}

// inSystemFolders says whether a plist lies directly in one of the two system
// folders.
func inSystemFolders(plist string) bool { return systemFolder(plist) != "" }

// logicalPlist is the plist's path as the system names it: in a test build the
// person's own list gives the path inside the fake system root, the root engine's
// list gives the logical one, and the two must meet.
func logicalPlist(plist string) string {
	switch systemFolder(plist) {
	case "daemons":
		return "/Library/LaunchDaemons/" + path.Base(plist)
	case "agents":
		return "/Library/LaunchAgents/" + path.Base(plist)
	}
	return plist
}

func isAllUsersAgent(plist string) bool { return systemFolder(plist) == "agents" }

func (s *server) saveRootStartup(snapshot string, st *rootStartup) {
	r := &s.root
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.startups[snapshot]; !ok {
		r.startupOrder = append(r.startupOrder, snapshot)
	}
	r.startups[snapshot] = st
	for len(r.startupOrder) > maxRootStartups {
		delete(r.startups, r.startupOrder[0])
		r.startupOrder = r.startupOrder[1:]
	}
}

// rootRowOf finds the root row a window row id names in a window snapshot. It
// reports false for a row that is not serve's own r row. A list that is too old
// is not found.
func (s *server) rootRowOf(snapshot, row string) (*rootStartup, *rootStartupRow) {
	r := &s.root
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.startups[snapshot]
	if st == nil || wallclock.Stale(s.now(), st.made, rootStartupLife) {
		return nil, nil
	}
	return st, st.rows[row]
}

// rootRowBody is the window's row for a root row.
func rootRowBody(id string, h *hwStartupRow) startupRowBody {
	b := startupRowBody{
		ID: id, Kind: h.Kind, Scope: h.Scope, Label: h.Label, Plist: h.Plist, State: h.State, Detail: h.Detail,
		App: h.App, AppName: h.AppName, Match: h.Match, GoneApp: h.GoneApp, Program: h.Program, ProgramHidden: h.ProgramHidden,
		ProgramState: h.ProgramState, Enabled: h.Enabled, Loaded: h.Loaded, LoadedFrom: h.LoadedFrom, Running: h.Running,
		PID: h.PID, Broken: h.Broken, BrokenWhy: h.BrokenWhy, Change: h.Change, WhyNot: h.WhyNot,
		Signature: h.Signature, SignedBy: h.SignedBy, By: byAdmin, NoAction: h.NoAction, OneWay: h.OneWay,
	}
	if len(h.Locks) > 0 {
		b.Locks = append([]string{}, h.Locks...)
	}
	b.Actions = append([]string{}, h.Actions...)
	return b
}

// mergeAgent joins the root row of an agent of /Library/LaunchAgents with the
// person's own row of the same plist: the facts and Remove of the root row, the
// switch of the person's (ruling 19). The merged row is at least as locked as the
// stricter of the two: its locks are the union, and the switch is offered only
// when neither row is locked, neither says no action, and both plists were read
// (R3: every lock of the root row binds the person's switch). Remove is offered
// only when the root row offers it and the merged row has no lock.
func mergeAgent(id string, h *hwStartupRow, p *startupRowBody) startupRowBody {
	b := rootRowBody(id, h)
	b.Enabled, b.Loaded, b.LoadedFrom, b.Running, b.PID = p.Enabled, p.Loaded, p.LoadedFrom, p.Running, p.PID
	b.Change = p.Change
	b.Locks = unionLocks(p.Locks, h.Locks)
	if len(b.Locks) == 0 {
		b.Locks = nil
	}
	switch {
	case p.WhyNot != "":
		b.WhyNot = p.WhyNot
	case h.WhyNot != "":
		b.WhyNot = h.WhyNot
	case len(b.Locks) > 0:
		b.WhyNot = firstLock(b.Locks)
	default:
		b.WhyNot = ""
	}
	b.Actions = []string{}
	locked := len(b.Locks) > 0 || b.WhyNot != ""
	if switchAllowed(h, p) {
		switch p.Enabled {
		case startup.On:
			b.Actions = append(b.Actions, engine.StartupDisable)
		case startup.Off:
			b.Actions = append(b.Actions, engine.StartupEnable)
		}
	}
	if !locked && h.NoAction == "" && containsString(h.Actions, engine.StartupRemove) {
		b.Actions = append(b.Actions, engine.StartupRemove)
	}
	if len(b.Actions) > 0 {
		b.NoAction = ""
	} else if b.NoAction == "" && b.WhyNot == "" && !locked {
		b.NoAction = "not-offered"
	}
	return b
}

// switchAllowed says whether the person's switch of a joined agent may be
// offered: the person may change it and neither row is locked or has no action.
func switchAllowed(h *hwStartupRow, p *startupRowBody) bool {
	return p.Change == startup.ChangeYou && p.State == startup.StateOK && len(p.Locks) == 0 && p.WhyNot == "" &&
		len(h.Locks) == 0 && h.WhyNot == "" && h.NoAction == "" && h.State == startup.StateOK
}

// unionLocks joins two lists of lock words, in the order of the table.
func unionLocks(a, b []string) []string {
	var out []string
	for _, w := range lockWords {
		if containsString(a, w) || containsString(b, w) {
			out = append(out, w)
		}
	}
	for _, l := range append(append([]string{}, a...), b...) {
		if !containsString(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// refuseNotOffered answers a change of a joined agent that its row did not offer:
// nothing reaches either engine.
func (s *server) refuseNotOffered(id string, req request, dry bool, row *rootStartupRow) {
	s.finish(id)
	reason, detail := "not-offered", "Preen does not offer this change for this item."
	if row.lockWhy != "" {
		reason, detail = row.lockWhy, "This item is locked ("+row.lockWhy+"), so Preen offers no change for it."
	}
	s.send(startupDoneEvent{Type: "startup_done", RequestID: id, Action: req.Action, State: "refused", Reason: reason, Detail: detail,
		DryRun: dry, By: byAdmin, Label: row.label, Kind: row.kind, Scope: row.scope, App: row.app, AppName: row.appName, Program: row.program})
}

// firstLock is the first of the locks in the order of the design's table.
func firstLock(locks []string) string {
	for _, w := range lockWords {
		if containsString(locks, w) {
			return w
		}
	}
	return locks[0]
}

// lockWords are the lock words of a startup row, in the order of the table (design
// the startup locks); not-yours is for a later step.
var lockWords = []string{startup.ReasonApple, startup.ReasonPreen, startup.ReasonProtected, startup.ReasonThisSession, startup.ReasonManaged,
	startup.ReasonLoadedElsewhere, startup.ReasonLink, startup.ReasonStateUnknown, startup.ReasonIndexUnsure, startup.ReasonNoSession,
	startup.ReasonNotYours}

// joinRootRows makes the rows of the window. A row of the person's of one of the
// two system folders is replaced only when a root row with the same plist took its
// place; every other row of the person's stays, with a line that says the
// administrator's list is not complete (the helper could not open a folder, the
// list was cut, or the plist is new). It returns the rows, the lines for the
// notes, and what to keep for a change.
func (s *server) joinRootRows(person []startupRowBody, root *hwStartupRows) ([]startupRowBody, []string, *rootStartup) {
	st := &rootStartup{helperSnap: root.Snapshot, made: s.now(), rows: map[string]*rootStartupRow{}}
	var notes []string
	// The person's rows of the two folders by plist.
	byPlist := map[string]int{}
	for i, p := range person {
		if inSystemFolders(p.Plist) {
			byPlist[logicalPlist(p.Plist)] = i
		}
	}
	replace := map[int]startupRowBody{} // person index -> merged row
	taken := map[int]bool{}             // person rows that a root row took the place of
	var added []startupRowBody
	n := 0
	for i := range root.Rows {
		h := &root.Rows[i]
		pi, found := byPlist[logicalPlist(h.Plist)]
		if !found {
			pi = -1
		}
		if pi >= 0 && person[pi].Label != h.Label && person[pi].State == startup.StateOK {
			// The two rows disagree on what the plist is: the person's row stays, and
			// nothing of the root row is shown. (A plist the person could not read has
			// only its file name for a label: then the root row wins.)
			notes = append(notes, fmt.Sprintf("The system list and your own list disagree about %s, so only your own row is shown.", h.Plist))
			continue
		}
		n++
		id := fmt.Sprintf("rt%d", n)
		row := &rootStartupRow{id: id, helperID: h.ID, kind: h.Kind, scope: h.Scope, label: h.Label, app: h.App, appName: h.AppName,
			program: h.Program, goneApp: h.GoneApp, actions: append([]string{}, h.Actions...)}
		switch {
		case pi >= 0 && h.Kind == startup.KindAgent && person[pi].Kind == startup.KindAgent && person[pi].State == startup.StateOK:
			row.personID = person[pi].ID
			m := mergeAgent(id, h, &person[pi])
			row.actions, row.locks, row.lockWhy = m.Actions, m.Locks, m.WhyNot
			replace[pi] = m
			taken[pi] = true
		default:
			if pi >= 0 {
				taken[pi] = true
			}
			added = append(added, rootRowBody(id, h))
		}
		st.rows[id] = row
	}
	out := make([]startupRowBody, 0, len(person)+len(added))
	kept := 0
	for i, p := range person {
		if m, ok := replace[i]; ok {
			out = append(out, m)
			continue
		}
		if taken[i] {
			continue
		}
		if inSystemFolders(p.Plist) {
			kept++
		}
		out = append(out, p)
	}
	out = append(out, added...)
	if kept > 0 {
		notes = append(notes, fmt.Sprintf("The administrator's list does not hold %d items of the system folders, so your own rows are shown for them. The administrator's rows are not complete.", kept))
	}
	return out, notes, st
}

// addGrants sets grants and grants_state on the rows, from a permissions snapshot
// taken now. An engine that cannot join leaves the rows as they are.
func (s *server) addGrants(ctx context.Context, rows []startupRowBody) {
	ge, ok := s.eng.(startupGrantsEngine)
	if !ok {
		return
	}
	q := make([]engine.GrantQuery, len(rows))
	for i, r := range rows {
		q[i] = engine.GrantQuery{ID: r.ID, Program: r.Program, Script: r.Script, App: r.App}
	}
	got := ge.StartupGrants(ctx, q)
	for i := range rows {
		g, ok := got[rows[i].ID]
		if !ok {
			continue
		}
		rows[i].GrantsState, rows[i].GrantsReason = g.State, g.Reason
		if len(g.Grants) > 0 {
			rows[i].Grants = g.Grants
		}
	}
}

// startupRootNote is the note when the helper could not give its rows.
func startupRootNote(end callEnd) string {
	return "The startup items of the whole Mac could not be read as administrator: " + reasonText(end.code, end.msg) + "."
}

// helperStartup starts the helper's reading of the two folders, when it is ready.
func (s *server) helperStartup(id string) *rcall {
	if !s.relay.ready() {
		return nil
	}
	return s.relayBegin(opStartup, id, rootCallEvent{}, s.relay.changeWait, nil, nil)
}

// rootStartupChange does a change of a root row at the helper. The window named
// a snapshot of serve and a row of serve; the helper gets its own.
func (s *server) rootStartupChange(ctx context.Context, req request, dry bool, st *rootStartup, row *rootStartupRow) {
	id := req.RequestID
	done := func(ev startupDoneEvent) {
		ev.Type, ev.RequestID, ev.Action, ev.DryRun, ev.By = "startup_done", id, req.Action, dry, byAdmin
		ev.Label, ev.Kind, ev.Scope, ev.App, ev.AppName, ev.Program = row.label, row.kind, row.scope, row.app, row.appName, row.program
		s.send(ev)
	}
	// Not beside an update of an app.
	if !dry {
		unlock, err := s.hold(false)
		if err != nil {
			s.finish(id)
			s.sendError(id, codeBusy, err.Error())
			return
		}
		defer unlock()
	}
	// A row that a real change used is used up in its snapshot, refused or not, and
	// one real change at a time: the check and the claim are one step.
	if reason, detail, refresh := s.claimRow(row, dry); reason != "" {
		s.finish(id)
		done(startupDoneEvent{State: "refused", Reason: reason, Detail: detail, Refresh: refresh})
		return
	}
	claimed := !dry
	release := func(used bool) {
		if claimed {
			s.root.mu.Lock()
			row.inFlight = false
			row.used = row.used || used
			s.root.mu.Unlock()
		}
	}
	// Ruling 18: an item of an app that is gone is not removed while the person's
	// own Launch Services still knows the id. An engine that cannot answer is the
	// same as an answer that cannot be trusted: nothing is sent.
	if req.Action == engine.StartupRemove && row.goneApp != "" {
		known, err := false, error(errNoLaunchServices)
		if ak, ok := s.eng.(appKnownEngine); ok {
			known, err = ak.AppKnown(ctx, row.goneApp)
		}
		switch {
		case err != nil:
			release(false)
			s.finish(id)
			done(startupDoneEvent{State: "refused", Reason: "app-unsure",
				Detail: fmt.Sprintf("Preen cannot tell whether %s is still known to macOS for your account, so it does not remove this item.", row.goneApp)})
			return
		case known:
			release(false)
			s.finish(id)
			done(startupDoneEvent{State: "refused", Reason: "app-known",
				Detail: fmt.Sprintf("%s is still known to macOS for your account, so Preen does not remove this item.", row.goneApp)})
			return
		}
	}
	ev := rootCallEvent{Snapshot: st.helperSnap, Row: row.helperID, Action: req.Action, DryRun: &dry}
	if !dry {
		ev.Confirm = st.helperSnap + "/" + row.helperID
	}
	call := s.relayBegin(opChange, id, ev, s.relay.changeWait, nil, nil)
	sent := call.id != ""
	end := s.relayAwait(ctx, call)
	stopped := ctx.Err() != nil
	s.finish(id)
	// A real change that was sent uses the row up, unless the helper refused it
	// before it looked at the row (a code of the helper's pre-run list).
	release(sent && !(end.failed() && (preRunRefusal(end.code) || end.code == "unknown-snapshot" || end.code == "unknown-row" || end.code == "too-large")))
	if end.failed() {
		s.startupChangeFailed(id, dry, sent, stopped, end, done)
		return
	}
	r := end.reply.v.(*hwStartupDone)
	if r.Snapshot != st.helperSnap || r.RowID != row.helperID || r.DryRun != dry || r.Action != req.Action {
		// The same outcome as a reply that cannot be read: a real change that was
		// sent may have been made, so it is told as failed.
		s.startupChangeFailed(id, dry, sent, stopped, callEnd{code: rcBadReply, msg: "the helper's reply is for another row or another kind of run"}, done)
		return
	}
	out := startupDoneEvent{State: r.State, Reason: r.Reason, Detail: r.Detail, Enabled: r.Row.Enabled, Loaded: r.Row.Loaded,
		Running: r.Row.Running, Stopped: r.Stopped, Moved: r.Moved, Records: r.Records, Refresh: !dry}
	if dry {
		out.Would = r.Steps
	} else {
		out.Steps = r.Steps
	}
	if r.Restore != nil {
		out.Restore = &restoreBody{Available: r.Restore.Available, Entries: r.Restore.Entries, Bytes: r.Restore.Bytes, Attributes: false}
	}
	done(out)
}

// startupChangeFailed answers a change whose call did not end with a reply. A
// refusal of the helper before it did anything, a dry run and a call that never
// left serve are errors. A real change that was sent and did not end well is told
// as failed: the item may have been changed.
func (s *server) startupChangeFailed(id string, dry, sent, stopped bool, end callEnd, done func(startupDoneEvent)) {
	text := reasonText(end.code, end.msg)
	switch {
	case stopped && (end.code == "cancelled" || end.code == rcNoAnswer):
		if dry || !sent {
			s.sendError(id, codeCancelled, "the request was cancelled before anything was run")
			return
		}
	case end.code == "unknown-snapshot":
		s.sendError(id, codeUnknownSnapshot, "the helper no longer knows this list, look again")
		return
	case end.code == "unknown-row":
		s.sendError(id, codeUnknownRow, "the helper's list has no such item")
		return
	case end.code == "confirm-mismatch":
		s.sendError(id, codeConfirmMismatch, text)
		return
	case end.code == "busy":
		s.sendError(id, codeBusy, text)
		return
	case end.code == rcBadReply && dry:
		s.sendError(id, codeBadReply, "the helper's reply is not the one for this change")
		return
	case preRunRefusal(end.code), end.code == "too-large", end.code == rcNoHelper && !sent, dry:
		s.sendError(id, codeChangeFailed, text)
		return
	}
	done(startupDoneEvent{State: "failed", Reason: end.code, Refresh: true,
		Detail: "The change did not end well (" + text + "). The item may have been changed: look at the list again."})
}

// errNoLaunchServices is the error of a lookup that this engine cannot make.
var errNoLaunchServices = errors.New("the engine cannot ask Launch Services")

// claimRow checks whether a change of the row may go on and, for a real one, claims
// it in the same step. It returns a reason (and the sentence, and whether the window
// should look again) when the change is refused.
func (s *server) claimRow(row *rootStartupRow, dry bool) (reason, detail string, refresh bool) {
	r := &s.root
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case row.used:
		return "changed", "This item was changed a moment ago. Look at the list again.", true
	case row.inFlight:
		return "busy", "Another change of this item is going on.", false
	}
	if !dry {
		row.inFlight = true
	}
	return "", "", false
}

// rootNotesLines turns the helper's notes into lines of the window's notes.
func rootNotesLines(notes []string) []string {
	var out []string
	for _, n := range notes {
		out = append(out, strings.TrimSpace(n))
	}
	return out
}
