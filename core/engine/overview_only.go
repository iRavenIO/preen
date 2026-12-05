package engine

import (
	"errors"
	"fmt"
	"time"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// ErrOverviewOnly means the fields "only" and "base" of an Overview do not go
// together, or "only" names a step twice or a step the Overview does not have
// (design section 22). Nothing is scanned.
var ErrOverviewOnly = errors.New("engine: bad request")

// checkOnlyShape applies rule 1 of design section 22 to the options. ids are
// the Overview's steps.
func checkOnlyShape(opts OverviewOptions, ids []string) error {
	switch {
	case opts.Only == nil && opts.Base == "":
		return nil
	case opts.Only != nil && opts.Base == "":
		return fmt.Errorf("%w: \"only\" needs \"base\"", ErrOverviewOnly)
	case opts.Only == nil:
		return fmt.Errorf("%w: \"base\" needs \"only\"", ErrOverviewOnly)
	case len(opts.Skip) > 0:
		return fmt.Errorf("%w: \"only\" cannot go with \"skip\"", ErrOverviewOnly)
	case len(opts.Only) == 0:
		return fmt.Errorf("%w: \"only\" names no step", ErrOverviewOnly)
	}
	known := map[string]bool{}
	for _, id := range ids {
		known[id] = true
	}
	seen := map[string]bool{}
	for _, id := range opts.Only {
		if !known[id] {
			return fmt.Errorf("%w: \"only\" names %q, which is not a step of the Overview", ErrOverviewOnly, id)
		}
		if seen[id] {
			return fmt.Errorf("%w: \"only\" names %q twice", ErrOverviewOnly, id)
		}
		seen[id] = true
	}
	return nil
}

// overviewBase finds a session a plan of the Overview could be made from, with
// the errors PlanOverview gives: unknown, not made by an Overview, not
// finished, or too old.
func (e *Engine) overviewBase(id string) (*scanner.Session, ovSession, error) {
	sess, ok := e.sessions.Get(id)
	if !ok {
		return nil, ovSession{}, plan.ErrUnknownSession
	}
	e.ov.mu.Lock()
	ovs, isOv := e.ov.sessions[id]
	e.ov.mu.Unlock()
	if !isOv {
		return nil, ovSession{}, ErrNotOverviewSession
	}
	if st := sess.State(); st != scanner.Finished {
		return nil, ovSession{}, fmt.Errorf("%w (scan is %s)", plan.ErrScanNotFinished, st)
	}
	if age := e.now().Sub(sess.EndedAt()); age < 0 || age > plan.ScanTTL {
		return nil, ovSession{}, fmt.Errorf("%w (ended %s ago, limit %s)", plan.ErrScanExpired, age.Round(time.Second), plan.ScanTTL)
	}
	return sess, ovs, nil
}

// CheckOverviewOnly checks the fields "only" and "base" of an Overview request
// as the Overview itself will (rules 1 and 2 of design section 22), so that a
// caller can refuse the request before it starts anything. Options without
// them pass.
func (e *Engine) CheckOverviewOnly(opts OverviewOptions) error {
	mods := e.OverviewModules()
	if err := checkOnlyShape(opts, append(mods, overviewAux...)); err != nil {
		return err
	}
	if opts.Base == "" {
		return nil
	}
	_, _, err := e.overviewBase(opts.Base)
	return err
}

// dropOverviewBase takes the base out of the session store and of the
// Overview's sessions, once a scan of some parts took its place.
func (e *Engine) dropOverviewBase(id string) {
	e.sessions.Prune(func(s *scanner.Session) bool { return s.ID() == id })
	e.ov.mu.Lock()
	delete(e.ov.sessions, id)
	e.ov.mu.Unlock()
}

// partTime is when the base's part of the step was scanned.
func (o ovSession) partTime(id string) time.Time {
	if t, ok := o.parts[id]; ok && !t.IsZero() {
		return t
	}
	return o.at
}
