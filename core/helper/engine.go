package helper

import (
	"context"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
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
