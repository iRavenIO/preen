package serve

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// The plan across both engines. The window sends one plan with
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

// adminStopBody names, for one app that goes to root, the jobs of the system
// domain that the helper stops first.
type adminStopBody struct {
	AppKey string   `json:"app_key"`
	Name   string   `json:"name"`
	Labels []string `json:"labels"`
}

// adminAppPlanBody says of one app that its bundle is by administrator. Item is
// the id of the bundle's row, under which the bundle's accepted entry and result
// come.
type adminAppPlanBody struct {
	AppKey   string `json:"app_key"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
	Item     string `json:"item"`
	Bundle   string `json:"bundle"`
	// Parts are the ids of the root items that go with the app.
	Parts []string `json:"parts,omitempty"`
}

// adminPlanBody is the root part of a plan_ready: what the helper accepts, its
// size and its dry run's lines. Stops and Apps are set when apps go to root.
type adminPlanBody struct {
	Items int                `json:"items"`
	Bytes int64              `json:"bytes"`
	Dry   []adminLineBody    `json:"dry"`
	Stops []adminStopBody    `json:"stops,omitempty"`
	Apps  []adminAppPlanBody `json:"apps,omitempty"`
}

// linkOfBundle finds the app a root bundle item belongs to.
func linkOfBundle(going []*linkedApp, notGoing map[*linkedApp]bool, it *rootItem) *linkedApp {
	for _, la := range going {
		if la.bundle == it {
			return la
		}
	}
	for la := range notGoing {
		if la.bundle == it {
			return la
		}
	}
	return nil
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
	// apps are the apps that go to root, in plan order.
	apps []*linkedApp
	// personApps is what the person's plan says of the apps it sends to root, as
	// it was made: execute compares it with Q before anything runs.
	personApps []plan.RootAppPlan
	// helperApps is what the helper's plan says of each accepted bundle, by the
	// helper's item id.
	helperApps map[string]hwApp
}

// splitPlan sorts the ids of a plan request into the helper's and the person's
// own. An id that serve made and still holds is the helper's; every other id is
// left to the person's engine, which refuses what it does not know. The bundle
// row of an app that goes to root stays the person's (its plan needs it) and also
// brings its root bundle: the apps come back as the third value.
func (s *server) splitPlan(req request) (*rootSession, []*rootItem, []string, []*linkedApp, []rejectedBody) {
	rs := s.rootSessionOf(req.Session)
	if rs == nil {
		return nil, nil, req.Items, nil, nil
	}
	var refused []rejectedBody
	var root []*rootItem
	var own []string
	var apps []*linkedApp
	seen := map[string]bool{}
	for _, id := range req.Items {
		if it, ok := rs.item(id); ok {
			if !seen[id] {
				seen[id] = true
				root = append(root, it)
			}
			continue
		}
		rs.mu.Lock()
		la := rs.links[id]
		rs.mu.Unlock()
		if la != nil && !la.offered {
			// The root scan blocks this bundle: the row is refused with the root's
			// reason, and the person's route does not take it.
			if !seen[id] {
				seen[id] = true
				refused = append(refused, rejectedBody{Item: id, Reason: la.bundle.blocked,
					Detail: reasonText(la.bundle.blocked, la.bundle.raw.BlockedBy), By: byAdministrator})
			}
			continue
		}
		own = append(own, id)
		if la != nil && !seen[id] {
			seen[id] = true
			apps = append(apps, la)
			root = append(root, la.bundle)
		}
	}
	// The parts come with the app: every root item tied to a chosen app by its id
	// goes to the helper with its bundle, whether or not the window named it.
	for _, la := range apps {
		for _, it := range la.required {
			if cur, ok := rs.item(it.id); ok && cur == it && !seen[it.id] {
				seen[it.id] = true
				root = append(root, it)
			}
		}
	}
	return rs, root, own, apps, refused
}

// personPlanner is the person's side of a plan that has a root part. The plain
// plan and the Overview's plan each have one; everything else about the root part
// is shared.
type personPlanner interface {
	// needed says whether the person's engine has anything to plan.
	needed(own []string) bool
	// absent is called when it has not. It may refuse the request: it then sends
	// the error and says true.
	absent(id string) bool
	// empty is the plan_ready event of a plan with no person's plan.
	empty(id string) planReadyEvent
	// plan makes the person's plan. It reports false after sending an error.
	plan(id string, own []string, confirmed map[string]bool) (ev planReadyEvent, expires time.Time, tot partTotalsBody, ok bool)
	// allows says whether the planner takes the root item: the Overview takes the
	// root items of its storage modules and the root leftovers.
	allows(it *rootItem) bool
	// overview says that the plan is the Overview's.
	overview() bool
}

// rootAcceptor is a planner that is told which root items the helper accepted,
// before it makes the person's plan.
type rootAcceptor interface {
	rootAccepted(items []*rootItem)
}

// rootAppsPlanner is a planner that knows which apps the person's plan sent to root.
type rootAppsPlanner interface {
	rootAppPlans() []plan.RootAppPlan
}

func (pp *plainPlanner) rootAppPlans() []plan.RootAppPlan {
	if pp.made == nil {
		return nil
	}
	return pp.made.RootApps
}

type plainPlanner struct {
	s    *server
	req  request
	apps []*linkedApp
	// made is the person's plan, for the apps that really go to root.
	made *plan.Plan
	// refused are the apps whose bundle the root side refused: the person's plan
	// refuses every item of them.
	refused []plan.RootRefused
}

func (pp *plainPlanner) allows(*rootItem) bool    { return true }
func (pp *plainPlanner) needed(own []string) bool { return len(own) > 0 }
func (pp *plainPlanner) overview() bool           { return false }
func (pp *plainPlanner) absent(id string) bool {
	if len(pp.req.QuitApps) > 0 || len(pp.req.SettingsApps) > 0 {
		pp.s.sendError(id, codeBadRequest, "quit_apps and settings_apps need the app bundle among the items")
		return true
	}
	return false
}
func (pp *plainPlanner) empty(id string) planReadyEvent {
	return planReadyEvent{Type: "plan_ready", RequestID: id, Plan: randomID("rp"), Accepted: []acceptedBody{}, Rejected: []rejectedBody{}}
}
func (pp *plainPlanner) plan(id string, own []string, confirmed map[string]bool) (planReadyEvent, time.Time, partTotalsBody, bool) {
	r := pp.s.personRequest(pp.req, own, confirmed)
	for _, la := range pp.apps {
		r.RootApps = append(r.RootApps, plan.RootApp{AppKey: la.appKey, Path: la.path, Identity: la.ident, Stops: append([]string(nil), la.stops...)})
	}
	r.RootRefused = append(r.RootRefused, pp.refused...)
	made, err := pp.s.eng.Plan(r)
	if pp.s.planFailure(id, err) {
		return planReadyEvent{}, time.Time{}, partTotalsBody{}, false
	}
	pp.made = made
	var tot partTotalsBody
	for _, a := range made.Accepted {
		tot.Items++
		tot.Bytes += a.Item.SizeOnDisk
	}
	return pp.s.planEvent(id, made), made.Created.Add(plan.ScanTTL), tot, true
}

// planCombined makes the plan of a request that names items of the helper. The
// root plan Q is made first; the person's plan is made after it, and names an app
// to root only when Q accepted that app's bundle. If the person's plan then
// refuses an app that Q has the bundle of, Q is made again without that app, so
// the two plans always name the same apps.
func (s *server) planCombined(req request, rs *rootSession, root []*rootItem, own []string, pp personPlanner, apps []*linkedApp, refusedRows []rejectedBody) {
	id := req.RequestID
	rejects := append([]rejectedBody(nil), refusedRows...)
	refuse := func(it *rootItem, reason, detail string) {
		rejects = append(rejects, rejectedBody{Item: it.id, Reason: reason, Detail: detail, By: byAdministrator})
	}

	// The person's ignore lists are applied here, before an id goes to the helper.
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
	var send []*rootItem
	for _, it := range root {
		switch {
		case !complete:
			refuse(it, "scan-incomplete", "the scan of the system places did not finish, so this item cannot be planned")
		case !pp.allows(it):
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

	// Q, the root plan. A call that fails refuses every item it held.
	callRoot := func(items []*rootItem) (*combinedPlan, rootPlanInfo, bool) {
		if len(items) == 0 {
			return nil, rootPlanInfo{dry: []adminLineBody{}, restore: map[string]*hwRestore{}}, true
		}
		ids := make([]string, len(items))
		conf := map[string]bool{}
		for i, it := range items {
			ids[i] = it.helperID
			if v, ok := req.Confirmed[it.id]; ok {
				conf[it.helperID] = v
			}
		}
		call := s.relayBegin(opPlan, id, rootCallEvent{Session: helperSession, Items: ids, Confirmed: conf}, s.relay.planWait, nil, nil)
		end := s.relayAwait(s.ctx, call)
		switch {
		case end.failed() && end.code == "too-large":
			s.sendError(id, codeTooLarge, "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator.")
			return nil, rootPlanInfo{}, false
		case end.failed():
			info := rootPlanInfo{dry: []adminLineBody{}, restore: map[string]*hwRestore{}}
			for _, it := range items {
				info.refused = append(info.refused, rejectedBody{Item: it.id, Reason: end.code, Detail: reasonText(end.code, end.msg), By: byAdministrator})
			}
			return nil, info, true
		}
		made, info, err := s.takeRootPlan(end.reply.v.(*hwPlanReady), items)
		if err != nil {
			info = rootPlanInfo{dry: []adminLineBody{}, restore: map[string]*hwRestore{}}
			for _, it := range items {
				info.refused = append(info.refused, rejectedBody{Item: it.id, Reason: rcBadReply, Detail: err.Error(), By: byAdministrator})
			}
			return nil, info, true
		}
		return made, info, true
	}
	cp, info, ok := callRoot(send)
	if !ok {
		return
	}

	// The apps whose bundle and every part Q accepted may go to root. An app with a
	// part that Q refused is refused as a whole: partial removal is not allowed.
	accepted := map[*rootItem]bool{}
	if cp != nil {
		for _, it := range cp.items {
			accepted[it] = true
		}
	}
	whyID := map[string]rejectedBody{}
	for _, r := range rejects {
		whyID[r.Item] = r
	}
	for _, r := range info.refused {
		whyID[r.Item] = r
	}
	var going, cut []*linkedApp
	cutWhy := map[*linkedApp]rejectedBody{}
	// An app whose bundle the root side refused is not removed by anyone: every
	// item of it leaves the person's plan too, refused with the root side's reason,
	// so that nothing of it goes to the Finder or the Trash.
	var refusedApps []plan.RootRefused
	refusedBundle := map[string]bool{}
	for _, la := range apps {
		if !accepted[la.bundle] {
			w, ok := whyID[la.bundle.id]
			if !ok {
				w = rejectedBody{Item: la.bundle.id, Reason: "not-planned", Detail: "the helper's plan did not take this app"}
			}
			refusedApps = append(refusedApps, plan.RootRefused{AppKey: la.appKey, Reason: plan.Reason(w.Reason), Detail: w.Detail})
			refusedBundle[la.personID] = true
			continue
		}
		var miss *rootItem
		for _, it := range la.required {
			if !accepted[it] {
				miss = it
				break
			}
		}
		if miss == nil {
			going = append(going, la)
			continue
		}
		cut = append(cut, la)
		w, ok := whyID[miss.id]
		if !ok {
			w = rejectedBody{Item: miss.id, Reason: "not-planned", Detail: "the helper's plan did not take this file"}
		}
		cutWhy[la] = w
		// A cut app stays whole: the person's plan refuses every item of it too, with
		// the reason of the file the helper refused.
		refusedApps = append(refusedApps, plan.RootRefused{AppKey: la.appKey, Reason: plan.Reason(w.Reason), Detail: w.Detail})
		refusedBundle[la.personID] = true
	}
	if ap, isPlain := pp.(*plainPlanner); isPlain {
		ap.apps = going
		ap.refused = refusedApps
	}

	// The person's plan.
	if ra, isRA := pp.(rootAcceptor); isRA {
		var items []*rootItem
		if cp != nil {
			items = cp.items
		}
		ra.rootAccepted(items)
	}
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

	// The apps the person's plan sent to root. If it refused one that Q holds the
	// bundle of, Q is made again without that app, and the two must then agree.
	var personApps []plan.RootAppPlan
	if rp, isRP := pp.(rootAppsPlanner); isRP {
		personApps = rp.rootAppPlans()
	}
	if len(going) > 0 || len(cut) > 0 {
		keys := map[string]bool{}
		for _, ra := range personApps {
			keys[ra.AppKey] = true
		}
		var kept, refusedByPerson []*linkedApp
		for _, la := range going {
			if keys[la.appKey] {
				kept = append(kept, la)
			} else {
				refusedByPerson = append(refusedByPerson, la)
			}
		}
		if len(kept) != len(going) || len(cut) > 0 {
			// Q is made again without the apps that go nowhere. What Q refused of
			// them is carried over, and every other item of theirs is refused with
			// the reason the app has.
			dropSet := map[string]bool{}
			already := map[string]bool{}
			for _, r := range rejects {
				already[r.Item] = true
			}
			drop := func(la *linkedApp, why func(it *rootItem) (string, string)) {
				for _, it := range append([]*rootItem{la.bundle}, la.required...) {
					dropSet[it.id] = true
					if already[it.id] {
						continue
					}
					if r, ok := whyID[it.id]; ok && !accepted[it] {
						rejects = append(rejects, r)
					} else {
						reason, detail := why(it)
						rejects = append(rejects, rejectedBody{Item: it.id, Reason: reason, Detail: detail, By: byAdministrator})
					}
					already[it.id] = true
				}
			}
			for _, la := range refusedByPerson {
				drop(la, func(*rootItem) (string, string) {
					return "bundle-refused", "the app is not uninstalled (its own plan refused it), so this file stays"
				})
			}
			for _, la := range cut {
				w := cutWhy[la]
				drop(la, func(it *rootItem) (string, string) {
					if it == la.bundle {
						return w.Reason, w.Detail
					}
					return "bundle-refused", "the app is not uninstalled (a file of it was refused as administrator), so this file stays"
				})
			}
			var again []*rootItem
			for _, it := range send {
				if !dropSet[it.id] {
					again = append(again, it)
				}
			}
			cp, info, ok = callRoot(again)
			if !ok {
				return
			}
			accepted = map[*rootItem]bool{}
			if cp != nil {
				for _, it := range cp.items {
					accepted[it] = true
				}
			}
			for _, la := range kept {
				full := accepted[la.bundle]
				for _, it := range la.required {
					full = full && accepted[it]
				}
				if !full {
					s.sendError(id, codePlanFailed, fmt.Sprintf("%s cannot be uninstalled as administrator: the helper's second plan did not accept all of it, so nothing of it is planned.", la.name))
					return
				}
			}
			going = kept
		}
	}

	// Ruling 31: the helper's plan and the link say the same of each app that goes.
	if why := helperAppsAgree(cp, going); why != "" {
		s.sendError(id, codeRootMismatch, why)
		return
	}
	admin := &adminPlanBody{Dry: []adminLineBody{}}
	if cp != nil {
		for _, it := range cp.items {
			a := acceptedBody{Item: it.id, Action: string(plan.ActionTrash), By: byAdministrator,
				Restore: restoreOf(info.restore[it.id])}
			// What a plug-in's confirmation states is this engine's own text: the
			// helper's reply carries no words for the person.
			if it.module == scanner.ExtensionsModule && strings.HasPrefix(it.path, "/Library/") {
				a.Notes = plan.PluginNotes(it.path)
			}
			ev.Accepted = append(ev.Accepted, a)
			admin.Items++
			admin.Bytes += it.size
		}
	}
	// The root side already says why it refused the bundle of an app: the person's
	// plan says the same under the same id, and the window hears it once.
	if len(refusedBundle) > 0 {
		said := map[string]bool{}
		for _, r := range rejects {
			said[r.Item] = true
		}
		for _, r := range info.refused {
			said[r.Item] = true
		}
		kept := ev.Rejected[:0:0]
		for _, r := range ev.Rejected {
			if refusedBundle[r.Item] && said[r.Item] {
				continue
			}
			kept = append(kept, r)
		}
		ev.Rejected = kept
	}
	ev.Rejected = append(ev.Rejected, rejects...)
	ev.Rejected = append(ev.Rejected, info.refused...)
	admin.Dry = info.dry
	if len(going) > 0 {
		cp.apps = going
		for _, ra := range personApps {
			cp.personApps = append(cp.personApps, ra)
		}
		for _, la := range going {
			admin.Stops = append(admin.Stops, adminStopBody{AppKey: la.appKey, Name: la.name, Labels: append([]string{}, la.stops...)})
			admin.Apps = append(admin.Apps, adminAppPlanBody{AppKey: la.appKey, Name: la.name, BundleID: la.bundleID, Item: la.personID,
				Bundle: plan.BundleByAdministrator, Parts: partIDs(la)})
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
	for _, a := range r.Apps {
		it, ok := cp.byHelp[a.Item]
		if !ok || !it.isBundle() {
			return nil, info, errors.New("the helper's plan names an app for an item that is not an accepted bundle")
		}
		if _, dup := cp.helperApps[a.Item]; dup {
			return nil, info, errors.New("the helper's plan names one app twice")
		}
		if cp.helperApps == nil {
			cp.helperApps = map[string]hwApp{}
		}
		cp.helperApps[a.Item] = a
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
		// A plan that leaves the store is spent for good, like a used one: its
		// person's part must never run alone.
		old := st.corder[0]
		delete(st.combined, old)
		st.corder = st.corder[1:]
		st.markSpentLocked(old)
	}
}

// markSpentLocked marks a plan id spent. The caller holds st.mu.
func (st *rootState) markSpentLocked(planID string) {
	if st.spent[planID] {
		return
	}
	st.spent[planID] = true
	st.sorder = append(st.sorder, planID)
	for len(st.sorder) > maxSpent {
		delete(st.spent, st.sorder[0])
		st.sorder = st.sorder[1:]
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
		st.markSpentLocked(planID)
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

// partIDs are the ids of the root parts that go with an app.
func partIDs(la *linkedApp) []string {
	var out []string
	for _, it := range la.required {
		out = append(out, it.id)
	}
	return out
}

// helperAppsAgree compares what the helper's plan says of each accepted bundle
// (the app's id, path, identity and stops) with serve's own link of that app. It
// returns the sentence of the first difference, or "".
func helperAppsAgree(cp *combinedPlan, going []*linkedApp) string {
	if cp == nil {
		return ""
	}
	byBundle := map[*rootItem]*linkedApp{}
	for _, la := range going {
		byBundle[la.bundle] = la
	}
	for _, it := range cp.items {
		if it.isBundle() && byBundle[it] == nil {
			// A bundle that no chosen app owns must not be in the plan.
			return "The administrator's part holds a bundle that belongs to no app of the plan."
		}
	}
	for _, la := range going {
		a, ok := cp.helperApps[la.bundle.helperID]
		if !ok {
			return fmt.Sprintf("The administrator's part did not say which app the bundle of %s is.", la.name)
		}
		b := la.bundle
		birth := ""
		if !b.birth.IsZero() {
			birth = b.birth.UTC().Format(time.RFC3339Nano)
		}
		ab := a.Birth
		if ab != "" {
			if t, err := time.Parse(time.RFC3339Nano, ab); err == nil {
				ab = t.UTC().Format(time.RFC3339Nano)
			}
		}
		switch {
		case a.App != la.bundleID || a.Path != b.path || a.Dev != b.dev || a.Ino != b.ino || ab != birth:
			return fmt.Sprintf("The administrator's part and your list disagree about which app %s is.", la.name)
		case !sameStrings(a.Stops, la.stops):
			return fmt.Sprintf("The jobs to stop for %s are not the same in both parts of the plan.", la.name)
		}
	}
	return ""
}
