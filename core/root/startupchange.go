package root

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/launchd"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/startup"
)

// The root engine's part of Startup. A snapshot is
// one reading of /Library/LaunchDaemons and /Library/LaunchAgents for one
// person, with an id for the snapshot and for each row. A change names a
// snapshot and a row and one of three actions. It is carried out by the actions
// the root engine already has (disable-daemon, enable-daemon, the stop of a
// daemon and the root mover), and nothing else: no request carries a label, a
// path or a user id, and the only user id that reaches launchctl is the
// person's own.

// The actions of a change.
//
// The words are the ones of the protocol. Disable and enable are the verbs of
// launchctl too, so the guard that keeps launchctl's words in one file has them
// from there.
const (
	StartupDisable = verbDisable
	StartupEnable  = verbEnable
	StartupRemove  = "remove"
)

// How many snapshots one person keeps, and for how long.
const (
	startupKeep = 8
	startupAge  = 15 * time.Minute
)

// The errors of the snapshot and the change. A snapshot that is unknown, expired
// or another person's is the same error, so that one person learns nothing of
// another's ids.
var (
	ErrNoSnapshot     = errors.New("root: no such startup snapshot for this person")
	ErrUnknownRow     = errors.New("root: no such row in this snapshot")
	ErrBadAction      = errors.New("root: this is not an action of a startup row")
	ErrStartupConfirm = errors.New("root: the confirmation is not <snapshot>/<row>")
)

// StartupView is what a snapshot gives the caller.
type StartupView struct {
	ID    string
	Taken time.Time
	Rows  []StartupRow
	// More counts rows that were found and are not listed because of the bound.
	More int
	// Notes say in a sentence what could not be read or was left out. They hold
	// nothing of a plist.
	Notes           []string
	IndexIncomplete []string
}

// StartupChangeRequest is one change: the snapshot and the row it names, the
// action, the confirmation and whether it is a dry run. Confirm is required
// when DryRun is false and must be exactly "<snapshot>/<row>": it ties the run to
// the row the person saw. It is a confirmation, not an authorization.
type StartupChangeRequest struct {
	Snapshot string
	Row      string
	Action   string
	Confirm  string
	DryRun   bool
}

// StartupAfter is the state of the row after the change, as far as the change
// knows it. A value it does not know is "unknown".
type StartupAfter struct {
	Enabled string `json:"enabled"`
	Loaded  string `json:"loaded"`
	Running string `json:"running"`
}

// StartupRestore says whether the moved files can be put back, with the sizes
// of all of them added up.
type StartupRestore struct {
	Available bool  `json:"available"`
	Bytes     int64 `json:"bytes"`
	Entries   int   `json:"entries"`
}

// StartupResult is how a change went. Records are the
// ids of the moves in root's log, which Restore takes, in the order the files
// were moved; Moved are the logical paths of those files. Restore is set for a
// removal only. A dry run has State "would" and Steps.
type StartupResult struct {
	Action  string          `json:"action"`
	Row     string          `json:"row"`
	State   string          `json:"state"`
	Reason  string          `json:"reason"`
	Detail  string          `json:"detail"`
	After   StartupAfter    `json:"after"`
	Records []string        `json:"records,omitempty"`
	Restore *StartupRestore `json:"restore,omitempty"`
	Moved   []string        `json:"moved,omitempty"`
	Steps   []string        `json:"steps,omitempty"`
	Stopped bool            `json:"stopped,omitempty"`
}

type heldRow struct {
	facts rowFacts
	acted bool
}

type heldSnapshot struct {
	id     string
	person uint32
	taken  time.Time
	rows   map[string]*heldRow
}

// StartupKeeper keeps the snapshots and makes the changes. It is safe for
// concurrent use; one change goes on at a time (ErrBusy for a second).
type StartupKeeper struct {
	store Store
	now   func() time.Time

	mu     sync.Mutex
	snaps  map[string]*heldSnapshot
	order  map[uint32][]string // per person, oldest first
	movers map[uint32]*Mover
	busy   bool
}

// NewStartupKeeper makes the keeper over root's log place.
func NewStartupKeeper(store Store) (*StartupKeeper, error) {
	if store == nil {
		return nil, errors.New("root: no log place for the startup changes")
	}
	return &StartupKeeper{store: store, now: time.Now, snaps: map[string]*heldSnapshot{},
		order: map[uint32][]string{}, movers: map[uint32]*Mover{}}, nil
}

// startupAuthorize is the check of every call: the engine is root, the person was made
// by a constructor, and the person is an administrator.
func startupAuthorize(p Person) error {
	if !IsRoot() {
		return ErrNeedsRoot
	}
	if !p.Valid() {
		return ErrNoPerson
	}
	ok, err := IsAdmin(p)
	if err != nil || !ok {
		return ErrNotAdmin
	}
	return nil
}

func newSnapshotID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "RS" + hex.EncodeToString(b[:]), nil
}

// Snapshot reads the two system folders for the person and keeps the reading.
// Ids are made here; the snapshot belongs to the person. A person has at most
// eight snapshots: a ninth pushes out the oldest. One older than 15 minutes is
// forgotten.
func (k *StartupKeeper) Snapshot(ctx context.Context, p Person) (StartupView, error) {
	if err := startupAuthorize(p); err != nil {
		return StartupView{}, err
	}
	list, err := readSystemRows(ctx, p)
	if err != nil {
		return StartupView{}, err
	}
	id, err := newSnapshotID()
	if err != nil {
		return StartupView{}, err
	}
	rows, dropped := orderRows(list.rows)
	held := &heldSnapshot{id: id, person: p.UID(), taken: k.now(), rows: map[string]*heldRow{}}
	view := StartupView{ID: id, Taken: held.taken, Rows: []StartupRow{}, More: list.more, Notes: append([]string{}, list.notes...),
		IndexIncomplete: append([]string{}, list.indexIncomplete...)}
	if dropped > 0 {
		view.Notes = append(view.Notes, fmt.Sprintf("%d items that are not launch daemons or launch agents were left out.", dropped))
	}
	for _, f := range rows {
		if danglingLink(f.row) {
			f.row.BrokenWhy = danglingLinkWhy
		}
		f.row.switchOnWhy = switchOnWhy(f.row)
		f.row.Actions, f.row.NoAction = actionsFor(f.row)
		f.row.OneWay = f.row.switchOnWhy != "" && hasAction(f.row.Actions, StartupDisable)
		held.rows[f.row.ID] = &heldRow{facts: f}
		view.Rows = append(view.Rows, f.row)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld()
	k.snaps[id] = held
	k.order[p.UID()] = append(k.order[p.UID()], id)
	for len(k.order[p.UID()]) > startupKeep {
		delete(k.snaps, k.order[p.UID()][0])
		k.order[p.UID()] = k.order[p.UID()][1:]
	}
	return view, nil
}

// forgetOld drops the snapshots older than 15 minutes. The caller holds mu.
func (k *StartupKeeper) forgetOld() {
	cutoff := k.now().Add(-startupAge)
	for uid, ids := range k.order {
		keep := ids[:0]
		for _, id := range ids {
			if s, ok := k.snaps[id]; ok && s.taken.After(cutoff) {
				keep = append(keep, id)
			} else {
				delete(k.snaps, id)
			}
		}
		if len(keep) == 0 {
			delete(k.order, uid)
		} else {
			k.order[uid] = keep
		}
	}
}

// lookup finds the row of a snapshot of this person. A snapshot of another
// person, an unknown one and an expired one are all ErrNoSnapshot.
func (k *StartupKeeper) lookup(p Person, snapshot, row string) (*heldSnapshot, *heldRow, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.forgetOld()
	s, ok := k.snaps[snapshot]
	if !ok || s.person != p.UID() {
		return nil, nil, ErrNoSnapshot
	}
	h, ok := s.rows[row]
	if !ok {
		return nil, nil, ErrUnknownRow
	}
	return s, h, nil
}

// actionsFor says what the root engine offers on a row, and when it
// offers nothing and the reason is not a lock, why.
func actionsFor(r StartupRow) (actions []string, noAction string) {
	actions = []string{}
	if len(r.Locks) > 0 || r.WhyNot != "" || r.State != rowOK {
		return actions, ""
	}
	if strings.TrimSuffix(filepath.Base(r.Plist), ".plist") != r.Label || filepath.Ext(r.Plist) != ".plist" {
		return actions, "name"
	}
	if r.Kind == rowDaemon {
		switch r.Enabled {
		case "on":
			// A switch off never depends on who owns the program, but it needs a
			// program that can be judged: the change refuses what cannot be.
			if programWhy(r) == "" {
				actions = append(actions, StartupDisable)
			}
		case "off":
			// A switch on is offered only when the change will accept it.
			if r.switchOnWhy == "" {
				actions = append(actions, StartupEnable)
			}
		}
	}
	if removeShape(r) {
		actions = append(actions, StartupRemove)
	}
	return actions, ""
}

// programWhy says why what a daemon row runs cannot be judged, or "" when it
// can: the one rule that the change itself uses (package startup), so that the
// list offers a switch off only where the change will accept it.
func programWhy(r StartupRow) string {
	_, why := startup.JudgeProgram(r.Program, r.Script, r.ProgramHidden)
	return why
}

// judgedPath is the path a daemon is judged by: the script of an interpreter,
// else the program.
func judgedPath(r StartupRow) string {
	judged, _ := startup.JudgeProgram(r.Program, r.Script, r.ProgramHidden)
	return judged
}

// switchOnWhy says why the switch on of a daemon row would be refused for its
// program, or "" when it would be accepted or the row is not a daemon that is
// switched on or off. It makes the same look-up as the change does.
func switchOnWhy(r StartupRow) string {
	if r.Kind != rowDaemon || (r.Enabled != "on" && r.Enabled != "off") {
		return ""
	}
	// The way as the plist names it, as the change walks it.
	path := r.programNamed
	if startup.IsInterpreter(r.Program) {
		path = r.scriptNamed
	}
	if path == "" {
		path = judgedPath(r)
	}
	if pr := programSafe(path); pr != nil {
		return pr.detail
	}
	return ""
}

// removeShape says whether a row may be removed at all: it is broken, and either
// its program is missing or its app is gone and its program is an entry of
// /Library/PrivilegedHelperTools named by the id of that app. The checks that
// need the machine are made again at the change.
func removeShape(r StartupRow) bool {
	if !r.Broken {
		return false
	}
	if r.ProgramState == programMissing {
		// An item of an installed app goes with its app. Root does not follow a link
		// when it removes: a program that is a link leading nowhere is still there as
		// a link, so Remove is not offered for it.
		return r.App == "" && !danglingLink(r)
	}
	_, ok := helperToolOf(r)
	return ok
}

// danglingLink says whether the program of a row is a link that leads nowhere:
// the list says it is missing because it followed the link, and a look-up that
// does not follow finds the link itself.
func danglingLink(r StartupRow) bool {
	return r.ProgramState == programMissing && r.Program != "" && programPresent(r.Program)
}

// danglingLinkWhy is what the person is told about such a row.
const danglingLinkWhy = "its program is a link that leads nowhere; remove the link yourself, then Preen can remove the item"

// helperToolOf names the helper tool of a row whose app is gone: the program is
// directly in /Library/PrivilegedHelperTools and is named by the id of the app.
func helperToolOf(r StartupRow) (name string, ok bool) {
	// The program as the plist names it: a link into the folder does not count.
	program := r.programNamed
	if program == "" {
		program = r.Program
	}
	if r.GoneApp == "" || program == "" || filepath.Dir(program) != helperFolder {
		return "", false
	}
	name = filepath.Base(program)
	if !fits(helperFolder, r.GoneApp, name) {
		return "", false
	}
	return name, true
}

// holdChange marks one change as going on.
func (k *StartupKeeper) holdChange() (release func(), err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.busy {
		return nil, ErrBusy
	}
	k.busy = true
	return func() { k.mu.Lock(); k.busy = false; k.mu.Unlock() }, nil
}

func (k *StartupKeeper) moverFor(p Person) (*Mover, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if m, ok := k.movers[p.UID()]; ok {
		return m, nil
	}
	m, err := NewMoverFor(k.store, p)
	if err != nil {
		return nil, err
	}
	k.movers[p.UID()] = m
	return m, nil
}

// Change makes one change of a row of a snapshot. The order of the checks: the
// engine is root and the person an administrator; the snapshot is the person's
// and fresh; the row is in it; the action is one of the three; a real run has
// the confirmation. Then the asked line, then the row is read again from the
// folders and compared with the snapshot (anything different is "changed" and
// nothing happens), the locks, and the action is one the snapshot offered. A dry
// run makes the same checks and changes and writes nothing.
func (k *StartupKeeper) Change(ctx context.Context, p Person, req StartupChangeRequest) (StartupResult, error) {
	if err := startupAuthorize(p); err != nil {
		return StartupResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return StartupResult{}, err
	}
	snap, held, err := k.lookup(p, req.Snapshot, req.Row)
	if err != nil {
		return StartupResult{}, err
	}
	switch req.Action {
	case StartupDisable, StartupEnable, StartupRemove:
	default:
		return StartupResult{}, ErrBadAction
	}
	if !req.DryRun && req.Confirm != snap.id+"/"+req.Row {
		return StartupResult{}, ErrStartupConfirm
	}
	release, err := k.holdChange()
	if err != nil {
		return StartupResult{}, err
	}
	defer release()

	row := held.facts.row
	out := StartupResult{Action: req.Action, Row: req.Row,
		After: StartupAfter{Enabled: row.Enabled, Loaded: row.Loaded, Running: row.Running}}
	var log Logger = k.store
	if req.DryRun {
		log = nil
	}
	r := newRun(log, ActionStartupChange, "", row.Plist, row.Label)
	r.fixed = &p
	r.res.Person = p.UID()
	if !req.DryRun {
		if ok, err := r.asked(); !ok {
			out.State, out.Reason, out.Detail = StateFailed, ReasonLogFailed, r.res.Detail
			return out, err
		}
	}
	finish := func(state, reason, detail string) (StartupResult, error) {
		// A real change uses the row up, also one that was refused. The event
		// carries refresh, so that the window reads the list again.
		out.State, out.Reason, out.Detail = state, reason, detail
		if req.DryRun {
			return out, nil
		}
		_, err := r.end(state, reason, detail)
		out.Detail = r.res.Detail
		return out, err
	}
	refuse := func(reason, detail string) (StartupResult, error) { return finish(StateRefused, reason, detail) }

	k.mu.Lock()
	acted := held.acted
	k.mu.Unlock()
	if acted {
		return refuse(ReasonChanged, "this row was already acted on in this list")
	}
	if !req.DryRun {
		k.mu.Lock()
		held.acted = true
		k.mu.Unlock()
	}
	cur, why := k.reread(ctx, p, held.facts)
	if why != nil {
		return refuse(why.reason, why.detail)
	}
	if lock := firstLock(cur.row); lock != "" {
		return refuse(lock, "the row is locked: nothing is done to it")
	}
	if !hasAction(held.facts.row.Actions, req.Action) {
		return refuse(notOffered(cur.row, req.Action))
	}
	switch req.Action {
	case StartupRemove:
		return k.remove(ctx, p, r, &out, cur, req.DryRun, finish)
	}
	return k.switchRow(ctx, p, r, &out, cur, req, finish)
}

func hasAction(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// firstLock is the first lock of a row, or "" when it has none and its plist is
// readable.
func firstLock(r StartupRow) string {
	switch {
	case r.WhyNot != "":
		return r.WhyNot
	case len(r.Locks) > 0:
		return r.Locks[0]
	case r.State != rowOK:
		return "unreadable-plist"
	}
	return ""
}

// notOffered says why an action is not one of the row: the person's own switch
// for an agent, an app's item that goes with its app, a program that is still
// there, or just that the snapshot did not offer it.
func notOffered(r StartupRow, action string) (reason, detail string) {
	switch {
	case strings.TrimSuffix(filepath.Base(r.Plist), ".plist") != r.Label || filepath.Ext(r.Plist) != ".plist":
		return ReasonNotOffered, "the file name of the plist is not its label, so nothing is done to it"
	case r.Kind == rowAgent && action != StartupRemove:
		return ReasonPersonAction, "an agent of /Library/LaunchAgents is switched on and off by the person for themselves, in their own session; the root engine does not do it"
	case action == StartupRemove && danglingLink(r):
		return ReasonNotOffered, danglingLinkWhy
	case action == StartupRemove && r.App != "" && r.Broken:
		return ReasonWithApp, "this item goes with its app: uninstall the app"
	case action == StartupRemove:
		return ReasonProgramPresent, "its program is still there, so Remove is not offered: switch it off, or uninstall its app"
	}
	return ReasonNotOffered, "the snapshot did not offer this action for this row"
}

// reread reads the two folders again and finds the row. It is the row of the
// snapshot only if it is the same row in the same state.
func (k *StartupKeeper) reread(ctx context.Context, p Person, was rowFacts) (rowFacts, *problem) {
	list, err := readSystemRows(ctx, p)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return rowFacts{}, problemf(ReasonCancelled, "%v", cerr)
		}
		return rowFacts{}, problemf(ReasonUnreadable, "the two system folders could not be read again: %v", err)
	}
	for _, f := range list.rows {
		if f.row.Kind == was.row.Kind && f.row.Label == was.row.Label && f.row.Plist == was.row.Plist {
			same, why := sameRow(was, f)
			if !same {
				return rowFacts{}, problemf(ReasonChanged, "%s", why)
			}
			f.row.ID = was.row.ID
			f.row.Actions = was.row.Actions
			return f, nil
		}
	}
	return rowFacts{}, problemf(ReasonChanged, "the item is not in its folder any more")
}

// switchRow runs disable or enable of a daemon with the built actions.
func (k *StartupKeeper) switchRow(ctx context.Context, p Person, r *run, out *StartupResult, cur rowFacts, req StartupChangeRequest,
	finish func(state, reason, detail string) (StartupResult, error)) (StartupResult, error) {
	action := ActionDisableDaemon
	if req.Action == StartupEnable {
		action = ActionEnableDaemon
	}
	var log Logger = k.store
	if req.DryRun {
		log = nil
	}
	res, err := switchDaemonAs(ctx, log, &p, action, cur.row.Label, Options{DryRun: req.DryRun})
	out.Steps = res.Steps
	out.Stopped = res.Stopped
	if res.Enabled != "" {
		out.After.Enabled = res.Enabled
	}
	if res.Loaded != "" {
		out.After.Loaded = res.Loaded
	}
	switch out.After.Loaded {
	case stateNo:
		out.After.Running = "no"
	case stateYes, stateElsewhere:
		out.After.Running = "unknown"
	}
	st, reason, detail := res.State, res.Reason, res.Detail
	if res.State == "" && err != nil {
		st, reason, detail = StateFailed, ReasonRunError, err.Error()
	}
	fr, ferr := finish(st, reason, detail)
	if err != nil && ferr == nil {
		ferr = err
	}
	return fr, ferr
}

// stopAgent stops an agent of the person in the graphical domain with the one
// form that stops it, as an action of its own with its own lines.
func stopAgent(ctx context.Context, log Logger, p Person, label, plist string) (failed string, err error) {
	r := newRun(log, ActionStopAgent, "", plist, label)
	r.fixed = &p
	r.res.Person = p.UID()
	if ok, err := r.asked(); !ok {
		return r.res.Detail, err
	}
	args, aerr := bootoutAgentArgs(p.UID(), label)
	if aerr != nil {
		_, err := r.refuse(ReasonLabel, aerr.Error())
		return aerr.Error(), err
	}
	exit, tail, berr := launchctlBootoutAgent(ctx, callerStop, p, label)
	rec := records.StartupRun{Form: formText(args), Exit: exit}
	if berr != nil {
		rec.Exit = -1
	}
	r.runs = append(r.runs, rec)
	switch {
	case berr != nil && ctx.Err() != nil:
		_, err := r.fail(ReasonCancelled, "the caller stopped waiting")
		return "the caller stopped waiting", err
	case berr != nil:
		_, err := r.fail(ReasonRunError, berr.Error())
		return berr.Error(), err
	}
	// After any answer of launchctl, status 0 or not, the agent is read until
	// launchd no longer has it loaded: launchd may answer that it is busy
	// stopping it. The caller saw the agent loaded.
	switch waitAgentGone(ctx, p, label) {
	case launchd.WaitCancelled:
		d := "The caller stopped waiting. launchd was asked to stop it, and it is not known whether it stopped"
		_, err := r.fail(ReasonCancelled, d)
		return d, err
	case launchd.WaitUnknown:
		d := "launchd took the request to stop it, and its state could not be read to say whether it stopped"
		if exit != 0 {
			d = stopStatus(exit, tail)
			_, err := r.fail(ReasonStopFailed, d)
			return d, err
		}
		_, err := r.fail(ReasonUnverified, d)
		return d, err
	case launchd.WaitListed:
		d := stillListed
		if exit != 0 {
			d = stopStatus(exit, tail)
		}
		_, err := r.fail(ReasonStopFailed, d)
		return d, err
	}
	r.res.Stopped = true
	if exit != 0 {
		_, err = r.end(StateDone, "", fmt.Sprintf("launchctl ended with status %d, and launchd no longer lists it", exit))
		return "", err
	}
	_, err = r.end(StateDone, "", "")
	return "", err
}

// StopAgent stops one agent of /Library/LaunchAgents in the person's session and
// does nothing else: the stop a removal makes, without the move. Its plist stays
// and nothing is switched off. The row is one of the person's own snapshot, is
// read again from the folders and has to be the same, and a lock refuses it. An
// agent that launchd does not have loaded needs nothing. The label and the
// plist are those of the row; no caller names them.
func (k *StartupKeeper) StopAgent(ctx context.Context, p Person, snapshotID, rowID string, dry bool) (StartupResult, error) {
	if err := startupAuthorize(p); err != nil {
		return StartupResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return StartupResult{}, err
	}
	_, held, err := k.lookup(p, snapshotID, rowID)
	if err != nil {
		return StartupResult{}, err
	}
	release, err := k.holdChange()
	if err != nil {
		return StartupResult{}, err
	}
	defer release()

	out := StartupResult{Row: rowID}
	finish := func(state, reason, detail string) (StartupResult, error) {
		out.State, out.Reason, out.Detail = state, reason, detail
		return out, nil
	}
	cur, why := k.reread(ctx, p, held.facts)
	if why != nil {
		return finish(StateRefused, why.reason, why.detail)
	}
	row := cur.row
	if row.Kind != rowAgent || filepath.Dir(row.Plist) != agentFolder || filepath.Base(row.Plist) != row.Label+".plist" {
		return finish(StateRefused, ReasonNotOffered, "only an agent of "+agentFolder+" named by its label is stopped")
	}
	if row.Loaded == stateNo {
		return finish(StateDone, "", "")
	}
	if lock := firstLock(row); lock != "" {
		return finish(StateRefused, lock, "the row is locked: nothing is done to it")
	}
	if row.Loaded != stateYes {
		return finish(StateRefused, ReasonNotOffered, "it is not known that launchd loaded it from this file, so it is not stopped")
	}
	if dry {
		return finish(StateWould, "", "")
	}
	m, err := k.moverFor(p)
	if err != nil {
		return finish(StateRefused, ReasonNoPerson, err.Error())
	}
	runCtx, end, err := m.Begin(ctx)
	if err != nil {
		return finish(StateRefused, ReasonBusy, "another root run is going on, so nothing was stopped: "+err.Error())
	}
	defer end()
	failed, serr := stopAgent(runCtx, k.store, p, row.Label, row.Plist)
	switch {
	case failed != "":
		return finish(StateFailed, ReasonStopFailed, failed)
	case serr != nil:
		out.Stopped = true
		return finish(StateFailed, ReasonLogFailed, "the line of the stop could not be written to root's log: "+serr.Error())
	}
	out.Stopped = true
	return finish(StateDone, "", "")
}

// agentLoadedNow asks launchd whether the person has the agent loaded, with the
// one question of package startup. A test replaces it.
var agentLoadedNow = func(ctx context.Context, p Person, label string) string {
	return startup.AgentLoaded(ctx, p.UID(), label)
}

// waitAgentGone reads the agent's state, one label and nothing else, every
// 250 ms for at most 25 seconds, until launchd no longer has it loaded in the
// person's session (package launchd). Each read is one launchctl question, so
// the wait stays near 25 s: the worst case is that plus one question, which the
// runner stops after 30 s.
func waitAgentGone(ctx context.Context, p Person, label string) launchd.Waited {
	return launchd.StopWaiter().Gone(ctx, func(ctx context.Context) launchd.Seen {
		switch agentLoadedNow(ctx, p, label) {
		case stateNo:
			return launchd.SeenGone
		case stateYes:
			return launchd.SeenListed
		}
		return launchd.SeenUnknown
	})
}

// removal is what a removal moves: the plist, and when the app is gone the
// helper tool of its id.
type removal struct {
	folder string
	name   string
	ident  Identity
	entry  identity
	phys   string
	tool   *removalTool
}

type removalTool struct {
	name   string
	ident  Identity
	id     string
	target helperTarget
}

func (rm removal) plistPath() string { return rm.folder + "/" + rm.name }

func identityOfStat(st *unix.Stat_t) Identity {
	return Identity{Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT, Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec))}
}

// inPreen says whether a program is Preen's own: inside an app called Preen, or
// inside the bundle of the program that runs this engine.
func inPreen(program string) bool {
	if strings.Contains(program, "/Preen.app/") {
		return true
	}
	if exe := selfExe(); exe != "" {
		if i := strings.Index(exe, ".app/"); i >= 0 && strings.HasPrefix(program, exe[:i+len(".app/")]) {
			return true
		}
	}
	return false
}

// planRemoval makes the checks of Remove, fresh, from handles: the plist is the
// listed one, it is not Preen's, and one of these two conditions holds: its program is gone
// and no installed app owns it, or its app is gone and its program is the helper tool of
// that app. Under the second condition it also makes the checks of the helper tool
// that can be made before anything is stopped: no other daemon or agent names it.
// It reads and changes nothing, and the dry run makes it too, so that what a dry
// run says is what a real run will find.
func (k *StartupKeeper) planRemoval(ctx context.Context, p Person, cur rowFacts) (*removal, *problem) {
	row := cur.row
	if isPreenLabel(row.Label) {
		return nil, problemf(ReasonPreen, "%s is Preen's own", row.Label)
	}
	// Without its own program the engine cannot tell what is Preen's.
	if selfExe() == "" {
		return nil, problemf(ReasonPreen, "the engine cannot tell which program it is")
	}
	folder := daemonFolder
	if row.Kind == rowAgent {
		folder = agentFolder
	}
	name := filepath.Base(row.Plist)
	if row.Plist != folder+"/"+name || name != row.Label+".plist" {
		return nil, problemf(ReasonWrongName, "the plist of the row is not %s/<label>.plist", folder)
	}
	phys, pr := resolveBelow(folder)
	if pr != nil {
		return nil, pr
	}
	fd, pr := openEntryFolder(phys)
	if pr != nil {
		return nil, pr
	}
	defer unix.Close(fd)
	if pr := checkFoldersOf(fd, folder); pr != nil {
		return nil, pr
	}
	st, err := statEntry(fd, name)
	if err != nil {
		return nil, problemf(ReasonChanged, "%s cannot be looked at again: %v", name, err)
	}
	if kindOf(&st) != unix.S_IFREG {
		return nil, problemf(ReasonKind, "%s is not a plain file", name)
	}
	if ident := identityOfStat(&st); ident != cur.ident {
		return nil, problemf(ReasonChanged, "%s is not the file that was listed", name)
	}
	progs, pr := plistPrograms(fd, name, st)
	if pr != nil {
		return nil, pr
	}
	for _, prog := range progs {
		if inPreen(prog) {
			return nil, problemf(ReasonPreen, "%s runs a program of Preen's own", row.Label)
		}
	}
	rm := &removal{folder: folder, name: name, ident: cur.ident, entry: identityOf(&st), phys: phys}
	gone := checkProgramGone(progs, name)
	if gone == nil {
		// The first condition: the program is missing. An item of an app that is
		// installed goes with its app, whatever state it is in (the app may be
		// halfway through an update).
		if row.App != "" {
			return nil, problemf(ReasonWithApp, "this item goes with its app %s: uninstall the app", row.AppName)
		}
		return rm, nil
	}
	// The program is still there. The second condition: the app is gone and the
	// program is the helper tool of its id.
	toolName, ok := helperToolOf(row)
	if !ok {
		if row.App != "" {
			return nil, problemf(ReasonWithApp, "this item goes with its app: uninstall the app (%s)", gone.detail)
		}
		return nil, gone
	}
	cat, err := loadCatalogue()
	if err != nil {
		return nil, problemf(ReasonBadID, "the catalogue cannot be loaded: %v", err)
	}
	id := row.GoneApp
	if pr := checkID(cat, id); pr != nil {
		return nil, pr
	}
	// The app is judged gone by root's Launch Services, which is not the
	// person's store. The relay has its own check before it sends a real
	// remove with a gone_app: it asks the person's Launch Services for that id and
	// refuses when it knows it. Nothing of that travels in the request; the check
	// belongs to the relay.
	if pr := checkGone(ctx, id, p); pr != nil {
		return nil, pr
	}
	hphys, pr := resolveBelow(helperFolder)
	if pr != nil {
		return nil, pr
	}
	hfd, pr := openEntryFolder(hphys)
	if pr != nil {
		return nil, pr
	}
	defer unix.Close(hfd)
	hst, err := statEntry(hfd, toolName)
	if err != nil {
		return nil, problemf(ReasonGone, "%s is not in %s", toolName, helperFolder)
	}
	if kindOf(&hst) != unix.S_IFREG {
		return nil, problemf(ReasonKind, "%s is not a plain file", toolName)
	}
	h := helperTarget{logical: helperFolder + "/" + toolName, phys: hphys + "/" + toolName, name: toolName,
		dev: uint64(uint32(hst.Dev)), ino: hst.Ino, skipFolder: folder, skipName: name, skip: rm.entry}
	// No other daemon or agent names the helper tool: the row's own plist, which
	// does, is left out. This is checked before anything is stopped, so that a
	// removal that would end with the tool left behind is refused whole.
	if pr := checkHelperNotNamedIn(h, daemonFolder, agentFolder); pr != nil {
		return nil, pr
	}
	rm.tool = &removalTool{name: toolName, ident: identityOfStat(&hst), id: id, target: h}
	return rm, nil
}

// startupMoveLimit bounds the moves of a removal once its stop has worked. They
// are made with a context that the caller cannot cancel, so that a cancel that
// comes after the stop does not leave the item stopped with its plist in place.
const startupMoveLimit = 2 * time.Minute

const agentOthers = "It keeps running for other users who are logged in, until they log out."

// remove makes the removal as one run: the lock of the one root run at a time
// is taken first (another root process makes it busy before anything is
// stopped), then the stop, then the plist to the person's Trash by the root
// mover, then the helper tool when there is one. A failed stop moves nothing,
// and so does a stop whose line could not be written. Root never deletes: the
// mover renames, and writes the record that Restore builds the file from.
func (k *StartupKeeper) remove(ctx context.Context, p Person, r *run, out *StartupResult, cur rowFacts, dry bool,
	finish func(state, reason, detail string) (StartupResult, error)) (StartupResult, error) {
	row := cur.row
	rm, pr := k.planRemoval(ctx, p, cur)
	if pr != nil {
		return finish(stateOf(pr.reason), pr.reason, pr.detail)
	}
	m, err := k.moverFor(p)
	if err != nil {
		return finish(StateRefused, ReasonNoPerson, err.Error())
	}
	runCtx := ctx
	if !dry {
		rc, end, berr := m.Begin(ctx)
		if berr != nil {
			return finish(StateRefused, ReasonBusy, "another root run is going on, so nothing was stopped or moved: "+berr.Error())
		}
		defer end()
		runCtx = rc
	}
	plistReq := MoveRequest{Path: rm.plistPath(), Identity: rm.ident, ExpectedOwners: []string{"root"}, NeedRestore: true, DryRun: true}
	// Both files are looked at by the mover before anything is stopped, so a
	// file the mover would refuse never costs a stop.
	preview, perr := m.Move(runCtx, plistReq)
	if perr != nil {
		return finish(moveOutcome(perr))
	}
	var toolPreview MoveResult
	if rm.tool != nil {
		toolReq := MoveRequest{Path: helperFolder + "/" + rm.tool.name, Identity: rm.tool.ident, ExpectedOwners: []string{"root"}, NeedRestore: true, DryRun: true}
		if toolPreview, perr = m.Move(runCtx, toolReq); perr != nil {
			return finish(moveOutcome(perr))
		}
	}
	loaded := row.Loaded == stateYes
	if dry {
		out.Steps = removalSteps(rm, row, loaded, p)
		out.Restore = &StartupRestore{Available: preview.Restorable && (rm.tool == nil || toolPreview.Restorable),
			Bytes: preview.Bytes + toolPreview.Bytes, Entries: preview.Entries + toolPreview.Entries}
		out.After.Loaded, out.After.Running = stateNo, "no"
		return finish(StateWould, "", "")
	}
	// What the person reads when something goes wrong after the stop.
	stoppedNotRemoved := func(why string) string {
		if !out.Stopped {
			return why
		}
		if r.res.TrashedTo != "" {
			// Something did go into the Trash, so "nothing was moved" would be false.
			return fmt.Sprintf("%s was stopped and it was not removed: %s", row.Label, why)
		}
		return fmt.Sprintf("%s was stopped and it was not removed. Nothing was moved: %s", row.Label, why)
	}
	// Stop first.
	var daemon *target
	if loaded && row.Kind == rowDaemon {
		daemon = &target{id: row.GoneApp, folder: daemonFolder, name: rm.name, label: row.Label, person: p, physFolder: rm.phys, entry: rm.entry}
		now, lp := loadedFromPlist(runCtx, daemon)
		if lp != nil {
			return finish(stateOf(lp.reason), lp.reason, lp.detail)
		}
		if !now {
			// It was unloaded since the listing: there is nothing to stop.
			loaded = false
			out.After.Loaded, out.After.Running = stateNo, "no"
		}
	}
	if loaded {
		var failed string
		var serr error
		if daemon != nil {
			failed, serr = stopForRemoval(runCtx, k.store, daemon)
		} else {
			failed, serr = stopAgent(runCtx, k.store, p, row.Label, row.Plist)
		}
		switch {
		case failed != "":
			rs := ReasonStopFailed
			if serr != nil && errors.Is(serr, ErrLog) {
				rs = ReasonLogFailed
			}
			return finish(StateFailed, rs, notStoppedText("", row.Label, "nothing was moved", failed))
		case serr != nil:
			// The stop worked and its line could not be written: root does not go on
			// with a log that is not complete.
			out.Stopped = true
			out.After.Loaded, out.After.Running = stateNo, "no"
			return finish(StateFailed, ReasonLogFailed, stoppedNotRemoved("the line of the stop could not be written to root's log: "+serr.Error()))
		}
		out.Stopped = true
		out.After.Loaded, out.After.Running = stateNo, "no"
	}
	// From here the moves cannot be cancelled by the caller; the lock is still the
	// run's.
	moveCtx, cancel := context.WithTimeout(context.WithoutCancel(runCtx), startupMoveLimit)
	defer cancel()
	if rm.tool != nil {
		// The helper tool must not run: the daemon was stopped, and nothing else
		// may be running it.
		if hp := checkHelperNotRunning(rm.tool.target); hp != nil {
			return finish(StateFailed, hp.reason, stoppedNotRemoved(hp.detail))
		}
	}
	plistReq.DryRun = false
	res, merr := m.Move(moveCtx, plistReq)
	if merr != nil {
		st, rs, dt := moveOutcome(merr)
		r.res.TrashedTo = res.TrashedTo
		if out.Stopped {
			st = StateFailed
		}
		return finish(st, rs, stoppedNotRemoved(dt))
	}
	out.Records, out.Moved = []string{res.ID}, []string{rm.plistPath()}
	rest := &StartupRestore{Available: res.Restorable, Bytes: res.Bytes, Entries: res.Entries}
	out.Restore = rest
	out.After.Loaded, out.After.Running = stateNo, "no"
	r.res.TrashedTo = res.TrashedTo
	detail := fmt.Sprintf("%s was moved to your Trash.", rm.plistPath())
	if rm.tool != nil {
		// The plist is gone from its folder: the helper is looked at once more, and
		// it must be named by no other daemon and run in no process.
		toolPath := helperFolder + "/" + rm.tool.name
		hphys, hp := resolveBelow(helperFolder)
		var hst unix.Stat_t
		if hp == nil {
			if hfd, p2 := openEntryFolder(hphys); p2 != nil {
				hp = p2
			} else {
				st, serr := statEntry(hfd, rm.tool.name)
				unix.Close(hfd)
				if serr != nil {
					hp = problemf(ReasonGone, "%s cannot be looked at again: %v", toolPath, serr)
				}
				hst = st
			}
		}
		if hp == nil {
			hp = checkHelperUnused(rm.tool.name, hphys+"/"+rm.tool.name, hst)
		}
		if hp != nil {
			return finish(StateFailed, hp.reason, fmt.Sprintf("%s was moved to your Trash (it can be restored). The helper tool %s was left where it is: %s", rm.plistPath(), toolPath, hp.detail))
		}
		toolReq := MoveRequest{Path: toolPath, Identity: rm.tool.ident, ExpectedOwners: []string{"root"}, NeedRestore: true}
		tres, terr := m.Move(moveCtx, toolReq)
		if terr != nil {
			_, rs, dt := moveOutcome(terr)
			left := "was left where it is"
			if tres.TrashedTo != "" {
				left = "was not removed as checked"
			}
			return finish(StateFailed, rs, fmt.Sprintf("%s was moved to your Trash (it can be restored). The helper tool %s %s: %s", rm.plistPath(), toolPath, left, dt))
		}
		out.Records = append(out.Records, tres.ID)
		out.Moved = append(out.Moved, toolPath)
		rest.Available = rest.Available && tres.Restorable
		rest.Bytes += tres.Bytes
		rest.Entries += tres.Entries
		detail = fmt.Sprintf("%s and the helper tool %s were moved to your Trash. Its app %s was judged gone by root's Launch Services.", rm.plistPath(), toolPath, rm.tool.id)
	}
	if rest.Available {
		detail += " Restore puts " + map[bool]string{true: "them", false: "it"}[rm.tool != nil] + " back; after a Restore " + afterRestore(row.Kind)
	} else {
		detail += " Restore is not available for " + map[bool]string{true: "them", false: "it"}[rm.tool != nil] + "."
	}
	if row.Kind == rowAgent {
		detail += " " + agentOthers
	}
	return finish(StateDone, "", detail)
}

// afterRestore says what is true of an item that was put back: the file is in
// its folder again and nothing loads it until launchd reads the folder.
func afterRestore(kind string) string {
	if kind == rowAgent {
		return "the file is back in its folder, and it is loaded again when you next log in."
	}
	return "the file is back in its folder, and it is not loaded until the Mac restarts."
}

// moveOutcome turns the error of the root mover into the state, reason and
// detail of a result.
func moveOutcome(err error) (state, reason, detail string) {
	var me *MoveError
	if errors.As(err, &me) {
		return me.State, me.Reason, me.Detail
	}
	if errors.Is(err, ErrBusy) {
		return StateRefused, ReasonBusy, err.Error()
	}
	return StateFailed, ReasonMoveFailed, err.Error()
}

func removalSteps(rm *removal, row StartupRow, loaded bool, p Person) []string {
	var steps []string
	if loaded {
		if row.Kind == rowDaemon {
			if args, err := bootoutArgs(row.Label); err == nil {
				steps = append(steps, "stop it with launchctl "+formText(args))
			}
		} else if args, err := bootoutAgentArgs(p.UID(), row.Label); err == nil {
			steps = append(steps, "stop it with launchctl "+formText(args)+" (in your session only)")
		}
	} else {
		steps = append(steps, "it is not loaded, so there is nothing to stop")
	}
	steps = append(steps, fmt.Sprintf("move %s into your Trash by a rename, and keep the record that Restore needs; nothing is deleted", rm.plistPath()))
	if rm.tool != nil {
		steps = append(steps, fmt.Sprintf("then, after the plist is gone and the tool is found unused again, move %s/%s into your Trash the same way", helperFolder, rm.tool.name))
	}
	steps = append(steps, "after a Restore "+afterRestore(row.Kind))
	if row.Kind == rowAgent {
		steps = append(steps, agentOthers)
	}
	return steps
}
