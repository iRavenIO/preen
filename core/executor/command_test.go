//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/plan/cmdtest"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
)

// noTrash fails the test if anything is moved to the Trash.
type noTrash struct{ t *testing.T }

func (n noTrash) Move(p string) (string, error) {
	n.t.Errorf("a command item was sent to the Trash: %s", p)
	return "", errors.New("no")
}

// cmdHarness is a harness over the cmdtest fixture. Nothing may reach the
// delete or the Trash code: the Trash mover fails the test, and so does the
// hook that runs right before a removal by the engine.
type cmdHarness struct {
	*harness
	f *cmdtest.Fixture
}

func newCmdHarness(t *testing.T, timeout string) *cmdHarness {
	t.Helper()
	f := cmdtest.New(t, timeout)
	h := newHarness(t)
	h.mover = noTrash{t}
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = f.Cat.Entry, f.Cat.Tool
	}
	prev := beforeRemove
	beforeRemove = func(p string) { t.Errorf("the engine removed by itself: %s", p) }
	t.Cleanup(func() { beforeRemove = prev })
	return &cmdHarness{harness: h, f: f}
}

func acceptCmd(items ...scanner.Item) *plan.Plan {
	p := &plan.Plan{ID: "plan-cmd"}
	for _, it := range items {
		p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: plan.ActionCommand})
	}
	return p
}

// walked makes the walked rule's folder, scans it and returns its item. The
// fake tool removes it and locates it.
func (h *cmdHarness) walked() scanner.Item {
	h.t.Helper()
	p := h.f.Mkdir(filepath.Join(h.f.Home, "Library", "Caches", "ftwalk"))
	h.f.Target(p)
	h.f.Where(p)
	sc := &scanner.Scanner{Catalogue: h.f.Cat}
	sess, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, it := range sess.Items() {
		if it.RuleID == cmdtest.Walk {
			if it.Remove != catalogue.RemoveCommand || len(it.Command) != 2 {
				h.t.Fatalf("the scanner's item: %+v", it)
			}
			return it
		}
	}
	h.t.Fatalf("no item for %s in %+v", cmdtest.Walk, sess.Items())
	return scanner.Item{}
}

// outside makes a folder below the outside root and its item for rule Val.
func (h *cmdHarness) outside(name string) scanner.Item {
	h.t.Helper()
	p := h.f.Mkdir(filepath.Join(h.f.Outside, name))
	h.f.Target(p)
	return h.f.Item(cmdtest.Val, p, name)
}

func (h *cmdHarness) wantNoRemove() {
	h.t.Helper()
	if r := h.f.Removes(); len(r) != 0 {
		h.t.Errorf("a removing command ran: %v", r)
	}
}

func TestCommandRemovesTheItemAndIsLogged(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	res, sum, err := h.run(acceptCmd(it), false)
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, res)
	want(t, r, Deleted, "")
	if r.Bytes != it.SizeOnDisk || sum.Deleted != 1 || sum.FreedBytes != it.SizeOnDisk {
		t.Errorf("bytes %d, summary %+v", r.Bytes, sum)
	}
	if exists(it.Path) {
		t.Error("the item is still there")
	}
	if got := h.f.Removes(); len(got) != 1 || got[0] != "rm all" {
		t.Errorf("calls %v", h.f.Calls())
	}
	if len(h.logged) != 2 || h.logged[0].State != records.Asked {
		t.Fatalf("log %+v", h.logged)
	}
	l := h.outcomes()[0]
	wantBin := filepath.Join(h.f.Home, "opt/ft/bin/ft")
	if l.Binary != wantBin || strings.Join(l.Args, " ") != "rm all" || l.Exit == nil || *l.Exit != 0 || l.Stderr != "" || l.State != "deleted" {
		t.Errorf("log %+v", l)
	}
}

func TestCommandOutsideTheHomeIsRunNotDeletedByTheEngine(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.outside("rt1")
	res, _, err := h.run(acceptCmd(it), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Deleted, "")
	if exists(it.Path) {
		t.Error("the tool did not remove the item")
	}
	if got := h.f.Removes(); len(got) != 1 || got[0] != "rm rt1" {
		t.Errorf("calls %v", h.f.Calls())
	}
}

func TestExitZeroButItemStillThereIsNoEffect(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.f.Mode("keep")
	res, sum, _ := h.run(acceptCmd(it), false)
	r := only(t, res)
	want(t, r, Failed, ReasonCommandNoEffect)
	if sum.Failed != 1 || sum.Deleted != 0 || r.Bytes != 0 {
		t.Errorf("%+v %+v", sum, r)
	}
	if !exists(it.Path) {
		t.Error("the item vanished")
	}
	if n := len(h.f.Removes()); n != 1 {
		t.Errorf("the command ran %d times", n)
	}
	if h.outcomes()[0].Exit == nil || *h.outcomes()[0].Exit != 0 {
		t.Errorf("log %+v", h.outcomes()[0])
	}
}

func TestNonZeroExitFailsWithStderrAndNeverFallsBack(t *testing.T) {
	h := newCmdHarness(t, "5s")
	for name, it := range map[string]scanner.Item{"inside": h.walked(), "outside": h.outside("rt1")} {
		t.Run(name, func(t *testing.T) {
			h.logged = nil
			h.f.Mode("fail")
			res, _, _ := h.run(acceptCmd(it), false)
			r := only(t, res)
			want(t, r, Failed, ReasonCommandFailed)
			if !exists(it.Path) {
				t.Error("the item was removed after the command failed")
			}
			l := h.outcomes()[0]
			if l.Exit == nil || *l.Exit != 1 || l.Stderr != "boom\n" || l.Reason != ReasonCommandFailed || !strings.Contains(l.Detail, "exit status 1") {
				t.Errorf("log %+v", l)
			}
		})
	}
}

func TestSignalledCommandFails(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.f.Mode("signal")
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Failed, ReasonCommandFailed)
	if l := h.outcomes()[0]; l.Exit == nil || *l.Exit != -1 || !strings.Contains(l.Detail, "signal") {
		t.Errorf("log %+v", l)
	}
	if !exists(it.Path) {
		t.Error("the item was removed")
	}
}

func TestCommandTimeout(t *testing.T) {
	h := newCmdHarness(t, "1s")
	it := h.walked()
	h.f.Mode("sleep")
	start := time.Now()
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Failed, ReasonCommandTimeout)
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %s", d)
	}
	if !exists(it.Path) {
		t.Error("the item was removed")
	}
}

func TestOnlyTheEndOfStderrIsLogged(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.f.Mode("noisy")
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Failed, ReasonCommandFailed)
	l := h.outcomes()[0]
	if len(l.Stderr) != stderrTail || !strings.HasSuffix(l.Stderr, "xEND\n") {
		t.Errorf("stderr is %d bytes, ends %q", len(l.Stderr), l.Stderr[len(l.Stderr)-8:])
	}
}

func TestDryRunNeverStartsTheRemoveCommand(t *testing.T) {
	h := newCmdHarness(t, "5s")
	inside, out := h.walked(), h.outside("rt1")
	started := 0
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			started++
			return owner.Output{}, errors.New("a dry run started a command")
		}
	}
	res, sum, err := h.run(acceptCmd(inside, out), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("%+v", res)
	}
	for _, r := range res {
		want(t, r, Deleted, "")
		if !r.DryRun || r.Bytes != 4096 || r.Binary == "" || len(r.Args) == 0 || r.Exit != nil {
			t.Errorf("%+v", r)
		}
	}
	if !sum.DryRun || sum.Deleted != 2 {
		t.Errorf("%+v", sum)
	}
	if started != 0 {
		t.Error("the start seam ran")
	}
	h.wantNoRemove()
	// The locate check of the walked item did run (the scan's own list calls
	// are read-only and not counted).
	where := 0
	for _, c := range h.f.Calls() {
		if c == "where" {
			where++
		}
	}
	if where != 1 {
		t.Errorf("calls %v", h.f.Calls())
	}
	if !exists(inside.Path) || !exists(out.Path) {
		t.Error("a dry run changed the disk")
	}
	l := h.outcomes()[0]
	if !l.DryRun || l.Binary == "" || l.Exit != nil {
		t.Errorf("log %+v", l)
	}
}

func TestDryRunStillRefusesWhatARealRunWouldRefuse(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.f.Where(filepath.Join(h.f.Home, "Library", "Caches", "elsewhere"))
	res, _, _ := h.run(acceptCmd(it), true)
	want(t, only(t, res), Skipped, ReasonLocateMismatch)
}

func TestStartSeamGetsTheExactCommand(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	var gotArgs, gotEnv []string
	var gotTimeout time.Duration
	var gotLimit int
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(ctx context.Context, b owner.Binary, args, env []string, to time.Duration, lim int) (owner.Output, error) {
			gotArgs, gotEnv, gotTimeout, gotLimit = args, env, to, lim
			return owner.Run(ctx, b, args, env, to, lim)
		}
	}
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Deleted, "")
	if strings.Join(gotArgs, " ") != "rm all" || gotTimeout != 5*time.Second || gotLimit != owner.LogLimit {
		t.Errorf("%v %s %d", gotArgs, gotTimeout, gotLimit)
	}
	hasHome, hasDir := false, false
	for _, e := range gotEnv {
		hasHome = hasHome || e == "HOME="+h.f.Home
		hasDir = hasDir || e == "FT_DIR="+h.f.Ctl
		if strings.HasPrefix(e, "PREEN") || strings.HasPrefix(e, "GO") {
			t.Errorf("stray variable %s", e)
		}
	}
	if !hasHome || !hasDir {
		t.Errorf("env %v", gotEnv)
	}
}

func TestACommandItemNeverGoesDownTheDeleteOrTrashWay(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	for _, act := range []plan.Action{plan.ActionDelete, plan.ActionTrash} {
		p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: act}}}
		res, _, _ := h.run(p, false)
		want(t, only(t, res), Failed, ReasonPolicy)
		if !exists(it.Path) {
			t.Fatalf("%s removed a command item", act)
		}
	}
	h.wantNoRemove()
}

func TestPolicyIsCheckedAgainForCommandItems(t *testing.T) {
	h := newCmdHarness(t, "5s")
	base := h.walked()
	cases := map[string]func(*scanner.Item){
		"unknown risk":              func(i *scanner.Item) { i.Risk = "wild" },
		"tool refuses":              func(i *scanner.Item) { i.ToolRefuses = true },
		"remove is trash":           func(i *scanner.Item) { i.Remove = catalogue.RemoveTrash },
		"rule not in the catalogue": func(i *scanner.Item) { i.RuleID = "no.such" },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			it := base
			mod(&it)
			res, _, _ := h.run(acceptCmd(it), false)
			want(t, only(t, res), Failed, ReasonPolicy)
		})
	}
	t.Run("no catalogue", func(t *testing.T) {
		h.tweak = nil
		res, _, _ := h.run(acceptCmd(base), false)
		want(t, only(t, res), Failed, ReasonPolicy)
	})
	h.wantNoRemove()
	if !exists(base.Path) {
		t.Error("the item was removed")
	}
}

func TestCommandMismatchFailsBeforeAnythingRuns(t *testing.T) {
	h := newCmdHarness(t, "5s")
	base := h.walked()
	for name, mod := range map[string]func(*scanner.Item){
		"other argument": func(i *scanner.Item) { i.Command = []string{"rm", "everything"} },
		"extra argument": func(i *scanner.Item) { i.Command = append(append([]string(nil), i.Command...), "-f") },
		"no command":     func(i *scanner.Item) { i.Command = nil },
		"stray value":    func(i *scanner.Item) { i.Value = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			it := base
			mod(&it)
			res, _, _ := h.run(acceptCmd(it), false)
			want(t, only(t, res), Failed, ReasonCommandMismatch)
		})
	}
	h.wantNoRemove()
}

func TestOutsidePathRules(t *testing.T) {
	h := newCmdHarness(t, "5s")
	t.Run("below the root", func(t *testing.T) {
		it := h.outside("rt1")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Deleted, "")
	})
	t.Run("the root itself", func(t *testing.T) {
		it := h.f.Item(cmdtest.Val, h.f.Outside, "rt1")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonProtected)
	})
	t.Run("not below the root", func(t *testing.T) {
		other, _ := filepath.EvalSymlinks(t.TempDir())
		p := h.f.Mkdir(filepath.Join(other, "rt2"))
		it := h.f.Item(cmdtest.Val, p, "rt2")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonProtected)
		if !exists(p) {
			t.Error("removed")
		}
	})
	t.Run("an entry with no root", func(t *testing.T) {
		p := h.f.Mkdir(filepath.Join(h.f.Outside, "nv"))
		it := h.f.Item(cmdtest.Never, p, "nv")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonProtected)
	})
	t.Run("a link that leads into the home", func(t *testing.T) {
		inside := h.f.Mkdir(filepath.Join(h.f.Home, "Library", "Caches", "victim"))
		link := filepath.Join(h.f.Outside, "lnk")
		if err := os.Symlink(inside, link); err != nil {
			t.Fatal(err)
		}
		it := h.f.Item(cmdtest.Val, inside, "lnk")
		it.Path = link
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonProtected)
		if !exists(inside) {
			t.Error("removed")
		}
	})
	t.Run("a link below the root", func(t *testing.T) {
		target := h.f.Mkdir(filepath.Join(h.f.Outside, "real"))
		link := filepath.Join(h.f.Outside, "alias")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		it := h.f.Item(cmdtest.Val, target, "real")
		it.Path = filepath.Join(link, "")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonChanged)
	})
	if r := h.f.Removes(); len(r) != 1 {
		t.Errorf("calls %v", r)
	}
}

func TestIgnoreAddedAfterThePlanSkipsACommandItem(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.ignored = []string{it.Path}
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonIgnored)
	h.wantNoRemove()
}

func TestOwnersOfCommandItems(t *testing.T) {
	h := newCmdHarness(t, "5s")
	runItem := func(name string) scanner.Item {
		p := h.f.Mkdir(filepath.Join(h.f.Home, "Library", "Caches", name))
		h.f.Target(p)
		return h.f.Item(cmdtest.Run, p, name)
	}
	t.Run("needs running and does not", func(t *testing.T) {
		it := runItem("m1")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonOwnerNotRunning)
		h.wantNoRemove()
	})
	t.Run("needs running and does", func(t *testing.T) {
		it := runItem("m2")
		h.ownerRun["com.example.srv"] = true
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Deleted, "")
	})
	t.Run("needs running, no owners named", func(t *testing.T) {
		it := runItem("m3")
		it.Owners = nil
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Failed, ReasonPolicy)
	})
	t.Run("the part one rule, owner running", func(t *testing.T) {
		p := h.f.Mkdir(filepath.Join(h.f.Home, "Library", "Caches", "ftowned"))
		h.f.Target(p)
		h.f.Where(p)
		it := h.f.Item(cmdtest.Owned, p, "")
		h.ownerRun["com.example.app"] = true
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonOwnerRunning)
		h.ownerRun["com.example.app"] = false
		res, _, _ = h.run(acceptCmd(it), false)
		want(t, only(t, res), Deleted, "")
	})
	t.Run("owner check fails", func(t *testing.T) {
		it := runItem("m4")
		h.ownerErr = errors.New("no snapshot")
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonOwnerUnknown)
		h.ownerErr = nil
	})
	if r := h.f.Removes(); len(r) != 2 {
		t.Errorf("calls %v", r)
	}
}

func TestIdentityChangedBetweenPlanAndRun(t *testing.T) {
	h := newCmdHarness(t, "5s")
	replace := func(p string) {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
		h.f.Mkdir(p)
	}
	t.Run("inside the home", func(t *testing.T) {
		it := h.walked()
		replace(it.Path)
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonChanged)
	})
	t.Run("outside the home", func(t *testing.T) {
		it := h.outside("rt1")
		replace(it.Path)
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonChanged)
	})
	t.Run("gone, inside and outside", func(t *testing.T) {
		in := h.walked()
		out := h.outside("rt2")
		for _, p := range []string{in.Path, out.Path} {
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
		}
		res, _, _ := h.run(acceptCmd(in, out), false)
		if len(res) != 2 {
			t.Fatal(res)
		}
		want(t, res[0], Skipped, ReasonGone)
		want(t, res[1], Skipped, ReasonGone)
	})
	t.Run("replaced by a link, outside", func(t *testing.T) {
		it := h.outside("rt3")
		keep := h.f.Mkdir(filepath.Join(h.f.Outside, "keep"))
		if err := os.RemoveAll(it.Path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(keep, it.Path); err != nil {
			t.Fatal(err)
		}
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonChanged)
		if !exists(keep) {
			t.Error("removed")
		}
	})
	t.Run("a folder above is a link now, outside", func(t *testing.T) {
		sub := h.f.Mkdir(filepath.Join(h.f.Outside, "dir", "rt4"))
		h.f.Target(sub)
		it := h.f.Item(cmdtest.Val, sub, "rt4")
		moved := filepath.Join(h.f.Outside, "dir.moved")
		if err := os.Rename(filepath.Join(h.f.Outside, "dir"), moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, filepath.Join(h.f.Outside, "dir")); err != nil {
			t.Fatal(err)
		}
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonLink)
	})
	t.Run("the folder above is a link now, inside", func(t *testing.T) {
		it := h.walked()
		caches := filepath.Join(h.f.Home, "Library", "Caches")
		moved := filepath.Join(h.f.Home, "Library", "Caches.moved")
		if err := os.Rename(caches, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, caches); err != nil {
			t.Fatal(err)
		}
		res, _, _ := h.run(acceptCmd(it), false)
		want(t, only(t, res), Skipped, ReasonLink)
	})
	h.wantNoRemove()
}

func TestLocateIsCheckedAgainBeforeTheCommand(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	// The tool names another folder now.
	h.f.Where(filepath.Join(h.f.Home, "Library", "Caches", "elsewhere"))
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonLocateMismatch)
	// The tool names a folder above the item: that is fine.
	sub := h.f.Mkdir(filepath.Join(it.Path, "sub"))
	h.f.Target(sub)
	h.f.Where(it.Path)
	deeper := h.f.Item(cmdtest.Walk, sub, "")
	res, _, _ = h.run(acceptCmd(deeper), false)
	want(t, only(t, res), Deleted, "")
	if len(h.f.Removes()) != 1 {
		t.Errorf("calls %v", h.f.Calls())
	}
}

func TestLocateFailureSkipsTheItem(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	if err := os.Remove(filepath.Join(h.f.Ctl, "where")); err != nil {
		t.Fatal(err)
	}
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonLocateFailed)
	h.wantNoRemove()
}

func TestBinaryIsVettedAgainBeforeTheCommand(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	out := h.outside("rt1") // its tool has no locate, so only the binary check speaks
	if err := os.Chmod(filepath.Join(h.f.Home, "opt/ft2/bin/ft2"), 0o777); err != nil {
		t.Fatal(err)
	}
	res, _, _ := h.run(acceptCmd(out), false)
	want(t, only(t, res), Skipped, ReasonToolMissing)
	// A tool with a locate command cannot even be asked.
	if err := os.Chmod(filepath.Join(h.f.Home, "opt/ft/bin/ft"), 0o777); err != nil {
		t.Fatal(err)
	}
	res, _, _ = h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonLocateFailed)
	h.wantNoRemove()
	// And a seam can say the tool is gone as well.
	if err := os.Chmod(filepath.Join(h.f.Home, "opt/ft/bin/ft"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Resolve = func(catalogue.Tool) (owner.Binary, error) { return owner.Binary{}, owner.ErrNoBinary }
	}
	res, _, _ = h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonToolMissing)
	h.wantNoRemove()
}

func TestCancelDuringACommandStopsItAndSkipsTheRest(t *testing.T) {
	h := newCmdHarness(t, "60s")
	first := h.walked()
	second := h.outside("rt1")
	h.f.Mode("sleep")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 400 && len(h.f.Removes()) == 0; i++ {
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	res, sum, err := h.runCtx(ctx, acceptCmd(first, second), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %s", d)
	}
	if len(res) != 2 {
		t.Fatalf("%+v", res)
	}
	want(t, res[0], Failed, ReasonCommandFailed)
	if !strings.HasPrefix(res[0].Detail, "cancelled; the item is still there") {
		t.Errorf("detail %q", res[0].Detail)
	}
	want(t, res[1], Skipped, ReasonCancelled)
	if sum.Failed != 1 || sum.Skipped != 1 {
		t.Errorf("%+v", sum)
	}
	if !exists(first.Path) || !exists(second.Path) {
		t.Error("something was removed")
	}
	if got := h.f.Removes(); len(got) != 1 {
		t.Errorf("calls %v", got)
	}
	if !strings.HasPrefix(h.outcomes()[0].Detail, "cancelled") || h.outcomes()[0].Reason != ReasonCommandFailed {
		t.Errorf("log %+v", h.outcomes()[0])
	}
}

func TestCancelledBeforeACommandItemRunsNothing(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, _, _ := h.runCtx(ctx, acceptCmd(it), false, nil)
	want(t, only(t, res), Skipped, ReasonCancelled)
	h.wantNoRemove()
}

func TestCommandItemsMixWithOthersInOneRun(t *testing.T) {
	h := newCmdHarness(t, "5s")
	cmd := h.walked()
	put(t, filepath.Join(h.f.Home, "Library/Caches/ftplain/f"), "x")
	// A delete item of the executor tests' own catalogue, scanned beside.
	beforeRemove = nil // the engine may remove this one by itself
	items := scanAll(t, h.f.Home)
	plain := items["Library/Caches/ftplain"]
	if plain.Path == "" {
		t.Fatalf("no plain item in %v", items)
	}
	p := acceptCmd(cmd)
	p.Accepted = append(p.Accepted, plan.Accepted{Item: plain, Action: plan.ActionDelete})
	res, sum, err := h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || sum.Deleted != 2 {
		t.Fatalf("%+v %+v", res, sum)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Deleted, "")
	if res[1].Binary != "" || res[1].Exit != nil || h.outcomes()[1].Binary != "" || h.outcomes()[1].Args != nil || h.outcomes()[1].Exit != nil {
		t.Errorf("a plain item carries command fields: %+v %+v", res[1], h.outcomes()[1])
	}
}

func TestIdentityIsCheckedAfterLocateNotBefore(t *testing.T) {
	for _, dry := range []bool{false, true} {
		h := newCmdHarness(t, "5s")
		it := h.walked()
		// Something else removes the item while the (slow) locate runs.
		h.f.WhereRemoves(it.Path)
		h.f.Mode("keep")
		res, _, _ := h.run(acceptCmd(it), dry)
		want(t, only(t, res), Skipped, ReasonGone)
		h.wantNoRemove()
	}
}

func TestCancelDuringLocateIsCancelledNotLocateFailed(t *testing.T) {
	h := newCmdHarness(t, "60s")
	it := h.walked()
	h.f.WhereSleeps()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 400; i++ {
			for _, c := range h.f.Calls() {
				if c == "where" {
					cancel()
					return
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
	}()
	res, _, _ := h.runCtx(ctx, acceptCmd(it), false, nil)
	want(t, only(t, res), Skipped, ReasonCancelled)
	h.wantNoRemove()
}

func TestEnvironmentFailureShowsInADryRunToo(t *testing.T) {
	for _, dry := range []bool{false, true} {
		h := newCmdHarness(t, "5s")
		it := h.walked()
		h.tweak = func(d *Deps) {
			d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
			d.Env = func(catalogue.Tool) ([]string, error) { return nil, errors.New("no temp folder") }
		}
		res, _, _ := h.run(acceptCmd(it), dry)
		r := only(t, res)
		want(t, r, Failed, ReasonCommandFailed)
		if !strings.Contains(r.Detail, "no environment") {
			t.Errorf("detail %q", r.Detail)
		}
		h.wantNoRemove()
	}
}

func TestFailedCommandSaysWhetherTheItemIsStillThere(t *testing.T) {
	for mode, wantSuffix := range map[string]string{"fail": "exit status 1; the item is still there", "signal": "signal; the item is still there"} {
		h := newCmdHarness(t, "5s")
		it := h.walked()
		h.f.Mode(mode)
		res, _, _ := h.run(acceptCmd(it), false)
		r := only(t, res)
		want(t, r, Failed, ReasonCommandFailed)
		if !strings.HasSuffix(r.Detail, wantSuffix) {
			t.Errorf("%s: detail %q", mode, r.Detail)
		}
	}
	h := newCmdHarness(t, "1s")
	it := h.walked()
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			return owner.Output{Exit: -1, TimedOut: true}, nil
		}
	}
	res, _, _ := h.run(acceptCmd(it), false)
	r := only(t, res)
	want(t, r, Failed, ReasonCommandTimeout)
	if !strings.HasSuffix(r.Detail, "; the item is still there") {
		t.Errorf("timeout detail %q", r.Detail)
	}
	// A command that fails after it removed the item: still failed, and the
	// log says the item is gone.
	h = newCmdHarness(t, "5s")
	it = h.walked()
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			if err := os.RemoveAll(it.Path); err != nil {
				t.Error(err)
			}
			return owner.Output{Exit: 2, Stderr: []byte("half done")}, nil
		}
	}
	res, sum, _ := h.run(acceptCmd(it), false)
	r = only(t, res)
	want(t, r, Failed, ReasonCommandFailed)
	if !strings.HasSuffix(r.Detail, "exit status 2; the item is gone") || sum.Deleted != 0 || sum.Failed != 1 || r.Bytes != 0 {
		t.Errorf("%+v %+v", r, sum)
	}
}

func TestErrorAfterTheProcessRanKeepsExitAndStderr(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			return owner.Output{Exit: 3, Stderr: []byte("late words")}, errors.New("wait failed")
		}
	}
	res, _, _ := h.run(acceptCmd(it), false)
	r := only(t, res)
	want(t, r, Failed, ReasonCommandFailed)
	if r.Exit == nil || *r.Exit != 3 || r.Stderr != "late words" || strings.Contains(r.Detail, "did not run") {
		t.Errorf("%+v", r)
	}
	// Exit 0 but the wait failed: failed, not trusted.
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			return owner.Output{Stderr: []byte("x")}, errors.New("wait failed")
		}
	}
	res, _, _ = h.run(acceptCmd(it), false)
	r = only(t, res)
	want(t, r, Failed, ReasonCommandFailed)
	if r.Exit == nil || *r.Exit != 0 {
		t.Errorf("%+v", r)
	}
	// A command that never started has no exit status.
	h.tweak = func(d *Deps) {
		d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
		d.Start = func(context.Context, owner.Binary, []string, []string, time.Duration, int) (owner.Output, error) {
			return owner.Output{}, errors.New("exec format error")
		}
	}
	res, _, _ = h.run(acceptCmd(it), false)
	r = only(t, res)
	want(t, r, Failed, ReasonCommandFailed)
	if r.Exit != nil || !strings.Contains(r.Detail, "did not run") {
		t.Errorf("%+v", r)
	}
}

// Whatever a tool writes to stderr must reach the real log as one valid line.
func TestStderrOfAnyShapeSurvivesTheRealStore(t *testing.T) {
	for mode, check := range map[string]func(t *testing.T, s string){
		"utf8": func(t *testing.T, s string) {
			if !strings.Contains(s, `"quoted"`) || !strings.Contains(s, `back\slash`) {
				t.Errorf("quotes or backslash lost: %q", s)
			}
		},
		"cut": func(t *testing.T, s string) {
			if len(s) < stderrTail {
				t.Errorf("only %d bytes", len(s))
			}
		},
	} {
		t.Run(mode, func(t *testing.T) {
			h := newCmdHarness(t, "5s")
			store, err := records.Open(filepath.Join(t.TempDir(), "records"))
			if err != nil {
				t.Fatal(err)
			}
			h.tweak = func(d *Deps) {
				d.Entry, d.Tool = h.f.Cat.Entry, h.f.Cat.Tool
				d.Log = store.Append
			}
			it := h.walked()
			h.f.Mode(mode)
			res, _, err := h.run(acceptCmd(it), false)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, res), Failed, ReasonCommandFailed)
			if !utf8.ValidString(res[0].Stderr) {
				t.Errorf("stderr of the result is not valid text: %q", res[0].Stderr)
			}
			var got []records.Record
			if err := store.ReadEntries(func(e records.Entry) error {
				if e.Run == nil {
					if e.Record.State != records.Asked {
						got = append(got, e.Record)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !utf8.ValidString(got[0].Stderr) || got[0].Stderr != res[0].Stderr {
				t.Fatalf("log %+v", got)
			}
			check(t, got[0].Stderr)
			if mode == "utf8" && !strings.ContainsRune(got[0].Stderr, utf8.RuneError) {
				t.Errorf("the invalid bytes were not replaced: %q", got[0].Stderr)
			}
			if mode == "cut" && !strings.ContainsRune(got[0].Stderr, utf8.RuneError) {
				t.Errorf("the cut character was not replaced: %q", got[0].Stderr[:8])
			}
		})
	}
}

func TestOutsidePathTheCheckerRefusesIsSkipped(t *testing.T) {
	h := newCmdHarness(t, "5s")
	p := h.f.Mkdir(filepath.Join(h.f.Outside, "Pics.photoslibrary"))
	h.f.Target(p)
	it := h.f.Item(cmdtest.Val, p, "pics")
	res, _, _ := h.run(acceptCmd(it), false)
	want(t, only(t, res), Skipped, ReasonProtected)
	h.wantNoRemove()
	if !exists(p) {
		t.Error("removed")
	}
}
