//go:build preentest

package executor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

type px struct {
	h          *harness
	home       string
	path, kept string // the plug-in, and a file a link inside it points at
	it         scanner.Item
}

func newPX(t *testing.T) *px {
	t.Helper()
	home := fakeHome(t)
	x := &px{h: newHarness(t), home: home,
		path: filepath.Join(home, "Library/PreferencePanes/A.prefPane"), kept: filepath.Join(home, "kept/f")}
	put(t, filepath.Join(x.path, "Contents/f"), "x")
	put(t, x.kept, "k")
	if err := os.Symlink(filepath.Dir(x.kept), filepath.Join(x.path, "Contents/link")); err != nil {
		t.Fatal(err)
	}
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sess, err := (&scanner.Scanner{Catalogue: c}).Scan(context.Background(), []string{scanner.ExtensionsModule}, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := sess.Items()
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	x.it = items[0]
	t.Cleanup(func() { beforeTrashRecheck = nil })
	return x
}

func (x *px) run(t *testing.T, p *plan.Plan, dry bool) Result {
	t.Helper()
	rs, _, err := x.h.run(p, dry)
	if err != nil {
		t.Fatal(err)
	}
	return only(t, rs)
}

func (x *px) stays(t *testing.T) {
	t.Helper()
	if !exists(filepath.Join(x.path, "Contents/f")) || !exists(x.kept) {
		t.Error("something is gone")
	}
}

func TestPluginMovesAsAWholeAndFollowsNoLink(t *testing.T) {
	x := newPX(t)
	if res := x.run(t, accept(x.it), true); res.State != Trashed || !res.DryRun {
		t.Fatalf("dry: %+v", res)
	}
	x.stays(t)
	res := x.run(t, accept(x.it), false)
	if res.State != Trashed || res.Reason != "" || exists(x.path) || !exists(x.kept) {
		t.Fatalf("%+v", res)
	}
	if !exists(filepath.Join(res.TrashedTo, "Contents/f")) || !exists(filepath.Join(res.TrashedTo, "Contents/link")) {
		t.Errorf("not the whole folder: %s", res.TrashedTo)
	}
}

func TestPluginRefusals(t *testing.T) {
	x := newPX(t)
	for name, change := range map[string]func(*plan.Accepted){
		"delete":    func(a *plan.Accepted) { a.Action = plan.ActionDelete },
		"permanent": func(a *plan.Accepted) { a.Action = plan.ActionDeletePermanently },
		"deeper":    func(a *plan.Accepted) { a.Item.Path += "/Contents" },
	} {
		p := accept(x.it)
		change(&p.Accepted[0])
		if res := x.run(t, p, false); res.State != Failed || res.Reason != ReasonPolicy {
			t.Errorf("%s: %+v", name, res)
		}
		x.stays(t)
	}
	x.h.tweak = func(d *Deps) { d.IsRoot = func() bool { return true } }
	if res := x.run(t, accept(x.it), false); res.State != Failed || res.Reason != ReasonPolicy {
		t.Errorf("root: %+v", res)
	}
	x.h.tweak = nil
	x.h.ignored = []string{x.path}
	want(t, x.run(t, accept(x.it), false), Skipped, ReasonIgnored)
	x.stays(t)
}

func TestPluginSwappedBeforeTheRunAndBeforeTheMove(t *testing.T) {
	for _, late := range []bool{false, true} {
		x := newPX(t)
		swap := func() {
			if err := os.Rename(x.path, filepath.Join(x.home, "away")); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(x.path, "Contents/other"), "o")
		}
		if late {
			beforeTrashRecheck = func(string) { swap() }
		} else {
			swap()
		}
		want(t, x.run(t, accept(x.it), false), Skipped, ReasonChanged)
		if !exists(filepath.Join(x.path, "Contents/other")) {
			t.Errorf("late %v: the other folder moved", late)
		}
		beforeTrashRecheck = nil
	}
}

func TestPluginTrashFailsAndNothingIsDeleted(t *testing.T) {
	x := newPX(t)
	x.h.mover = noMover{}
	want(t, x.run(t, accept(x.it), false), Failed, ReasonTrashFailed)
	x.stays(t)
}
