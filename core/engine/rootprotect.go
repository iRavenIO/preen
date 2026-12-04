package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/root"
)

// The root half of Protection (design phase 2, section 10): the helper scans as
// root for the person, makes a plan of the findings the person's engine leaves
// to it, and runs it through the root mover and the Startup module's switch.
// Every id is one this engine made; no path, pid or label comes from a caller.

// protectScan is the Protection scan; a test replaces it.
var protectScan = scan.Scan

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
	old := func(t time.Time, ttl time.Duration) bool { age := now.Sub(t); return age < 0 || age > ttl }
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
// person's home and the system's places. The person's keep list is not applied
// here: the window shows what root found. The session is the person's; a person
// keeps at most two, the oldest goes first.
func (e *RootEngine) ProtectScan(ctx context.Context, p root.Person, progress func(scan.Progress)) (string, scan.Result, error) {
	if err := e.authorize(p); err != nil {
		return "", scan.Result{}, err
	}
	home, err := personHome(p)
	if err != nil {
		return "", scan.Result{}, err
	}
	res, err := protectScan(ctx, scan.Options{Home: home, Progress: progress})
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
	pl, err := act.BuildRootPlan(ps.res, act.RootOptions{Home: home, PersonUID: p.UID(), Picks: items})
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
	m, err := e.moverFor(p)
	if err != nil {
		return nil, err
	}
	ops := &rootProtectOps{e: e, p: p, m: m}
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

// rootProtectOps are the root actions of a Protection run: the root mover of
// the person for a move, the Startup module's own switch for a job.
type rootProtectOps struct {
	e *RootEngine
	p root.Person
	m *root.Mover
}

// TurnOff switches the system job off as the Startup screen does: a fresh
// reading of the two system folders, the row of this plist and label, and its
// disable action. A job the Startup module does not offer to switch off is
// refused, unless it is off and not loaded already.
func (o *rootProtectOps) TurnOff(ctx context.Context, label, plist string, dry bool) error {
	snap, err := o.e.startup.Snapshot(ctx, o.p)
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
	if row == nil {
		return errors.New("The job is not in the list of the system's launch jobs.")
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
	r, err := o.e.startup.Change(ctx, o.p, root.StartupChangeRequest{Snapshot: snap.ID, Row: row.ID, Action: root.StartupDisable,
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

// Move moves one item into the person's Trash with the root mover: MoveBundle
// for an app, with the app's id read as the uninstall reads it, Move for the
// rest. The owner is any: a Protection finding is judged by what it is, not by
// who owns it.
func (o *rootProtectOps) Move(ctx context.Context, mv act.RootMove) (string, error) {
	id := root.Identity{Dev: mv.Ident.Dev, Ino: mv.Ident.Ino, Type: mv.Ident.Type, Birth: time.Unix(mv.Ident.BirthSec, mv.Ident.BirthNsec)}
	var mr root.MoveResult
	var err error
	if mv.Bundle {
		home, herr := personHome(o.p)
		if herr != nil {
			return "", errors.New("The home folder could not be read.")
		}
		facts, ferr := apps.InspectBundleAs(mv.Path, apps.Subject{Home: home, UID: o.p.UID(), GIDs: []uint32{o.p.GID()}})
		if ferr != nil {
			return "", errors.New("The app could not be read again.")
		}
		mr, err = o.m.MoveBundle(ctx, root.BundleRequest{Path: mv.Path, Identity: id, App: facts.ID, AppIdentity: id,
			ExpectedOwners: []string{"any"}, DryRun: mv.DryRun})
	} else {
		mr, err = o.m.Move(ctx, root.MoveRequest{Path: mv.Path, Identity: id, ExpectedOwners: []string{"any"}, DryRun: mv.DryRun})
	}
	if err != nil {
		return "", errors.New(moveWords(err))
	}
	return mr.ID, nil
}

// moveWords says in plain words why the root mover refused a move.
func moveWords(err error) string {
	var me *root.MoveError
	if !errors.As(err, &me) {
		if errors.Is(err, root.ErrBusy) {
			return "Another clean is running. Nothing was moved."
		}
		return "It could not be moved, so it stays where it is."
	}
	switch me.Reason {
	case root.ReasonBadPath, root.ReasonWrongFolder:
		return "The helper does not move items from this place."
	case root.ReasonLink:
		return "A link is in the way, so nothing was followed or moved."
	case root.ReasonChanged, root.ReasonGone:
		return "It changed or went away after the scan, so nothing was moved."
	case root.ReasonApple:
		return "Apple's own items are never removed."
	case root.ReasonPreen:
		return "Preen never removes itself."
	case root.ReasonNoTrash:
		return "The Trash could not be used, so nothing was moved."
	case root.ReasonOtherVolume:
		return "It is on another disk than the Trash, so nothing was moved."
	case root.ReasonCancelled:
		return "The run was stopped before this one."
	}
	if me.Detail != "" {
		return me.Detail
	}
	return "It could not be moved, so it stays where it is."
}
