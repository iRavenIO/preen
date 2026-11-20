package startup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/launchd"
	"gitlab.com/koushamad/preen/core/records"
)

// Results of an action.
const (
	ResultDone    = "done"
	ResultFailed  = "failed"
	ResultRefused = "refused"
)

// The reasons that come with a result, besides the locks of design section 6
// (the Reason constants of startup.go), which refuse an action under their own
// names.
const (
	// ReasonChanged: the list, the plist, the app tie or the state of launchd
	// is not what the person was shown. The window takes a fresh snapshot.
	ReasonChanged = "changed"
	// ReasonNotOffered: the action is not one the person can do here; the
	// detail says who can change the item.
	ReasonNotOffered = "not-offered"
	// ReasonDisableFailed: launchd did not take the override. Nothing changed.
	ReasonDisableFailed = "disable-failed"
	// ReasonStopFailed: the program could not be stopped. For a disable it is
	// off from the next login and still running now.
	ReasonStopFailed = "stop-failed"
	// ReasonEnableFailed: launchd did not take the override.
	ReasonEnableFailed = "enable-failed"
	// ReasonLoadFailed: the item is enabled from the next login and was not
	// loaded now.
	ReasonLoadFailed = "load-failed"
	// ReasonUnverified: the commands ended well and the state could not be
	// read back to say so.
	ReasonUnverified = "unverified"
	// ReasonCancelled: the caller stopped waiting.
	ReasonCancelled = "cancelled"
	// ReasonLogFailed: the operations log could not be written, so nothing was
	// run.
	ReasonLogFailed = "log-failed"
)

// The names of the actions. The two that stand for a verb of launchctl are
// not that verb: the verbs are named in one file only.
const (
	ActionOff = "off"
	ActionOn  = "on"
)

// ErrNoRow is returned when the snapshot has no row with the given key.
var ErrNoRow = errors.New("startup: no such row in the snapshot")

// ErrLog is returned, wrapped, when a line of the operations log could not be
// written. With the line "asked" nothing was run. With the outcome line the
// action happened and the Result says what became of it.
var ErrLog = errors.New("startup: the operations log could not be written")

// Logger takes the lines of an action. *records.Store is one.
type Logger interface {
	AppendStartup(records.StartupRecord) error
}

// Result is what became of one action, or, for a dry run, what would be done.
type Result struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	DryRun bool   `json:"dry_run"`

	Label   string `json:"label,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Scope   string `json:"scope,omitempty"`
	Plist   string `json:"plist,omitempty"`
	App     string `json:"app,omitempty"`
	AppName string `json:"app_name,omitempty"`
	Program string `json:"program,omitempty"`
	Script  string `json:"script,omitempty"`

	// Would lists, for a dry run, what would be done in order.
	Would []string `json:"would,omitempty"`
	// Runs lists the forms of launchctl that were run, in order.
	Runs []records.StartupRun `json:"runs,omitempty"`
	// Enabled and Loaded are the row's state read again after the action. They
	// are empty when it was not read.
	Enabled string `json:"enabled,omitempty"`
	Loaded  string `json:"loaded,omitempty"`
	// MovedTo is where a moved plist went.
	MovedTo string `json:"trashed_to,omitempty"`
}

// actionSpec is what differs between the three actions.
type actionSpec struct {
	name string
	// offered says why the action is not offered for the row, or "".
	offered func(r Row) string
	// check makes the checks of the action on the fresh facts.
	check func(h *held) *refusal
	// steps lists what would be done, in order, for a dry run.
	steps func(h *held) []string
	// do does it, after the line "asked".
	do func(x *exec, h *held)
}

// exec is one action under way.
type exec struct {
	ctx  context.Context
	uid  uint32
	row  Row
	res  *Result
	runs []records.StartupRun
}

// What the actions remember between calls: the rows already acted on or being
// acted on, by snapshot and row. An entry is dropped when it is as old as a
// snapshot may be.
var (
	actedMu sync.Mutex
	acted   = map[string]time.Time{}
)

const maxActed = 4096

// actedPlist remembers, by plist path, the number of the engine's last action
// on it, and snapSeq numbers the snapshots and the actions from one counter. A
// row of a snapshot taken before the last action on its plist is stale.
var (
	snapSeq    uint64
	actedPlist = map[string]uint64{}
	// actMu lets one real action at a time work, from the second look to the
	// outcome.
	actMu sync.Mutex
)

func nextSeq() uint64 {
	actedMu.Lock()
	defer actedMu.Unlock()
	snapSeq++
	return snapSeq
}

// markPlist records an action on a plist and says whether the snapshot with
// number seq was taken after the last one. It only reads when mark is false.
func plistFresh(plist string, seq uint64) bool {
	actedMu.Lock()
	defer actedMu.Unlock()
	return actedPlist[plist] <= seq
}

func markPlist(plist string) {
	actedMu.Lock()
	defer actedMu.Unlock()
	snapSeq++
	actedPlist[plist] = snapSeq
}

func actedKey(snapshot, row string) string { return snapshot + "/" + row }

// reserve marks the row as acted on. It says false when it already was.
func reserve(key string) bool {
	actedMu.Lock()
	defer actedMu.Unlock()
	now := keepClock()
	if len(acted) >= maxActed {
		live := map[string]time.Time{}
		for k, t := range acted {
			if now.Sub(t) <= keepFor {
				live[k] = t
			}
		}
		acted = live
	}
	if _, ok := acted[key]; ok {
		return false
	}
	acted[key] = now
	return true
}

// release takes the mark off a row that nothing was done to.
func release(key string) {
	actedMu.Lock()
	defer actedMu.Unlock()
	rest := make(map[string]time.Time, len(acted))
	for k, t := range acted {
		if k != key {
			rest[k] = t
		}
	}
	acted = rest
}

func wasActed(key string) bool {
	actedMu.Lock()
	defer actedMu.Unlock()
	_, ok := acted[key]
	return ok
}

// Sentences joins sentences into one detail. It changes no letter: it only
// makes sure that each part ends with a full stop, so that the next begins
// after one and the whole text ends with one. A part that is empty is left out.
func Sentences(parts ...string) string {
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if last := p[len(p)-1]; last != '.' && last != '!' && last != '?' {
			p += "."
		}
		out = append(out, p)
	}
	return strings.Join(out, " ")
}

// formLine is an argument list as one line.
func formLine(args []string) string { return strings.Join(args, " ") }

// run runs one of the forms that change state and records it. It says whether
// launchctl ended with status 0 and could be trusted.
func (x *exec) run(f changeForm, plist string) bool {
	args, err := changeArgs(f, x.uid, x.row.Label, plist)
	if err != nil {
		x.runs = append(x.runs, records.StartupRun{Form: formLine(args), Exit: -1})
		return false
	}
	if x.ctx.Err() != nil {
		return false
	}
	out, err := launchctlRunChange(x.ctx, args)
	rec := records.StartupRun{Form: formLine(args), Exit: out.Exit}
	if err != nil || out.Bad {
		rec.Exit = -1
	}
	x.runs = append(x.runs, rec)
	return err == nil && !out.Bad && out.Exit == 0
}

// fail ends the action as failed.
func (x *exec) fail(reason, detail string) {
	x.res.State, x.res.Reason, x.res.Detail = ResultFailed, reason, detail
	if x.ctx.Err() != nil && reason != ReasonChanged {
		x.res.Reason = ReasonCancelled
		x.res.Detail = Sentences("The caller stopped waiting", detail)
	}
}

// readBack reads the row again after the commands.
func (x *exec) readBack(h *held) (Row, bool) {
	row, it, err := readRow(x.ctx, h)
	if err != nil || !it.Parsed || row.Label != x.row.Label {
		return Row{}, false
	}
	x.res.Enabled, x.res.Loaded = row.Enabled, row.Loaded
	return row, true
}

// stopWaited reads the job's state after the form that stops it, every 250 ms
// for at most 25 seconds, until the job is gone. It does so after any answer of
// launchctl, not only status 0: launchd may answer that it is busy stopping the
// job. The job was listed before the request, and the wait only reads. took
// says that launchctl ended with status 0, which only the words of a failure
// use. It never loads the job again. The row is the last one read.
func (x *exec) stopWaited(h *held, took bool) (Row, launchd.Waited) {
	var last Row
	seen := func(context.Context) launchd.Seen {
		row, ok := x.readBack(h)
		last = row
		switch {
		case !ok || row.Loaded == Unknown:
			return launchd.SeenUnknown
		case row.Loaded == No:
			return launchd.SeenGone
		}
		return launchd.SeenListed
	}
	w := launchd.StopWaiter().Gone(x.ctx, seen)
	return last, w
}

// Disable switches off one launch agent of the person, as design 5.2 says: the
// override is written, then the program is stopped now when launchd has it
// loaded from the row's plist, and the state is read again. It takes the id of
// a snapshot the engine took and the id of one row of it, never a path, a label
// or a domain. With dryRun it makes every check and every read, runs nothing,
// moves nothing and writes no line, and reports what would be done in order.
//
// An error means no outcome could be told: the row is not in the snapshot, the
// context ended before anything ran, or there is no log. An error that wraps
// ErrLog comes with a Result: with the line "asked" nothing was run; with the
// outcome line the Result is the outcome and its Detail says so.
func Disable(ctx context.Context, l Logger, snapshotID, rowID string, dryRun bool) (Result, error) {
	return runAction(ctx, l, snapshotID, rowID, disableSpec, dryRun)
}

// Enable switches on one launch agent of the person, as design 5.3 says: the
// override is written, then the plist is loaded when launchd does not have it,
// and the state is read again. The arguments and the result are those of
// Disable.
func Enable(ctx context.Context, l Logger, snapshotID, rowID string, dryRun bool) (Result, error) {
	return runAction(ctx, l, snapshotID, rowID, enableSpec, dryRun)
}

// notOffered says in words who can change a row that the action is not
// offered for.
func notOffered(r Row, what string) string {
	switch r.Change {
	case ChangeAdministrator:
		return "an administrator changes this item, not you: " + what
	case ChangeSystemSettings:
		return "change it in System Settings, General, Login Items: " + what
	case ChangeWithApp:
		return "it goes with its app: " + what
	case ChangeNobody:
		return "macOS offers no way to change it: " + what
	}
	return what
}

// ownAgent says why an action on a launch agent of the person's own domain is
// not offered for the row, or "".
func ownAgent(r Row) string {
	if r.Kind == KindAgent && (r.Scope == ScopeUser || r.Scope == ScopeAllUsers) && r.Change == ChangeYou {
		return ""
	}
	return notOffered(r, "this action is for a launch agent that runs for you")
}

// base fills the part of a result that names the row.
func base(res *Result, r Row, action string, dry bool) {
	res.Action, res.DryRun = action, dry
	res.Label, res.Kind, res.Scope, res.Plist = r.Label, r.Kind, r.Scope, r.Plist
	res.App, res.AppName, res.Program, res.Script = r.App, r.AppName, r.Program, r.Script
}

// record turns a result into a line of the log in the given state.
func record(res Result, state records.StartupState) records.StartupRecord {
	line := records.StartupRecord{
		Action: res.Action, State: state, Label: res.Label, ItemKind: res.Kind, Scope: res.Scope,
		Plist: res.Plist, App: res.App, Runs: res.Runs, Reason: res.Reason, Detail: res.Detail,
	}
	placeInLine(&line, res)
	return line
}

// finish writes the outcome line of a result that is not a dry run.
func finish(l Logger, res Result) (Result, error) {
	if res.DryRun {
		return res, nil
	}
	if err := l.AppendStartup(record(res, records.StartupState(res.State))); err != nil {
		note := "the operations log could not be written: " + err.Error()
		if res.Detail != "" {
			res.Detail = Sentences(res.Detail, "The operations log could not be written: "+err.Error())
		} else {
			res.Detail = note
		}
		return res, fmt.Errorf("%w: %v", ErrLog, err)
	}
	return res, nil
}

func runAction(ctx context.Context, l Logger, snapshotID, rowID string, sp *actionSpec, dry bool) (Result, error) {
	if l == nil && !dry {
		return Result{}, errors.New("startup: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	snap, ok := Find(snapshotID)
	if age := keepClock().Sub(snapTaken(snap)); !ok || age > keepFor || age < -5*time.Second {
		return Result{Action: sp.name, State: ResultRefused, Reason: ReasonChanged, DryRun: dry,
			Detail: "the list is unknown or out of date: look again"}, nil
	}
	var row *Row
	for i := range snap.Rows {
		if snap.Rows[i].ID == rowID {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil {
		return Result{}, fmt.Errorf("%w: %q", ErrNoRow, rowID)
	}
	var res Result
	base(&res, *row, sp.name, dry)
	refuse := func(reason, detail string) (Result, error) {
		res.State, res.Reason, res.Detail = ResultRefused, reason, detail
		return finish(l, res)
	}
	key := actedKey(snapshotID, rowID)
	if why := sp.offered(*row); why != "" {
		return refuse(ReasonNotOffered, why)
	}
	if row.WhyNot != "" {
		return refuse(row.WhyNot, "locked: "+row.WhyNot)
	}
	if dry {
		if wasActed(key) {
			return refuse(ReasonChanged, "this item was already acted on in this list: look again")
		}
	} else if !reserve(key) {
		return refuse(ReasonChanged, "this item was already acted on in this list: look again")
	}
	if !dry {
		actMu.Lock()
		defer actMu.Unlock()
	}
	ran := false
	defer func() {
		if !ran && !dry {
			release(key)
		}
	}()
	if row.Plist != "" && !plistFresh(row.Plist, snap.seq) {
		return refuse(ReasonChanged, "this item was acted on through a later list: look again")
	}

	h, rf, err := freshen(ctx, *row)
	if err != nil {
		return Result{}, err
	}
	if rf != nil {
		return refuse(rf.reason, rf.detail)
	}
	defer h.close()
	if rf = sp.check(h); rf != nil {
		return refuse(rf.reason, rf.detail)
	}
	if dry {
		res.State, res.Detail = ResultDone, "dry run: nothing was changed"
		res.Would = sp.steps(h)
		return res, nil
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	// The line "asked" goes first. If it cannot be written, nothing is run.
	if aerr := l.AppendStartup(record(res, records.StartupAsked)); aerr != nil {
		res.State, res.Reason = ResultFailed, ReasonLogFailed
		res.Detail = "the operations log could not be written, so nothing was run: " + aerr.Error()
		return res, fmt.Errorf("%w: %v", ErrLog, aerr)
	}
	ran = true
	markPlist(row.Plist)
	x := &exec{ctx: ctx, uid: h.uid, row: *row, res: &res}
	sp.do(x, h)
	res.Runs = x.runs
	return finish(l, res)
}

// snapTaken is the time a snapshot was taken; a missing snapshot has none, so
// it is as old as can be.
func snapTaken(s *Snapshot) time.Time {
	if s == nil || s.Taken.IsZero() {
		return time.Time{}
	}
	return s.Taken
}

var disableSpec = &actionSpec{
	name:    ActionOff,
	offered: ownAgent,
	check:   func(*held) *refusal { return nil },
	steps: func(h *held) []string {
		out := []string{stepLine(changeDisable, h, "")}
		if h.row.Loaded == Yes {
			out = append(out, stepLine(changeBootout, h, "")+" (stops "+programOf(h.row)+")")
		}
		return append(out, "read the state of launchd again")
	},
	do: doDisable,
}

var enableSpec = &actionSpec{
	name:    ActionOn,
	offered: ownAgent,
	check:   func(*held) *refusal { return nil },
	steps: func(h *held) []string {
		out := []string{stepLine(changeEnable, h, "")}
		if h.row.Loaded == No {
			out = append(out, stepLine(changeBootstrap, h, h.row.Plist))
		}
		return append(out, "read the state of launchd again")
	},
	do: doEnable,
}

// stepLine is the line of one form for a dry run.
func stepLine(f changeForm, h *held, plist string) string {
	args, err := changeArgs(f, h.uid, h.row.Label, plist)
	if err != nil {
		return "(a form that cannot be built)"
	}
	return "launchctl " + formLine(args)
}

func programOf(r Row) string {
	switch {
	case r.Script != "":
		return r.Program + " " + r.Script
	case r.Program != "":
		return r.Program
	}
	return "its program"
}

// unread says that a form did not end well and the state could not be read
// back, so nothing is claimed about it.
func (x *exec) unread(what string) {
	x.fail(ReasonUnverified, Sentences(what, "The state of launchd could not be read, so it is not known what was changed"))
}

func doDisable(x *exec, h *held) {
	if !x.run(changeDisable, "") {
		// Whatever the form did is read, not assumed.
		row, ok := x.readBack(h)
		switch {
		case !ok || row.Enabled == Unknown:
			x.unread("launchctl did not end well")
			return
		case row.Enabled != Off:
			x.fail(ReasonDisableFailed, "launchctl did not end well, and launchd does not show it as switched off")
			return
		}
	}
	if h.row.Loaded == Yes {
		took := x.run(changeBootout, "")
		row, w := x.stopWaited(h, took)
		switch w {
		case launchd.WaitGone:
		case launchd.WaitCancelled:
			x.fail(ReasonUnverified, "launchd was asked to stop the job, and it is not known whether it stopped")
			return
		case launchd.WaitUnknown:
			if took {
				x.unread("launchd took the request to stop the job")
			} else {
				x.unread("launchctl did not end well when it stopped the job")
			}
			return
		default:
			detail := "it is off from the next login, and launchd still has it loaded"
			if took {
				detail = "launchd was asked to stop it and still lists it. It is off from the next login"
			}
			if row.Running == Yes {
				detail = "it is off from the next login, and it is still running now"
				if took {
					detail = "launchd was asked to stop it and still lists it, and it is still running now. It is off from the next login"
				}
			}
			x.fail(ReasonStopFailed, detail)
			return
		}
	}
	row, ok := x.readBack(h)
	switch {
	case !ok || row.Enabled == Unknown || row.Loaded == Unknown:
		x.fail(ReasonUnverified, "the commands ended well, and the state could not be read back to say so")
	case row.Enabled != Off:
		x.fail(ReasonDisableFailed, "launchd does not show it as switched off")
	case row.Loaded != No:
		x.fail(ReasonStopFailed, "it is off from the next login, and launchd still has it loaded")
	default:
		x.res.State = ResultDone
		x.res.Detail = "switched off, and stopped now"
		if h.row.Loaded != Yes {
			x.res.Detail = "switched off; it was not running"
		}
		if h.row.Scope == ScopeAllUsers {
			x.res.Detail = Sentences(x.res.Detail, "It stays on for the other users of this Mac")
		}
	}
}

func doEnable(x *exec, h *held) {
	if !x.run(changeEnable, "") {
		row, ok := x.readBack(h)
		switch {
		case !ok || row.Enabled == Unknown:
			x.unread("launchctl did not end well")
			return
		case row.Enabled != On:
			x.fail(ReasonEnableFailed, "launchctl did not end well, and launchd does not show it as switched on")
			return
		}
	}
	if h.row.Loaded == No {
		if why := h.plistStill(x.row); why != "" {
			x.fail(ReasonChanged, Sentences(why, "It is switched on and was not loaded"))
			return
		}
		if !x.run(changeBootstrap, x.row.Plist) {
			row, ok := x.readBack(h)
			switch {
			case !ok || row.Loaded == Unknown:
				x.unread("launchctl did not end well when it loaded the job")
				return
			case row.Loaded != Yes:
				x.fail(ReasonLoadFailed, "it is switched on from the next login, and it could not be loaded now")
				return
			}
		}
	}
	row, ok := x.readBack(h)
	switch {
	case !ok || row.Enabled == Unknown || row.Loaded == Unknown:
		x.fail(ReasonUnverified, "the commands ended well, and the state could not be read back to say so")
	case row.Enabled != On:
		x.fail(ReasonEnableFailed, "launchd does not show it as switched on")
	case row.Loaded != Yes || (row.LoadedFrom != "" && !samePath(row.LoadedFrom, x.row.Plist)):
		x.fail(ReasonLoadFailed, "it is switched on from the next login, and launchd does not have it loaded from this plist")
	default:
		x.res.State = ResultDone
		x.res.Detail = "switched on, and loaded now"
		if h.row.Loaded == Yes {
			x.res.Detail = "switched on; it was already loaded"
		}
	}
}
