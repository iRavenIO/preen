//go:build preentest

package startup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/trash"
)

// simMac is a fake Mac with a small launchd behind the two fake runners: the
// reads answer from its state, and the four forms that change state change it.
// Nothing here starts a program.
type simMac struct {
	*fakeMac
	uid     uint32
	tool    string
	mu      sync.Mutex
	over    map[string]bool   // label -> disabled
	loaded  map[string]string // label -> the plist launchd reports
	pid     map[string]int
	byPlist map[string]string
	changes [][]string
	exit    map[string]int  // verb -> the status launchctl answers, nothing applied
	ignore  map[string]bool // verb -> status 0, nothing applied
	hook    func(args []string)
	// applyErr: the form is applied and then reported as one that ran out of
	// time. errOnly: it is reported so and not applied.
	applyErr map[string]bool
	errOnly  map[string]bool
	// moves records the paths the mover was asked about.
	moves   []string
	moveErr error
}

func newSim(t *testing.T) *simMac {
	t.Helper()
	m := newMac(t)
	uid := uint32(os.Getuid())
	t.Cleanup(SetUIDForTest(uid))
	s := &simMac{fakeMac: m, uid: uid, tool: "/usr/local/bin/tool",
		over: map[string]bool{}, loaded: map[string]string{}, pid: map[string]int{}, byPlist: map[string]string{},
		exit: map[string]int{}, ignore: map[string]bool{}, applyErr: map[string]bool{}, errOnly: map[string]bool{}}
	put(t, filepath.Join(m.sys, "usr/local/bin/tool"), "x")
	t.Cleanup(SetLaunchctlChangeForTest(s.change))
	t.Cleanup(SetMoveForTest(func(p string) (string, error) {
		s.mu.Lock()
		s.moves = append(s.moves, p)
		err := s.moveErr
		s.mu.Unlock()
		if err != nil {
			return "", err
		}
		return trash.Default().Move(p)
	}))
	s.sync()
	return s
}

func (s *simMac) u() string { return strconv.FormatUint(uint64(s.uid), 10) }

// sync rewrites the answers of the read forms from the state.
func (s *simMac) sync() {
	u := s.u()
	var labels []string
	for l := range s.loaded {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	var list, dom []string
	for _, l := range labels {
		p := "-"
		if s.pid[l] > 0 {
			p = strconv.Itoa(s.pid[l])
		}
		list = append(list, p+"\t0\t"+l)
		dom = append(dom, strconv.Itoa(s.pid[l])+" 0 "+l)
	}
	var overLabels []string
	for l := range s.over {
		overLabels = append(overLabels, l)
	}
	sort.Strings(overLabels)
	s.lc.mu.Lock()
	defer s.lc.mu.Unlock()
	a := map[string]lcAnswer{
		"list":                    {0, listText(list...)},
		"print gui/" + u:          {0, domainText("gui/"+u, dom...)},
		"print system":            {0, domainText("system")},
		"print-disabled gui/" + u: {0, disabledText(s.over, overLabels...)},
		"print-disabled system":   {0, disabledText(nil)},
	}
	for _, l := range labels {
		a["print gui/"+u+"/"+l] = lcAnswer{0, serviceText("gui/"+u, l, s.loaded[l])}
	}
	s.lc.answers = a
}

// change is the fake of the forms that change state.
func (s *simMac) change(args []string) (int, error) {
	if s.hook != nil {
		s.hook(args)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changes = append(s.changes, args)
	verb := args[0]
	if e := s.exit[verb]; e != 0 {
		return e, nil
	}
	if s.ignore[verb] {
		return 0, nil
	}
	if s.errOnly[verb] {
		return 0, errors.New("launchctl ran out of time")
	}
	label := ""
	if len(args) > 1 {
		label = args[1][strings.LastIndex(args[1], "/")+1:]
	}
	switch verb {
	case "disable":
		s.over[label] = true
	case "enable":
		s.over[label] = false
	case "bootout":
		delete(s.loaded, label)
	case "bootstrap":
		l := s.byPlist[args[2]]
		s.loaded[l] = args[2]
	}
	s.sync()
	if s.applyErr[verb] {
		return 0, errors.New("launchctl ran out of time")
	}
	return 0, nil
}

// agent writes the plist of one agent of the person.
func (s *simMac) agent(label string, loaded bool) string {
	plist := filepath.Join(s.agentDir(), label+".plist")
	put(s.t, plist, agentPlist(label, s.tool, `<key>RunAtLoad</key><true/>`))
	s.byPlist[plist] = label
	if loaded {
		s.loaded[label] = plist
	}
	s.sync()
	return plist
}

func (s *simMac) take() *Snapshot {
	s.t.Helper()
	snap, err := Take(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	return snap
}

func (s *simMac) calls() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.changes...)
}

func (s *simMac) forms() []string {
	var out []string
	for _, c := range s.calls() {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func rowNamed(t *testing.T, snap *Snapshot, label string) Row {
	t.Helper()
	for _, r := range snap.Rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("no row %q in %+v", label, snap.Rows)
	return Row{}
}

// memLog is a fake operations log.
type memLog struct {
	mu     sync.Mutex
	lines  []records.StartupRecord
	failOn map[records.StartupState]bool
}

func (l *memLog) AppendStartup(r records.StartupRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failOn[r.State] {
		return errors.New("disk full")
	}
	l.lines = append(l.lines, r)
	return nil
}

func (l *memLog) states() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var s []string
	for _, r := range l.lines {
		s = append(s, string(r.State))
	}
	return strings.Join(s, ",")
}

type actFn func(ctx context.Context, l Logger, snap, row string, dry bool) (Result, error)

var actions = map[string]actFn{"disable": Disable, "enable": Enable, "remove": Remove}

func (s *simMac) forms2(want ...string) {
	s.t.Helper()
	got := s.forms()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		s.t.Errorf("launchctl forms run:\n got %q\nwant %q", got, want)
	}
}

// The exact argument lists of a disable and their order, the read-back, the
// asked line before and the outcome line after.
// Mutation caught: bootout before disable; the verb or the domain changed;
// the bootout dropped; the asked line written after the run.
func TestDisableRunsTheFormsInOrder(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	l := &memLog{}
	res, err := Disable(context.Background(), l, snap.ID, r.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	u := s.u()
	s.forms2("disable gui/"+u+"/com.kousha.a", "bootout gui/"+u+"/com.kousha.a")
	if res.State != ResultDone || res.Enabled != Off || res.Loaded != No || res.Action != ActionOff {
		t.Errorf("result %+v", res)
	}
	if l.states() != "asked,done" {
		t.Errorf("log %s", l.states())
	}
	if len(l.lines[0].Runs) != 0 || len(l.lines[1].Runs) != 2 || l.lines[1].Runs[0].Form != "disable gui/"+u+"/com.kousha.a" || l.lines[1].Runs[1].Exit != 0 {
		t.Errorf("runs in the log: %+v", l.lines)
	}
	if l.lines[1].Label != "com.kousha.a" || l.lines[1].ItemKind != KindAgent || l.lines[1].Scope != ScopeUser || l.lines[1].Plist != r.Plist {
		t.Errorf("fields of the line: %+v", l.lines[1])
	}
	if !strings.Contains(res.Detail, "stopped") {
		t.Errorf("detail %q", res.Detail)
	}
}

func TestDisableOfAnAgentThatIsNotLoadedOnlyWritesTheOverride(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	res, err := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	s.forms2("disable gui/" + s.u() + "/com.kousha.a")
}

// Mutation caught: the bootstrap dropped, or run for a job that is loaded.
func TestEnableRunsTheFormsInOrder(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	s.over["com.kousha.a"] = true
	s.sync()
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	if r.Enabled != Off {
		t.Fatalf("setup %+v", r)
	}
	l := &memLog{}
	res, err := Enable(context.Background(), l, snap.ID, r.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	u := s.u()
	s.forms2("enable gui/"+u+"/com.kousha.a", "bootstrap gui/"+u+" "+plist)
	if res.State != ResultDone || res.Enabled != On || res.Loaded != Yes {
		t.Errorf("%+v", res)
	}
	if l.states() != "asked,done" {
		t.Errorf("log %s", l.states())
	}
}

func TestEnableOfAnAgentThatIsLoadedDoesNotLoadItAgain(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	s.over["com.kousha.a"] = true
	s.sync()
	snap := s.take()
	res, err := Enable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	s.forms2("enable gui/" + s.u() + "/com.kousha.a")
}

// An agent for all users is switched off for the person only, and its plist
// in the system folder may be loaded again.
func TestDisableAndEnableOfAnAgentForAllUsers(t *testing.T) {
	s := newSim(t)
	plist := filepath.Join(s.sys, "Library/LaunchAgents/com.shared.a.plist")
	put(t, plist, agentPlist("com.shared.a", s.tool, ""))
	s.byPlist[plist] = "com.shared.a"
	s.loaded["com.shared.a"] = plist
	s.sync()
	snap := s.take()
	r := rowNamed(t, snap, "com.shared.a")
	if r.Scope != ScopeAllUsers || r.WhyNot != "" {
		t.Fatalf("%+v", r)
	}
	res, err := Disable(context.Background(), &memLog{}, snap.ID, r.ID, false)
	if err != nil || res.State != ResultDone || !strings.Contains(res.Detail, "other users") {
		t.Fatalf("%+v %v", res, err)
	}
	snap = s.take()
	r = rowNamed(t, snap, "com.shared.a")
	res, err = Enable(context.Background(), &memLog{}, snap.ID, r.ID, false)
	if err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	u := s.u()
	s.forms2("disable gui/"+u+"/com.shared.a", "bootout gui/"+u+"/com.shared.a", "enable gui/"+u+"/com.shared.a", "bootstrap gui/"+u+" "+r.Plist)
	// Removing it is for an administrator.
	snap = s.take()
	res, _ = Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.shared.a").ID, false)
	if res.State != ResultRefused || res.Reason != ReasonNotOffered || len(s.moves) != 0 {
		t.Errorf("remove of an agent for all users: %+v", res)
	}
}

// Remove: the job is stopped, the plist is in the fake Trash with the identity
// the snapshot saw, no override is written, and no file is deleted.
// Mutation caught: the move made before the stop; an override written; the
// identity of what is in the Trash not looked at.
func TestRemoveStopsThenMovesToTheTrash(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", true)
	s.agent("com.kousha.other", false)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	l := &memLog{}
	res, err := Remove(context.Background(), l, snap.ID, r.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultDone || res.MovedTo == "" || res.Action != "remove" {
		t.Fatalf("%+v", res)
	}
	s.forms2("bootout gui/" + s.u() + "/com.kousha.a")
	if _, err := os.Lstat(plist); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the plist is still in place: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(s.agentDir(), "com.kousha.other.plist")); err != nil {
		t.Errorf("another plist went: %v", err)
	}
	trashDir, _ := filepath.EvalSymlinks(filepath.Join(s.home, ".Trash"))
	fi, err := os.Lstat(res.MovedTo)
	if err != nil || !strings.HasPrefix(res.MovedTo, trashDir) {
		t.Fatalf("the Trash holds nothing at %q: %v", res.MovedTo, err)
	}
	b, _ := os.ReadFile(res.MovedTo)
	if string(b) != agentPlist("com.kousha.a", s.tool, `<key>RunAtLoad</key><true/>`) {
		t.Error("the file in the Trash is not the plist")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Ino != r.Identity.Ino || uint64(uint32(st.Dev)) != r.Identity.Dev {
		t.Errorf("the file in the Trash is not the file the snapshot saw: %+v vs %+v", fi.Sys(), r.Identity)
	}
	if l.states() != "asked,done" || l.lines[1].TrashedTo != res.MovedTo || l.lines[1].Plist != plist {
		t.Errorf("log %+v", l.lines)
	}
	if len(s.moves) != 1 {
		t.Errorf("%d moves", len(s.moves))
	}
	if !strings.Contains(res.Detail, "Put Back") || !strings.Contains(res.Detail, "Enable") {
		t.Errorf("detail %q", res.Detail)
	}
}

func TestRemoveOfAnAgentThatIsNotLoadedRunsNoForm(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	res, err := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	s.forms2()
}

// The item of an app says that the app may write it again.
func TestRemoveOfAnAppsAgentSaysTheAppMayWriteItAgain(t *testing.T) {
	s := newSim(t)
	app := filepath.Join(s.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Info.plist"), s.plistInfo("Foo", "com.foo.app"))
	put(t, filepath.Join(s.agentDir(), "com.foo.app.plist"), agentPlist("com.foo.app", s.tool, ""))
	s.sync()
	snap := s.take()
	r := rowNamed(t, snap, "com.foo.app")
	if r.App != "com.foo.app" {
		t.Fatalf("%+v", r)
	}
	res, err := Remove(context.Background(), &memLog{}, snap.ID, r.ID, false)
	if err != nil || res.State != ResultDone || !strings.Contains(res.Detail, "may write it again") {
		t.Errorf("%+v %v", res, err)
	}
}

// Each fact that the second look reads again, for each action: the action is
// refused with "changed" or the lock's reason, nothing is run or moved, no
// "asked" line is written, and the row is not used up.
// Mutations caught, one per case: the check of the snapshot's age, of the
// identity, of the link, of the Label, of the app tie, of the locks, of the
// loaded state, of the plist loaded from.
func TestEveryRecheckRefuses(t *testing.T) {
	u := func(s *simMac) string { return s.u() }
	type fact struct {
		name string
		// loaded and over set the starting state of the agent.
		loaded bool
		// alter changes the world after the snapshot.
		alter func(t *testing.T, s *simMac, plist string)
		// reason is wanted; some facts differ by action.
		reason string
		// skip lists actions the fact does not apply to.
		skip map[string]bool
	}
	facts := []fact{
		{name: "plist swapped for another file", alter: func(t *testing.T, s *simMac, p string) {
			os.Remove(p)
			put(t, p, agentPlist("com.kousha.a", s.tool, `<key>RunAtLoad</key><true/>`))
		}, reason: ReasonChanged},
		{name: "plist became a link", alter: func(t *testing.T, s *simMac, p string) {
			os.Remove(p)
			put(t, filepath.Join(s.home, "elsewhere.plist"), agentPlist("com.kousha.a", s.tool, ""))
			if err := os.Symlink(filepath.Join(s.home, "elsewhere.plist"), p); err != nil {
				t.Fatal(err)
			}
		}, reason: ReasonLink},
		{name: "plist is gone", alter: func(t *testing.T, s *simMac, p string) { os.Remove(p) }, reason: ReasonChanged},
		{name: "label changed in place", alter: func(t *testing.T, s *simMac, p string) {
			if err := os.WriteFile(p, []byte(agentPlist("com.kousha.renamed", s.tool, `<key>RunAtLoad</key><true/>`)), 0o644); err != nil {
				t.Fatal(err)
			}
		}, reason: ReasonChanged},
		{name: "program changed in place", alter: func(t *testing.T, s *simMac, p string) {
			put(t, filepath.Join(s.sys, "usr/local/bin/other"), "x")
			if err := os.WriteFile(p, []byte(agentPlist("com.kousha.a", "/usr/local/bin/other", `<key>RunAtLoad</key><true/>`)), 0o644); err != nil {
				t.Fatal(err)
			}
		}, reason: ReasonChanged},
		{name: "app tie changed to a protected app", alter: func(t *testing.T, s *simMac, p string) {
			app := filepath.Join(s.sys, "Applications", "Vault.app")
			put(t, filepath.Join(app, "Contents/Info.plist"), s.plistInfo("Vault", "com.1password.1password"))
			if err := os.WriteFile(p, []byte(agentPlist("com.kousha.a", s.tool, `<key>AssociatedBundleIdentifiers</key><string>com.1password.1password</string>`)), 0o644); err != nil {
				t.Fatal(err)
			}
		}, reason: ReasonProtected},
		{name: "app tie changed to an app that is not protected", alter: func(t *testing.T, s *simMac, p string) {
			app := filepath.Join(s.sys, "Applications", "Foo.app")
			put(t, filepath.Join(app, "Contents/Info.plist"), s.plistInfo("Foo", "com.foo.app"))
			if err := os.WriteFile(p, []byte(agentPlist("com.kousha.a", s.tool, `<key>AssociatedBundleIdentifiers</key><string>com.foo.app</string>`)), 0o644); err != nil {
				t.Fatal(err)
			}
		}, reason: ReasonChanged},
		{name: "a lock appeared: it runs as an ancestor of the engine", loaded: true, alter: func(t *testing.T, s *simMac, p string) {
			s.pid["com.kousha.a"] = 4000
			s.sync()
		}, reason: ReasonThisSession},
		{name: "loaded state changed: unloaded", loaded: true, alter: func(t *testing.T, s *simMac, p string) {
			delete(s.loaded, "com.kousha.a")
			s.sync()
		}, reason: ReasonChanged},
		{name: "loaded state changed: loaded", alter: func(t *testing.T, s *simMac, p string) {
			s.loaded["com.kousha.a"] = p
			s.sync()
		}, reason: ReasonChanged},
		{name: "loaded from another plist", loaded: true, alter: func(t *testing.T, s *simMac, p string) {
			s.loaded["com.kousha.a"] = filepath.Join(s.home, "Library/LaunchAgents/other.plist")
			s.sync()
		}, reason: ReasonLoadedElsewhere},
		{name: "override changed", alter: func(t *testing.T, s *simMac, p string) {
			s.over["com.kousha.a"] = true
			s.sync()
		}, reason: ReasonChanged},
		{name: "launchd cannot be read", alter: func(t *testing.T, s *simMac, p string) {
			s.lc.mu.Lock()
			s.lc.failAll = true
			s.lc.mu.Unlock()
		}, reason: ReasonStateUnknown},
	}
	for _, f := range facts {
		for name, act := range actions {
			t.Run(f.name+"/"+name, func(t *testing.T) {
				s := newSim(t)
				plist := s.agent("com.kousha.a", f.loaded)
				snap := s.take()
				r := rowNamed(t, snap, "com.kousha.a")
				if r.WhyNot != "" {
					t.Fatalf("setup: locked %+v", r)
				}
				f.alter(t, s, plist)
				l := &memLog{}
				res, err := act(context.Background(), l, snap.ID, r.ID, false)
				if err != nil {
					t.Fatal(err)
				}
				if res.State != ResultRefused || res.Reason != f.reason {
					t.Fatalf("result %+v, want refused %s", res, f.reason)
				}
				if got := s.forms(); len(got) != 0 {
					t.Errorf("forms run: %v", got)
				}
				if len(s.moves) != 0 {
					t.Errorf("moved: %v", s.moves)
				}
				if l.states() != "refused" {
					t.Errorf("log %s, want only the outcome line", l.states())
				}
				_ = u
			})
		}
	}
}

// A snapshot nobody took, one that is too old, and a row used twice.
// Mutations caught: the age check (the keep time and the date of the
// snapshot), the used-row mark.
func TestSnapshotUnknownTooOldAndRowUsedTwice(t *testing.T) {
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			s.agent("com.kousha.a", false)
			now := time.Now()
			t.Cleanup(SetKeepClockForTest(func() time.Time { return now }))
			snap := s.take()
			r := rowNamed(t, snap, "com.kousha.a")
			l := &memLog{}
			// Unknown.
			res, err := act(context.Background(), l, "0000000000000000", r.ID, false)
			if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged {
				t.Errorf("unknown snapshot: %+v %v", res, err)
			}
			// A row that is not in the snapshot is an error, not a result.
			if _, err := act(context.Background(), l, snap.ID, "r999", false); !errors.Is(err, ErrNoRow) {
				t.Errorf("unknown row: %v", err)
			}
			// Too old.
			now = now.Add(keepFor + time.Second)
			res, err = act(context.Background(), l, snap.ID, r.ID, false)
			if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged {
				t.Errorf("old snapshot: %+v %v", res, err)
			}
			if len(s.forms()) != 0 || len(s.moves) != 0 || l.states() != "" {
				t.Errorf("ran or logged: %v %v %s", s.forms(), s.moves, l.states())
			}
			// Used twice.
			now = time.Now()
			snap = s.take()
			r = rowNamed(t, snap, "com.kousha.a")
			res, err = act(context.Background(), l, snap.ID, r.ID, false)
			if err != nil || res.State != ResultDone {
				t.Fatalf("first: %+v %v", res, err)
			}
			n := len(s.forms())
			res, err = act(context.Background(), l, snap.ID, r.ID, false)
			if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged {
				t.Errorf("second: %+v %v", res, err)
			}
			if len(s.forms()) != n || len(s.moves) > 1 {
				t.Errorf("the second ran: %v %v", s.forms(), s.moves)
			}
		})
	}
}

// A row is acted on once in a snapshot even when the second look finds every
// fact as it was: an enable of an agent that is on and loaded changes none.
// Mutation caught: the used-row mark dropped.
func TestARowIsActedOnOnceEvenWhenNothingDiffers(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	l := &memLog{}
	res, err := Enable(context.Background(), l, snap.ID, r.ID, false)
	if err != nil || res.State != ResultDone {
		t.Fatalf("first: %+v %v", res, err)
	}
	res, err = Enable(context.Background(), l, snap.ID, r.ID, false)
	if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged {
		t.Errorf("second: %+v %v", res, err)
	}
	if len(s.forms()) != 1 {
		t.Errorf("forms %v", s.forms())
	}
	// A dry run of a row already acted on is refused too.
	if res, _ := Enable(context.Background(), l, snap.ID, r.ID, true); res.State != ResultRefused {
		t.Errorf("dry run: %+v", res)
	}
}

// A refusal does not use up the row, and the same row can be acted on once the
// fact is as it was.
func TestARefusalDoesNotUseUpTheRow(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	s.loaded["com.kousha.a"] = plist
	s.sync()
	res, _ := Disable(context.Background(), &memLog{}, snap.ID, r.ID, false)
	if res.State != ResultRefused {
		t.Fatalf("%+v", res)
	}
	delete(s.loaded, "com.kousha.a")
	s.sync()
	res, err := Disable(context.Background(), &memLog{}, snap.ID, r.ID, false)
	if err != nil || res.State != ResultDone {
		t.Errorf("%+v %v", res, err)
	}
}

// The locks of the snapshot refuse before anything is read again, with the
// lock's reason; rows that the person cannot change are not offered.
func TestLockedAndNotOfferedRowsRefuse(t *testing.T) {
	s := newSim(t)
	// A daemon.
	put(t, filepath.Join(s.daemonDir(), "com.cloudflare.cloudflared.plist"), secretPlist("com.cloudflare.cloudflared"))
	put(t, filepath.Join(s.sys, "usr/local/bin/tunnel"), "x")
	// A locked agent: Apple's label.
	s.agent("com.apple.fake", false)
	// An app's bundled agent.
	app := filepath.Join(s.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Info.plist"), s.plistInfo("Foo", "com.foo.app"))
	put(t, filepath.Join(app, "Contents/Library/LaunchAgents/com.foo.app.agent.plist"), agentPlist("com.foo.app.agent", app+"/Contents/MacOS/agent", ""))
	put(t, filepath.Join(app, "Contents/MacOS/agent"), "x")
	snap := s.take()
	l := &memLog{}
	cases := map[string]string{
		"com.cloudflare.cloudflared": ReasonNotOffered,
		"com.apple.fake":             ReasonApple,
		"com.foo.app.agent":          ReasonNotOffered,
	}
	for label, want := range cases {
		for name, act := range actions {
			res, err := act(context.Background(), l, snap.ID, rowNamed(t, snap, label).ID, false)
			if err != nil || res.State != ResultRefused || res.Reason != want {
				t.Errorf("%s %s: %+v %v, want %s", name, label, res, err, want)
			}
		}
	}
	if len(s.forms()) != 0 || len(s.moves) != 0 {
		t.Errorf("ran %v moved %v", s.forms(), s.moves)
	}
	if strings.Contains(l.states(), "asked") {
		t.Errorf("an asked line for a refusal: %s", l.states())
	}
}

// A failure at each step, and what is and is not done after it.
// Mutations caught: a bootout run after a failed disable; a failed bootout
// read as done; the read-back dropped; a disagreeing read-back taken as done.
func TestDisableFailures(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(s *simMac)
		reason string
		forms  int
		overOn bool // the override is written
	}{
		{"disable fails", func(s *simMac) { s.exit["disable"] = 1 }, ReasonDisableFailed, 1, false},
		{"bootout fails", func(s *simMac) { s.exit["bootout"] = 5 }, ReasonStopFailed, 2, true},
		{"launchctl cannot be run", func(s *simMac) { s.hook = nil; s.exit["disable"] = -1 }, ReasonDisableFailed, 1, false},
		{"read-back: the override is not there", func(s *simMac) { s.ignore["disable"] = true }, ReasonDisableFailed, 2, false},
		{"read-back: still loaded", func(s *simMac) { s.ignore["bootout"] = true }, ReasonStopFailed, 2, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSim(t)
			s.agent("com.kousha.a", true)
			snap := s.take()
			c.setup(s)
			l := &memLog{}
			res, err := Disable(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if res.State != ResultFailed || res.Reason != c.reason {
				t.Fatalf("%+v", res)
			}
			if len(s.forms()) != c.forms {
				t.Errorf("forms %v, want %d", s.forms(), c.forms)
			}
			if s.over["com.kousha.a"] != c.overOn {
				t.Errorf("override %v", s.over)
			}
			if l.states() != "asked,failed" || l.lines[1].Reason != c.reason {
				t.Errorf("log %+v", l.lines)
			}
		})
	}
}

// A failed stop says the item is off from the next login and runs now.
func TestStopFailedSaysWhatIsAndIsNotDone(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	s.pid["com.kousha.a"] = 777
	s.sync()
	snap := s.take()
	s.exit["bootout"] = 5
	res, _ := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if !strings.Contains(res.Detail, "next login") || !strings.Contains(res.Detail, "still running") {
		t.Errorf("detail %q", res.Detail)
	}
}

func TestEnableFailures(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(s *simMac)
		reason string
		forms  int
	}{
		{"enable fails", func(s *simMac) { s.exit["enable"] = 1 }, ReasonEnableFailed, 1},
		{"bootstrap fails", func(s *simMac) { s.exit["bootstrap"] = 5 }, ReasonLoadFailed, 2},
		{"read-back: the override is not there", func(s *simMac) { s.ignore["enable"] = true }, ReasonEnableFailed, 2},
		{"read-back: not loaded", func(s *simMac) { s.ignore["bootstrap"] = true }, ReasonLoadFailed, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSim(t)
			s.agent("com.kousha.a", false)
			s.over["com.kousha.a"] = true
			s.sync()
			snap := s.take()
			c.setup(s)
			l := &memLog{}
			res, err := Enable(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if res.State != ResultFailed || res.Reason != c.reason || len(s.forms()) != c.forms {
				t.Fatalf("%+v %v", res, s.forms())
			}
			if l.states() != "asked,failed" {
				t.Errorf("log %s", l.states())
			}
		})
	}
}

// The read-back that cannot be read is "unverified", never done.
func TestReadBackThatCannotBeReadIsUnverified(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.hook = func(args []string) {
		if args[0] == "bootout" {
			s.lc.mu.Lock()
			s.lc.failAll = true
			s.lc.mu.Unlock()
		}
	}
	res, _ := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonUnverified {
		t.Errorf("%+v", res)
	}
}

// A plist that changes after the switch-on and before the load is not loaded.
func TestEnableDoesNotLoadAPlistThatChangedAfterTheSwitch(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	s.hook = func(args []string) {
		if args[0] == "enable" {
			os.WriteFile(plist, []byte(agentPlist("com.kousha.a", s.tool, `<key>Debug</key><true/>`)), 0o644)
			os.Remove(plist)
			put(t, plist, agentPlist("com.kousha.a", s.tool, ""))
		}
	}
	res, _ := Enable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonChanged {
		t.Errorf("%+v", res)
	}
	for _, f := range s.forms() {
		if strings.HasPrefix(f, "bootstrap") {
			t.Errorf("bootstrap run: %v", s.forms())
		}
	}
}

// Remove: a stop that fails moves nothing; a stop that does not stop moves
// nothing; a mover that fails leaves the file and deletes nothing; a plist
// swapped between the stop and the move is not moved.
// Mutations caught: the move made after a failed stop; the read-back of the
// stop dropped; a failed move turned into a delete; the identity look before
// the move dropped.
func TestRemoveFailures(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(s *simMac, plist string)
		reason string
		moved  int
		there  bool // the plist is still where it was
	}{
		{"the stop fails", func(s *simMac, p string) { s.exit["bootout"] = 5 }, ReasonStopFailed, 0, true},
		{"the stop does not stop", func(s *simMac, p string) { s.ignore["bootout"] = true }, ReasonStopFailed, 0, true},
		{"the mover fails", func(s *simMac, p string) { s.moveErr = errors.New("trash: no") }, ReasonTrashFailed, 1, true},
		{"the plist is swapped before the move", func(s *simMac, p string) {
			t := s.t
			t.Cleanup(SetBeforeMovingForTest(func(string) {
				os.Remove(p)
				put(t, p, agentPlist("com.kousha.a", s.tool, ""))
			}))
		}, ReasonChanged, 0, true},
		{"the plist becomes a link before the move", func(s *simMac, p string) {
			t := s.t
			t.Cleanup(SetBeforeMovingForTest(func(string) {
				os.Remove(p)
				os.Symlink(filepath.Join(s.home, "x"), p)
			}))
		}, ReasonChanged, 0, false},
		{"the folder is swapped before the move", func(s *simMac, p string) {
			t := s.t
			t.Cleanup(SetBeforeMovingForTest(func(string) {
				d := filepath.Dir(p)
				os.Rename(d, d+".old")
				os.MkdirAll(d, 0o755)
				put(t, p, agentPlist("com.kousha.a", s.tool, ""))
			}))
		}, ReasonChanged, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSim(t)
			plist := s.agent("com.kousha.a", true)
			snap := s.take()
			c.setup(s, plist)
			l := &memLog{}
			before, _ := os.ReadDir(s.agentDir())
			res, err := Remove(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if res.State != ResultFailed || res.Reason != c.reason {
				t.Fatalf("%+v", res)
			}
			if len(s.moves) != c.moved {
				t.Errorf("moves %v, want %d", s.moves, c.moved)
			}
			_, err = os.Lstat(plist)
			if c.there && err != nil {
				t.Errorf("the plist is gone: %v", err)
			}
			if _, terr := os.Lstat(filepath.Join(s.home, ".Trash")); terr == nil {
				if es, _ := os.ReadDir(filepath.Join(s.home, ".Trash")); len(es) != 0 {
					t.Errorf("something is in the Trash: %v", es)
				}
			}
			_ = before
			if l.states() != "asked,failed" {
				t.Errorf("log %s", l.states())
			}
		})
	}
}

// A mover that says it moved the file to a place that holds another file, and
// one that gives no place, are failed, and the Trash is looked at.
func TestRemoveChecksWhatIsInTheTrash(t *testing.T) {
	for name, mover := range map[string]func(s *simMac, p string) (string, error){
		"another file at the place": func(s *simMac, p string) (string, error) {
			other := filepath.Join(s.home, ".Trash", "other.plist")
			put(s.t, other, "not it")
			os.Remove(p)
			return other, nil
		},
		"no place": func(s *simMac, p string) (string, error) { return "", nil },
		"the plist still in place": func(s *simMac, p string) (string, error) {
			c := filepath.Join(s.home, ".Trash", "copy.plist")
			b, _ := os.ReadFile(p)
			put(s.t, c, string(b))
			return c, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			plist := s.agent("com.kousha.a", false)
			snap := s.take()
			t.Cleanup(SetMoveForTest(func(p string) (string, error) { return mover(s, plist) }))
			res, err := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
			if err != nil || res.State != ResultFailed || res.Reason != ReasonChangedInTrash {
				t.Errorf("%+v %v", res, err)
			}
		})
	}
}

// A plist in the home that the person does not own is refused as not-yours,
// and so is one that has more than one hard link.
func TestRemoveRefusesAPlistThatIsNotYoursOrNotOneFile(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	// Not yours: the engine runs as another user than the file's owner.
	t.Cleanup(SetUIDForTest(s.uid + 1))
	s.uid++
	s.sync()
	res, err := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultRefused || res.Reason != ReasonNotYours {
		t.Errorf("not yours: %+v %v", res, err)
	}
	if len(s.moves) != 0 || len(s.forms()) != 0 {
		t.Errorf("ran or moved: %v %v", s.forms(), s.moves)
	}
	// Disable and Enable of a file that is not yours are the person's own
	// business: the override is theirs.
	s.uid--
	t.Cleanup(SetUIDForTest(s.uid))
	s.sync()
	// More than one hard link.
	if err := os.Link(plist, filepath.Join(s.home, "second-name.plist")); err != nil {
		t.Fatal(err)
	}
	snap = s.take()
	res, err = Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultRefused || res.Reason != ReasonShape {
		t.Errorf("hard link: %+v %v", res, err)
	}
	if len(s.moves) != 0 {
		t.Errorf("moved: %v", s.moves)
	}
}

// If the line "asked" cannot be written nothing runs, whatever the action.
// Mutation caught: the run made before the line, or despite its failure.
func TestNothingRunsWhenTheAskedLineFails(t *testing.T) {
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			s.agent("com.kousha.a", true)
			snap := s.take()
			r := rowNamed(t, snap, "com.kousha.a")
			l := &memLog{failOn: map[records.StartupState]bool{records.StartupAsked: true}}
			res, err := act(context.Background(), l, snap.ID, r.ID, false)
			if !errors.Is(err, ErrLog) || res.State != ResultFailed || res.Reason != ReasonLogFailed {
				t.Fatalf("%+v %v", res, err)
			}
			if len(s.forms()) != 0 || len(s.moves) != 0 || len(l.lines) != 0 {
				t.Errorf("ran %v moved %v logged %v", s.forms(), s.moves, l.lines)
			}
			// The row was not used up: a working log lets it through.
			res, err = act(context.Background(), &memLog{}, snap.ID, r.ID, false)
			if err != nil || res.State != ResultDone {
				t.Errorf("second try: %+v %v", res, err)
			}
		})
	}
}

// If only the outcome line fails the action happened, and the result says so.
func TestOutcomeLineThatFailsIsSaid(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	l := &memLog{failOn: map[records.StartupState]bool{records.StartupDone: true}}
	res, err := Disable(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if !errors.Is(err, ErrLog) || res.State != ResultDone || !strings.Contains(res.Detail, "operations log") {
		t.Errorf("%+v %v", res, err)
	}
	if len(s.forms()) != 1 {
		t.Errorf("forms %v", s.forms())
	}
}

func TestNoLogIsAnErrorForARealRunOnly(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	if _, err := Disable(context.Background(), nil, snap.ID, r.ID, false); err == nil {
		t.Error("a real run without a log")
	}
	if len(s.forms()) != 0 {
		t.Errorf("ran %v", s.forms())
	}
	if res, err := Disable(context.Background(), nil, snap.ID, r.ID, true); err != nil || res.State != ResultDone {
		t.Errorf("dry run without a log: %+v %v", res, err)
	}
}

// A dry run makes every check and read, runs no form that changes state, moves
// nothing, writes no line, changes no file, and reports what would be done in
// order. It does not use up the row.
// Mutations caught: a form run or a move made in a dry run; a line written.
func TestDryRunChangesNothing(t *testing.T) {
	want := func(s *simMac, plist string) map[string][]string {
		u := s.u()
		return map[string][]string{
			"disable": {"launchctl disable gui/" + u + "/com.kousha.a", "launchctl bootout gui/" + u + "/com.kousha.a (stops /usr/local/bin/tool)", "read the state of launchd again"},
			"enable":  {"launchctl enable gui/" + u + "/com.kousha.a", "read the state of launchd again"},
			"remove":  {"launchctl bootout gui/" + u + "/com.kousha.a (stops /usr/local/bin/tool)", "move " + plist + " to your Trash", "write no override"},
		}
	}
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			plist := s.agent("com.kousha.a", true)
			snap := s.take()
			r := rowNamed(t, snap, "com.kousha.a")
			l := &memLog{}
			before := hashTree(t, s.home, s.sys)
			for i := 0; i < 2; i++ {
				res, err := act(context.Background(), l, snap.ID, r.ID, true)
				if err != nil || res.State != ResultDone || !res.DryRun {
					t.Fatalf("%+v %v", res, err)
				}
				if strings.Join(res.Would, "|") != strings.Join(want(s, plist)[name], "|") {
					t.Errorf("would %q\nwant %q", res.Would, want(s, plist)[name])
				}
			}
			if len(s.forms()) != 0 || len(s.moves) != 0 || len(l.lines) != 0 {
				t.Errorf("ran %v moved %v logged %v", s.forms(), s.moves, l.lines)
			}
			if after := hashTree(t, s.home, s.sys); !equalMaps(before, after) {
				t.Error("a dry run changed a file")
			}
			// The dry run did not use up the row.
			res, err := act(context.Background(), &memLog{}, snap.ID, r.ID, false)
			if err != nil || res.State != ResultDone {
				t.Errorf("real run: %+v %v", res, err)
			}
		})
	}
}

// A dry run checks everything a real run checks.
func TestDryRunRefusesWhatARealRunRefuses(t *testing.T) {
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			plist := s.agent("com.kousha.a", false)
			snap := s.take()
			r := rowNamed(t, snap, "com.kousha.a")
			os.Remove(plist)
			put(t, plist, agentPlist("com.kousha.a", s.tool, ""))
			l := &memLog{}
			res, err := act(context.Background(), l, snap.ID, r.ID, true)
			if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged || !res.DryRun {
				t.Errorf("%+v %v", res, err)
			}
			if len(l.lines) != 0 {
				t.Errorf("a dry run wrote a line: %v", l.lines)
			}
		})
	}
}

// What the person is shown, logged or sent never holds what a job runs with.
func TestNoSecretInAnyResultOrLine(t *testing.T) {
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			s := newSim(t)
			put(t, filepath.Join(s.sys, "usr/local/bin/tunnel"), "x")
			plist := filepath.Join(s.agentDir(), "com.kousha.tunnel.plist")
			put(t, plist, secretPlist("com.kousha.tunnel"))
			s.byPlist[plist] = "com.kousha.tunnel"
			s.loaded["com.kousha.tunnel"] = plist
			s.sync()
			snap := s.take()
			r := rowNamed(t, snap, "com.kousha.tunnel")
			l := &memLog{}
			dry, err := act(context.Background(), l, snap.ID, r.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			res, err := act(context.Background(), l, snap.ID, r.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal([]any{dry, res, l.lines, s.forms()})
			if strings.Contains(string(b), "TOKEN") || strings.Contains(string(b), "--token") {
				t.Errorf("a secret: %s", b)
			}
		})
	}
}

// Many callers at once on one row: exactly one acts.
func TestOneRowIsActedOnOnceWhenCallersRace(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	r := rowNamed(t, snap, "com.kousha.a")
	l := &memLog{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _ := Disable(context.Background(), l, snap.ID, r.ID, false)
			if res.State == ResultDone {
				mu.Lock()
				done++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if done != 1 {
		t.Errorf("%d callers acted", done)
	}
	if len(s.forms()) != 1 {
		t.Errorf("forms %v", s.forms())
	}
}

func TestACancelledContextRunsNothing(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	snap := s.take()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Disable(ctx, &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false); err == nil {
		t.Error("no error")
	}
	if len(s.forms()) != 0 {
		t.Errorf("ran %v", s.forms())
	}
}

// The four forms are built from a checked label, the engine's own user id and
// a plist of the two agent folders only; nothing else passes the check the
// runner makes, and the system domain never does.
// Mutation caught: the domain, the user id, the label rule or the folder rule
// of the check dropped.
func TestVetChangeArgs(t *testing.T) {
	s := newSim(t)
	u := s.u()
	user := filepath.Join(s.home, "Library/LaunchAgents")
	all := filepath.Join(s.sys, "Library/LaunchAgents")
	good := [][]string{
		{"disable", "gui/" + u + "/com.x.y"}, {"enable", "gui/" + u + "/com.x.y"}, {"bootout", "gui/" + u + "/com.x.y"},
		{"bootstrap", "gui/" + u, user + "/com.x.y.plist"}, {"bootstrap", "gui/" + u, all + "/a b.plist"},
	}
	for _, a := range good {
		if err := vetChangeArgs(a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	bad := [][]string{
		nil, {}, {"disable"}, {"disable", "system/com.x.y"}, {"enable", "system/com.x.y"}, {"bootout", "system/com.x.y"},
		{"bootstrap", "system", user + "/com.x.y.plist"}, {"bootstrap", "system", "/Library/LaunchDaemons/com.x.y.plist"},
		{"disable", "gui/0/com.x.y"}, {"disable", "gui/" + u + "0/com.x.y"}, {"disable", "user/" + u + "/com.x.y"},
		{"disable", "gui/" + u}, {"disable", "gui/" + u + "/"}, {"disable", "gui/" + u + "/../x"}, {"disable", "gui/" + u + "/a b"},
		{"disable", "gui/" + u + "/com.x.y", "extra"}, {"disable", "-a", "gui/" + u + "/com.x.y"},
		{"kickstart", "gui/" + u + "/com.x.y"}, {"kill", "9", "gui/" + u + "/com.x.y"}, {"load", user + "/com.x.y.plist"},
		{"unload", user + "/com.x.y.plist"}, {"remove", "com.x.y"}, {"list"}, {"print", "gui/" + u},
		{"bootstrap", "gui/" + u}, {"bootstrap", "gui/" + u, user + "/com.x.y.plist", "extra"},
		{"bootstrap", "gui/" + u, "com.x.y.plist"}, {"bootstrap", "gui/" + u, "/tmp/com.x.y.plist"},
		{"bootstrap", "gui/" + u, user + "/../com.x.y.plist"}, {"bootstrap", "gui/" + u, user + "/sub/com.x.y.plist"},
		{"bootstrap", "gui/" + u, user + "/com.x.y.txt"}, {"bootstrap", "gui/" + u, user + "/.hidden.plist"},
		{"bootstrap", "gui/" + u, user + "/a\nb.plist"}, {"bootstrap", "gui/" + u, s.sys + "/Library/LaunchDaemons/com.x.y.plist"},
		{"bootstrap", "gui/" + u, "/System/Library/LaunchAgents/com.apple.x.plist"}, {"bootstrap", "gui/0", user + "/com.x.y.plist"},
		{"bootstrap", "gui/" + u, user + "/" + strings.Repeat("a", 1100) + ".plist"},
		{"Disable", "gui/" + u + "/com.x.y"},
	}
	for _, a := range bad {
		if err := vetChangeArgs(a); err == nil {
			t.Errorf("%q passes", a)
		}
	}
	// The builder never builds a list the check refuses.
	for f := changeDisable; f <= changeBootstrap; f++ {
		args, err := changeArgs(f, s.uid, "com.x.y", user+"/com.x.y.plist")
		if err != nil || vetChangeArgs(args) != nil {
			t.Errorf("form %d: %v %v", f, args, err)
		}
	}
	for _, label := range []string{"", "a b", "../x", "x/y", "a\nb", strings.Repeat("a", 300)} {
		if _, err := changeArgs(changeDisable, s.uid, label, ""); err == nil {
			t.Errorf("label %q built", label)
		}
	}
	if _, err := changeArgs(changeBootstrap, s.uid, "com.x.y", "/tmp/x.plist"); err == nil {
		t.Error("a plist outside the folders built")
	}
	if _, err := changeArgs(changeForm(99), s.uid, "com.x.y", ""); err == nil {
		t.Error("an unknown form built")
	}
	// The runner gives a list that is not one of the four back unrun, even
	// with a stub set.
	if _, err := launchctlRunChange(context.Background(), []string{"kickstart", "gui/" + u + "/com.x.y"}); err == nil {
		t.Error("the runner ran a form that is not one of the four")
	}
	if len(s.calls()) != 0 {
		t.Errorf("the stub was reached: %v", s.calls())
	}
}

// The user id in every form is the engine's own, whatever it is.
func TestFormsUseTheEnginesOwnUserID(t *testing.T) {
	s := newSim(t)
	t.Cleanup(SetUIDForTest(777))
	args, err := changeArgs(changeDisable, 777, "com.x.y", "")
	if err != nil || args[1] != "gui/777/com.x.y" || vetChangeArgs(args) != nil {
		t.Errorf("%v %v", args, err)
	}
	if vetChangeArgs([]string{"disable", "gui/" + s.u() + "/com.x.y"}) == nil && s.u() != "777" {
		t.Error("another user's domain passes")
	}
}

// Whatever the row says, the folder of the plist decides which folder a
// loaded agent may come from: the row of another scope is not mixed up.
var _ = fmt.Sprint

func (s *simMac) failReads() {
	s.lc.mu.Lock()
	s.lc.failAll = true
	s.lc.mu.Unlock()
}

// A form that ran out of time is read back, and the result says what the
// read shows; when the read fails the state is said to be unknown. Nothing is
// claimed that was not read.
// Mutations caught: "nothing was changed" claimed after a timeout; a timed-out
// form that did its work taken as failed; a failed read-back taken as a state.
func TestAFormThatRanOutOfTimeIsReadBack(t *testing.T) {
	type c struct {
		name   string
		act    string
		loaded bool
		setup  func(s *simMac)
		state  string
		reason string
		not    []string // texts the detail must not hold
		has    string
		moves  int
	}
	cases := []c{
		{"disable applied, then timed out", "disable", false, func(s *simMac) { s.applyErr["disable"] = true }, ResultDone, "", nil, "switched off", 0},
		{"disable not applied, timed out", "disable", false, func(s *simMac) { s.errOnly["disable"] = true }, ResultFailed, ReasonDisableFailed, []string{"nothing was changed"}, "does not show", 0},
		{"disable timed out, read fails", "disable", false, func(s *simMac) {
			s.errOnly["disable"] = true
			s.hook = func(a []string) { s.failReads() }
		}, ResultFailed, ReasonUnverified, []string{"nothing was changed"}, "not known", 0},
		{"bootout not applied, timed out", "disable", true, func(s *simMac) { s.errOnly["bootout"] = true }, ResultFailed, ReasonStopFailed, []string{"nothing was changed"}, "still has it loaded", 0},
		{"bootout applied, timed out", "disable", true, func(s *simMac) { s.applyErr["bootout"] = true }, ResultDone, "", nil, "switched off", 0},
		{"bootout timed out, read fails", "disable", true, func(s *simMac) {
			s.errOnly["bootout"] = true
			s.hook = func(a []string) {
				if a[0] == "bootout" {
					s.failReads()
				}
			}
		}, ResultFailed, ReasonUnverified, []string{"still running"}, "not known", 0},
		{"enable applied, then timed out", "enable", true, func(s *simMac) { s.applyErr["enable"] = true }, ResultDone, "", nil, "switched on", 0},
		{"enable not applied, timed out", "enable", true, func(s *simMac) { s.errOnly["enable"] = true }, ResultFailed, ReasonEnableFailed, []string{"nothing was changed"}, "does not show", 0},
		{"bootstrap applied, timed out", "enable", false, func(s *simMac) { s.applyErr["bootstrap"] = true }, ResultDone, "", nil, "loaded now", 0},
		{"bootstrap not applied, timed out", "enable", false, func(s *simMac) { s.errOnly["bootstrap"] = true }, ResultFailed, ReasonLoadFailed, nil, "could not be loaded", 0},
		{"remove: bootout applied, timed out", "remove", true, func(s *simMac) { s.applyErr["bootout"] = true }, ResultDone, "", nil, "Trash", 1},
		{"remove: bootout not applied, timed out", "remove", true, func(s *simMac) { s.errOnly["bootout"] = true }, ResultFailed, ReasonStopFailed, nil, "nothing was moved", 0},
		{"remove: bootout timed out, read fails", "remove", true, func(s *simMac) {
			s.errOnly["bootout"] = true
			s.hook = func(a []string) { s.failReads() }
		}, ResultFailed, ReasonUnverified, nil, "Enable loads it again", 0},
		{"remove: bootout well, read fails", "remove", true, func(s *simMac) {
			s.hook = func(a []string) {
				if a[0] == "bootout" {
					s.failReads()
				}
			}
		}, ResultFailed, ReasonUnverified, nil, "Enable loads it again", 0},
	}
	for _, k := range cases {
		t.Run(k.name, func(t *testing.T) {
			s := newSim(t)
			s.agent("com.kousha.a", k.loaded)
			if k.act == "enable" {
				s.over["com.kousha.a"] = true
				s.sync()
			}
			snap := s.take()
			k.setup(s)
			l := &memLog{}
			res, err := actions[k.act](context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if res.State != k.state || res.Reason != k.reason || len(s.moves) != k.moves {
				t.Fatalf("%+v moves %v", res, s.moves)
			}
			for _, n := range k.not {
				if strings.Contains(res.Detail, n) {
					t.Errorf("detail %q claims %q", res.Detail, n)
				}
			}
			if !strings.Contains(res.Detail, k.has) {
				t.Errorf("detail %q lacks %q", res.Detail, k.has)
			}
			bad := 0
			for _, r := range l.lines[len(l.lines)-1].Runs {
				if r.Exit == -1 {
					bad++
				}
			}
			if bad == 0 && !strings.Contains(k.name, "well,") {
				t.Errorf("the timed-out form is not in the log as one that did not end: %+v", l.lines[len(l.lines)-1].Runs)
			}
		})
	}
}

// A mover that fails is followed by a look into the folder.
// Mutation caught: the claim "is where it was" made without the look.
func TestARemoveMoverErrorIsFollowedByALookInTheFolder(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	t.Cleanup(SetMoveForTest(func(p string) (string, error) {
		os.Remove(plist)
		return "", errors.New("trash: failed after it moved")
	}))
	res, _ := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonChangedInTrash || !strings.Contains(res.Detail, "left its place") || strings.Contains(res.Detail, "is where it was") {
		t.Errorf("%+v", res)
	}
}

// The folder renamed between the fresh look and the check: nothing moves out
// of the renamed folder.
// Mutation caught: the folder path compare of the removal dropped.
func TestRemoveRefusesAFolderRenamedAfterTheFreshLook(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	fired := false
	t.Cleanup(SetBeforeOpenForTest(func(name string) {
		if fired || name != "com.kousha.a.plist" {
			return
		}
		fired = true
		d := filepath.Dir(plist)
		os.Rename(d, d+".old")
		os.MkdirAll(d, 0o755)
		put(t, plist, agentPlist("com.kousha.a", s.tool, `<key>RunAtLoad</key><true/>`))
	}))
	res, err := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged {
		t.Errorf("%+v %v", res, err)
	}
	if len(s.moves) != 0 {
		t.Errorf("moved %v", s.moves)
	}
	if _, err := os.Lstat(plist + ""); err != nil {
		t.Errorf("the new plist is gone: %v", err)
	}
	if _, err := os.Lstat(filepath.Dir(plist) + ".old/com.kousha.a.plist"); err != nil {
		t.Errorf("the held plist moved: %v", err)
	}
}

// A hard link added after the first narrow check is refused by the second.
// Mutation caught: the second CheckLaunchAgent dropped.
func TestRemoveRefusesAHardLinkAddedBeforeTheMove(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	t.Cleanup(SetBeforeMovingForTest(func(string) {
		if err := os.Link(plist, filepath.Join(s.home, "second.plist")); err != nil {
			t.Error(err)
		}
	}))
	res, _ := Remove(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonShape || len(s.moves) != 0 {
		t.Errorf("%+v %v", res, s.moves)
	}
}

// Enable opens the folder again from its written place before it loads the
// plist: a folder swapped after the switch-on is not loaded from.
// Mutation caught: the folder look before the bootstrap dropped.
func TestEnableRefusesAFolderSwappedBeforeTheLoad(t *testing.T) {
	s := newSim(t)
	plist := s.agent("com.kousha.a", false)
	snap := s.take()
	s.hook = func(args []string) {
		if args[0] == "enable" {
			d := filepath.Dir(plist)
			os.Rename(d, d+".old")
			os.MkdirAll(d, 0o755)
			// The same file under the same name in a new folder: only the
			// folder is not the one that was held.
			if err := os.Link(d+".old/com.kousha.a.plist", plist); err != nil {
				t.Error(err)
			}
		}
	}
	res, _ := Enable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonChanged {
		t.Errorf("%+v", res)
	}
	for _, f := range s.forms() {
		if strings.HasPrefix(f, "bootstrap") {
			t.Errorf("bootstrap run: %v", s.forms())
		}
	}
}

// A row whose plist was acted on through another snapshot since its own
// snapshot was taken is stale, even when every fact reads the same.
// Mutation caught: the sequence check dropped.
func TestARowOfAnOlderSnapshotIsStaleAfterAnActionOnItsPlist(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", true)
	one := s.take()
	two := s.take()
	l := &memLog{}
	if res, err := Enable(context.Background(), l, one.ID, rowNamed(t, one, "com.kousha.a").ID, false); err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	res, err := Enable(context.Background(), l, two.ID, rowNamed(t, two, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultRefused || res.Reason != ReasonChanged || !strings.Contains(res.Detail, "later list") {
		t.Errorf("older snapshot: %+v %v", res, err)
	}
	if res, _ := Enable(context.Background(), l, two.ID, rowNamed(t, two, "com.kousha.a").ID, true); res.State != ResultRefused {
		t.Errorf("dry run: %+v", res)
	}
	// A snapshot taken after the action is fine.
	three := s.take()
	if res, err := Enable(context.Background(), l, three.ID, rowNamed(t, three, "com.kousha.a").ID, false); err != nil || res.State != ResultDone {
		t.Errorf("later snapshot: %+v %v", res, err)
	}
}

// Real actions work one at a time, whichever snapshot or plist.
// Mutation caught: the mutex around the acting part dropped.
func TestActionsOnDifferentPlistsRunOneAtATime(t *testing.T) {
	s := newSim(t)
	s.agent("com.kousha.a", false)
	s.agent("com.kousha.b", false)
	one, two := s.take(), s.take()
	var mu sync.Mutex
	in, most := 0, 0
	s.hook = func(args []string) {
		mu.Lock()
		in++
		if in > most {
			most = in
		}
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		in--
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for i, snap := range []*Snapshot{one, two} {
		label := []string{"com.kousha.a", "com.kousha.b"}[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, err := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, label).ID, false); err != nil || res.State != ResultDone {
				t.Errorf("%s: %+v %v", label, res, err)
			}
		}()
	}
	wg.Wait()
	if most != 1 {
		t.Errorf("%d forms ran at once", most)
	}
}
