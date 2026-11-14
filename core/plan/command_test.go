//go:build preentest

package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/owner"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan/cmdtest"
	"gitlab.com/koushamad/preen/core/scanner"
)

// cmdEnv is a planner over hand-built items and the cmdtest fixture.
type cmdEnv struct {
	t       *testing.T
	f       *cmdtest.Fixture
	p       *Planner
	items   map[string]scanner.Item
	running map[string]bool
	deps    Deps
}

func newCmdEnv(t *testing.T) *cmdEnv {
	t.Helper()
	f := cmdtest.New(t, "5s")
	e := &cmdEnv{t: t, f: f, items: map[string]scanner.Item{}, running: map[string]bool{}}
	e.deps = Deps{
		Sessions: &scanner.Registry{},
		Ignored:  func() ([]string, error) { return nil, nil },
		Owners: func(o []string) (bool, string, error) {
			for _, x := range o {
				if e.running[x] {
					return true, x, nil
				}
			}
			return false, "", nil
		},
		NewChecker: paths.NewChecker,
		Now:        func() time.Time { return t0 },
		Entry:      f.Cat.Entry,
		Tool:       f.Cat.Tool,
	}
	e.build()
	return e
}

func (e *cmdEnv) build() {
	p, err := New(e.deps)
	if err != nil {
		e.t.Fatal(err)
	}
	p.session = func(string) (source, bool) {
		return fakeSession{items: e.items, state: scanner.Finished, ended: t0}, true
	}
	e.p = p
}

// walkItem makes the folder of the walked rule and an item for it.
func (e *cmdEnv) walkItem() scanner.Item {
	p := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "ftwalk"))
	e.f.Where(p)
	it := e.f.Item(cmdtest.Walk, p, "")
	e.items[it.ID] = it
	return it
}

func (e *cmdEnv) make(ids ...string) *Plan {
	e.t.Helper()
	c := map[string]bool{}
	for _, id := range ids {
		c[id] = true
	}
	pl, err := e.p.Make(Request{Session: "s", Items: ids, Confirmed: c})
	if err != nil {
		e.t.Fatal(err)
	}
	return pl
}

func (e *cmdEnv) makeUnconfirmed(ids ...string) *Plan {
	e.t.Helper()
	pl, err := e.p.Make(Request{Session: "s", Items: ids})
	if err != nil {
		e.t.Fatal(err)
	}
	return pl
}

func (e *cmdEnv) put(it scanner.Item) scanner.Item {
	e.items[it.ID] = it
	return it
}

func (e *cmdEnv) noRemoveRan() {
	e.t.Helper()
	if r := e.f.Removes(); len(r) != 0 {
		e.t.Errorf("the planner ran a removing command: %v", r)
	}
}

func TestCommandItemIsAcceptedAsCommand(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	pl := e.make(it.ID)
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionCommand || len(pl.Rejected) != 0 {
		t.Fatalf("%+v", pl)
	}
	if string(pl.Accepted[0].Action) != "command" {
		t.Errorf("action string %q", pl.Accepted[0].Action)
	}
	e.noRemoveRan()
}

func TestPartialCommandItemIsAcceptedPartialWalkedItemIsNot(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	it.Partial = true
	e.put(it)
	if pl := e.make(it.ID); len(pl.Accepted) != 1 {
		t.Errorf("a partial command item was refused: %+v", pl.Rejected)
	}
	del := fakeItem(e.f.Home, catalogue.RiskSafe, catalogue.RemoveDelete, "g")
	del.Partial = true
	e.put(del)
	wantRejected(t, e.make(del.ID), ReasonPartial)
}

func TestToolRefusesRefuses(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	it.ToolRefuses = true
	e.put(it)
	r := wantRejected(t, e.make(it.ID), ReasonPolicy)
	if !strings.Contains(r.Detail, "cannot remove") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestOutsideHomePathMustBeBelowTheRoot(t *testing.T) {
	e := newCmdEnv(t)
	good := e.f.Mkdir(filepath.Join(e.f.Outside, "rt1"))
	it := e.put(e.f.Item(cmdtest.Val, good, "rt1"))
	pl := e.make(it.ID)
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionCommand {
		t.Fatalf("%+v", pl)
	}

	// The root itself is not below the root.
	root := e.put(e.f.Item(cmdtest.Val, e.f.Outside, "rt1"))
	root.ID = "root"
	e.put(root)
	wantRejected(t, e.make("root"), ReasonProtected)

	// A folder next to the root.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f2 := e.f.Mkdir(filepath.Join(other, "rt2"))
	it2 := e.f.Item(cmdtest.Val, f2, "rt2")
	it2.ID = "other"
	e.put(it2)
	r := wantRejected(t, e.make("other"), ReasonProtected)
	if !strings.Contains(r.Detail, "not below") {
		t.Errorf("detail %q", r.Detail)
	}

	// An entry with no outside root never acts outside the home.
	nv := e.f.Mkdir(filepath.Join(e.f.Outside, "nv"))
	it3 := e.f.Item(cmdtest.Never, nv, "nv")
	it3.ID = "never"
	e.put(it3)
	wantRejected(t, e.make("never"), ReasonProtected)
	e.noRemoveRan()
}

func TestOutsideHomePathThatLeadsIntoTheHomeIsRefused(t *testing.T) {
	e := newCmdEnv(t)
	inside := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "target"))
	link := filepath.Join(e.f.Outside, "link")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	it := e.f.Item(cmdtest.Val, inside, "x")
	it.Path = link // the name is outside, the place is inside the home
	e.put(it)
	wantRejected(t, e.make(it.ID), ReasonProtected)
}

func TestCommandPathNamesOfTheHome(t *testing.T) {
	e := newCmdEnv(t)
	ent, _ := e.f.Cat.Entry(cmdtest.Val)
	c, err := paths.NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	p := e.f.Mkdir(filepath.Join(e.f.Outside, "sub", "x"))
	// The home, said another way, is the folder the path is in.
	if in, why := CommandPath(c, ent, p, Homes{Plain: filepath.Join(e.f.Outside, "sub"), Resolved: e.f.Home}); in || why == "" {
		t.Errorf("a path inside the home by name was allowed (%v %q)", in, why)
	}
	if in, why := CommandPath(c, ent, p, Homes{Plain: e.f.Home, Resolved: strings.ToUpper(filepath.Join(e.f.Outside, "SUB"))}); in || why == "" {
		t.Errorf("a path inside the home by another spelling was allowed (%v %q)", in, why)
	}
	if in, why := CommandPath(c, ent, p, Homes{Plain: e.f.Home, Resolved: e.f.Home}); in || why != "" {
		t.Errorf("the plain case was refused (%v %q)", in, why)
	}
}

func TestInHomeCommandPathStillGoesThroughTheChecker(t *testing.T) {
	e := newCmdEnv(t)
	e.f.Mkdir(filepath.Join(e.f.Home, "Documents"))
	it := e.f.Item(cmdtest.Walk, e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "ftwalk")), "")
	it.Path = filepath.Join(e.f.Home, "Documents")
	e.put(it)
	wantRejected(t, e.make(it.ID), ReasonProtected)
}

func TestLocateMismatch(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()

	// The tool names another folder.
	other := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "elsewhere"))
	e.f.Where(other)
	r := wantRejected(t, e.make(it.ID), ReasonLocateMismatch)
	if !strings.Contains(r.Detail, "does not keep") {
		t.Errorf("detail %q", r.Detail)
	}

	// A folder that holds the item, and a folder the item is inside of.
	e.f.Where(filepath.Join(e.f.Home, "Library", "Caches", "nothere"), it.Path)
	if pl := e.make(it.ID); len(pl.Accepted) != 1 {
		t.Errorf("located exactly: %+v", pl.Rejected)
	}
	deeper := e.f.Mkdir(filepath.Join(it.Path, "sub"))
	d := e.f.Item(cmdtest.Walk, deeper, "")
	d.ID = "deeper"
	e.put(d)
	if pl := e.make("deeper"); len(pl.Accepted) != 1 {
		t.Errorf("located above: %+v", pl.Rejected)
	}

	// A folder that merely starts with the same letters is not a parent.
	e.f.Where(it.Path + "x")
	wantRejected(t, e.make(it.ID), ReasonLocateMismatch)

	// The tool fails to answer: the item is refused, never trusted.
	if err := os.Remove(filepath.Join(e.f.Ctl, "where")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.make(it.ID), ReasonLocateMismatch)
	e.noRemoveRan()
}

func TestLocateIsAskedOncePerPlan(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	sub := e.f.Mkdir(filepath.Join(it.Path, "sub"))
	d := e.f.Item(cmdtest.Walk, sub, "")
	d.ID = "second"
	e.put(d)
	pl := e.make(it.ID, "second")
	if len(pl.Accepted) != 2 {
		t.Fatalf("%+v", pl.Rejected)
	}
	n := 0
	for _, c := range e.f.Calls() {
		if c == "where" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("locate asked %d times for one plan", n)
	}
	e.make(it.ID)
	n = 0
	for _, c := range e.f.Calls() {
		if c == "where" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("a second plan did not ask again: %d", n)
	}
}

func TestLocateSeam(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	var asked []string
	e.deps.Locate = func(_ context.Context, tl catalogue.Tool) ([]string, error) {
		asked = append(asked, tl.ID)
		return []string{filepath.Join(e.f.Home, "Library", "Caches", "other")}, nil
	}
	e.build()
	wantRejected(t, e.make(it.ID), ReasonLocateMismatch)
	if len(asked) != 1 || asked[0] != "ft" {
		t.Errorf("seam asked %v", asked)
	}
	if n := len(e.f.Calls()); n != 0 {
		t.Errorf("the real locate ran %d times", n)
	}
}

func TestCommandMismatchIsRefused(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	cases := map[string]func(*scanner.Item){
		"other argument":  func(i *scanner.Item) { i.Command = []string{"rm", "everything"} },
		"extra argument":  func(i *scanner.Item) { i.Command = append(i.Command, "--force") },
		"no command":      func(i *scanner.Item) { i.Command = nil },
		"value for none":  func(i *scanner.Item) { i.Value = "x" },
		"bad value shape": nil,
	}
	for name, mod := range cases {
		if mod == nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			bad := it
			bad.Command = append([]string(nil), it.Command...)
			mod(&bad)
			e.put(bad)
			wantRejected(t, e.make(bad.ID), ReasonCommandMismatch)
		})
	}
	t.Run("value outside the pattern", func(t *testing.T) {
		d := e.f.Mkdir(filepath.Join(e.f.Outside, "ok"))
		v := e.f.Item(cmdtest.Val, d, "ok")
		v.ID = "val"
		v.Value, v.Command = "UP/../x", []string{"rm", "UP/../x"}
		e.put(v)
		wantRejected(t, e.make("val"), ReasonCommandMismatch)
	})
	e.noRemoveRan()
}

func TestUnknownRuleOrToolRefusesTheCommandItem(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	ghost := it
	ghost.ID, ghost.RuleID = "ghost", "no.such.rule"
	e.put(ghost)
	wantRejected(t, e.make("ghost"), ReasonPolicy)

	// An entry that does not remove by command cannot carry a command item.
	e.deps.Entry = func(id string) (catalogue.Entry, bool) {
		en, ok := e.f.Cat.Entry(id)
		en.Remove = catalogue.RemoveTrash
		return en, ok
	}
	e.build()
	wantRejected(t, e.make(it.ID), ReasonPolicy)

	// New refuses a planner with no entry lookup, so "no entries" is a lookup
	// that finds nothing.
	e.deps.Entry = func(string) (catalogue.Entry, bool) { return catalogue.Entry{}, false }
	e.deps.Tool = nil
	e.build()
	wantRejected(t, e.make(it.ID), ReasonPolicy)
}

func TestToolBinaryMustPassResolveNow(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	if pl := e.make(it.ID); len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl.Rejected)
	}
	// Loosen the file: group and others may write, so it no longer passes.
	if err := os.Chmod(filepath.Join(e.f.Home, "opt/ft/bin/ft"), 0o777); err != nil {
		t.Fatal(err)
	}
	r := wantRejected(t, e.make(it.ID), ReasonToolMissing)
	if !strings.Contains(r.Detail, "writable") {
		t.Errorf("detail %q", r.Detail)
	}
	if err := os.Remove(filepath.Join(e.f.Home, "opt/ft/bin/ft")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.make(it.ID), ReasonToolMissing)
}

func TestResolveSeam(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	called := 0
	e.deps.Resolve = func(tl catalogue.Tool) (owner.Binary, error) {
		called++
		return owner.Binary{}, owner.ErrNoBinary
	}
	e.build()
	wantRejected(t, e.make(it.ID), ReasonToolMissing)
	if called != 1 {
		t.Errorf("resolve called %d times", called)
	}
}

func TestNeedsRunningBothWays(t *testing.T) {
	e := newCmdEnv(t)
	d := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "m1"))
	it := e.put(e.f.Item(cmdtest.Run, d, "m1"))

	// Owner running: expected, so accepted. The plain rule would refuse it.
	e.running["com.example.srv"] = true
	if pl := e.make(it.ID); len(pl.Accepted) != 1 {
		t.Errorf("a running owner blocked a needs_running command: %+v", pl.Rejected)
	}
	// Owner not running: refused with its own reason.
	e.running["com.example.srv"] = false
	r := wantRejected(t, e.make(it.ID), ReasonOwnerNotRunning)
	if !strings.Contains(r.Detail, "start com.example.srv to remove it") {
		t.Errorf("detail %q", r.Detail)
	}
	// An owner check that fails is unknown, whichever way.
	e.deps.Owners = func([]string) (bool, string, error) { return false, "", errors.New("no snapshot") }
	e.build()
	wantRejected(t, e.make(it.ID), ReasonOwnerUnknown)
	// With a display name the reason uses it.
	e.deps.Owners = func([]string) (bool, string, error) { return false, "", nil }
	e.deps.OwnerName = func(string) string { return "Ollama" }
	e.build()
	r = wantRejected(t, e.make(it.ID), ReasonOwnerNotRunning)
	if r.Detail != "start Ollama to remove it" {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestWithoutNeedsRunningTheOwnerRuleOfPartOneHolds(t *testing.T) {
	e := newCmdEnv(t)
	d := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "ftowned"))
	e.f.Where(d)
	it := e.put(e.f.Item(cmdtest.Owned, d, ""))
	e.running["com.example.app"] = true
	wantRejected(t, e.make(it.ID), ReasonOwnerRunning)
	e.running["com.example.app"] = false
	if pl := e.make(it.ID); len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionCommand {
		t.Errorf("%+v", pl)
	}
}

func TestNeedsRunningWithoutOwnersIsRefused(t *testing.T) {
	e := newCmdEnv(t)
	d := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "m2"))
	it := e.f.Item(cmdtest.Run, d, "m2")
	it.Owners = nil
	e.put(it)
	wantRejected(t, e.make(it.ID), ReasonPolicy)
}

func TestNeverAutoCommandNeedsItsOwnConfirmation(t *testing.T) {
	e := newCmdEnv(t)
	d := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "nv"))
	it := e.put(e.f.Item(cmdtest.Never, d, "nv"))
	wantRejected(t, e.makeUnconfirmed(it.ID), ReasonNeedsConfirmation)
	pl := e.make(it.ID)
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionCommand {
		t.Errorf("%+v", pl)
	}
}

func TestDeleteStaysSafeOnly(t *testing.T) {
	e := newCmdEnv(t)
	for _, c := range []struct {
		risk  catalogue.Risk
		group string
	}{{catalogue.RiskReview, "g"}, {catalogue.RiskNeverAuto, "g"}, {catalogue.RiskNeverAuto, catalogue.GroupTrash}} {
		it := fakeItem(e.f.Home, c.risk, catalogue.RemoveDelete, c.group)
		e.put(it)
		wantRejected(t, e.make(it.ID), ReasonPolicy)
	}
}

func TestIgnoreListStillRefusesACommandItem(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	e.deps.Ignored = func() ([]string, error) { return []string{it.Path}, nil }
	e.build()
	wantRejected(t, e.make(it.ID), ReasonIgnored)
}

func TestPlanNeverRunsARemovingCommand(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	d := e.f.Mkdir(filepath.Join(e.f.Outside, "q"))
	v := e.put(e.f.Item(cmdtest.Val, d, "q"))
	e.make(it.ID, v.ID)
	e.noRemoveRan()
}

func TestBelowIsStrictAndFoldsCase(t *testing.T) {
	for p, want := range map[string]bool{
		"/Lib/Dev/CoreSimulator/x":   true,
		"/lib/dev/coresimulator/x/y": true,
		"/Lib/Dev/CoreSimulator":     false,
		"/Lib/Dev/CoreSimulator/":    false,
		"/Lib/Dev/CoreSimulatorX/x":  false,
		"/Lib/Dev":                   false,
	} {
		if got := below(p, "/Lib/Dev/CoreSimulator"); got != want {
			t.Errorf("below(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCommandPathMustBeCleanAndAbsolute(t *testing.T) {
	e := newCmdEnv(t)
	good := e.f.Mkdir(filepath.Join(e.f.Outside, "rt1"))
	for name, p := range map[string]string{
		"dot dot":  good + "/../rt1",
		"trailing": good + "/",
		"double":   strings.Replace(good, "/rt1", "//rt1", 1),
		"relative": "rt1",
	} {
		t.Run(name, func(t *testing.T) {
			it := e.f.Item(cmdtest.Val, good, "rt1")
			it.Path = p
			e.put(it)
			r := wantRejected(t, e.make(it.ID), ReasonProtected)
			if !strings.Contains(r.Detail, "clean and absolute") {
				t.Errorf("detail %q", r.Detail)
			}
		})
	}
}

// A name the protected-path rules refuse is refused below the outside root as
// well: below the root is not enough.
func TestOutsidePathThatTheCheckerRefusesIsRefused(t *testing.T) {
	e := newCmdEnv(t)
	p := e.f.Mkdir(filepath.Join(e.f.Outside, "Pics.photoslibrary"))
	it := e.put(e.f.Item(cmdtest.Val, p, "pics"))
	r := wantRejected(t, e.make(it.ID), ReasonProtected)
	if strings.Contains(r.Detail, "outside-home") || r.Detail == "" {
		t.Errorf("detail %q", r.Detail)
	}
	e.noRemoveRan()
}

func TestAPlanKeepsItsOwnCopyOfTheCommand(t *testing.T) {
	e := newCmdEnv(t)
	it := e.walkItem()
	pl := e.make(it.ID)
	pl.Accepted[0].Item.Command[0] = "CHANGED"
	taken, err := e.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if taken.Accepted[0].Item.Command[0] != "rm" {
		t.Errorf("the stored plan shares the command with the caller: %v", taken.Accepted[0].Item.Command)
	}
	taken.Accepted[0].Item.Command[1] = "X"
	if it.Command[1] != "all" {
		t.Errorf("the item's own list changed: %v", it.Command)
	}
}
