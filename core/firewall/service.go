package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The errors of the service. A rule the store refuses is returned as the
// store's own error, which starts with "firewall: ".
var (
	ErrNoRule = errors.New("firewall: no such rule")
	ErrClosed = errors.New("firewall: the helper is leaving")
	// ErrLoad and ErrSave wrap a failure to read or write the rule file. The
	// wrapped text can hold a path.
	ErrLoad = errors.New("firewall: the rule file could not be read")
	ErrSave = errors.New("firewall: the rule file could not be saved")
)

// Service is the one owner of the rule file and of pf. Every method that reads
// or changes the rules takes the lock, so Apply and Clear never run at the same
// time.
type Service struct {
	// OnRules, when set, is told the rule file each time the service loaded or
	// saved it, under the service's lock: it must not call back or wait.
	OnRules func(State)
	// OnNames, when set, is told the rules for one app and a name with the
	// addresses seen for them, after OnRules and at each refresh, under the
	// service's lock: it must not call back or wait. A firewall that is off has none.
	OnNames func([]AppName)

	// Path is the rule file; the helper passes
	// "/Library/Application Support/Preen/firewall.json".
	Path string
	PF   PF
	// Inputs is called under the lock before each Generate; nil gives Inputs{}.
	Inputs func() Inputs
	// Live gives the names and addresses the helper's reader holds now; nil
	// gives none.
	Live func() []Seen
	// Learned keeps the addresses of the names the rules ask for; nil keeps
	// none, and a name then blocks only what Live holds.
	Learned *Learned
	// Keep gives the addresses a name may never block (DNS servers, gateways);
	// nil gives none beyond Inputs.
	Keep func() []netip.Addr
	// WantNames is told, after each Start and each saved change, whether the
	// firewall needs host names; nil tells nobody.
	WantNames func(bool)
	// InputsProblem gives "" or the text of a table Inputs could not read and
	// kept the old one of; it goes into the apply error. nil gives none.
	InputsProblem func() string
	// Lists gives the data of the built-in lists by list id; nil gives none. It
	// is called at most once per call of the service. A list with the version
	// already held is kept as it was. A list it does not give has no data: it
	// blocks nothing, and its view says so.
	Lists func() map[string]ListData
	// Damaged says whether the data of a built-in list (for a geography list,
	// the country table) has a file that cannot be used; nil says never.
	Damaged func(id string) bool
	// ListsDir is the folder of the person's own lists; the helper passes
	// "/Library/Application Support/Preen/lists". "" holds no own list.
	ListsDir string

	mu     sync.Mutex
	closed bool
	// lastApply is "" or the text of the last failed Apply or Clear of this
	// process: pf is then not what the saved rules say, and every View says so
	// until an Apply or Clear works.
	lastApply string
	// applied is the set the last Apply of this process loaded, nil when the
	// last Apply or Clear failed or was a Clear.
	applied *Output
	// index is applied as Blocked reads it, without the lock.
	index atomic.Pointer[blockIndex]
	// Own gives the addresses of the Mac's own interfaces; Blocked never
	// reports one as blocked, as pf passes them on lo0. nil reads the interfaces
	// of the Mac (ownAddrs).
	Own     func() []netip.Addr
	ownMu   sync.Mutex
	ownSeen map[netip.Addr]struct{}
	ownAt   time.Time
	// needNames is what WantNames was last told; read without the lock.
	needNames atomic.Bool
	// seen is the sum of the rule file as this service last loaded or saved
	// it; zero before the first. A Refresh that loads another sum takes a
	// change saved beside the service (by the command line).
	seen [32]byte
	// lists is the data of the built-in lists as Lists last gave it, with the
	// set of each list's domains, made once per version.
	lists map[string]*listEntry
	// listBuilds counts the sets made, for the tests.
	listBuilds int
	// users reads the files of ListsDir; own is what it last gave, oldest
	// first, and ownProblem the text of the files it skipped.
	users userStore
	// repairedAt and repairedFrom are View.RepairedAt and RepairedFrom.
	repairedAt   int64
	repairedFrom string
	// stand is the state in force while the rule file is not taken: damaged
	// and not yet saved anew (unsaved), or of a newer version.
	stand   *State
	unsaved bool
	// ensureFailed says that a missing rule file could not be written.
	ensureFailed bool
	// standRun says that stand is for a file found damaged while the service ran.
	standRun bool
	// removing is the id of the own list RemoveList is taking away.
	removing string
	// MarkerPath is the file that holds a choice of on or off until the Mac
	// starts again (choice.go); "" holds it in memory only.
	MarkerPath string
	choice     *choice
	choiceRead bool
	// ownApplied names the own lists of the set last applied.
	ownApplied string
	own        []*userFile
	ownProblem string
	// learnedRead and learnedWrite say that the last read (at Begin) or the
	// last write (Flush) of the learned addresses failed. Each clears at the
	// next success.
	learnedRead, learnedWrite bool

	// timer is the one timer of the timed rules, set for the earliest end
	// time (timerAt) of the rule file as last loaded or saved; nil when no
	// rule has one. It is set again after every change and at Start, and
	// stopped by Close.
	timer   *time.Timer
	timerAt int64

	// stamp is the stamp of the rule file before it was last loaded and
	// cached the state it gave; "" when there is none. loadProblem is the text
	// of a rule file that could not be read at the last refresh.
	stamp       string
	cached      State
	loadProblem string

	// stageMu guards stage, the one list that comes in parts (staging.go).
	stageMu sync.Mutex
	stage   *listStage
}

// ListData is the data of one built-in list: its texts, its domains in
// canonical form, sorted, and the version of its data file.
type ListData struct {
	Name, Source, Licence string
	Domains               []string
	Version               int64
}

// ListInfo is what a view says of a built-in list. Without data, Available is
// false and the rest is empty.
type ListInfo struct {
	Available             bool
	Name, Source, Licence string
	Domains               int
	Version               int64
	// Damaged is set, without data, when the data file cannot be used.
	Damaged bool
}

type listEntry struct {
	data ListData
	set  map[string]struct{}
}

// Seen is one address the helper saw given for a name.
type Seen struct {
	Name string
	Addr netip.Addr
}

// View is the rules and the state of pf after a call.
type View struct {
	// State is the rule file as loaded or as just saved.
	State  State
	Status []RuleStatus
	// Cut says that some address was left out of a table. CutSources says
	// which rules and lists lost addresses; it is empty when nothing was cut.
	Cut        bool
	CutSources []CutSource
	// Active says that Preen holds an enable reference of pf after the call.
	Active bool
	// RepairedAt is when the helper found the rule file damaged at its start
	// and replaced it, 0 when it did not; RepairedFrom is RepairedCopy or
	// RepairedDefault.
	RepairedAt   int64
	RepairedFrom string
	// RepairUnsaved says that the repaired rules could not be saved yet.
	RepairUnsaved bool
	// Until says how long State.Enabled holds when the rule file does not say
	// it: UntilRestart, UntilHelper or "".
	Until string
	// ApplyError is "" or the text of the last failed Apply or Clear: of this
	// call, or of an earlier call or the start when nothing has worked since.
	ApplyError string
	// Lists says, for each built-in list id, whether it has data and what.
	Lists map[string]ListInfo
	// UserLists are the person's own lists, oldest first, without their
	// names.
	UserLists []UserListInfo
	// GeoBlocked are the places blocked now (Output.Places); empty when the
	// firewall is off.
	GeoBlocked []GeoPlace
	// Guarded are the update hosts a rule or list would have blocked and that
	// stayed reachable (Output.Guarded).
	Guarded []string
}

// UserListInfo is what a view says of one of the person's own lists.
type UserListInfo struct {
	ID, Name, Action string
	Added            int64
	Domains          int
}

// loadLists calls Lists once and keeps its data. A list of a version already
// held keeps its data and its set; a new version gets a new set; a list Lists
// no longer gives is dropped. Ids that are not built-in lists are ignored.
func (s *Service) loadLists() {
	if s.Lists == nil {
		return
	}
	got := s.Lists()
	next := make(map[string]*listEntry, len(got))
	for id, d := range got {
		if _, geo := GeographyList(id); !IsBuiltinID(id) || geo {
			continue
		}
		if old := s.lists[id]; old != nil && old.data.Version == d.Version {
			next[id] = old
			continue
		}
		next[id] = &listEntry{data: d, set: ListSet(d.Domains)}
		s.listBuilds++
	}
	s.lists = next
}

// loadOwn reads the person's own lists. A file that fails a check is left out
// and its text is kept for the view.
func (s *Service) loadOwn() {
	s.users.dir = s.ListsDir
	own, problems := s.users.load()
	own = slices.DeleteFunc(own, func(f *userFile) bool { return f.list.ID == s.removing })
	s.own = own
	s.ownProblem = strings.Join(problems, "; ")
}

// ownInfo says what the service holds of the person's own lists.
func (s *Service) ownInfo() []UserListInfo {
	out := make([]UserListInfo, 0, len(s.own))
	for _, f := range s.own {
		l := f.list
		out = append(out, UserListInfo{ID: l.ID, Name: l.Name, Action: l.Action, Added: l.Added, Domains: len(l.Domains)})
	}
	return out
}

// TextStoreUnreadable is what the state says while a changed rule file cannot
// be read: the rules in force stay.
const TextStoreUnreadable = "The firewall's rule file could not be read, so Preen keeps the rules it has."

// TextClearPending is what the state says while a Clear that failed has not
// been retried with success.
const TextClearPending = "The firewall's rules could not be removed. Preen will try again."

// The texts of a failed read or write of the learned addresses.
const (
	TextLearnedWrite = "Preen could not save the addresses it learned. Blocking by name may miss some sites."
	TextLearnedRead  = "Preen could not read the addresses it learned. They are learned again as sites are visited."
)

// applyError is the text of the last failed Apply or Clear, with the own list
// files that were skipped, a city table that could not be read, and a Clear
// that failed and is not yet done.
func (s *Service) applyError() string {
	var parts []string
	if s.lastApply != "" {
		parts = append(parts, s.lastApply)
	}
	if s.ownProblem != "" {
		parts = append(parts, s.ownProblem)
	}
	if s.loadProblem != "" {
		parts = append(parts, s.loadProblem)
	}
	if s.InputsProblem != nil {
		if p := s.InputsProblem(); p != "" {
			parts = append(parts, p)
		}
	}
	if s.stand != nil && s.standRun {
		parts = append(parts, TextStoreUnreadable)
	}
	if s.PF.ClearPending() {
		parts = append(parts, TextClearPending)
	}
	if s.learnedRead {
		parts = append(parts, TextLearnedRead)
	}
	if s.learnedWrite {
		parts = append(parts, TextLearnedWrite)
	}
	return strings.Join(parts, "; ")
}

// retryClear runs the Clear that failed before, when the marker says there is
// one, so that it comes before any Apply. Its failure leaves the marker.
func (s *Service) retryClear(ctx context.Context) error {
	if !s.PF.ClearPending() {
		return nil
	}
	return s.PF.Clear(context.WithoutCancel(ctx))
}

// listInfo says what the service holds for each built-in list. A geography
// list is available when the country table is loaded (countries), with the
// catalogue's name and no names.
func (s *Service) listInfo(countries bool) map[string]ListInfo {
	out := make(map[string]ListInfo, len(catalogue))
	for _, id := range ListIDs() {
		if g, ok := GeographyList(id); ok {
			out[id] = ListInfo{Damaged: !countries && s.damaged(id)}
			if countries {
				out[id] = ListInfo{Available: true, Name: g.Name}
			}
			continue
		}
		e := s.lists[id]
		if e == nil {
			out[id] = ListInfo{Damaged: s.damaged(id)}
			continue
		}
		out[id] = ListInfo{Available: true, Name: e.data.Name, Source: e.data.Source, Licence: e.data.Licence,
			Domains: len(e.data.Domains), Version: e.data.Version}
	}
	return out
}

func (s *Service) damaged(id string) bool { return s.Damaged != nil && s.Damaged(id) }

// countriesLoaded says whether the country table is loaded: in.Country is
// set when in came from Inputs, else Inputs is asked.
func (s *Service) countriesLoaded(in Inputs, asked bool) bool {
	if asked || s.Inputs == nil {
		return in.Country != nil
	}
	return s.Inputs().Country != nil
}

// inputs takes the inputs of one Generate, under the lock: Inputs, then Keep,
// the lists loadLists kept, then the names. With Learned, the file is loaded
// again (Begin) and each name resolves to its kept addresses with what Live
// holds now added. The error is that of Begin; the work goes on with an empty
// set.
func (s *Service) inputs() (Inputs, error) {
	in := Inputs{}
	if s.Inputs != nil {
		in = s.Inputs()
	}
	in.CountryDamaged = in.Country == nil && s.damaged("geo-kp")
	if s.Keep != nil {
		in.Keep = s.Keep()
	}
	if s.Lists != nil {
		in.Lists = make(map[string][]string, len(s.lists))
		in.ListSets = make(map[string]map[string]struct{}, len(s.lists))
		for id, e := range s.lists {
			in.Lists[id] = e.data.Domains
			in.ListSets[id] = e.set
		}
	}
	if len(s.own) > 0 {
		in.UserLists = make([]UserList, 0, len(s.own))
		in.UserSets = make(map[string]map[string]struct{}, len(s.own))
		for _, f := range s.own {
			in.UserLists = append(in.UserLists, f.list)
			in.UserSets[f.list.ID] = f.set
		}
	}
	var live liveIndex
	if s.Live != nil {
		live = indexLive(s.Live())
	}
	if s.Learned == nil {
		if s.Live != nil {
			in.Resolved = live.find
			in.Names = live.names
		}
		return in, nil
	}
	err := s.Learned.Begin()
	s.learnedRead = err != nil
	l := s.Learned
	in.Resolved = func(name string, subdomains bool) []netip.Addr {
		return l.Resolve(name, subdomains, live.find(name, subdomains))
	}
	in.Names = func() []string { return append(live.names(), l.Names(true)...) }
	return in, err
}

// flush saves the learned addresses after a Generate.
func (s *Service) flush() error {
	if s.Learned == nil {
		return nil
	}
	_, err := s.Learned.Flush()
	s.learnedWrite = err != nil
	return err
}

// liveIndex finds the live addresses of a name: exact holds each name,
// under holds each name and every parent of it, so that a.b.example.com
// counts for b.example.com and example.com.
type liveIndex struct {
	exact, under map[string][]netip.Addr
}

func indexLive(seen []Seen) liveIndex {
	x := liveIndex{exact: map[string][]netip.Addr{}, under: map[string][]netip.Addr{}}
	for _, s := range seen {
		if !s.Addr.IsValid() {
			continue
		}
		name, ok := canonicalHost(s.Name)
		if !ok {
			continue
		}
		x.exact[name] = append(x.exact[name], s.Addr)
		for n := name; ; {
			x.under[n] = append(x.under[n], s.Addr)
			i := strings.IndexByte(n, '.')
			if i < 0 {
				break
			}
			n = n[i+1:]
		}
	}
	return x
}

// names gives every name the index holds with its subdomains: each name seen
// and each parent of it.
func (x liveIndex) names() []string {
	out := make([]string, 0, len(x.under))
	for n := range x.under {
		out = append(out, n)
	}
	return out
}

func (x liveIndex) find(name string, subdomains bool) []netip.Addr {
	if subdomains {
		return x.under[name]
	}
	return x.exact[name]
}

// needsNames says whether the firewall needs host names: it is on, and a
// domain or host rule exists, or a built-in list or an own list is on.
func (s *Service) needsNames(st State) bool {
	if !st.Enabled {
		return false
	}
	for _, r := range st.Rules {
		if r.Kind == KindDomain || r.Kind == KindHost {
			return true
		}
	}
	for _, l := range catalogue {
		if l.Category != CategoryGeography && st.ListOn(l.ID) {
			return true
		}
	}
	for _, f := range s.own {
		if st.ListOn(f.list.ID) {
			return true
		}
	}
	return false
}

// wantNames records need and tells WantNames.
func (s *Service) wantNames(need bool) {
	s.needNames.Store(need)
	if s.WantNames != nil {
		s.WantNames(need)
	}
}

// NeedsNames says whether the firewall needs host names, as WantNames was
// last told. It does not wait for the lock.
func (s *Service) NeedsNames() bool { return s.needNames.Load() }

// setApplied records the result of an Apply (out) or a Clear (nil).
func (s *Service) setApplied(out *Output, err error) {
	s.lastApply = ""
	s.applied = nil
	if err != nil {
		s.lastApply = err.Error()
		s.setIndex(nil)
		return
	}
	s.applied = out
	s.setIndex(out)
	s.reindex()
}

// pfDoubt is "" or why pf does not evaluate the rules that were loaded.
func (s *Service) pfDoubt() string {
	switch {
	case s.PF.Outside():
		return TextPFOff
	case s.PF.Replaced():
		return TextPFReplaced
	}
	return ""
}

// reindex keeps Blocked to what pf does: nothing while pf does not evaluate
// the rules, and the applied set again once it does.
func (s *Service) reindex() {
	switch {
	case s.pfDoubt() != "":
		s.setIndex(nil)
	case s.applied != nil && s.index.Load() == nil:
		s.setIndex(s.applied)
	}
}

// sameSet says whether two rule sets load the same anchor and tables.
func sameSet(a, b Output) bool {
	if a.Anchor != b.Anchor || len(a.Tables) != len(b.Tables) {
		return false
	}
	for k, av := range a.Tables {
		bv, ok := b.Tables[k]
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if av[i] != bv[i] {
				return false
			}
		}
	}
	return true
}

func (s *Service) load() (State, error) {
	st, err := s.loadFile()
	if err != nil {
		return State{}, err
	}
	if c := s.activeChoice(); c != nil {
		st.Enabled = c.on
	}
	return st, nil
}

func (s *Service) loadFile() (State, error) {
	st, err := Load(s.Path)
	if s.stand != nil {
		missing := false
		if err == nil {
			_, serr := os.Lstat(s.Path)
			missing = errors.Is(serr, os.ErrNotExist)
		}
		if err == nil && !missing {
			s.stand, s.unsaved = nil, false
			return st, nil
		}
		if missing || errors.Is(err, ErrDamaged) || errors.Is(err, ErrNewer) {
			return s.stand.withoutExpired(nowUnix()), nil
		}
	}
	// A file that goes bad or missing under a running service leaves the rules
	// in force, and saveRepair mends it.
	if s.seen != [32]byte{} {
		if errors.Is(err, ErrDamaged) || errors.Is(err, ErrNewer) {
			return s.standInRunning(err)
		}
		if err == nil && errors.Is(existing(s.Path), os.ErrNotExist) {
			from := RepairedCopy
			copied, ok := goodCopy(s.Path)
			switch {
			case ok:
			case s.cached.Version != 0:
				copied = s.cached
			default:
				copied, from = DefaultState(), RepairedDefault
			}
			s.standOn(copied, from)
			return copied.withoutExpired(nowUnix()), nil
		}
	}
	if err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrLoad, err)
	}
	return st, nil
}

// standInRunning stands in for a file found damaged or newer while the service
// runs. Without a copy the rules it holds are better than the default.
func (s *Service) standInRunning(cause error) (State, error) {
	st, from, err := standIn(s.Path)
	if err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrLoad, err)
	}
	if from == "" {
		return st, nil
	}
	if _, ok := goodCopy(s.Path); !ok && s.cached.Version != 0 {
		st = s.cached
		var newer newerError
		if errors.As(cause, &newer) {
			if newer.enabled != nil {
				st.Enabled = *newer.enabled
			}
		} else {
			from = RepairedCopy
		}
	}
	s.standOn(st, from)
	s.standRun = from != RepairedNewer
	return st.withoutExpired(nowUnix()), nil
}

// standOn puts st in force while the rule file is not taken.
func (s *Service) standOn(st State, from string) {
	// A newer file is told once: its time is that of the file, so it is the
	// same at each start of the helper.
	s.repairedAt, s.repairedFrom = nowUnix(), from
	if fi, err := os.Lstat(s.Path); from == RepairedNewer && err == nil {
		s.repairedAt = fi.ModTime().Unix()
	}
	s.stand, s.unsaved, s.standRun = &st, from != RepairedNewer, false
}

// ownKey names the own lists held now.
func (s *Service) ownKey() string {
	var b strings.Builder
	for _, f := range s.own {
		b.WriteString(f.list.ID)
		b.WriteByte(' ')
	}
	return b.String()
}

// viewLocked is the View of st. The caller holds s.mu.
func (s *Service) viewLocked(st State) View {
	s.loadLists()
	s.loadOwn()
	in, _ := s.inputs()
	out := Generate(st, in)
	v := View{State: st, Status: out.Status, Cut: out.Cut || len(out.CutSources) > 0, CutSources: out.CutSources, ApplyError: s.applyError(), Lists: s.listInfo(s.countriesLoaded(in, true)),
		RepairedAt: s.repairedAt, RepairedFrom: s.repairedFrom, RepairUnsaved: s.unsaved,
		Until: s.until(), UserLists: s.ownInfo(), GeoBlocked: out.Places, Guarded: out.Guarded}
	s.active(&v)
	return v
}

// View loads the rules and generates the rule set. It changes no rule and never
// writes the learned addresses; it may ask pf whether it is on.
func (s *Service) View() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	st, err := s.load()
	if err != nil {
		return View{}, err
	}
	return s.viewLocked(st), nil
}

// ensureFolder makes the folder of a file when it is missing, with mode: 0755
// for the folder of the rule file (the files in it are 0600), 0700 for the
// firewall folder, as PF.checkDir makes it. The folder, or the parent it is
// made in, passes the check of the firewall folder: a real folder, and as root
// owned by root and closed to writes by the group and others.
func ensureFolder(path string, mode os.FileMode) error {
	dir := filepath.Dir(path)
	err := checkFolder(dir)
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := checkFolder(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkFolder(dir)
}

// Add adds a new rule. Its id must be empty: the service gives it one.
func (s *Service) Add(ctx context.Context, r Rule) (View, error) {
	if r.ID != "" {
		return View{}, refuse("a new rule has no id")
	}
	r.ID = NewID()
	return s.change(ctx, func(st State) (State, error) {
		if r.Timed() {
			// The shape first, then the end time by the helper's own clock,
			// under the lock: the client's clock is never asked.
			if _, err := r.Normalized(); err != nil {
				return st, err
			}
			if err := CheckUntilAhead(r.Until, nowUnix()); err != nil {
				return st, err
			}
		}
		return st.Add(r)
	})
}

// Replace puts r in place of the rule with its id; an unknown id is ErrNoRule.
func (s *Service) Replace(ctx context.Context, r Rule) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		found := false
		for _, o := range st.Rules {
			if o.ID == r.ID {
				found = true
				break
			}
		}
		if !found {
			return st, ErrNoRule
		}
		return st.Replace(r)
	})
}

// Remove takes out the rule with this id; an unknown id is ErrNoRule.
func (s *Service) Remove(ctx context.Context, id string) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		out, ok := st.Remove(id)
		if !ok {
			return st, ErrNoRule
		}
		return out, nil
	})
}

// Enable turns the firewall on or off.
func (s *Service) Enable(ctx context.Context, on bool) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	s.PF.ForgetOutside()
	v, err := s.changeLocked(ctx, func(st State) (State, error) {
		st.Enabled = on
		return st, nil
	})
	if err != nil && s.cannotKeep(err) {
		return s.chooseForNow(ctx, on, err)
	}
	return v, err
}

// SetStrict keeps the choice of strict mode with the other switches. Whether
// it may be turned on is the caller's to decide.
func (s *Service) SetStrict(ctx context.Context, on bool) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		st.Strict = on
		return st, nil
	})
}

// Reapply sets pf again from the saved state, which stays as it is. The state
// is read and applied under one lock, so no change of the person is undone.
func (s *Service) Reapply(ctx context.Context) (View, error) {
	return s.change(ctx, func(st State) (State, error) { return st, nil })
}

// SetRule turns one rule on or off; an unknown id is ErrNoRule.
func (s *Service) SetRule(ctx context.Context, id string, on bool) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		rules := st.copyRules()
		for i := range rules {
			if rules[i].ID == id {
				if rules[i].Timed() {
					return st, refuse(TextUntilNoOff)
				}
				rules[i].Off = !on
				st.Rules = rules
				return st, nil
			}
		}
		return st, ErrNoRule
	})
}

// SetList turns a list on or off: a built-in list or an own list that
// exists. Another id is refused.
func (s *Service) SetList(ctx context.Context, id string, on bool) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	if IsUserListID(id) {
		s.loadOwn()
		found := false
		for _, f := range s.own {
			found = found || f.list.ID == id
		}
		if !found {
			return View{}, ErrNoList
		}
	} else if !IsBuiltinID(id) {
		return View{}, refuse("the rule file names a list that does not exist")
	}
	return s.changeLocked(ctx, func(st State) (State, error) {
		st.Lists = copyLists(st)
		s.pruneUserKeys(st.Lists)
		st.Lists[id] = on
		return st, nil
	})
}

// change is every changing method: load, make the new state, save it, then
// apply it to pf (or clear pf when the firewall is off). A failure of pf is
// not an error of the call: the saved rules stay and the view says so.
func (s *Service) change(ctx context.Context, edit func(State) (State, error)) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	return s.changeLocked(ctx, edit)
}

// changeLocked is change under the lock the caller holds.
func (s *Service) changeLocked(ctx context.Context, edit func(State) (State, error)) (View, error) {
	// A rule file that went missing is written again first, from what the
	// service holds.
	if s.seen != [32]byte{} && errors.Is(existing(s.Path), os.ErrNotExist) {
		if _, err := s.loadFile(); err == nil {
			_ = s.saveRepair()
		}
	}
	// A choice held for now goes into the file with the next change that can
	// be saved, so that it does not come undone then.
	now := s.activeChoice()
	next, err := Edit(s.Path, func(st State) (State, error) {
		if now != nil {
			st.Enabled = now.on
		}
		return edit(st)
	})
	if err != nil {
		return View{}, err
	}
	s.dropChoice()
	s.seen, s.cached = next.sum(), next
	s.stand, s.unsaved = nil, false
	s.ruled(next)
	// The next refresh loads the file once more, whatever its stamp says.
	s.stamp = ""
	s.loadProblem = ""
	s.arm(next)
	s.loadLists()
	s.loadOwn()
	s.ownApplied = s.ownKey()
	// The learned addresses are derived data: a file that fails its checks or
	// cannot be written does not fail the change.
	// A firewall that is off resolves nothing, so its learned addresses are
	// left as they are: flushing then would drop them all.
	var in Inputs
	if next.Enabled {
		in, _ = s.inputs()
	}
	out := Generate(next, in)
	s.named(out)
	if next.Enabled {
		_ = s.flush()
	}
	v := View{State: next, RepairedAt: s.repairedAt, RepairedFrom: s.repairedFrom, RepairUnsaved: s.unsaved, Status: out.Status, Cut: out.Cut || len(out.CutSources) > 0, CutSources: out.CutSources, Lists: s.listInfo(s.countriesLoaded(in, next.Enabled)),
		UserLists: s.ownInfo(), GeoBlocked: out.Places, Guarded: out.Guarded}
	// Once started, pf is set to its end: a client that goes away does not
	// leave half a rule set.
	run := context.WithoutCancel(ctx)
	if next.Enabled {
		_ = s.retryClear(run)
		err = s.PF.Apply(run, out)
		s.setApplied(&out, err)
	} else {
		err = s.PF.Clear(run)
		s.setApplied(nil, err)
	}
	v.ApplyError = s.applyError()
	s.active(&v)
	s.wantNames(s.needsNames(next))
	return v, nil
}

func (s *Service) named(out Output) {
	if s.OnNames != nil {
		s.OnNames(out.AppNames)
	}
}

func (s *Service) ruled(st State) {
	if s.OnRules != nil {
		s.OnRules(st)
	}
}

// TextPFOff is what the page says when somebody else turned pf off. The window
// knows it by these words.
const TextPFOff = "The firewall is not active: pf was turned off outside Preen."

// TextPFReplaced is what the page says when pf no longer reaches Preen's rules.
const TextPFReplaced = "The firewall is not active: another program replaced the rules of pf."

// active sets v.Active from the token file, after asking pf when its last answer
// is old. An error reading it counts as not
// active and is added to ApplyError.
func (s *Service) active(v *View) {
	if v.State.Enabled {
		s.PF.Check(context.Background(), askAfter)
		s.reindex()
		if text := s.pfDoubt(); text != "" {
			v.Active, v.ApplyError = false, text
			v.Status = slices.Clone(v.Status)
			for i := range v.Status {
				v.Status[i].Enforced, v.Status[i].Reason = false, text
			}
			return
		}
	}
	ps, err := s.PF.State()
	if err != nil {
		if v.ApplyError != "" {
			v.ApplyError += "; "
		}
		v.ApplyError += err.Error()
		return
	}
	v.Active = ps.Token != ""
}

// Start is called once when the helper starts. When the firewall is on it
// loads the rule set again (pf forgets it at a restart of the Mac). When it is
// off it does nothing at all.
func (s *Service) Start(ctx context.Context) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	stamp := StatStamp(s.Path)
	st, err := s.load()
	// A rule file that is damaged or of a newer version does not leave the
	// firewall off: its rules come into force first, saving comes after.
	if errors.Is(err, ErrDamaged) || errors.Is(err, ErrNewer) {
		var from string
		if st, from, err = standIn(s.Path); err == nil && from != "" {
			s.standOn(st, from)
		}
	} else if _, serr := os.Lstat(s.Path); err == nil && s.stand == nil && errors.Is(serr, os.ErrNotExist) {
		// A missing file that could not be written: the copy, else the default.
		if copied, ok := goodCopy(s.Path); ok {
			st = copied
			s.standOn(st, RepairedCopy)
		} else if s.ensureFailed {
			st = DefaultState()
			s.standOn(st, RepairedDefault)
		}
	}
	if c := s.activeChoice(); c != nil && err == nil {
		st.Enabled = c.on
	}
	if err != nil {
		s.wantNames(false)
		return err
	}
	if s.stand == nil {
		s.copyNow()
	}
	s.stamp, s.cached = stamp, st
	s.seen = st.sum()
	s.ruled(st)
	s.arm(st)
	s.loadOwn()
	s.ownApplied = s.ownKey()
	defer func() { s.wantNames(s.needsNames(st)) }()
	// After the rules are in force: the damaged file is kept and the state
	// saved. A failure is tried again at the next refresh.
	defer func() {
		if serr := s.saveRepair(); serr != nil {
			err = errors.Join(err, serr)
		}
	}()
	// A Clear that failed before the helper stopped is done again first, so
	// that nothing is applied on top of it. It runs when the file says off too.
	cerr := s.retryClear(ctx)
	if !st.Enabled {
		// An earlier run may have left rules or a reference in pf: the file was
		// turned off while no helper ran, or the Turn Off was cut short.
		if cerr == nil {
			if ps, perr := s.PF.State(); perr != nil || ps.Loaded || ps.Token != "" {
				cerr = s.PF.Clear(context.WithoutCancel(ctx))
				s.setApplied(nil, cerr)
			}
		} else {
			s.setApplied(nil, cerr)
		}
		return cerr
	}
	s.loadLists()
	in, berr := s.inputs()
	out := Generate(st, in)
	s.named(out)
	ferr := s.flush()
	err = s.PF.Apply(context.WithoutCancel(ctx), out)
	s.setApplied(&out, err)
	// The learned addresses go to the log of the start only; the rules are
	// applied with what could be kept.
	return errors.Join(cerr, err, berr, ferr)
}

// saveRepair saves a repaired state that is not saved yet. The caller holds
// s.mu.
func (s *Service) saveRepair() error {
	if !s.unsaved || s.stand == nil {
		return nil
	}
	st := *s.stand
	c := s.activeChoice()
	if c != nil {
		st.Enabled = c.on
	}
	if err := repair(s.Path, st); err != nil {
		return err
	}
	if c != nil {
		s.dropChoice()
	}
	s.stand, s.unsaved, s.stamp = nil, false, ""
	return nil
}

// copyNow makes the copy of a file from before there were copies, and brings
// an older one up to date, under the store's lock.
func (s *Service) copyNow() {
	unlock, err := lockFile(s.Path)
	if err != nil {
		return
	}
	defer unlock()
	st, err := Load(s.Path)
	if err != nil || existing(s.Path) != nil {
		return
	}
	b, err := st.encode()
	if err != nil {
		return
	}
	if old, err := os.ReadFile(s.Path + copySuffix); err != nil || !bytes.Equal(old, b) {
		keepCopy(s.Path, b)
	}
}

// Refresh applies the rule set again with the names seen since: nothing when
// the service is closed, when the file says off, or when no rule needs names.
// Otherwise it generates, saves the learned addresses, and runs Apply only when
// the anchor or a table differs from the set this process last applied.
// applied says Apply ran; err is its failure or that of saving the learned
// addresses.
//
// A rule file that differs from the one the service last loaded or saved was
// saved beside it (by the command line): Refresh then sets pf as a change
// does, Apply when the file says on and Clear when it says off, and applied
// is true.
func (s *Service) Refresh(ctx context.Context) (applied bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, nil
	}
	// One stat per tick: a rule file with the stamp it had when it was last
	// loaded is not read again, unless a timed rule waits (it is read for the
	// clock). A file that cannot be read keeps the rules in force and says so.
	_ = s.saveRepair() // the failure was said at the start
	s.PF.Persist()
	s.PF.Check(ctx, 0)
	s.reindex()
	stamp := StatStamp(s.Path)
	var st State
	if stamp != "" && stamp == s.stamp && s.cached.nextUntil() == 0 {
		st = s.cached
	} else {
		var err error
		if st, err = s.load(); err != nil {
			s.loadProblem = TextStoreUnreadable
			return false, err
		}
		s.loadProblem = ""
		s.stamp, s.cached = stamp, st
	}
	if st.sum() != s.seen {
		s.ruled(st)
	}
	// A timed rule the command line added is timed from here.
	s.arm(st)
	s.loadOwn()
	// A Clear that failed is tried again while the file says off. With the
	// file on, the next Apply is preceded by it.
	// lastApply stands for a Clear whose marker could not be written.
	if !st.Enabled && (s.PF.ClearPending() || s.lastApply != "") {
		cerr := s.PF.Clear(context.WithoutCancel(ctx))
		s.setApplied(nil, cerr)
		s.seen = st.sum()
		s.wantNames(false)
		return true, cerr
	}
	// An own list the command line removed leaves the state as it was.
	if sum, own := st.sum(), s.ownKey(); sum != s.seen || own != s.ownApplied {
		s.seen, s.ownApplied = sum, own
		if st.Enabled {
			s.loadLists()
		}
		return true, s.reconcile(ctx, st)
	}
	// A load that failed is tried again, needed names or not, and so is one
	// whose rules are gone from the anchor.
	if st.Enabled && (s.applied == nil && s.lastApply != "" || s.applied != nil && s.PF.Lost()) {
		s.loadLists()
		return true, s.reconcile(ctx, st)
	}
	if !s.needsNames(st) {
		return false, nil
	}
	s.loadLists()
	// Said again at each refresh: a snapshot that raced a change may have
	// stopped the reader after the change asked for it.
	s.wantNames(true)
	in, _ := s.inputs()
	out := Generate(st, in)
	s.named(out)
	ferr := s.flush()
	if s.applied != nil && sameSet(*s.applied, out) {
		// The labels may differ; they never cause an Apply.
		s.relabel(out)
		return false, ferr
	}
	err = s.PF.Apply(context.WithoutCancel(ctx), out)
	s.setApplied(&out, err)
	return true, errors.Join(err, ferr)
}

// reconcile sets pf to a rule file saved beside the service, as change does
// after its save. Its error is that of Apply or Clear, or of saving the learned
// addresses.
func (s *Service) reconcile(ctx context.Context, st State) error {
	run := context.WithoutCancel(ctx)
	var err, ferr error
	if st.Enabled {
		in, _ := s.inputs()
		out := Generate(st, in)
		s.named(out)
		ferr = s.flush()
		_ = s.retryClear(run)
		err = s.PF.Apply(run, out)
		s.setApplied(&out, err)
	} else {
		s.named(Output{})
		err = s.PF.Clear(run)
		s.setApplied(nil, err)
	}
	s.wantNames(s.needsNames(st))
	return errors.Join(err, ferr)
}

// arm sets the timer for the earliest end time of st, under the lock. A timer
// already set for that time is kept; no end time stops it.
func (s *Service) arm(st State) {
	at := st.nextUntil()
	if s.closed {
		at = 0
	}
	if at == s.timerAt && (at == 0) == (s.timer == nil) {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.timerAt = at
	if at == 0 {
		return
	}
	s.timer = afterFunc(tickIn(at, nowUnix()), s.expire)
}

// maxTick is the longest the timer of the timed rules sleeps. The timer of the
// Go runtime does not count the time the Mac sleeps, so a long timer would end
// late after a wake. Each tick reads the wall clock, and a Mac that slept over
// an end removes the allow at the first tick after the wake.
const maxTick = 30 * time.Second

// tickIn is how long the timer waits when the end is at and the time is now.
func tickIn(at, now int64) time.Duration {
	return min(max(time.Duration(at-now)*time.Second, 0), maxTick)
}

// TimerAt is the end time the timer is set for, 0 when it is not set.
func (s *Service) TimerAt() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timerAt
}

// expire is what the timer runs: as a rule removal does, under the same lock,
// it saves the rule file without every timed rule past its end time (Load
// leaves them out) and loads the rule set again, which sets the timer for the
// next end time. A timer that fired early is set again.
func (s *Service) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.timerAt
	s.timer, s.timerAt = nil, 0
	if s.closed {
		return
	}
	// A tick before the end only sets the timer again; the end is read from
	// the wall clock, not counted by the timer.
	if now := nowUnix(); at > now {
		s.timerAt = at
		s.timer = afterFunc(tickIn(at, now), s.expire)
		return
	}
	// A failure leaves pf as it was; the next Refresh loads the file, which
	// leaves out the rules past their time, and sets pf without them.
	_, err := s.changeLocked(context.Background(), func(st State) (State, error) { return st, nil })
	if err != nil && s.cannotKeep(err) {
		if st, lerr := s.load(); lerr == nil {
			s.putInForce(context.Background(), st)
		}
	}
}

// putInForce sets pf to st, which no rule file took. The caller holds s.mu.
func (s *Service) putInForce(ctx context.Context, st State) {
	s.seen, s.stamp = st.sum(), ""
	s.ruled(st)
	s.arm(st)
	s.loadLists()
	s.loadOwn()
	s.ownApplied = s.ownKey()
	_ = s.reconcile(ctx, st) // what failed is in the view's ApplyError
}

// Close waits for the call that holds the lock; later calls give ErrClosed.
// It stops the timer of the timed rules.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer, s.timerAt = nil, 0
	}
	s.mu.Unlock()
	s.stageMu.Lock()
	s.dropStageLocked()
	s.stageMu.Unlock()
}
