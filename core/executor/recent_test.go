//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

const recentName = paths.RecentFolder + "/com.apple.LSSharedFileList."

var favourites = []string{
	"FavoriteItems.sfl3", "FavoriteVolumes.sfl3", "ProjectsItems.sfl4", "iCloudItems.sfl3", "MediaFavorites.sfl2",
}

type rx struct {
	t     *testing.T
	home  string
	h     *harness
	items []scanner.Item // apps, documents, app lists, servers
	ended int
	ends  bool
}

func newRX(t *testing.T) *rx {
	t.Helper()
	x := &rx{t: t, home: fakeHome(t), h: newHarness(t), ends: true}
	for _, n := range append([]string{"RecentApplications.sfl3", "RecentDocuments.sfl2", "RecentServers.sfl3", "RecentHosts.sfl4"}, favourites...) {
		put(t, filepath.Join(x.home, recentName+n), n)
	}
	for _, n := range []string{"a.sfl3", "b.sfl3"} {
		put(t, filepath.Join(x.home, paths.RecentAppFolder, n), n)
	}
	x.h.tweak = func(d *Deps) {
		d.EndListService = func(context.Context) bool { x.ended++; return x.ends }
	}
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sess, err := (&scanner.Scanner{Catalogue: c}).Scan(context.Background(), []string{scanner.PrivacyModule}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range sess.Items() {
		if it.Group == catalogue.SourceRecentItems {
			x.items = append(x.items, it)
		}
	}
	slices.SortFunc(x.items, func(a, b scanner.Item) int {
		if a.Title < b.Title {
			return -1
		}
		return 1
	})
	if len(x.items) != 4 {
		t.Fatalf("items = %+v", x.items)
	}
	return x
}

func (x *rx) item(title string) scanner.Item {
	for _, it := range x.items {
		if it.Title == title {
			return it
		}
	}
	x.t.Fatal(title)
	return scanner.Item{}
}

func (x *rx) run(dry bool, items ...scanner.Item) ([]Result, Summary) {
	x.t.Helper()
	rs, sum, err := x.h.run(accept(items...), dry)
	if err != nil {
		x.t.Fatal(err)
	}
	x.favouritesStay()
	return rs, sum
}

func (x *rx) favouritesStay() {
	x.t.Helper()
	for _, n := range favourites {
		if !exists(filepath.Join(x.home, recentName+n)) {
			x.t.Errorf("%s is gone", n)
		}
	}
}

func TestRecentItemsMoveAndTheServiceEndsOnce(t *testing.T) {
	for _, ends := range []bool{true, false} {
		x := newRX(t)
		x.ends = ends
		rs, sum := x.run(false, x.items...)
		for _, r := range rs {
			want(t, r, Trashed, "")
			if !exists(r.TrashedTo) {
				t.Errorf("not in the Trash: %+v", r)
			}
		}
		if x.ended != 1 || sum.Trashed != 4 {
			t.Errorf("ended %d, %+v", x.ended, sum)
		}
		note := ""
		if !ends {
			note = TextLogOutAndIn
		}
		if sum.Note != note {
			t.Errorf("note = %q", sum.Note)
		}
	}
}

func TestRecentItemsWithoutAWayToEndTheServiceSayToLogOut(t *testing.T) {
	x := newRX(t)
	x.h.tweak = nil
	if _, sum := x.run(false, x.items...); sum.Note != TextLogOutAndIn {
		t.Errorf("note = %q", sum.Note)
	}
}

func TestRecentItemsDryRunLeavesTheServiceAlone(t *testing.T) {
	x := newRX(t)
	_, sum := x.run(true, x.items...)
	if x.ended != 0 || sum.Note != "" || !exists(filepath.Join(x.home, recentName+"RecentApplications.sfl3")) {
		t.Errorf("ended %d, %+v", x.ended, sum)
	}
}

func TestRecentItemsNewListSinceTheScanIsTaken(t *testing.T) {
	x := newRX(t)
	late := filepath.Join(x.home, paths.RecentAppFolder, "late.sfl3")
	put(t, late, "late")
	rs, _ := x.run(false, x.item("Recent items of apps"))
	want(t, only(t, rs), Trashed, "")
	if exists(late) {
		t.Error("the new list stayed")
	}
}

// A list that had a fault at the scan was never part of the item, and one that
// gets a fault later without having been part of it does not stop the others.
func TestRecentItemsAFaultyListThatWasNotScannedStays(t *testing.T) {
	x := newRX(t)
	it := x.item("Recent items of apps")
	late := filepath.Join(x.home, paths.RecentAppFolder, "late.sfl3")
	if err := os.Symlink("a.sfl3", late); err != nil {
		t.Fatal(err)
	}
	rs, _ := x.run(false, it)
	want(t, only(t, rs), Trashed, "")
	if _, err := os.Lstat(late); err != nil {
		t.Error("the faulty list was moved")
	}
	if exists(filepath.Join(x.home, paths.RecentAppFolder, "b.sfl3")) {
		t.Error("a sound list stayed")
	}
}

func TestRecentItemsRefusalsMoveNothingAndLeaveTheService(t *testing.T) {
	first := func(x *rx) string { return filepath.Join(x.home, paths.RecentAppFolder, "a.sfl3") }
	second := func(x *rx) string { return filepath.Join(x.home, paths.RecentAppFolder, "b.sfl3") }
	replace := func(x *rx, make func(p string) error) {
		os.Remove(second(x))
		if err := make(second(x)); err != nil {
			x.t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		change func(x *rx)
		st     State
		reason string
	}{
		"folder replaced": {func(x *rx) {
			dir := filepath.Dir(first(x))
			os.Rename(dir, dir+" old")
			put(x.t, first(x), "new")
		}, Skipped, ReasonChanged},
		"a link":      {func(x *rx) { replace(x, func(p string) error { return os.Symlink("a.sfl3", p) }) }, Skipped, ReasonChanged},
		"a FIFO":      {func(x *rx) { replace(x, func(p string) error { return unix.Mkfifo(p, 0o600) }) }, Skipped, ReasonChanged},
		"a hard link": {func(x *rx) { replace(x, func(p string) error { return os.Link(first(x), p) }) }, Skipped, ReasonChanged},
		"a folder":    {func(x *rx) { replace(x, func(p string) error { return os.Mkdir(p, 0o755) }) }, Skipped, ReasonChanged},
		"another owner": {func(x *rx) {
			old := currentUID
			currentUID = func() uint32 { return old() + 1 }
			x.t.Cleanup(func() { currentUID = old })
		}, Skipped, ReasonChanged},
		"all gone":    {func(x *rx) { os.Remove(first(x)); os.Remove(second(x)) }, Skipped, ReasonGone},
		"ignored":     {func(x *rx) { x.h.ignored = []string{second(x)} }, Skipped, ReasonIgnored},
		"trash fails": {func(x *rx) { x.h.mover = noMover{} }, Failed, ReasonTrashFailed},
	} {
		t.Run(name, func(t *testing.T) {
			x := newRX(t)
			it := x.item("Recent items of apps")
			c.change(x)
			rs, sum := x.run(false, it)
			want(t, only(t, rs), c.st, c.reason)
			if x.ended != 0 || sum.Note != "" {
				t.Errorf("ended %d, %q", x.ended, sum.Note)
			}
		})
	}
}

type noMover struct{}

func (noMover) Move(string) (string, error) { return "", errors.New("no") }

type secondFails struct {
	n     *int
	inner interface{ Move(string) (string, error) }
}

func (m secondFails) Move(p string) (string, error) {
	if *m.n++; *m.n > 1 {
		return "", errors.New("no")
	}
	return m.inner.Move(p)
}

func TestRecentItemsPartlyMovedEndTheService(t *testing.T) {
	x := newRX(t)
	x.h.mover = secondFails{new(int), x.h.mover}
	rs, sum := x.run(false, x.item("Recent items of apps"))
	want(t, only(t, rs), Failed, ReasonTrashFailed)
	if x.ended != 1 || sum.Note != "" {
		t.Errorf("ended %d, %q", x.ended, sum.Note)
	}
}

func TestRecentItemsAlteredPlanIsRefused(t *testing.T) {
	for name, change := range map[string]func(a *plan.Accepted){
		"permanent": func(a *plan.Accepted) { a.Action = plan.ActionDeletePermanently },
		"favourites": func(a *plan.Accepted) {
			a.Item.Members = []scanner.Member{{Path: "com.apple.LSSharedFileList.FavoriteItems.sfl3"}}
		},
		"favourite item": func(a *plan.Accepted) {
			a.Item.Path = filepath.Join(filepath.Dir(a.Item.Path), "com.apple.LSSharedFileList.FavoriteItems.sfl3")
		},
		"other kind": func(a *plan.Accepted) {
			a.Item.Members = []scanner.Member{{Path: "com.apple.LSSharedFileList.RecentDocuments.sfl2"}}
		},
		"owners": func(a *plan.Accepted) { a.Item.Owners = []string{"com.example.app"} },
	} {
		t.Run(name, func(t *testing.T) {
			x := newRX(t)
			p := accept(x.item("Recent apps"))
			change(&p.Accepted[0])
			rs, _, err := x.h.run(p, false)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, rs), Failed, ReasonPolicy)
			x.favouritesStay()
			if x.ended != 0 {
				t.Error("the service was ended")
			}
		})
	}
}

func TestRecentItemsNeverAsRoot(t *testing.T) {
	x := newRX(t)
	inner := x.h.tweak
	x.h.tweak = func(d *Deps) { inner(d); d.IsRoot = func() bool { return true } }
	rs, _ := x.run(false, x.items...)
	for _, r := range rs {
		want(t, r, Failed, ReasonPolicy)
	}
	if x.ended != 0 {
		t.Error("the service was ended")
	}
	r := &run{e: &Executor{d: Deps{RootMover: noRootMover{t}}}}
	want(t, r.item(context.Background(), accept(x.items[0]).Accepted[0]), Failed, ReasonPolicy)
}
