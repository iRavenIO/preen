package plan

import (
	"errors"
	"fmt"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

// checkRoot is the per-item check of a planner built for the root engine. An
// item passes only when it is a plain item of an entry of scope root that goes to
// the person's Trash, its path passes the root lists (the allow-list and the
// protected list), the scan did not block it, it is not ignored, nothing that
// owns it runs, and a never-auto item is confirmed. Everything else the person's
// check knows about (apps, bundles, Files, preferences, commands, the Finder) is
// refused here: the root engine moves, and only moves.
func (p *Planner) checkRoot(it scanner.Item, ignored []string, confirmed bool) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	if it.Partial {
		return rej(ReasonPartial, "part of the item could not be read")
	}
	if it.Remove != catalogue.RemoveTrash {
		return rej(ReasonPolicy, "%s", RootNeverDeletes)
	}
	switch it.Risk {
	case catalogue.RiskSafe, catalogue.RiskReview, catalogue.RiskNeverAuto:
	default:
		return rej(ReasonPolicy, "unknown risk %q", it.Risk)
	}
	if KindGuard(it) != "" || IsAppItem(it) || IsFilesItem(it) {
		return rej(ReasonPolicy, "the root engine moves plain system items only")
	}
	ent, ok := p.d.Entry(it.RuleID)
	if !ok || ent.Scope != catalogue.ScopeRoot || len(ent.ExpectedOwners) == 0 {
		return rej(ReasonPolicy, "the item's entry is not an entry of scope root")
	}
	if it.Blocked == scanner.BlockedOwnerUnexpected || it.Blocked == scanner.BlockedNotAllowed {
		return rej(ReasonPolicy, "%s: %s", it.Blocked, it.BlockedBy)
	}
	if v := p.d.RootCheck(it.Path); !v.Allowed {
		return rej(ReasonProtected, "%s (%s)", v.Reason, v.Detail)
	}
	if ig, _, hit := IgnoredBy(it.Path, ignored); hit {
		return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
	}
	if len(it.Owners) > 0 {
		running, who, err := p.d.Owners(it.Owners)
		switch {
		case err != nil:
			return rej(ReasonOwnerUnknown, "could not tell whether the owners run: %v", err)
		case running:
			if p.d.OwnerName != nil {
				if name := p.d.OwnerName(who); name != "" {
					return rej(ReasonOwnerRunning, "quit %s to clean (%s is running)", name, who)
				}
			}
			return rej(ReasonOwnerRunning, "%s is running", who)
		}
	}
	if it.Risk == catalogue.RiskNeverAuto && !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}

// rootCaps refuses a root plan above the caps: more than MaxRootItems accepted
// items, or more than MaxRootBytes of them on disk. At the cap is allowed.
func rootCaps(pl *Plan) error {
	var bytes int64
	for _, a := range pl.Accepted {
		bytes += a.Item.SizeOnDisk
	}
	if len(pl.Accepted) > MaxRootItems || bytes > MaxRootBytes {
		return fmt.Errorf("%w (%d items, %d bytes)", ErrRootTooLarge, len(pl.Accepted), bytes)
	}
	return nil
}

// Review lets the root engine settle a stored plan with what its dry run said,
// before the person sees it: f is asked about each accepted item, in order. It
// returns the facts about Restore for the item (kept with the plan), or a
// refusal, which moves the item from the accepted to the rejected. It works only
// on a plan of a planner built for the root engine, that was not taken, and it
// returns a copy of the settled plan.
func (p *Planner) Review(planID string, f func(Accepted) (*RestoreFacts, *Rejected)) (*Plan, error) {
	if !p.d.RootEngine {
		return nil, errors.New("plan: only a root plan is reviewed")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.plans[planID]
	if !ok {
		return nil, ErrUnknownPlan
	}
	if s.taken {
		return nil, ErrPlanUsed
	}
	kept := s.plan.Accepted[:0:0]
	for _, a := range s.plan.Accepted {
		facts, refused := f(a)
		if refused != nil {
			s.plan.Rejected = append(s.plan.Rejected, *refused)
			continue
		}
		if facts != nil {
			c := *facts
			a.Restore = &c
		}
		kept = append(kept, a)
	}
	s.plan.Accepted = kept
	return clonePlan(s.plan), nil
}
