package firewall

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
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

// Service is the one owner of the rule file and of pf. Every method takes the
// lock, so Apply and Clear never run at the same time.
type Service struct {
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
	// Lists gives the data of the built-in lists by list id; nil gives none. It
	// is called at most once per call of the service. A list with the version
	// already held is kept as it was. A list it does not give has no data: it
	// blocks nothing, and its view says so.
	Lists func() map[string]ListData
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
	users      userStore
	own        []*userFile
	ownProblem string

	// timer is the one timer of the timed rules, set for the earliest end
	// time (timerAt) of the rule file as last loaded or saved; nil when no
	// rule has one. It is set again after every change and at Start, and
	// stopped by Close.
	timer   *time.Timer
	timerAt int64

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
	Cut    bool
	// Active says that Preen holds an enable reference of pf after the call.
	Active bool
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

// applyError is the text of the last failed Apply or Clear, with the own list
// files that were skipped.
func (s *Service) applyError() string {
	switch {
	case s.lastApply == "":
		return s.ownProblem
	case s.ownProblem == "":
		return s.lastApply
	}
	return s.lastApply + "; " + s.ownProblem
}

// listInfo says what the service holds for each built-in list. A geography
// list is available when the country table is loaded (countries), with the
// catalogue's name and no names.
func (s *Service) listInfo(countries bool) map[string]ListInfo {
	out := make(map[string]ListInfo, len(catalogue))
	for _, id := range ListIDs() {
		if g, ok := GeographyList(id); ok {
			out[id] = ListInfo{}
			if countries {
				out[id] = ListInfo{Available: true, Name: g.Name}
			}
			continue
		}
		e := s.lists[id]
		if e == nil {
			out[id] = ListInfo{}
			continue
		}
		out[id] = ListInfo{Available: true, Name: e.data.Name, Source: e.data.Source, Licence: e.data.Licence,
			Domains: len(e.data.Domains), Version: e.data.Version}
	}
	return out
}

// countriesLoaded says whether the country table is loaded: in.Country is
// set when in came from Inputs, else Inputs is asked.
func (s *Service) countriesLoaded(in Inputs, asked bool) bool {
	if asked || s.Inputs == nil {
		return in.Country != nil
	}
	return s.Inputs().Country != nil
}

// inputs takes the inputs of one Generate, under the lock: Inputs, then Keep,
// the lists loadLists kept, then the names. With Learned, the file is loaded again (Begin) and each name
// resolves to its kept addresses with what Live holds now added. The error is
// that of Begin; the work goes on with an empty set.
func (s *Service) inputs() (Inputs, error) {
	in := Inputs{}
	if s.Inputs != nil {
		in = s.Inputs()
	}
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
	st, err := Load(s.Path)
	if err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrLoad, err)
	}
	return st, nil
}

// View loads the rules and generates the rule set. It runs no program and
// never writes the learned addresses.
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
	s.loadLists()
	s.loadOwn()
	in, _ := s.inputs()
	out := Generate(st, in)
	v := View{State: st, Status: out.Status, Cut: out.Cut, ApplyError: s.applyError(), Lists: s.listInfo(s.countriesLoaded(in, true)),
		UserLists: s.ownInfo(), GeoBlocked: out.Places}
	s.active(&v)
	return v, nil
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
	return s.change(ctx, func(st State) (State, error) {
		st.Enabled = on
		return st, nil
	})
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
	next, err := Edit(s.Path, edit)
	if err != nil {
		return View{}, err
	}
	s.seen = next.sum()
	s.arm(next)
	s.loadLists()
	s.loadOwn()
	// The learned addresses are derived data: a file that fails its checks or
	// cannot be written does not fail the change.
	// A firewall that is off resolves nothing, so its learned addresses are
	// left as they are: flushing then would drop them all.
	var in Inputs
	if next.Enabled {
		in, _ = s.inputs()
	}
	out := Generate(next, in)
	if next.Enabled {
		_ = s.flush()
	}
	v := View{State: next, Status: out.Status, Cut: out.Cut, Lists: s.listInfo(s.countriesLoaded(in, next.Enabled)),
		UserLists: s.ownInfo(), GeoBlocked: out.Places}
	// Once started, pf is set to its end: a client that goes away does not
	// leave half a rule set.
	run := context.WithoutCancel(ctx)
	if next.Enabled {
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

// active sets v.Active from the token file. An error reading it counts as not
// active and is added to ApplyError.
func (s *Service) active(v *View) {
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
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	st, err := s.load()
	if err != nil {
		s.wantNames(false)
		return err
	}
	s.seen = st.sum()
	s.arm(st)
	s.loadOwn()
	defer func() { s.wantNames(s.needsNames(st)) }()
	if !st.Enabled {
		return nil
	}
	s.loadLists()
	in, berr := s.inputs()
	out := Generate(st, in)
	ferr := s.flush()
	err = s.PF.Apply(context.WithoutCancel(ctx), out)
	s.setApplied(&out, err)
	// The learned addresses go to the log of the start only; the rules are
	// applied with what could be kept.
	return errors.Join(err, berr, ferr)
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
	st, err := s.load()
	if err != nil {
		return false, err
	}
	// A timed rule the command line added is timed from here.
	s.arm(st)
	s.loadOwn()
	if sum := st.sum(); sum != s.seen {
		s.seen = sum
		if st.Enabled {
			s.loadLists()
		}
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
		ferr = s.flush()
		err = s.PF.Apply(run, out)
		s.setApplied(&out, err)
	} else {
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
	d := time.Duration(at-nowUnix()) * time.Second
	s.timer = afterFunc(max(d, 0), s.expire)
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
	s.timer, s.timerAt = nil, 0
	if s.closed {
		return
	}
	// A failure leaves pf as it was; the next Refresh loads the file, which
	// leaves out the rules past their time, and sets pf without them.
	_, _ = s.changeLocked(context.Background(), func(st State) (State, error) { return st, nil })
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
