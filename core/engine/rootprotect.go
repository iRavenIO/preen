package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The root half of Protection: the helper scans as
// root for the person, makes a plan of the findings the person's engine leaves
// to it, and runs it through the root mover and the Startup module's switch.
// Every id is one this engine made; no path, pid or label comes from a caller.

// protectScan is the Protection scan; a test replaces it.
var protectScan = scan.Scan

// protectScanFile is the scan of one file; a test replaces it.
var protectScanFile = scan.ScanFile

// maxProtectSessions is how many Protection scans a person keeps at once.
const maxProtectSessions = 2

type protectSession struct {
	uid  uint32
	made time.Time
	res  scan.Result
}

type protectPlan struct {
	uid  uint32
	made time.Time
	plan *act.Plan
}

// protectState holds the Protection scans and plans of every person.
type protectState struct {
	sessions map[string]*protectSession
	order    []string
	plans    map[string]*protectPlan
}

// protectLocked is the engine's Protection state; e.mu is held.
func (e *RootEngine) protectLocked() *protectState {
	if e.protect == nil {
		e.protect = &protectState{sessions: map[string]*protectSession{}, plans: map[string]*protectPlan{}}
	}
	return e.protect
}

// pruneProtect drops the Protection scans and plans past their time. Prune
// calls it with e.mu held.
func (e *RootEngine) pruneProtectLocked(now time.Time) {
	s := e.protectLocked()
	old := func(t time.Time, ttl time.Duration) bool { return wallclock.Stale(now, t, ttl) }
	keep := s.order[:0]
	for _, id := range s.order {
		if ps, ok := s.sessions[id]; ok && !old(ps.made, plan.ScanTTL) {
			keep = append(keep, id)
			continue
		}
		delete(s.sessions, id)
	}
	s.order = keep
	for id, pp := range s.plans {
		if old(pp.made, act.PlanLife) {
			delete(s.plans, id)
		}
	}
}

// ProtectScan runs the Protection scan as root for the person, over the
// person's home and the system's places. kept is the person's keep list as data
// the request carried (nil for none): a finding on it is not reported, and the
// result counts it as kept. The session is the person's; a person keeps at most
// two, the oldest goes first.
func (e *RootEngine) ProtectScan(ctx context.Context, p root.Person, kept scan.Ignorer, progress func(scan.Progress)) (string, scan.Result, error) {
	return e.protectSession(ctx, p, kept, progress, protectScan)
}

// ProtectFile is ProtectScan about one file, judged again as root: the session
// is planned and run like any other.
func (e *RootEngine) ProtectFile(ctx context.Context, p root.Person, path string) (string, scan.Result, error) {
	return e.protectSession(ctx, p, nil, nil, func(ctx context.Context, o scan.Options) (scan.Result, error) {
		return protectScanFile(ctx, o, path)
	})
}

// protectSession runs one scan for the person and keeps its result.
func (e *RootEngine) protectSession(ctx context.Context, p root.Person, kept scan.Ignorer, progress func(scan.Progress), run func(context.Context, scan.Options) (scan.Result, error)) (string, scan.Result, error) {
	if err := e.authorize(p); err != nil {
		return "", scan.Result{}, err
	}
	home, err := personHome(p)
	if err != nil {
		return "", scan.Result{}, err
	}
	o := scan.Options{Home: home, Version: e.version, Progress: progress}
	if kept != nil {
		o.Ignore = kept
	}
	res, err := run(ctx, o)
	if err != nil {
		return "", scan.Result{}, err
	}
	id, err := protectID()
	if err != nil {
		return "", scan.Result{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.protectLocked()
	var mine []string
	for _, sid := range s.order {
		if ps, ok := s.sessions[sid]; ok && ps.uid == p.UID() {
			mine = append(mine, sid)
		}
	}
	for len(mine) >= maxProtectSessions {
		delete(s.sessions, mine[0])
		mine = mine[1:]
	}
	keep := s.order[:0]
	for _, sid := range s.order {
		if _, ok := s.sessions[sid]; ok {
			keep = append(keep, sid)
		}
	}
	s.order = append(keep, id)
	s.sessions[id] = &protectSession{uid: p.UID(), made: e.now(), res: res}
	return id, res, nil
}

// ProtectPlan makes a root plan of the picked findings of the person's own
// session. A session of another person is unknown.
func (e *RootEngine) ProtectPlan(ctx context.Context, p root.Person, session string, items []string) (*act.Plan, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	ps, ok := e.protectLocked().sessions[session]
	e.mu.Unlock()
	if !ok || ps.uid != p.UID() {
		return nil, plan.ErrUnknownSession
	}
	home, err := personHome(p)
	if err != nil {
		return nil, err
	}
	pl, err := act.BuildRootPlan(ps.res, act.RootOptions{Home: home, PersonUID: p.UID(), ClientPID: p.ClientPID(), Picks: items})
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.protectLocked().plans[pl.ID] = &protectPlan{uid: p.UID(), made: e.now(), plan: pl}
	e.mu.Unlock()
	return pl, nil
}

// ProtectExecute runs the person's root plan once. A real run needs the digest
// of the plan; a wrong one runs nothing and leaves the plan as it was. A plan of
// another person is unknown. The engine is busy while it runs.
func (e *RootEngine) ProtectExecute(ctx context.Context, p root.Person, planID string, dryRun bool, digest string) ([]act.Result, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	e.mu.Lock()
	pp, ok := e.protectLocked().plans[planID]
	e.mu.Unlock()
	if !ok || pp.uid != p.UID() {
		return nil, plan.ErrUnknownPlan
	}
	if !dryRun && (digest == "" || digest != pp.plan.Digest) {
		return nil, fmt.Errorf("%w (the Protection plan)", ErrRootConfirmMismatch)
	}
	release, err := e.reserve()
	if err != nil {
		return nil, err
	}
	defer release()
	ops := &rootProtectOps{e: e, p: p}
	o := act.RunOptions{Apply: !dryRun}
	if !dryRun {
		o.Log = e.store
	}
	res, err := act.ExecuteRoot(ctx, pp.plan, ops, o)
	if err == nil || errors.Is(err, act.ErrUsed) {
		e.mu.Lock()
		delete(e.protectLocked().plans, planID)
		e.mu.Unlock()
	}
	return res, err
}

// ProtectQuarantine lists the helper's quarantine. It only reads, and it reads
// one folder the engine names itself. Nothing comes from the caller but the
// person, who must be allowed to use the root engine.
func (e *RootEngine) ProtectQuarantine(ctx context.Context, p root.Person) ([]act.ListEntry, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return act.ListRoot()
}

// ProtectRestore puts one entry of the helper's quarantine back. The entry is
// named by its id; the engine checks the id against its own record and the
// place against the record and the root rules (act.RestoreRoot). The engine is
// busy while it runs, so a Protection run and a restore never overlap.
func (e *RootEngine) ProtectRestore(ctx context.Context, p root.Person, id string, dryRun bool) (act.RestoreResult, error) {
	if err := e.authorize(p); err != nil {
		return act.RestoreResult{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return act.RestoreResult{}, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return act.RestoreResult{}, err
	}
	return act.RestoreRoot(id, !dryRun)
}

// personHome is the person's home folder as the file system has it: below the
// system root (the same place in a release build), links resolved.
func personHome(p root.Person) (string, error) {
	phys, err := paths.SystemPath(p.Home())
	if err == nil {
		phys, err = filepath.EvalSymlinks(phys)
	}
	if err != nil {
		return "", fmt.Errorf("the home folder of the person cannot be resolved: %w", err)
	}
	return phys, nil
}

func protectID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// rootProtectOps is the root action of a Protection run that is not a move: the
// Startup module's own switch for a job. A move goes into the helper's
// quarantine, inside the act package.
type rootProtectOps struct {
	e *RootEngine
	p root.Person

	// The readings and the change of the Startup module. A test replaces them;
	// nil means the engine's own.
	snapshot func(ctx context.Context, p root.Person) (root.StartupView, error)
	change   func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error)
	// stop is the Startup module's stop of one agent.
	stop func(ctx context.Context, p root.Person, snapshot, row string, dry bool) (root.StartupResult, error)
	// same says whether a job's file is still the object of the plan.
	same func(path string, ident act.Ident) bool
}

// TurnOff switches the system job off as the Startup screen does. The reading of
// the two system folders is taken now, at the moment of the change, and the row
// is found by the job's plist path and label, never by a position or an id of an
// older reading. The plist must still be the object the plan described (same
// device, inode, birth, size and time); a job that changed or is gone is refused
// with act.ErrChangedSinceScan and nothing is changed. An agent of
// /Library/LaunchAgents is not switched off (that is the person's own switch):
// it is stopped, and its plist stays. A daemon the Startup module
// does not offer to switch off is refused, unless it is off and not loaded
// already.
func (o *rootProtectOps) TurnOff(ctx context.Context, label, plist string, ident act.Ident, dry bool) error {
	snapshot, change, same := o.snapshot, o.change, o.same
	if snapshot == nil {
		snapshot = o.e.startup.Snapshot
	}
	if change == nil {
		change = o.e.startup.Change
	}
	if same == nil {
		same = act.SameJobFile
	}
	snap, err := snapshot(ctx, o.p)
	if err != nil {
		return errors.New("The system's launch jobs could not be read.")
	}
	var row *root.StartupRow
	for i := range snap.Rows {
		if snap.Rows[i].Plist == plist && snap.Rows[i].Label == label {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil || !same(plist, ident) {
		return act.ErrChangedSinceScan
	}
	if row.Kind == "agent" && filepath.Dir(plist) == "/Library/LaunchAgents" {
		return o.stopAgent(ctx, snap.ID, row.ID, plist, dry)
	}
	offered := false
	for _, a := range row.Actions {
		if a == root.StartupDisable {
			offered = true
		}
	}
	if !offered {
		if row.Enabled == "off" && row.Loaded == "no" {
			return nil
		}
		why := "Preen cannot switch this job off here."
		if row.WhyNot != "" {
			why = "Preen cannot switch this job off here: " + row.WhyNot
		}
		return errors.New(why)
	}
	r, err := change(ctx, o.p, root.StartupChangeRequest{Snapshot: snap.ID, Row: row.ID, Action: root.StartupDisable,
		Confirm: snap.ID + "/" + row.ID, DryRun: dry})
	if err != nil {
		return errors.New("The job could not be switched off.")
	}
	if r.State == root.StateRefused || r.State == root.StateFailed {
		if r.Detail != "" {
			return errors.New(r.Detail)
		}
		return errors.New("The job could not be switched off.")
	}
	return nil
}

// stopAgent stops the agent of a row. Whatever is not a clear yes refuses the
// item, so that nothing of it is moved.
func (o *rootProtectOps) stopAgent(ctx context.Context, snapshot, row, plist string, dry bool) error {
	stop := o.stop
	if stop == nil {
		stop = o.e.startup.StopAgent
	}
	r, err := stop(ctx, o.p, snapshot, row, dry)
	switch {
	case err == nil && (r.State == root.StateDone || r.State == root.StateWould):
		return nil
	case err == nil && r.State == root.StateRefused && r.Reason == root.ReasonApple:
		// A locked row is never acted on (Startup design, section 6), so the
		// line says what the person can do.
		return errors.New("Its startup item is locked as Apple's, by its name or its program, and Preen never stops those. " +
			"Switch it off in System Settings, General, Login Items & Extensions, or move " + plist +
			" to the Trash in the Finder. Then log out, log in and scan again.")
	case err == nil && r.Detail != "":
		return errors.New("Preen cannot stop it: " + r.Detail + ".")
	}
	return errors.New("Preen cannot stop it.")
}
