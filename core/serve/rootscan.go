package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// What serve keeps of the root helper's work for the person's session: the
// items it found, under ids serve made, and the map to the helper's own ids.
// The window sees only serve's ids. The helper's ids, its session
// and its plan stay in here.

const (
	// byAdministrator is the value of the field "by" for everything that came
	// from the root helper.
	byAdministrator = "administrator"
	// maxRootItems is the most items serve takes from one root scan. It is the
	// helper's own limit.
	maxRootItems = 100000
	// maxRootSessions and maxCombined bound what serve remembers.
	maxRootSessions = 16
	maxCombined     = 64
	maxSpent        = 1024
)

// stateNeedsHelper is the state of a root group when no helper is ready.
const stateNeedsHelper = "needs-helper"

// stateIncomplete is the state of a root group whose scan failed after some of
// its items were listed: the counts are what was listed, and a note says why.
const stateIncomplete = "incomplete"

// rootItem is an item of the root scan under serve's id.
type rootItem struct {
	id       string // r1, r2, ...
	helperID string
	path     string
	rule     string
	module   string
	group    string
	title    string
	size     int64
	blocked  string

	// The facts of an item of the applications module (part 8, 6.11).
	app       string // the bundle id (for a leftover, the id its name carries)
	appName   string
	appPath   string // the logical path of the bundle
	part      string
	match     string
	stops     []string
	signature string
	signedBy  string
	dev, ino  uint64
	birth     time.Time
	raw       *hwItem
	// deferred says the item waits for the end of the scan: its link to the
	// person's row is not known before.
	deferred bool
}

// isLeftover says the item is a leftover of an app that is gone.
func (it *rootItem) isLeftover() bool { return it.rule == scanner.RuleLeftover }

// isBundle says the item is the bundle of an app.
func (it *rootItem) isBundle() bool {
	return it.module == applicationsModule && it.part == catalogue.PartBundle && !it.isLeftover()
}

// rootSession is the root part of one scan of the person.
type rootSession struct {
	mu       sync.Mutex
	helper   string // the helper's session id, known when its scan finished
	complete bool
	items    map[string]*rootItem // by serve's id
	byHelper map[string]string    // the helper's item id to serve's
	order    []string             // serve's ids in the order they came
	groups   map[string]*hwGroup
	closed   bool
	// received counts the items the helper sent, shown or not, and choosable those
	// of them that can be chosen: the helper's scan_done counts only these.
	received, choosable int
	// pending are the items of the applications module that wait for the person's
	// scan; links are the apps whose root bundle was joined to the person's row, by
	// the id of that row's bundle item.
	pending []*rootItem
	links   map[string]*linkedApp
}

func newRootSession() *rootSession {
	return &rootSession{items: map[string]*rootItem{}, byHelper: map[string]string{}, groups: map[string]*hwGroup{}, links: map[string]*linkedApp{}}
}

// totals is the number and size on disk of the items of the session.
func (rs *rootSession) totals() (int, int64) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	var n int
	var size int64
	for _, it := range rs.items {
		if neverCleanable(it.blocked) {
			continue
		}
		n++
		size += it.size
	}
	return n, size
}

// neverCleanable says whether a system item can never be chosen: it belongs to
// an owner its entry does not expect, or the lists do not allow it. Such an item
// is listed with its reason, and left out of every total, as the helper's own
// group figures leave it out. Found on the real Mac: a 320 MB live store of a
// system account made "System caches" read 325 MB with 3 MB to clean.
func neverCleanable(blocked string) bool {
	return blocked == scanner.BlockedOwnerUnexpected || blocked == scanner.BlockedNotAllowed
}

func (rs *rootSession) item(id string) (*rootItem, bool) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	it, ok := rs.items[id]
	return it, ok
}

// rootState is everything serve keeps for the root part of the session.
type rootState struct {
	mu       sync.Mutex
	sessions map[string]*rootSession
	order    []string
	combined map[string]*combinedPlan
	corder   []string
	spent    map[string]bool
	sorder   []string
	// startups are the root lists of the Startup screen, by the window's snapshot.
	startups     map[string]*rootStartup
	startupOrder []string
	seq          int
	// itemSeq numbers the root items of every scan for the life of the engine,
	// so that an id never names two paths, also across a scan of some parts.
	itemSeq atomic.Uint64
}

func newRootState() rootState {
	return rootState{sessions: map[string]*rootSession{}, combined: map[string]*combinedPlan{}, spent: map[string]bool{}, startups: map[string]*rootStartup{}}
}

func (s *server) saveRootSession(id string, rs *rootSession) {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.sessions[id]; !ok {
		st.order = append(st.order, id)
	}
	st.sessions[id] = rs
	for len(st.order) > maxRootSessions {
		delete(st.sessions, st.order[0])
		st.order = st.order[1:]
	}
}

func (s *server) rootSessionOf(id string) *rootSession {
	st := &s.root
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.sessions[id]
}

// randomID makes an id for a session or a plan that serve itself names.
func randomID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// rootModules are the modules of a scan that have entries for the root engine.
func (s *server) rootModules(modules []string) []string {
	have := map[string]bool{}
	for _, e := range s.eng.Catalogue().RootEntries() {
		have[e.Module] = true
	}
	// The applications module has only tied entries (the root scan offers an item
	// when its tie holds): it is a root module too.
	for _, e := range s.eng.Catalogue().TiedRootEntries() {
		have[e.Module] = true
	}
	var out []string
	for _, m := range modules {
		if have[m] && !containsString(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// rootGroupsOf lists the groups that only root entries fill, of the given
// modules, in the order of the catalogue, with the ids of their rules.
func (s *server) rootGroupsOf(modules []string) []groupBody {
	cat := s.eng.Catalogue()
	rules := map[string][]string{}
	for _, e := range cat.RootEntries() {
		rules[e.Group] = append(rules[e.Group], e.ID)
	}
	var out []groupBody
	for _, g := range cat.RootGroups() {
		if !containsString(modules, g.Module) {
			continue
		}
		r := append([]string{}, rules[g.ID]...)
		sort.Strings(r)
		out = append(out, groupBody{ID: g.ID, Title: g.Title, Rules: r, State: "empty"})
	}
	return out
}

// groupTitle is the name of a group of either engine.
func (s *server) groupTitle(id string) string {
	cat := s.eng.Catalogue()
	if g, ok := cat.Group(id); ok {
		return g.Title
	}
	for _, g := range cat.RootGroups() {
		if g.ID == id {
			return g.Title
		}
	}
	return id
}

// rootScan is the root part of one running scan.
type rootScan struct {
	s     *server
	reqID string
	mods  []string
	call  *rcall
	sess  *rootSession
	tick  func(size int64)
	// ap is what the scan keeps for the link of root apps to the person's rows.
	ap appLink
	// plugins are the person's rows of /Library that wait for the root part.
	plugMu  sync.Mutex
	plugins []heldRow
}

// startRootScan sends the scan to the helper. Only module ids go.
func (s *server) startRootScan(reqID string, mods []string, tick func(int64)) *rootScan {
	rs := &rootScan{s: s, reqID: reqID, mods: mods, sess: newRootSession(), tick: tick}
	rs.ap.covers = containsString(mods, applicationsModule)
	rs.call = s.relayBegin(opScan, reqID, rootCallEvent{Modules: mods}, s.relay.scanSilence, []string{"item", "group"}, rs.onEvent)
	return rs
}

// onEvent takes one event of the helper's scan. An item becomes a normal item
// event under an id of serve's own, marked as the administrator's, and is never
// preselected.
func (rs *rootScan) onEvent(m helperMsg) error {
	sess := rs.sess
	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		return errors.New("the scan call is over")
	}
	switch v := m.v.(type) {
	case *hwItem:
		if err := rs.sameSession(v.Session); err != nil {
			sess.mu.Unlock()
			return err
		}
		if !containsString(rs.mods, v.Module) {
			sess.mu.Unlock()
			return fmt.Errorf("an item of the module %q, which was not asked for", v.Module)
		}
		if len(sess.items) >= maxRootItems {
			sess.mu.Unlock()
			return errors.New("too many items")
		}
		if _, dup := sess.byHelper[v.Item]; dup {
			sess.mu.Unlock()
			return errors.New("an item id was sent twice")
		}
		sess.received++
		if !neverCleanable(v.Blocked) {
			sess.choosable++
		}
		id := "r" + strconv.FormatUint(rs.s.root.itemSeq.Add(1), 10)
		it := &rootItem{id: id, helperID: v.Item, path: v.Path, rule: v.Rule, module: v.Module, group: v.Group,
			title: v.Title, size: v.Size, blocked: v.Blocked, raw: v}
		it.app, it.appName, it.appPath, it.part, it.match = v.App, v.AppName, v.AppPath, v.Part, v.Match
		it.stops, it.signature, it.signedBy, it.dev, it.ino = append([]string(nil), v.Stops...), v.Signature, v.SignedBy, v.Dev, v.Ino
		if t, err := time.Parse(time.RFC3339Nano, v.Birth); err == nil {
			it.birth = t
		}
		sess.items[id] = it
		sess.byHelper[v.Item] = id
		sess.order = append(sess.order, id)
		if v.Module == applicationsModule {
			// Linked to the person's row at the end of the scan, then shown or not.
			it.deferred = true
			sess.pending = append(sess.pending, it)
			sess.mu.Unlock()
			return nil
		}
		// Sent under the lock: finishRootScan closes the session under it, so no
		// item can reach the window after scan_done.
		rs.s.send(itemEvent{Type: "item", RequestID: rs.reqID, Item: rootItemBody(it, v)})
		rs.tick(v.Size)
		sess.mu.Unlock()
		return nil
	case *hwGroup:
		defer sess.mu.Unlock()
		if err := rs.sameSession(v.Session); err != nil {
			return err
		}
		if _, dup := sess.groups[v.Group]; dup {
			return errors.New("a group was sent twice")
		}
		sess.groups[v.Group] = v
		return nil
	}
	sess.mu.Unlock()
	return errors.New("not an event of a scan")
}

// sameSession checks that every message of one scan names one helper session.
// The caller holds the lock.
func (rs *rootScan) sameSession(helper string) error {
	if rs.sess.helper == "" {
		rs.sess.helper = helper
		return nil
	}
	if rs.sess.helper != helper {
		return errors.New("a message of another scan session")
	}
	return nil
}

// rootItemBody is the item event body of a root item. The path is shown as the
// helper's scan found it; nothing else of the helper's message is passed on.
func rootItemBody(it *rootItem, v *hwItem) itemBody {
	b := itemBody{
		ID: it.id, Path: it.path, Rule: it.rule, Module: it.module, Group: it.group, Title: it.title,
		Risk: v.Risk, Remove: string(catalogue.RemoveTrash), Preselected: false,
		SizeOnDisk: v.Size, NominalSize: v.Nominal, Partial: v.Partial,
		Blocked: v.Blocked, BlockedBy: v.BlockedBy, App: v.App, AppName: v.AppName,
		By:   byAdministrator,
		Part: v.Part, Match: v.Match, AppPath: v.AppPath, Signature: v.Signature, SignedBy: v.SignedBy,
	}
	b.Label, b.Kind, b.Version, b.Identifier, b.Developer = v.Label, v.Kind, v.Version, v.Identifier, v.Developer
	if len(v.Stops) > 0 {
		b.Stops = append([]string{}, v.Stops...)
	}
	if v.LastUsed != "" {
		if t, err := time.Parse(time.RFC3339, v.LastUsed); err == nil {
			u := t.UTC().Format(time.RFC3339)
			b.LastUsed = &u
		}
	}
	return b
}

// rootScanOutcome is how the root part of a scan ended.
type rootScanOutcome struct {
	// partial says that the helper's scan ran out of time.
	partial bool
	ok      bool
	code    string
	text    string
	notes   []noteBody
}

// abandonRootScan gives the root part up, because the person's own scan failed:
// the helper is asked to stop and the answer is not waited for.
func (s *server) abandonRootScan(rs *rootScan) {
	rs.sess.mu.Lock()
	rs.sess.closed = true
	rs.sess.mu.Unlock()
	s.relayCancel(rs.call)
	s.relayFinish(rs.call, callEnd{code: "cancelled", msg: "the scan was given up"})
}

// finishRootScan waits for the end of the root part. A cancel of the person's
// scan is relayed by the wait itself.
func (s *server) finishRootScan(ctx context.Context, rs *rootScan) rootScanOutcome {
	end := s.relayAwait(ctx, rs.call)
	sess := rs.sess
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.closed = true
	if end.failed() {
		return rootScanOutcome{code: end.code, text: reasonText(end.code, end.msg)}
	}
	done := end.reply.v.(*hwScanDone)
	switch {
	case done.Items != sess.choosable:
		return rootScanOutcome{code: rcBadReply, text: "the helper's count does not match the items it sent"}
	case len(sess.items) > 0 && done.Session != sess.helper:
		return rootScanOutcome{code: rcBadReply, text: "the helper's reply is for another scan"}
	}
	sess.helper, sess.complete = done.Session, true
	out := rootScanOutcome{ok: true, notes: []noteBody{}}
	for _, n := range done.Notes {
		out.partial = out.partial || n.Reason == scanner.NoteOutOfTime
		out.notes = append(out.notes, noteBody{Rule: n.Rule, Path: n.Path, Reason: n.Reason, Detail: n.Detail, Bytes: n.Bytes})
	}
	return out
}

// reasonNoRootPart is the code of the note that says the scan listed the apps
// without the helper's part: the helper was not ready when the scan began, or its
// part of the scan failed. A row of an app that root owns is then listed as
// needs_helper. The window uses the code, with the helper's state, to say "Scan
// again to remove it as administrator" when the helper is ready now.
const reasonNoRootPart = "no-root-part"

// noRootPartNote is that note, or nil. It is sent only to an app that knows the
// relay, only when the scan covers the applications module and listed at least one
// row that is needs_helper, and not for a scan that was cancelled.
func (s *server) noRootPartNote(rootMods []string, rs *rootScan, out rootScanOutcome, cancelled, sawNeedsHelper bool) *noteBody {
	if cancelled || !sawNeedsHelper || !containsString(rootMods, applicationsModule) || !s.relay.isKnown() {
		return nil
	}
	if rs != nil && out.ok {
		return nil
	}
	return &noteBody{Reason: reasonNoRootPart, Detail: "The helper was not part of this scan, so an app that root owns is listed but cannot be removed yet. Scan again to remove it as administrator."}
}

// mergeRoot adds the root part to a scan_done: the groups and totals add up,
// the notes of the helper and its failure are notes, and without a helper the
// root groups say what they need.
func (s *server) mergeRoot(done *scanDoneEvent, rootMods []string, rs *rootScan, out rootScanOutcome, cancelled, sawNeedsHelper bool) {
	if n := s.noRootPartNote(rootMods, rs, out, cancelled, sawNeedsHelper); n != nil {
		done.Notes = append(done.Notes, *n)
	}
	if rs == nil {
		// An app that never sent helper_state does not know the relay: it sees
		// no new group.
		if !s.relay.isKnown() {
			return
		}
		have := map[string]bool{}
		for _, g := range done.Groups {
			have[g.ID] = true
		}
		for _, g := range s.rootGroupsOf(rootMods) {
			if !have[g.ID] {
				g.State = stateNeedsHelper
				done.Groups = append(done.Groups, g)
			}
		}
		return
	}
	failed := !out.ok
	if failed && cancelled {
		return
	}
	sess := rs.sess
	sess.mu.Lock()
	defer sess.mu.Unlock()
	// The totals of each group come from the items serve sent on, so that the
	// window's lists and numbers agree; the state is the helper's.
	type tot struct {
		items int
		size  int64
	}
	totals := map[string]*tot{}
	for _, id := range sess.order {
		it := sess.items[id]
		t := totals[it.group]
		if t == nil {
			t = &tot{}
			totals[it.group] = t
		}
		if neverCleanable(it.blocked) {
			continue
		}
		t.items++
		t.size += it.size
	}
	root := s.rootGroupsOf(rootMods)
	known := map[string]bool{}
	for _, g := range root {
		known[g.ID] = true
	}
	var extra []string
	for id := range totals {
		if !known[id] {
			extra = append(extra, id)
		}
	}
	for id := range sess.groups {
		if !known[id] && totals[id] == nil {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for i, id := range extra {
		if i > 0 && extra[i-1] == id {
			continue
		}
		root = append(root, groupBody{ID: id, Title: s.groupTitle(id), Rules: []string{}, State: "empty"})
	}
	idx := map[string]int{}
	for i, g := range done.Groups {
		idx[g.ID] = i
	}
	for _, g := range root {
		if t := totals[g.ID]; t != nil {
			g.Items, g.Size = t.items, t.size
		}
		state := "empty"
		if g.Items > 0 {
			state = "ok"
		}
		if hg := sess.groups[g.ID]; hg != nil && hg.State == "no-access" {
			state = "no-access"
		}
		if failed || out.partial {
			// The root scan did not finish: the counts are what was listed so far.
			state = stateIncomplete
		}
		if i, ok := idx[g.ID]; ok {
			p := &done.Groups[i]
			p.Items += g.Items
			p.Size += g.Size
			p.Rules = unionStrings(p.Rules, g.Rules)
			switch {
			// A group that was not reached or not finished is never "empty" or "ok".
			case failed || out.partial:
				p.State = stateIncomplete
			case p.State == "no-access" || state == "no-access":
				p.State = "no-access"
			case p.State == "ok" || state == "ok":
				p.State = "ok"
			}
			continue
		}
		g.State = state
		done.Groups = append(done.Groups, g)
	}
	if failed {
		done.Notes = append(done.Notes, noteBody{Rule: "", Path: "", Reason: out.code,
			Detail: "The system places could not be scanned: " + out.text})
		if len(sess.items) > 0 && done.Session != "" {
			// What was listed cannot be planned: the helper never confirmed its scan.
			s.saveRootSession(done.Session, sess)
		}
		return
	}
	done.Notes = append(done.Notes, out.notes...)
	if cancelled || !sess.complete {
		return
	}
	if done.Session == "" {
		done.Session = randomID("rs")
	}
	s.saveRootSession(done.Session, sess)
}

func unionStrings(a, b []string) []string {
	out := append([]string{}, a...)
	for _, x := range b {
		if !containsString(out, x) {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}
