package plan

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// Quit to uninstall and the settings of an app.
// A request may name apps the person agreed to quit (QuitApps) and apps whose
// permissions and settings are handled with them (SettingsApps). Both are app
// keys, and an app key needs the app's bundle in the same request. A request
// that names neither quits nothing and resets nothing.

// Reasons of an app that cannot be quit. They are the codes of package memory.
const (
	// ReasonQuitRefused: the app may not be quit by this flow (a never rule,
	// a protected app, another user's process, a process that is not an
	// application, something that could not be read).
	ReasonQuitRefused Reason = memory.UninstallRefused
	// ReasonThisSession: the app holds the program that runs Preen, or sits
	// above it. The person quits it and runs the uninstall from elsewhere.
	ReasonThisSession Reason = memory.UninstallThisSession
)

// Whole-request refusals of the quit and settings fields. No plan is made.
var (
	ErrQuitNeedsBundle     = errors.New("plan: quit_apps names an app whose bundle is not among the items")
	ErrSettingsNeedsBundle = errors.New("plan: settings_apps names an app whose bundle is not among the items")
)

// RunFact is one process of what runs of an app, as the plan saw it. Names are
// for people; the pid, start time and executable are what the run compares with.
type RunFact struct {
	Name       string
	PID        int
	Start      time.Time
	Exe        string
	UID        uint32
	Kind       string // memory.MemberApplication or memory.MemberOther
	Main       bool
	BundlePath string
	BundleID   string
}

// JobFact is one job of the person's launchd domain that belongs to an app by
// its program, its registration or its id. It never carries the job's
// arguments or environment.
type JobFact struct {
	Label      string
	Kind       string
	Scope      string
	Match      string
	Loaded     string // yes, no or unknown
	LoadedFrom string
	Running    string
	Plist      string
}

// QuitRefusal says why an app cannot be quit.
type QuitRefusal struct {
	Reason Reason
	Detail string
}

// QuitPlan is what the plan saw of one app the person agreed to quit, and what
// the run will do about it: ask each application of Ask to quit, stop Jobs,
// check that nothing runs, then remove. Refused is set when the app cannot be
// quit; nothing of that app is in the plan then.
type QuitPlan struct {
	AppKey, Name, BundleID, BundlePath string
	// BundleItem is the id of the bundle's item.
	BundleItem string
	Identity   fsx.Identity
	// Parts are the folders of the app's parts in this plan, Owners the ids
	// that mark a process as the app's, Programs the names of its programs.
	Parts    []string
	Owners   []string
	Programs []string
	// RootStops are the labels of the jobs of the system domain that the root
	// plan stops for this app, when it goes to root: the running program of such a
	// job does not refuse the app. RootStopped names those programs.
	RootStops   []string
	RootStopped []RunFact
	// Running is what runs of the app now; Ask names the applications that
	// will be asked to quit politely, Jobs the jobs that will be stopped.
	Running []RunFact
	Ask     []string
	Jobs    []JobFact
	Refused *QuitRefusal
}

// ResetEntry is one permission that an uninstall resets: Key is the service as
// the permissions snapshot names it, Short Apple's short name and Plain the
// words for the person.
type ResetEntry struct{ Key, Short, Plain string }

// LeftEntry is a permission or setting that macOS gives no supported way to
// remove: it is left for the person, with the page of System Settings to open.
type LeftEntry struct{ Plain, Pane string }

// SettingsPlan is what an uninstall does about the permissions and settings of
// one app: reset Reset, stop Stop, and leave Left to the person. ResetAll is
// set when the privacy decisions of the app could not be read: then
// `tccutil reset All <id>` is run for the app's own id, which resets all that
// macOS holds for it. ResetAllText is the one
// sentence the confirmation, the dry run and the result use for it.
type SettingsPlan struct {
	AppKey, Name, BundleID, BundlePath string
	Reset                              []ResetEntry
	ResetAll                           bool
	Why                                string
	Stop                               []JobFact
	Left                               []LeftEntry
}

// ResetAllText says what a reset of everything does, in the words every part of
// Preen uses for it.
func (s SettingsPlan) ResetAllText() string {
	return "all permissions macOS holds for " + s.BundleID
}

// SettingsQuery names the app whose permissions and settings are asked about.
type SettingsQuery struct {
	AppKey, Name, BundleID, BundlePath string
}

// SettingsFacts are the permissions and settings of one app, read by the
// Settings seam of Deps: Reset are the decisions tccutil may reset for the
// app's own ids, Left the rest, and Unreadable says that a privacy database
// could not be read, so that the list may be short. SettingsOf builds it from a
// permissions snapshot.
type SettingsFacts struct {
	Reset      []ResetEntry
	Left       []LeftEntry
	Unreadable bool
	Why        string
	// SharedID says that another installed bundle carries the app's id, as its
	// own or as one inside it, or that this could not be told. A reset works by
	// id, so nothing of the app is reset then.
	SharedID bool
}

// SameKeys reports whether two lists of app keys name the same set. An absent
// list and an empty one are the same.
func SameKeys(a, b []string) bool {
	set := map[string]bool{}
	for _, k := range a {
		set[k] = true
	}
	other := map[string]bool{}
	for _, k := range b {
		other[k] = true
	}
	if len(set) != len(other) {
		return false
	}
	for k := range set {
		if !other[k] {
			return false
		}
	}
	return true
}

// keysOf returns the keys once each, in the order they first appear.
func keysOf(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range in {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// quitApp is one app of quit_apps while a plan is made: its bundle, its parts
// in the request, and the running set, worked out once.
type quitApp struct {
	key    string
	bundle scanner.Item
	parts  []scanner.Item
	owners map[string]bool // lower case
	app    memory.UninstallApp
	done   bool
	set    memory.QuitSet
	err    error
	// rootStops are the labels of the system jobs the root plan stops for this
	// app, when it goes to root.
	rootStops []string
}

// quitState is the quit and settings part of one Make.
type quitState struct {
	p        *Planner
	apps     map[string]*quitApp
	order    []string // quit_apps, in request order
	settings []string // settings_apps, in request order
	// all holds every item of the scan, to see other copies of an app.
	all []scanner.Item
	// bundles holds the bundle item of every app named by either list.
	bundles map[string]scanner.Item
	// refused holds the refusal of each app that cannot be quit.
	refused map[string]QuitRefusal
	// jobs and perms are read once each: the jobs of an app, by key, and the
	// facts of an app's permissions.
	jobs  map[string][]JobFact
	facts map[string]SettingsFacts
}

// newQuitState checks quit_apps and settings_apps against the items of the
// request. It returns nil when the request names neither.
func (p *Planner) newQuitState(req Request, list []scanner.Item, rs *rootState) (*quitState, error) {
	if len(req.QuitApps) == 0 && len(req.SettingsApps) == 0 {
		return nil, nil
	}
	q := &quitState{p: p, apps: map[string]*quitApp{}, bundles: map[string]scanner.Item{},
		refused: map[string]QuitRefusal{}, jobs: map[string][]JobFact{}, facts: map[string]SettingsFacts{}}
	for _, it := range list {
		if IsBundle(it) && it.AppKey != "" {
			if _, ok := q.bundles[it.AppKey]; !ok {
				q.bundles[it.AppKey] = it
			}
		}
	}
	q.order, q.settings = keysOf(req.QuitApps), keysOf(req.SettingsApps)
	for _, k := range q.order {
		if _, ok := q.bundles[k]; !ok || k == "" {
			return nil, fmt.Errorf("%w (%q)", ErrQuitNeedsBundle, k)
		}
	}
	for _, k := range q.settings {
		if _, ok := q.bundles[k]; !ok || k == "" {
			return nil, fmt.Errorf("%w (%q)", ErrSettingsNeedsBundle, k)
		}
	}
	for _, k := range q.order {
		b := q.bundles[k]
		qa := &quitApp{key: k, bundle: b, owners: map[string]bool{}}
		if rs != nil {
			if ra, ok := rs.apps[k]; ok {
				qa.rootStops = ra.Stops
			}
		}
		for _, o := range append([]string{b.App}, b.Owners...) {
			if o != "" {
				qa.owners[strings.ToLower(o)] = true
			}
		}
		for _, it := range list {
			// A part that several apps share is never the app's alone, so a
			// process inside it is not taken for the app's.
			if IsAppItem(it) && !IsBundle(it) && !IsLeftover(it) && !IsShared(it) && it.AppKey == k {
				qa.parts = append(qa.parts, it)
			}
		}
		qa.app = memory.UninstallApp{Name: nameOfApp(b), BundleID: b.App, BundlePath: b.Path}
		for _, it := range qa.parts {
			qa.app.Parts = append(qa.app.Parts, it.Path)
		}
		for _, o := range append([]string{b.App}, b.Owners...) {
			if o != "" && !containsFold(qa.app.Owners, o) {
				qa.app.Owners = append(qa.app.Owners, o)
			}
		}
		q.apps[k] = qa
	}
	return q, nil
}

// otherCopy says whether the scan holds another bundle with the id of b.
func otherCopy(all []scanner.Item, b scanner.Item) bool {
	for _, it := range all {
		if IsBundle(it) && it.Path != b.Path && strings.EqualFold(it.App, b.App) {
			return true
		}
	}
	return false
}

func nameOfApp(b scanner.Item) string {
	switch {
	case b.AppName != "":
		return b.AppName
	case b.App != "":
		return b.App
	}
	return strings.TrimSuffix(filepath.Base(b.Path), ".app")
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// quitFor returns the app of an item that may be accepted with a quit: a part
// or the bundle of an app in quit_apps. A leftover and a part that several apps
// share are never covered, so what runs from them refuses the item.
func (s *makeState) quitFor(it scanner.Item) *quitApp {
	if s.quit == nil || !IsAppItem(it) || IsLeftover(it) || IsShared(it) || it.AppKey == "" {
		return nil
	}
	return s.quit.apps[it.AppKey]
}

// split divides the owners of an item into those that are not the app's, which
// are checked, and those the app's running set covers.
func (a *quitApp) split(owners []string) (other, covered []string) {
	for _, o := range owners {
		if a.owners[strings.ToLower(o)] {
			covered = append(covered, o)
		} else {
			other = append(other, o)
		}
	}
	return other, covered
}

// resolve works out the running set of the app, once.
func (a *quitApp) resolve(p *Planner) {
	if a.done {
		return
	}
	a.done = true
	if p.d.QuitSet == nil {
		a.err = errors.New("this engine cannot work out what runs of an app")
		return
	}
	app := a.app
	if programs, err := p.programsOf(app); err == nil {
		app.Programs = programs
	}
	app.Protected = p.protectedApp
	if len(a.rootStops) > 0 {
		app.RootStops = append([]string(nil), a.rootStops...)
		app.RootJobs = p.rootJobsFor(a.rootStops)
	}
	a.app = app
	a.set, a.err = p.d.QuitSet(app)
}

func (p *Planner) programsOf(app memory.UninstallApp) ([]string, error) {
	if p.d.Programs != nil {
		return p.d.Programs(app)
	}
	return memory.ProgramsOf(app)
}

// protectedApp says whether an id belongs to an app of the protected-apps
// catalogue. An error counts as protected: it is not known.
func (p *Planner) protectedApp(id string) bool {
	if p.d.ProtectedApp != nil {
		return p.d.ProtectedApp(id)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return true
	}
	_, ok := cat.ProtectedApp(id)
	return ok
}

// refusal is the refusal of the whole app, or nil when it can be quit.
func (a *quitApp) refusal() *QuitRefusal {
	switch {
	case a.err != nil:
		return &QuitRefusal{Reason: ReasonOwnerUnknown, Detail: fmt.Sprintf("could not tell what runs of the app: %v", a.err)}
	case a.set.Refusal != nil:
		r := Reason(a.set.Refusal.Reason)
		if r != ReasonThisSession {
			r = ReasonQuitRefused
		}
		return &QuitRefusal{Reason: r, Detail: a.set.Refusal.Detail}
	}
	return nil
}

// accept decides an item of the app that something runs for. It returns ok when
// the item is accepted with the mark needs_quit; a reason and detail when the
// app cannot be quit; and nothing at all when the running set does not account
// for what runs, and the item is then refused as owner-running.
func (a *quitApp) accept(p *Planner) (r Reason, detail string, ok bool) {
	a.resolve(p)
	if ref := a.refusal(); ref != nil {
		return ref.Reason, ref.Detail, false
	}
	if len(a.set.Members) == 0 {
		// Only the programs of jobs that the root engine stops run: nothing for the
		// person's engine to quit, and nothing that holds the item back.
		return "", "", len(a.set.RootStopped) > 0
	}
	return "", "", true
}

// resolveAll works out the running set of every app whose bundle is still in
// the plan, and of an app that was refused already. It records the refusals.
func (q *quitState) resolveAll(pl *Plan) {
	have := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) {
			have[a.Item.AppKey] = true
		}
	}
	for _, k := range q.order {
		qa := q.apps[k]
		if !have[k] && !qa.done {
			continue
		}
		qa.resolve(q.p)
		if ref := qa.refusal(); ref != nil {
			q.refused[k] = *ref
		}
	}
}

// dropRefused moves to Rejected every accepted item of an app that cannot be
// quit: nothing of a running app that stays is removed. Shared parts are left
// to dropShared, which refuses them once the bundle is gone.
func (q *quitState) dropRefused(pl *Plan) {
	if len(q.refused) == 0 {
		return
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		it := a.Item
		if ref, ok := q.refused[it.AppKey]; ok && IsAppItem(it) && !IsLeftover(it) && !IsShared(it) && it.AppKey != "" {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: ref.Reason,
				Detail: "the app cannot be quit, so none of it is removed: " + ref.Detail})
			continue
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// fill writes the quit and settings parts of the plan, after the accepted list
// is final.
func (q *quitState) fill(pl *Plan) {
	pl.QuitApps, pl.SettingsApps = q.order, q.settings
	have := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) {
			have[a.Item.AppKey] = true
		}
	}
	for _, k := range q.order {
		ref, refused := q.refused[k]
		if !have[k] && !refused {
			continue // the bundle was refused for another reason: nothing to quit
		}
		qa := q.apps[k]
		qa.resolve(q.p)
		qp := QuitPlan{AppKey: k, Name: qa.app.Name, BundleID: qa.app.BundleID, BundlePath: qa.app.BundlePath,
			BundleItem: qa.bundle.ID, Identity: qa.bundle.Identity,
			Parts: append([]string(nil), qa.app.Parts...), Owners: append([]string(nil), qa.app.Owners...),
			Programs: append([]string(nil), qa.app.Programs...), RootStops: append([]string(nil), qa.rootStops...)}
		if refused {
			qp.Refused = &QuitRefusal{Reason: ref.Reason, Detail: ref.Detail}
		} else {
			for _, m := range qa.set.Members {
				qp.Running = append(qp.Running, RunFact{Name: m.Name, PID: m.PID, Start: m.Start, Exe: m.Exe, UID: m.UID,
					Kind: m.Kind, Main: m.Main, BundlePath: m.BundlePath, BundleID: m.BundleID})
				if m.Kind == memory.MemberApplication {
					qp.Ask = append(qp.Ask, m.Name)
				}
			}
			for _, m := range qa.set.RootStopped {
				qp.RootStopped = append(qp.RootStopped, RunFact{Name: m.Name, PID: m.PID, Start: m.Start, Exe: m.Exe, UID: m.UID,
					Kind: m.Kind, Main: m.Main, BundlePath: m.BundlePath, BundleID: m.BundleID})
			}
			qp.Jobs = q.jobsOf(k)
		}
		pl.Quits = append(pl.Quits, qp)
	}
	for _, k := range q.settings {
		if !have[k] {
			continue
		}
		b := q.bundles[k]
		sp := SettingsPlan{AppKey: k, Name: nameOfApp(b), BundleID: b.App, BundlePath: b.Path}
		facts, err := q.factsOf(sp)
		switch {
		case errors.Is(err, errNoSettings):
			// The engine cannot read permissions at all: that is not a read that
			// came back unreadable, so nothing is reset, and the person is pointed
			// to System Settings.
			sp.Why = err.Error()
			sp.Left = []LeftEntry{{Plain: "Privacy and Security", Pane: perms.PanePrivacy}}
		case err != nil:
			sp.ResetAll, sp.Why = true, fmt.Sprintf("the permissions of the app could not be read: %v", err)
		default:
			sp.Reset, sp.Left, sp.ResetAll, sp.Why = facts.Reset, facts.Left, facts.Unreadable, facts.Why
		}
		// A reset of all works by id, so it would reach another copy too, and the
		// run refuses it. The plan does not promise it.
		if facts.SharedID && (sp.ResetAll || len(sp.Reset) > 0) || sp.ResetAll && otherCopy(q.all, b) {
			sp.ResetAll, sp.Reset = false, nil
			sp.Left = append(sp.Left, LeftEntry{Plain: "Privacy and Security (another installed copy carries the same id)", Pane: perms.PanePrivacy})
		}
		sp.Stop = q.jobsOf(k)
		pl.Settings = append(pl.Settings, sp)
	}
}

// jobsOf lists the jobs of an app that an uninstall would stop: the loaded jobs
// of the person's domain tied to it by its program, its registration or its id.
// A seam that is missing or fails lists none, and then none is stopped.
func (q *quitState) jobsOf(key string) []JobFact {
	if jobs, ok := q.jobs[key]; ok {
		return jobs
	}
	var out []JobFact
	if q.p.d.Jobs != nil {
		b := q.bundles[key]
		if list, err := q.p.d.Jobs(b.App, b.Path); err == nil {
			for _, j := range list {
				if j.WhyNot != "" || j.Loaded == startup.No {
					continue
				}
				out = append(out, JobFact{Label: j.Label, Kind: j.Kind, Scope: j.Scope, Match: j.Match, Loaded: j.Loaded,
					LoadedFrom: j.LoadedFrom, Running: j.Running, Plist: j.Plist})
			}
		}
	}
	q.jobs[key] = out
	return out
}

// errNoSettings is the answer of a plan whose Deps have no Settings seam.
var errNoSettings = errors.New("this engine cannot read permissions")

func (q *quitState) factsOf(sp SettingsPlan) (SettingsFacts, error) {
	if f, ok := q.facts[sp.AppKey]; ok {
		return f, nil
	}
	if q.p.d.Settings == nil {
		return SettingsFacts{}, errNoSettings
	}
	f, err := q.p.d.Settings(SettingsQuery{AppKey: sp.AppKey, Name: sp.Name, BundleID: sp.BundleID, BundlePath: sp.BundlePath})
	if err != nil {
		return SettingsFacts{}, err
	}
	q.facts[sp.AppKey] = f
	return f, nil
}

// cloneQuit copies the quit and settings parts of a plan so that a plan taken
// out of the store shares nothing with it.
func cloneQuit(c *Plan, p *Plan) {
	c.QuitApps = append([]string(nil), p.QuitApps...)
	c.SettingsApps = append([]string(nil), p.SettingsApps...)
	c.QuitOwners = append([]string(nil), p.QuitOwners...)
	c.OwnerQuits = append([]OwnerQuit(nil), p.OwnerQuits...)
	if p.Quits != nil {
		c.Quits = make([]QuitPlan, len(p.Quits))
		for i, q := range p.Quits {
			q.Parts = append([]string(nil), q.Parts...)
			q.Owners = append([]string(nil), q.Owners...)
			q.Programs = append([]string(nil), q.Programs...)
			q.Running = append([]RunFact(nil), q.Running...)
			q.RootStops = append([]string(nil), q.RootStops...)
			q.RootStopped = append([]RunFact(nil), q.RootStopped...)
			q.Ask = append([]string(nil), q.Ask...)
			q.Jobs = append([]JobFact(nil), q.Jobs...)
			if q.Refused != nil {
				r := *q.Refused
				q.Refused = &r
			}
			c.Quits[i] = q
		}
	}
	if p.Settings != nil {
		c.Settings = make([]SettingsPlan, len(p.Settings))
		for i, s := range p.Settings {
			s.Reset = append([]ResetEntry(nil), s.Reset...)
			s.Stop = append([]JobFact(nil), s.Stop...)
			s.Left = append([]LeftEntry(nil), s.Left...)
			c.Settings[i] = s
		}
	}
}

// dropOrphanQuits rejects an item marked needs_quit whose app has no bundle in
// the plan after every other drop: nothing would quit the app, since a quit
// entry exists only with an accepted bundle.
func dropOrphanQuits(pl *Plan) {
	have := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) {
			have[a.Item.AppKey] = true
		}
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		if a.NeedsQuit && !have[a.Item.AppKey] {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: ReasonOwnerRunning,
				Detail: "the app is running and its bundle is not in this plan, so nothing would quit it"})
			continue
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}
