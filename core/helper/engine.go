package helper

import (
	"context"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// ScanOut is what a finished scan leaves: the session id and its summaries.
type ScanOut struct {
	Session string
	Groups  []scanner.GroupSummary
	Notes   []scanner.RuleNote
}

// Engine is what the handler needs of the root engine. *engine.RootEngine
// satisfies it through Adapt; a test uses a fake. Every call names the person,
// who the handler made from the peer, and every id is one the engine made.
type Engine interface {
	Scan(ctx context.Context, p root.Person, modules []string, emit func(scanner.Item)) (ScanOut, error)
	Plan(ctx context.Context, p root.Person, session string, items []string, confirmed map[string]bool) (*engine.RootPlan, error)
	Execute(ctx context.Context, p root.Person, planID string, dryRun bool, digest string, emit func(executor.Result)) (engine.RootRun, error)
	Moves(p root.Person) ([]root.MoveInfo, error)
	Restore(ctx context.Context, p root.Person, id string, dryRun bool, confirm string) (root.Result, error)
	Finish(ctx context.Context, p root.Person, id string, dryRun bool, confirm string) (root.Result, error)
	// Free empties the file cache for the person. An error with an empty result
	// means nothing ran (busy, no person, not an administrator); a result says
	// how the command ended, a failed one included.
	Free(ctx context.Context, p root.Person) (memory.FreeResult, error)
	// StartupSnapshot reads the two system folders for the person and keeps the
	// reading; StartupChange makes one change of a row of a snapshot of the
	// person (root.StartupKeeper).
	StartupSnapshot(ctx context.Context, p root.Person) (root.StartupView, error)
	StartupChange(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error)
	// WifiForget forgets the named networks of the Wi-Fi device
	// (root.WifiForgetFor). An error with an empty result means nothing ran.
	WifiForget(ctx context.Context, p root.Person, device string, names []string) (root.WifiResult, error)
	// MaintenanceRun runs the task dns or spotlight (root.MaintenanceFor).
	MaintenanceRun(ctx context.Context, p root.Person, task string) (root.MaintenanceResult, error)
	// SnapshotsDelete deletes the local snapshots of the dates
	// (root.SnapshotsDeleteFor).
	SnapshotsDelete(ctx context.Context, p root.Person, dates []string) (root.SnapshotsResult, error)
	// BTMReset resets macOS's background items list for the person
	// (root.BTMResetFor). An error with an empty result means nothing ran.
	BTMReset(ctx context.Context, p root.Person, dryRun bool) (root.Result, error)
	// ProtectScan, ProtectPlan and ProtectExecute are the Protection scan as
	// root, a root plan of picked findings and its run (engine/rootprotect.go).
	ProtectScan(ctx context.Context, p root.Person, keep scan.Ignorer, progress func(scan.Progress)) (string, scan.Result, error)
	ProtectFile(ctx context.Context, p root.Person, path string) (string, scan.Result, error)
	ProtectPlan(ctx context.Context, p root.Person, session string, items []string) (*act.Plan, error)
	ProtectExecute(ctx context.Context, p root.Person, planID string, dryRun bool, digest string) ([]act.Result, error)
	// ProtectQuarantine lists the helper's quarantine, read only. ProtectRestore
	// puts one entry back by its id (engine/rootprotect.go).
	ProtectQuarantine(ctx context.Context, p root.Person) ([]act.ListEntry, error)
	ProtectRestore(ctx context.Context, p root.Person, id string, dryRun bool) (act.RestoreResult, error)
	// NetSnapshot reads the connections of every process (netview.TakeAll):
	// no country, no host name, no notes. It changes nothing.
	NetSnapshot(ctx context.Context, p root.Person) (netview.Report, error)
	// Prune drops the sessions and plans that are past their time.
	Prune()
}

// Adapt makes the real root engine an Engine.
func Adapt(e *engine.RootEngine) Engine { return adapter{e} }

type adapter struct{ e *engine.RootEngine }

func (a adapter) Scan(ctx context.Context, p root.Person, modules []string, emit func(scanner.Item)) (ScanOut, error) {
	s, err := a.e.Scan(ctx, p, modules, emit)
	if s == nil {
		return ScanOut{}, err
	}
	return ScanOut{Session: s.ID(), Groups: s.Groups(), Notes: s.Notes()}, err
}

func (a adapter) Plan(ctx context.Context, p root.Person, session string, items []string, confirmed map[string]bool) (*engine.RootPlan, error) {
	return a.e.Plan(ctx, p, plan.Request{Session: session, Items: items, Confirmed: confirmed})
}

func (a adapter) Execute(ctx context.Context, p root.Person, planID string, dryRun bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
	var conf *engine.RootConfirm
	if digest != "" {
		conf = &engine.RootConfirm{Digest: digest}
	}
	return a.e.Execute(ctx, p, planID, dryRun, conf, emit)
}

func (a adapter) Moves(p root.Person) ([]root.MoveInfo, error) { return a.e.Moves(p) }

func (a adapter) Restore(ctx context.Context, p root.Person, id string, dryRun bool, confirm string) (root.Result, error) {
	return a.e.Restore(ctx, p, id, engine.RestoreOptions{DryRun: dryRun, Confirmed: confirm})
}

func (a adapter) Finish(ctx context.Context, p root.Person, id string, dryRun bool, confirm string) (root.Result, error) {
	return a.e.Finish(ctx, p, id, engine.RestoreOptions{DryRun: dryRun, Confirmed: confirm})
}

// Free runs the root engine's Free for real (the protocol has no dry run for
// it). A refusal at the gate has no figures of the command; it becomes a result
// of the same shape with exit -1. Whenever the engine gave a state, the state is
// the answer and the error (a line of the log that could not be written, which
// the detail already says) is not returned; with no state, the error is.
func (a adapter) Free(ctx context.Context, p root.Person) (memory.FreeResult, error) {
	res, err := a.e.Free(ctx, p, false)
	out := memory.FreeResult{State: res.State, Reason: res.Reason, Detail: res.Detail, Exit: -1}
	if res.Free != nil {
		out = *res.Free
	}
	if out.State != "" {
		return out, nil
	}
	return out, err
}

func (a adapter) StartupSnapshot(ctx context.Context, p root.Person) (root.StartupView, error) {
	return a.e.StartupSnapshot(ctx, p)
}

func (a adapter) StartupChange(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
	return a.e.StartupChange(ctx, p, req)
}

func (a adapter) WifiForget(ctx context.Context, p root.Person, device string, names []string) (root.WifiResult, error) {
	return a.e.WifiForget(ctx, p, device, names)
}

func (a adapter) MaintenanceRun(ctx context.Context, p root.Person, task string) (root.MaintenanceResult, error) {
	return a.e.MaintenanceRun(ctx, p, task)
}

func (a adapter) SnapshotsDelete(ctx context.Context, p root.Person, dates []string) (root.SnapshotsResult, error) {
	return a.e.SnapshotsDelete(ctx, p, dates)
}

func (a adapter) BTMReset(ctx context.Context, p root.Person, dryRun bool) (root.Result, error) {
	return a.e.BTMReset(ctx, p, dryRun)
}

func (a adapter) ProtectFile(ctx context.Context, p root.Person, path string) (string, scan.Result, error) {
	return a.e.ProtectFile(ctx, p, path)
}

func (a adapter) ProtectScan(ctx context.Context, p root.Person, keep scan.Ignorer, progress func(scan.Progress)) (string, scan.Result, error) {
	return a.e.ProtectScan(ctx, p, keep, progress)
}

func (a adapter) ProtectPlan(ctx context.Context, p root.Person, session string, items []string) (*act.Plan, error) {
	return a.e.ProtectPlan(ctx, p, session, items)
}

func (a adapter) ProtectExecute(ctx context.Context, p root.Person, planID string, dryRun bool, digest string) ([]act.Result, error) {
	return a.e.ProtectExecute(ctx, p, planID, dryRun, digest)
}

func (a adapter) ProtectQuarantine(ctx context.Context, p root.Person) ([]act.ListEntry, error) {
	return a.e.ProtectQuarantine(ctx, p)
}

func (a adapter) ProtectRestore(ctx context.Context, p root.Person, id string, dryRun bool) (act.RestoreResult, error) {
	return a.e.ProtectRestore(ctx, p, id, dryRun)
}

func (a adapter) NetSnapshot(ctx context.Context, p root.Person) (netview.Report, error) {
	return a.e.NetSnapshot(ctx, p)
}

func (a adapter) Prune() { a.e.Prune() }

// Records is root's log, for the program: the handler does not ask for it.
func (a adapter) Records() *records.Store { return a.e.Records() }
