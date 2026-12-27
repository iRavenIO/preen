//go:build preentest

package plan

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

func pluginEnv(t *testing.T) (*env, *scanner.Session, scanner.Item) {
	t.Helper()
	e := newEnv(t, spec{name: "a"})
	srcFile(t, filepath.Join(e.home, "Library/Audio/Plug-Ins/HAL/X.driver/Contents/f"), "x")
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	e.deps.Entry = cat.Entry
	e.p.d.Entry = cat.Entry
	sess, err := (&scanner.Scanner{Catalogue: cat, Now: e.deps.Now}).Scan(context.Background(), []string{scanner.ExtensionsModule}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.reg.Add(sess)
	items := sess.Items()
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	return e, sess, items[0]
}

func pluginPlan(t *testing.T, e *env, sess *scanner.Session, it scanner.Item, yes bool, removal Removal) *Plan {
	t.Helper()
	pl, err := e.p.Make(Request{Session: sess.ID(), Items: []string{it.ID}, Confirmed: map[string]bool{it.ID: yes}, Removal: removal})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func refusedPlugin(t *testing.T, pl *Plan, want Reason) {
	t.Helper()
	if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != want {
		t.Errorf("want %s: %+v %+v", want, pl.Accepted, pl.Rejected)
	}
}

func TestPluginPlanNeedsItsYesAndOnlyTrashes(t *testing.T) {
	e, sess, it := pluginEnv(t)
	for _, removal := range []Removal{"", RemovalDeletePermanently} {
		refusedPlugin(t, pluginPlan(t, e, sess, it, false, removal), ReasonNeedsConfirmation)
		pl := pluginPlan(t, e, sess, it, true, removal)
		if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash ||
			!slices.Equal(pl.Accepted[0].Notes, []string{NotePluginOpen, NotePluginSound, NoteTrashKeeps}) {
			t.Errorf("%q: %+v %+v", removal, pl.Accepted, pl.Rejected)
		}
	}
}

func TestPluginPlanRefusesRootIgnoredAndSwapped(t *testing.T) {
	e, sess, it := pluginEnv(t)
	e.p.d.IsRoot = func() bool { return true }
	refusedPlugin(t, pluginPlan(t, e, sess, it, true, ""), ReasonPolicy)
	e.p.d.IsRoot = func() bool { return false }

	ignored := e.p.d.Ignored
	e.p.d.Ignored = func() ([]string, error) { return []string{it.Path}, nil }
	refusedPlugin(t, pluginPlan(t, e, sess, it, true, ""), ReasonIgnored)
	e.p.d.Ignored = ignored

	// Another folder of the same name takes its place.
	if err := os.Rename(it.Path, filepath.Join(e.home, "kept")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(it.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	refusedPlugin(t, pluginPlan(t, e, sess, it, true, ""), ReasonChanged)
	// A link takes its place.
	if err := os.Remove(it.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.home, "kept"), it.Path); err != nil {
		t.Fatal(err)
	}
	refusedPlugin(t, pluginPlan(t, e, sess, it, true, ""), ReasonProtected)
}

func TestPluginShapeRefusesWhatOnlyClaimsToBeOne(t *testing.T) {
	_, _, it := pluginEnv(t)
	home := filepath.Dir(it.Path[:len(it.Path)-len("/Library/Audio/Plug-Ins/HAL/X.driver")] + "/x")
	if why := PluginShape(it, home); why != "" {
		t.Fatal(why)
	}
	for name, change := range map[string]func(*scanner.Item){
		"deeper":   func(x *scanner.Item) { x.Path += "/Contents" },
		"module":   func(x *scanner.Item) { x.Module = "cleanup" },
		"delete":   func(x *scanner.Item) { x.Remove = catalogue.RemoveDelete },
		"owner":    func(x *scanner.Item) { x.Owners = []string{"a.b"} },
		"members":  func(x *scanner.Item) { x.Members = []scanner.Member{{Path: "f"}} },
		"selected": func(x *scanner.Item) { x.Preselected = true },
	} {
		x := it
		change(&x)
		if !IsPlugin(x) || PluginShape(x, home) == "" {
			t.Errorf("%s: taken", name)
		}
	}
}
