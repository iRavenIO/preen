//go:build preentest

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// qoEnv is an env whose owners all run and whose OwnerApp answers from apps.
func qoEnv(t *testing.T, apps map[string]OwnerApp, specs ...spec) *env {
	t.Helper()
	e := newEnv(t, specs...)
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	e.deps.OwnerApp = func(o string) (OwnerApp, bool, error) {
		a, ok := apps[o]
		return a, ok, nil
	}
	var err error
	if e.p, err = New(e.deps); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) makeQuit(quit []string, names ...string) (*Plan, error) {
	e.t.Helper()
	var ids []string
	for _, n := range names {
		ids = append(ids, e.id(n))
	}
	return e.p.Make(Request{Session: e.sess.ID(), Items: ids, QuitOwners: quit})
}

var fooApp = map[string]OwnerApp{"com.example.App": {Name: "Example", BundlePath: "/Applications/Example.app"}}

func TestQuitOwnersAcceptsNamedApp(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}}, spec{name: "b", owners: []string{"com.example.App"}})
	pl, err := e.makeQuit([]string{" com.example.app ", "", "COM.EXAMPLE.APP"}, "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 2 || len(pl.Rejected) != 0 {
		t.Fatalf("%+v", pl)
	}
	for _, a := range pl.Accepted {
		if !reflect.DeepEqual(a.QuitOwners, []string{"com.example.App"}) {
			t.Errorf("QuitOwners %v", a.QuitOwners)
		}
	}
	if !reflect.DeepEqual(pl.QuitOwners, []string{"com.example.app"}) {
		t.Errorf("plan QuitOwners %v", pl.QuitOwners)
	}
	var bytes int64
	for _, a := range pl.Accepted {
		bytes += a.Item.SizeOnDisk
	}
	want := []OwnerQuit{{BundleID: "com.example.App", Name: "Example", BundlePath: "/Applications/Example.app", Items: 2, Bytes: bytes}}
	if !reflect.DeepEqual(pl.OwnerQuits, want) {
		t.Errorf("OwnerQuits %+v, want %+v", pl.OwnerQuits, want)
	}
	// The stored plan keeps them.
	got, err := e.p.Take(pl.ID)
	if err != nil || !reflect.DeepEqual(got.OwnerQuits, want) {
		t.Errorf("taken %+v %v", got.OwnerQuits, err)
	}
}

func TestQuitOwnersNotNamedRefused(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}}, spec{name: "z", owners: []string{"com.other.Z"}})
	pl, err := e.makeQuit([]string{"com.other.Z"}, "a")
	if !errors.Is(err, ErrQuitOwnerUnknown) {
		t.Fatalf("a name outside the request: %v %v", pl, err)
	}
	pl, err = e.makeQuit([]string{"com.other.Z"}, "a", "z")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.OwnerQuits) != 0 {
		t.Errorf("%+v", pl.OwnerQuits)
	}
	if r := rejection(t, pl, e.id("a")); r.Reason != ReasonOwnerRunning || r.Detail != "com.example.App is running" {
		t.Errorf("%+v", r)
	}
}

func TestQuitOwnersPathOwnerRefused(t *testing.T) {
	const lima = "/opt/homebrew/bin/limactl"
	e := qoEnv(t, map[string]OwnerApp{lima: {Name: "limactl", BundlePath: "/Applications/L.app"}}, spec{name: "a", owners: []string{lima}})
	pl, err := e.makeQuit([]string{lima}, "a")
	if err != nil {
		t.Fatal(err)
	}
	r := wantRejected(t, pl, ReasonOwnerRunning)
	if r.Detail != lima+" is running" {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestQuitOwnersBackgroundRefused(t *testing.T) {
	e := qoEnv(t, nil, spec{name: "a", owners: []string{"com.example.App"}})
	pl, err := e.makeQuit([]string{"com.example.App"}, "a")
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonOwnerRunning)
	// An error from the seam refuses too, and so does a missing seam.
	e.deps.OwnerApp = func(string) (OwnerApp, bool, error) { return fooApp["com.example.App"], true, errors.New("no") }
	e.p, _ = New(e.deps)
	pl, _ = e.makeQuit([]string{"com.example.App"}, "a")
	wantRejected(t, pl, ReasonOwnerRunning)
	e.deps.OwnerApp = nil
	e.p, _ = New(e.deps)
	pl, _ = e.makeQuit([]string{"com.example.App"}, "a")
	wantRejected(t, pl, ReasonOwnerRunning)
}

func TestQuitOwnersPreenAndFinderRefused(t *testing.T) {
	for _, id := range []string{"dev.koushamad.preen", "dev.koushamad.preen.helper", "com.apple.finder", "COM.Apple.Finder"} {
		t.Run(id, func(t *testing.T) {
			e := qoEnv(t, map[string]OwnerApp{id: {Name: "X", BundlePath: "/Applications/X.app"}}, spec{name: "a", owners: []string{id}})
			pl, err := e.makeQuit([]string{id}, "a")
			if err != nil {
				t.Fatal(err)
			}
			wantRejected(t, pl, ReasonOwnerRunning)
		})
	}
}

func TestQuitOwnersBadBundlePathRefused(t *testing.T) {
	for _, bp := range []string{"relative.app", "/A/../B.app", "/Applications/X", "/Applications//X.app", ""} {
		t.Run(bp, func(t *testing.T) {
			e := qoEnv(t, map[string]OwnerApp{"com.example.App": {Name: "X", BundlePath: bp}}, spec{name: "a", owners: []string{"com.example.App"}})
			pl, err := e.makeQuit([]string{"com.example.App"}, "a")
			if err != nil {
				t.Fatal(err)
			}
			wantRejected(t, pl, ReasonOwnerRunning)
		})
	}
}

func TestQuitOwnersAllRunningOwnersMustBeNamed(t *testing.T) {
	apps := map[string]OwnerApp{
		"com.example.A": {Name: "A", BundlePath: "/Applications/A.app"},
		"com.example.B": {Name: "B", BundlePath: "/Applications/B.app"},
	}
	e := qoEnv(t, apps, spec{name: "a", owners: []string{"com.example.A", "com.example.B"}})
	pl, err := e.makeQuit([]string{"com.example.A"}, "a")
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonOwnerRunning)
	pl, err = e.makeQuit([]string{"com.example.A", "com.example.B"}, "a")
	if err != nil || len(pl.Accepted) != 1 || len(pl.OwnerQuits) != 2 {
		t.Fatalf("%+v %v", pl, err)
	}
	if !reflect.DeepEqual(pl.Accepted[0].QuitOwners, []string{"com.example.A", "com.example.B"}) {
		t.Errorf("%v", pl.Accepted[0].QuitOwners)
	}
	// An owner that does not run needs no name.
	e.owner = func(o []string) (bool, string, error) { return o[0] == "com.example.A", o[0], nil }
	pl, err = e.makeQuit([]string{"com.example.A", "com.example.B"}, "a")
	if err != nil || len(pl.Accepted) != 1 || len(pl.OwnerQuits) != 1 || pl.OwnerQuits[0].BundleID != "com.example.A" {
		t.Fatalf("%+v %v", pl, err)
	}
}

func TestQuitOwnersUnknownOwnerFails(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}})
	if _, err := e.makeQuit([]string{"com.nobody.Else"}, "a"); !errors.Is(err, ErrQuitOwnerUnknown) {
		t.Fatalf("err = %v", err)
	}
}

func TestQuitOwnersRootFails(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}})
	e.deps.IsRoot = func() bool { return true }
	e.p, _ = New(e.deps)
	if _, err := e.makeQuit([]string{"com.example.App"}, "a"); !errors.Is(err, ErrQuitOwnersRoot) {
		t.Fatalf("err = %v", err)
	}
}

func TestQuitOwnersOtherChecksStillApply(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}})
	mail := filepath.Join(e.home, "Library", "Mail")
	if err := os.MkdirAll(mail, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.home, "Library", "Caches", "a")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mail, dir); err != nil {
		t.Fatal(err)
	}
	pl, err := e.makeQuit([]string{"com.example.App"}, "a")
	if err != nil {
		t.Fatal(err)
	}
	r := wantRejected(t, pl, ReasonProtected)
	if !strings.Contains(r.Detail, "Mail") || len(pl.OwnerQuits) != 0 {
		t.Errorf("%+v %+v", r, pl.OwnerQuits)
	}
}

func TestQuitOwnersAbsentPlanUnchanged(t *testing.T) {
	e := qoEnv(t, fooApp, spec{name: "a", owners: []string{"com.example.App"}}, spec{name: "b"})
	var ids []string
	for _, n := range []string{"a", "b"} {
		ids = append(ids, e.id(n))
	}
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 1 || pl.Accepted[0].Item.ID != e.id("b") || len(pl.Rejected) != 1 ||
		pl.Rejected[0].Reason != ReasonOwnerRunning || pl.Rejected[0].Detail != "com.example.App is running" {
		t.Errorf("%+v", pl)
	}
	if len(pl.OwnerQuits) != 0 || len(pl.QuitOwners) != 0 || len(pl.Accepted[0].QuitOwners) != 0 {
		t.Errorf("%+v", pl)
	}
}

// An app's bundle item is never accepted through quit_owners; a running app
// refuses it.
func TestQuitOwnersBundleItemRefused(t *testing.T) {
	a := newAppEnv(t)
	it := a.bundle("com.acme.foo", "k1", "com.acme.foo")
	a.e().owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	a.p.d.OwnerApp = func(o string) (OwnerApp, bool, error) {
		return OwnerApp{Name: "Foo", BundlePath: "/Applications/Foo.app"}, true, nil
	}
	pl, err := a.p.Make(Request{Session: "s", Items: []string{it.ID}, QuitOwners: []string{"com.acme.foo"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 0 || len(pl.OwnerQuits) != 0 {
		t.Fatalf("accepted %v quits %+v", acceptedIDs(pl), pl.OwnerQuits)
	}
	if r := rejection(t, pl, it.ID); r.Reason != ReasonOwnerRunning {
		t.Errorf("%+v", r)
	}
}
