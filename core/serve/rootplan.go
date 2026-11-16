package serve

import (
	"errors"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
)

// The plan across both engines (design 5.3). The window sends one plan with
// ids of its session. Serve splits them: its own items make the person's plan,
// the ids that serve made for the helper's items go to the helper as a plan of
// its own, and the window gets one plan_ready that holds both.

// partTotalsBody is the item count and the size on disk of one part of a plan.
type partTotalsBody struct {
	Items int   `json:"items"`
	Bytes int64 `json:"bytes"`
}

// adminLineBody is one line of the root dry run, under the person's ids.
type adminLineBody struct {
	Item      string       `json:"item"`
	Path      string       `json:"path"`
	State     string       `json:"state"`
	Reason    string       `json:"reason,omitempty"`
	Detail    string       `json:"detail,omitempty"`
	Bytes     int64        `json:"bytes"`
	DryRun    bool         `json:"dry_run"`
	TrashedTo string       `json:"trashed_to,omitempty"`
	Restore   *restoreBody `json:"restore,omitempty"`
}

// restoreBody says whether a move can be put back: the entry count, the size,
// the reason when it cannot, and that extended attributes are not put back.
type restoreBody struct {
	Available  bool   `json:"available"`
	Entries    int    `json:"entries"`
	Bytes      int64  `json:"bytes"`
	Why        string `json:"why,omitempty"`
	Attributes bool   `json:"attributes"`
}

func restoreOf(r *hwRestore) *restoreBody {
	if r == nil {
		return nil
	}
	return &restoreBody{Available: r.Available, Entries: r.Entries, Bytes: r.Bytes, Why: r.Why, Attributes: r.Attributes}
}

// adminPlanBody is the root part of a plan_ready: what the helper accepts, its
// size and its dry run's lines.
type adminPlanBody struct {
	Items int             `json:"items"`
	Bytes int64           `json:"bytes"`
	Dry   []adminLineBody `json:"dry"`
}

// combinedPlan is a plan that has a root part. The helper's plan id and its
// digest stay here; the window never gets them.
type combinedPlan struct {
	id      string
	session string // the person's session
	person  bool   // the person's engine has a plan under this id
	q       string // the helper's plan
	digest  string
	expires time.Time
	items   []*rootItem // the accepted items, in the helper's order
	byHelp  map[string]*rootItem
	// overview says the plan is the Overview's: its run also reports startup totals.
	overview bool
}

// splitPlan sorts the ids of a plan request into the helper's and the person's
// own. An id that serve made and still holds is the helper's; every other id is
// left to the person's engine, which refuses what it does not know.
func (s *server) splitPlan(req request) (*rootSession, []*rootItem, []string) {
	rs := s.rootSessionOf(req.Session)
	if rs == nil {
		return nil, nil, req.Items
	}
	var root []*rootItem
	var own []string
	seen := map[string]bool{}
	for _, id := range req.Items {
		if it, ok := rs.item(id); ok {
			if !seen[id] {
				seen[id] = true
				root = append(root, it)
			}
			continue
		}
		own = append(own, id)
	}
	return rs, root, own
}

// personPlanner is the person's side of a plan that has a root part. The plain
// plan and the Overview's plan each have one; everything else about the root part
// is shared.
type personPlanner interface {
	// scope lists the modules whose root items may be planned; nil means any.
	scope() []string
	// needed says whether the person's engine has anything to plan.
	needed(own []string) bool
	// absent is called when it has not. It may refuse the request: it then sends
	// the error and says true.
	absent(id string) bool
	// empty is the plan_ready event of a plan with no person's plan.
	empty(id string) planReadyEvent
	// plan makes the person's plan. It reports false after sending an error.
	plan(id string, own []string, confirmed map[string]bool) (ev planReadyEvent, expires time.Time, tot partTotalsBody, ok bool)
	// overview says that the plan is the Overview's.
	overview() bool
}

type plainPlanner struct {
	s   *server
	req request
}

func (pp plainPlanner) scope() []string          { return nil }
func (pp plainPlanner) needed(own []string) bool { return len(own) > 0 }
func (pp plainPlanner) overview() bool           { return false }
func (pp plainPlanner) absent(id string) bool {
	if len(pp.req.QuitApps) > 0 || len(pp.req.SettingsApps) > 0 {
		pp.s.sendError(id, codeBadRequest, "quit_apps and settings_apps need the app bundle among the items")
		return true
	}
	return false
}
func (pp plainPlanner) empty(id string) planReadyEvent {
	return planReadyEvent{Type: "plan_ready", RequestID: id, Plan: randomID("rp"), Accepted: []acceptedBody{}, Rejected: []rejectedBody{}}
}
func (pp plainPlanner) plan(id string, own []string, confirmed map[string]bool) (planReadyEvent, time.Time, partTotalsBody, bool) {
	made, err := pp.s.eng.Plan(pp.s.personRequest(pp.req, own, confirmed))
	if pp.s.planFailure(id, err) {
		return planReadyEvent{}, time.Time{}, partTotalsBody{}, false
	}
	var tot partTotalsBody
	for _, a := range made.Accepted {
		tot.Items++
		tot.Bytes += a.Item.SizeOnDisk
	}
	return pp.s.planEvent(id, made), made.Created.Add(plan.ScanTTL), tot, true
}

// planCombined makes the plan of a request that names items of the helper.
func (s *server) planCombined(req request, rs *rootSession, root []*rootItem, own []string, pp personPlanner) {
	id := req.RequestID
	var ev planReadyEvent
	var expires time.Time
	pt := &partTotalsBody{}
	havePerson := false
	if pp.needed(own) {
		confirmed := map[string]bool{}
		for _, it := range own {
			if v, ok := req.Confirmed[it]; ok {
				confirmed[it] = v
			}
		}
		var tot partTotalsBody
		var ok bool
		if ev, expires, tot, ok = pp.plan(id, own, confirmed); !ok {
			return
		}
		*pt, havePerson = tot, true
	} else {
		if pp.absent(id) {
			return
		}
		ev = pp.empty(id)
	}
	refuse := func(it *rootItem, reason, detail string) {
		ev.Rejected = append(ev.Rejected, rejectedBody{Item: it.id, Reason: reason, Detail: detail, By: byAdministrator})
	}

	// The person's ignore lists are applied here, before an id goes to the helper.
	var send []*rootItem
	var ignored []string
	if st := s.eng.Records(); st != nil {
		list, err := st.AllIgnored()
		if err != nil {
			s.sendError(id, codePlanFailed, "the ignore lists could not be read: "+err.Error())
			return
		}
		ignored = list
	}
	rs.mu.Lock()
	helperSession, complete := rs.helper, rs.complete
	rs.mu.Unlock()
	for _, it := range root {
		switch {
		case !complete:
			refuse(it, "scan-incomplete", "the scan of the system places did not finish, so this item cannot be planned")
		case pp.scope() != nil && !containsString(pp.scope(), it.module):
			refuse(it, string(plan.ReasonNotInScope), "this plan does not take items of the module "+it.module)
		default:
			if ig, rel, hit := plan.IgnoredBy(it.path, ignored); hit {
				switch rel {
				case paths.Equal:
					refuse(it, string(plan.ReasonIgnored), "the path is on the ignore list: "+ig)
				case paths.Inside:
					refuse(it, string(plan.ReasonIgnored), "the item is inside the ignored path "+ig)
				default:
					refuse(it, string(plan.ReasonIgnored), "the item contains the ignored path "+ig)
				}
				continue
			}
			send = append(send, it)
		}
	}

	admin := &adminPlanBody{Dry: []adminLineBody{}}
	var cp *combinedPlan
	if len(send) > 0 {
		ids := make([]string, len(send))
		conf := map[string]bool{}
		for i, it := range send {
			ids[i] = it.helperID
			if v, ok := req.Confirmed[it.id]; ok {
				conf[it.helperID] = v
			}
		}
		call := s.relayBegin(opPlan, id, rootCallEvent{Session: helperSession, Items: ids, Confirmed: conf},
			s.relay.planWait, nil, nil)
		end := s.relayAwait(s.ctx, call)
		switch {
		case end.failed() && end.code == "too-large":
			s.sendError(id, codeTooLarge, "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator.")
			return
		case end.failed():
			for _, it := range send {
				refuse(it, end.code, reasonText(end.code, end.msg))
			}
		default:
			made, info, err := s.takeRootPlan(end.reply.v.(*hwPlanReady), send)
			if err != nil {
				for _, it := range send {
					refuse(it, rcBadReply, err.Error())
				}
				break
			}
			cp = made
			if made != nil {
				for _, it := range made.items {
					ev.Accepted = append(ev.Accepted, acceptedBody{Item: it.id, Action: string(plan.ActionTrash), By: byAdministrator,
						Restore: restoreOf(info.restore[it.id])})
					admin.Items++
					admin.Bytes += it.size
				}
			}
			ev.Rejected = append(ev.Rejected, info.refused...)
			admin.Dry = info.dry
		}
	}
	ev.Administrator = admin
	ev.Person = pt
	if cp != nil {
		cp.session, cp.person, cp.id, cp.overview = req.Session, havePerson, ev.Plan, pp.overview()
		if expires.IsZero() || cp.expires.Before(expires) {
			expires = cp.expires
		}
		cp.expires = expires
		s.storeCombined(cp)
	}
	if !expires.IsZero() {
		n := int(expires.Sub(s.now()) / time.Second)
		if n < 0 {
			n = 0
		}
		ev.ExpiresIn = &n
	}
	s.send(ev)
}

// rootPlanInfo is what planCombined shows of the helper's plan_ready, after the
// checks: what it says about putting each item back, what it refused, and the
// lines of its dry run, all under serve's ids.
type rootPlanInfo struct {
	restore map[string]*hwRestore
	refused []rejectedBody
	dry     []adminLineBody
}

// takeRootPlan checks the helper's plan_ready against what was asked and maps it
// to serve's ids. A reply that names an item that was not asked for, names one
// twice, or has an expiry that cannot be used, is refused whole. The plan is nil
// when the helper accepted nothing: there is nothing to run there.
func (s *server) takeRootPlan(r *hwPlanReady, asked []*rootItem) (*combinedPlan, rootPlanInfo, error) {
	byHelp := map[string]*rootItem{}
	for _, it := range asked {
		byHelp[it.helperID] = it
	}
	seen := map[string]bool{}
	cp := &combinedPlan{q: r.Plan, digest: r.Digest, byHelp: map[string]*rootItem{}}
	info := rootPlanInfo{restore: map[string]*hwRestore{}, dry: []adminLineBody{}}
	exp, err := time.Parse(time.RFC3339, r.Expires)
	if err != nil {
		return nil, info, errors.New("the helper's plan has no usable expiry")
	}
	cp.expires = exp
	for _, a := range r.Accepted {
		it, ok := byHelp[a.Item]
		if !ok || seen[a.Item] {
			return nil, info, errors.New("the helper's plan names an item that was not asked for, or one twice")
		}
		seen[a.Item] = true
		cp.items = append(cp.items, it)
		cp.byHelp[a.Item] = it
		info.restore[it.id] = a.Restore
	}
	for _, f := range r.Refused {
		it, ok := byHelp[f.Item]
		if !ok || seen[f.Item] {
			return nil, info, errors.New("the helper's plan names an item that was not asked for, or one twice")
		}
		seen[f.Item] = true
		info.refused = append(info.refused, rejectedBody{Item: it.id, Reason: f.Reason, Detail: f.Detail, By: byAdministrator})
	}
	for _, it := range asked {
		if !seen[it.helperID] {
			info.refused = append(info.refused, rejectedBody{Item: it.id, Reason: "not-planned",
				Detail: "the helper's plan did not mention this item", By: byAdministrator})
		}
	}
	lines := map[string]int{}
	for _, l := range r.Dry {
		it, ok := byHelp[l.Item]
		if !ok {
			return nil, info, errors.New("the helper's dry run names an item that was not asked for")
		}
		if _, acc := cp.byHelp[l.Item]; !acc {
			return nil, info, errors.New("the helper's dry run names an item that its plan refuses")
		}
		lines[l.Item]++
		info.dry = append(info.dry, adminLineBody{Item: it.id, Path: l.Path, State: l.State, Reason: l.Reason, Detail: l.Detail,
			Bytes: l.Bytes, DryRun: true, TrashedTo: l.To, Restore: restoreOf(l.Restore)})
	}
	for _, it := range cp.items {
		if lines[it.helperID] != 1 {
			return nil, info, errors.New("the helper's dry run does not have exactly one line for each accepted item")
		}
	}
	if len(cp.items) == 0 {
		return nil, info, nil
	}
	return cp, info, nil
}

func (s *server) storeCombined(cp *combinedPlan) {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.combined[cp.id]; !ok {
		st.corder = append(st.corder, cp.id)
	}
	st.combined[cp.id] = cp
	for len(st.corder) > maxCombined {
		delete(st.combined, st.corder[0])
		st.corder = st.corder[1:]
	}
}

// takeCombined takes the root part of a plan for its one run and marks the plan
// spent for good. A second call finds nothing, and wasCombined says why.
func (s *server) takeCombined(planID string) *combinedPlan {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	cp := st.combined[planID]
	delete(st.combined, planID)
	if cp != nil {
		st.spent[planID] = true
		st.sorder = append(st.sorder, planID)
		for len(st.sorder) > maxSpent {
			delete(st.spent, st.sorder[0])
			st.sorder = st.sorder[1:]
		}
	}
	return cp
}

// wasCombined says whether the plan had a root part and was taken. The plain
// path answers plan-used for it, so the person's part cannot run alone later.
func (s *server) wasCombined(planID string) bool {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.spent[planID]
}

// combinedIsOverview says whether the plan id names a combined Overview plan, without
// taking it.
func (s *server) combinedIsOverview(planID string) bool {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	cp := st.combined[planID]
	return cp != nil && cp.overview
}
