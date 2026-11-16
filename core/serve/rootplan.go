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

// planCombined makes the plan of a request that names items of the helper.
func (s *server) planCombined(req request, rs *rootSession, root []*rootItem, own []string) {
	id := req.RequestID
	var p *plan.Plan
	if len(own) > 0 {
		confirmed := map[string]bool{}
		for _, it := range own {
			if v, ok := req.Confirmed[it]; ok {
				confirmed[it] = v
			}
		}
		made, err := s.eng.Plan(s.personRequest(req, own, confirmed))
		if s.planFailure(id, err) {
			return
		}
		p = made
	} else if len(req.QuitApps) > 0 || len(req.SettingsApps) > 0 {
		s.sendError(id, codeBadRequest, "quit_apps and settings_apps need the app bundle among the items")
		return
	}

	var ev planReadyEvent
	if p != nil {
		ev = s.planEvent(id, p)
	} else {
		ev = planReadyEvent{Type: "plan_ready", RequestID: id, Plan: randomID("rp"), Accepted: []acceptedBody{}, Rejected: []rejectedBody{}}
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
	pt := &partTotalsBody{}
	var expires time.Time
	if p != nil {
		for _, a := range p.Accepted {
			pt.Items++
			pt.Bytes += a.Item.SizeOnDisk
		}
		expires = p.Created.Add(plan.ScanTTL)
	}
	ev.Person = pt
	if cp != nil {
		cp.session, cp.person, cp.id = req.Session, p != nil, ev.Plan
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
