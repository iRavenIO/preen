//go:build preentest

package plan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
)

var t0 = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

type spec struct {
	name, risk, remove string
	owners             []string
	group              string // default "g"
	running            bool   // its owners run, so the scan marks the item blocked
	partial            bool   // part of the item cannot be read
}

func (s spec) yaml() string {
	if s.risk == "" {
		s.risk = "safe"
	}
	if s.remove == "" {
		s.remove = "delete"
		if s.risk != "safe" {
			s.remove = "trash"
		}
	}
	if s.group == "" {
		s.group = "g"
	}
	y := fmt.Sprintf("- id: %s\n  module: cleanup\n  group: %s\n  title: T %s\n  paths: [\"~/Library/Caches/%s\"]\n  risk: %s\n  remove: %s\n",
		s.name, s.group, s.name, s.name, s.risk, s.remove)
	if len(s.owners) > 0 {
		y += "  owners: [" + `"` + strings.Join(s.owners, `", "`) + `"` + "]\n"
	}
	return y
}

type env struct {
	t      *testing.T
	home   string
	reg    *scanner.Registry
	store  *records.Store
	recDir string
	now    time.Time
	owner  func([]string) (bool, string, error)
	deps   Deps
	p      *Planner
	sess   *scanner.Session
}

// newEnv makes a fake home with one file in each rule folder, scans it at
// t0 and builds a planner whose clock also reads t0.
func newEnv(t *testing.T, specs ...spec) *env { return newEnvWith(t, "", specs...) }

// newEnvWith is newEnv with more catalogue text, which it does not populate.
func newEnvWith(t *testing.T, extraYAML string, specs ...spec) *env {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	e := &env{t: t, home: home, reg: &scanner.Registry{}, now: t0}
	e.owner = func([]string) (bool, string, error) { return false, "", nil }

	var y strings.Builder
	runs := map[string]bool{}
	for _, s := range specs {
		y.WriteString(s.yaml())
		dir := filepath.Join(home, "Library", "Caches", s.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, o := range s.owners {
			if s.running {
				runs[o] = true
			}
		}
		if s.partial {
			if os.Geteuid() == 0 {
				t.Skip("root reads everything")
			}
			locked := filepath.Join(dir, "locked")
			if err := os.MkdirAll(locked, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(locked, 0o755) })
		}
	}
	y.WriteString(extraYAML)
	cat, err := catalogue.Load(cattest.FS(y.String()), catalogue.DefaultOptions())
	if err != nil {
		t.Fatalf("catalogue: %v\n%s", err, y.String())
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: func() time.Time { return t0 },
		Owners: func() (scanner.OwnerCheck, error) {
			return scanner.OwnerCheck{Running: func(owners []string) (bool, string, error) {
				for _, o := range owners {
					if runs[o] {
						return true, o, nil
					}
				}
				return false, "", nil
			}}, nil
		}}
	e.sess, err = sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil || e.sess.State() != scanner.Finished {
		t.Fatalf("scan: %v %v", err, e.sess.State())
	}
	e.reg.Add(e.sess)

	e.recDir = filepath.Join(t.TempDir(), "records")
	e.store, err = records.Open(e.recDir)
	if err != nil {
		t.Fatal(err)
	}
	e.deps = Deps{
		Sessions:   e.reg,
		Ignored:    e.store.AllIgnored,
		Owners:     func(o []string) (bool, string, error) { return e.owner(o) },
		NewChecker: paths.NewChecker,
		Now:        func() time.Time { return e.now },
		Entry:      cat.Entry,
	}
	e.p, err = New(e.deps)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// id returns the id of the item for the rule folder name.
func (e *env) id(name string) string {
	e.t.Helper()
	want := filepath.Join(e.home, "Library", "Caches", name)
	for _, it := range e.sess.Items() {
		if it.Path == want {
			return it.ID
		}
	}
	e.t.Fatalf("no item for %s in %v", name, e.sess.Items())
	return ""
}

func (e *env) make(names []string, confirmed ...string) (*Plan, error) {
	e.t.Helper()
	var ids []string
	for _, n := range names {
		ids = append(ids, e.id(n))
	}
	c := map[string]bool{}
	for _, n := range confirmed {
		c[e.id(n)] = true
	}
	return e.p.Make(Request{Session: e.sess.ID(), Items: ids, Confirmed: c})
}

func (e *env) mustMake(names []string, confirmed ...string) *Plan {
	e.t.Helper()
	pl, err := e.make(names, confirmed...)
	if err != nil {
		e.t.Fatal(err)
	}
	return pl
}

func wantRejected(t *testing.T, pl *Plan, reason Reason) Rejected {
	t.Helper()
	if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 {
		t.Fatalf("accepted %d rejected %d, want 0 and 1: %+v", len(pl.Accepted), len(pl.Rejected), pl)
	}
	r := pl.Rejected[0]
	if r.Reason != reason {
		t.Fatalf("reason = %q (%s), want %q", r.Reason, r.Detail, reason)
	}
	return r
}

func TestAcceptsSafeItemWithDelete(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	if len(pl.Accepted) != 1 || len(pl.Rejected) != 0 {
		t.Fatalf("%+v", pl)
	}
	if pl.Accepted[0].Action != ActionDelete || pl.Session != e.sess.ID() || pl.ID == "" || !pl.Created.Equal(t0) {
		t.Errorf("%+v", pl)
	}
}

func TestAcceptedKeepRequestOrderAndTrashAction(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"}, spec{name: "c"})
	pl := e.mustMake([]string{"c", "b", "a"})
	if len(pl.Accepted) != 3 {
		t.Fatalf("%+v", pl)
	}
	for i, n := range []string{"c", "b", "a"} {
		if pl.Accepted[i].Item.ID != e.id(n) {
			t.Errorf("position %d is not %s", i, n)
		}
	}
	if pl.Accepted[1].Action != ActionTrash {
		t.Errorf("review item action = %q", pl.Accepted[1].Action)
	}
}

func TestDuplicateIDsAreHandledOnce(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a", "a", "a"})
	if len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl)
	}
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{"nope", "nope"}})
	if err != nil || len(pl.Rejected) != 1 {
		t.Fatalf("%v %+v", err, pl)
	}
}

func TestZeroAcceptedIsStillAPlan(t *testing.T) {
	e := newEnv(t, spec{name: "a", risk: "never-auto"})
	pl := e.mustMake([]string{"a"})
	if pl.ID == "" || len(pl.Accepted) != 0 {
		t.Fatalf("%+v", pl)
	}
	if _, err := e.p.Take(pl.ID); err != nil {
		t.Errorf("take: %v", err)
	}
}

func TestUnknownItem(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{"no-such-id"}})
	if err != nil {
		t.Fatal(err)
	}
	r := wantRejected(t, pl, ReasonUnknownItem)
	if r.ItemID != "no-such-id" {
		t.Errorf("item id %q", r.ItemID)
	}
}

func TestForeignItemIsUnknown(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	other := e.rescan()
	var foreign string
	for _, it := range other.Items() {
		foreign = it.ID
	}
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{foreign}})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonUnknownItem)
}

// rescan scans the same home again into a second registered session.
func (e *env) rescan() *scanner.Session {
	e.t.Helper()
	cat, err := catalogue.Load(cattest.FS(spec{name: "a"}.yaml()), catalogue.DefaultOptions())
	if err != nil {
		e.t.Fatal(err)
	}
	s, err := (&scanner.Scanner{Catalogue: cat, Now: func() time.Time { return t0 }}).Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.reg.Add(s)
	return s
}

func TestPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a folder of mode 0")
	}
	e := newEnv(t, spec{name: "a"})
	// Rescan with an unreadable subfolder so the item is partial.
	sub := filepath.Join(e.home, "Library", "Caches", "a", "locked")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	s := e.rescan()
	items := s.Items()
	if len(items) != 1 || !items[0].Partial {
		t.Fatalf("fixture is not partial: %+v", items)
	}
	pl, err := e.p.Make(Request{Session: s.ID(), Items: []string{items[0].ID}})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonPartial)
}

// fakeSession is an item source with hand-built items, for items the
// scanner would never offer.
type fakeSession struct {
	items map[string]scanner.Item
	state scanner.State
	ended time.Time
}

func (f fakeSession) State() scanner.State { return f.state }
func (f fakeSession) EndedAt() time.Time   { return f.ended }
func (f fakeSession) ListedPictures() bool {
	for _, it := range f.items {
		if it.Group == scanner.GroupSimilarPhotos {
			return true
		}
	}
	return false
}
func (f fakeSession) Item(id string) (scanner.Item, bool) {
	it, ok := f.items[id]
	return it, ok
}

// Items lists the items by id, as a session does.
func (f fakeSession) Items() []scanner.Item {
	ids := make([]string, 0, len(f.items))
	for id := range f.items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]scanner.Item, 0, len(ids))
	for _, id := range ids {
		out = append(out, f.items[id])
	}
	return out
}

// fakeItem returns a plausible item inside the fake home.
func fakeItem(home string, risk catalogue.Risk, rm catalogue.Remove, group string) scanner.Item {
	return scanner.Item{
		ID: "x", Path: filepath.Join(home, "Library", "Caches", "x"), Module: "cleanup",
		Group: group, Risk: risk, Remove: rm,
	}
}

func TestPolicy(t *testing.T) {
	const (
		safe  = catalogue.RiskSafe
		rev   = catalogue.RiskReview
		never = catalogue.RiskNeverAuto
		del   = catalogue.RemoveDelete
		trash = catalogue.RemoveTrash
	)
	cases := []struct {
		name  string
		risk  catalogue.Risk
		rm    catalogue.Remove
		group string
		ok    bool
	}{
		{"safe delete", safe, del, "g", true},
		{"safe trash", safe, trash, "g", true},
		{"review trash", rev, trash, "g", true},
		{"review delete in trash group", rev, del, catalogue.GroupTrash, true},
		{"review delete elsewhere", rev, del, "g", false},
		{"never-auto delete", never, del, "g", false},
		{"never-auto delete in trash group", never, del, catalogue.GroupTrash, false},
		{"unknown remove", safe, "shred", "g", false},
		{"unknown risk", "wild", trash, "g", false},
		{"empty remove", safe, "", "g", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, spec{name: "a"})
			it := fakeItem(e.home, c.risk, c.rm, c.group)
			e.p.session = func(string) (source, bool) {
				return fakeSession{items: map[string]scanner.Item{"x": it}, state: scanner.Finished, ended: t0}, true
			}
			pl, err := e.p.Make(Request{Session: "s", Items: []string{"x"}, Confirmed: map[string]bool{"x": true}})
			if err != nil {
				t.Fatal(err)
			}
			if c.ok {
				if len(pl.Accepted) != 1 {
					t.Fatalf("rejected: %+v", pl.Rejected)
				}
				return
			}
			wantRejected(t, pl, ReasonPolicy)
		})
	}
}

func TestProtectedAfterScan(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	// The scan saw an ordinary folder. Now it becomes a link into Mail.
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
	pl := e.mustMake([]string{"a"})
	r := wantRejected(t, pl, ReasonProtected)
	if !strings.Contains(r.Detail, "Mail") {
		t.Errorf("detail does not name the protected entry: %q", r.Detail)
	}
}

func TestIgnored(t *testing.T) {
	for _, c := range []struct {
		name   string
		ignore func(home string) string
	}{
		{"equal", func(h string) string { return filepath.Join(h, "Library", "Caches", "a") }},
		{"item inside ignored", func(h string) string { return filepath.Join(h, "Library", "Caches") }},
		{"item contains ignored", func(h string) string { return filepath.Join(h, "Library", "Caches", "a", "f") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, spec{name: "a"})
			if _, err := e.store.AddIgnore("cleanup", c.ignore(e.home)); err != nil {
				t.Fatal(err)
			}
			r := wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
			if !strings.Contains(r.Detail, c.ignore(e.home)) {
				t.Errorf("detail %q does not name the ignored path", r.Detail)
			}
		})
	}
}

func TestIgnoreOfAnotherPathDoesNotReject(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	if _, err := e.store.AddIgnore("cleanup", filepath.Join(e.home, "Library", "Caches", "ab")); err != nil {
		t.Fatal(err)
	}
	if pl := e.mustMake([]string{"a"}); len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl)
	}
}

func TestDamagedIgnoreListIsAnError(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	if err := os.WriteFile(filepath.Join(e.recDir, "ignore.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.make([]string{"a"}); !errors.Is(err, records.ErrDamaged) {
		t.Fatalf("err = %v, want a damaged-file error", err)
	}
}

func TestOwnerRunning(t *testing.T) {
	e := newEnv(t, spec{name: "a", owners: []string{"com.example.App"}})
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	r := wantRejected(t, e.mustMake([]string{"a"}), ReasonOwnerRunning)
	if !strings.Contains(r.Detail, "com.example.App") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestOwnerRunningDetailUsesTheDisplayName(t *testing.T) {
	e := newEnv(t, spec{name: "a", owners: []string{"com.example.App"}})
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	e.deps.OwnerName = func(o string) string { return map[string]string{"com.example.App": "Example"}[o] }
	var err error
	if e.p, err = New(e.deps); err != nil {
		t.Fatal(err)
	}
	r := wantRejected(t, e.mustMake([]string{"a"}), ReasonOwnerRunning)
	if r.Detail != "quit Example to clean (com.example.App is running)" {
		t.Errorf("detail %q", r.Detail)
	}
	// With no name known the bundle id is said.
	e.deps.OwnerName = func(string) string { return "" }
	if e.p, err = New(e.deps); err != nil {
		t.Fatal(err)
	}
	r = wantRejected(t, e.mustMake([]string{"a"}), ReasonOwnerRunning)
	if r.Detail != "com.example.App is running" {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestOwnerNotRunningAccepts(t *testing.T) {
	e := newEnv(t, spec{name: "a", owners: []string{"com.example.App"}})
	var asked []string
	e.owner = func(o []string) (bool, string, error) { asked = append(asked, o...); return false, "", nil }
	if pl := e.mustMake([]string{"a"}); len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl)
	}
	if len(asked) != 1 || asked[0] != "com.example.App" {
		t.Errorf("asked %v", asked)
	}
}

func TestOwnerErrorFailsClosed(t *testing.T) {
	e := newEnv(t, spec{name: "a", owners: []string{"com.example.App"}})
	e.owner = func([]string) (bool, string, error) { return false, "", errors.New("no process list") }
	wantRejected(t, e.mustMake([]string{"a"}), ReasonOwnerUnknown)
}

func TestNeverAutoNeedsConfirmation(t *testing.T) {
	e := newEnv(t, spec{name: "a", risk: "never-auto"}, spec{name: "b", risk: "never-auto"})
	wantRejected(t, e.mustMake([]string{"a"}), ReasonNeedsConfirmation)

	pl := e.mustMake([]string{"a"}, "a")
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("%+v", pl)
	}

	// Confirming one item does not confirm the other.
	pl = e.mustMake([]string{"a", "b"}, "a")
	if len(pl.Accepted) != 1 || pl.Accepted[0].Item.ID != e.id("a") {
		t.Fatalf("%+v", pl)
	}
	if len(pl.Rejected) != 1 || pl.Rejected[0].ItemID != e.id("b") || pl.Rejected[0].Reason != ReasonNeedsConfirmation {
		t.Fatalf("%+v", pl.Rejected)
	}

	// A false confirmation is no confirmation.
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Confirmed: map[string]bool{e.id("a"): false}})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonNeedsConfirmation)
}

func TestConfirmationDoesNotRescueOtherRejections(t *testing.T) {
	e := newEnv(t, spec{name: "a", risk: "never-auto", owners: []string{"com.example.App"}})
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	wantRejected(t, e.mustMake([]string{"a"}, "a"), ReasonOwnerRunning)
}

func TestCheckOrder(t *testing.T) {
	// Ignored, owner running and unconfirmed at once: ignored comes first.
	e := newEnv(t, spec{name: "a", risk: "never-auto", owners: []string{"com.example.App"}})
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	if _, err := e.store.AddIgnore("cleanup", filepath.Join(e.home, "Library", "Caches", "a")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
}

func TestOwnersAskedOncePerItemNotForOwnerless(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", owners: []string{"com.example.B"}})
	var calls int
	e.owner = func([]string) (bool, string, error) { calls++; return false, "", nil }
	e.mustMake([]string{"a", "b"})
	if calls != 1 {
		t.Errorf("owner check called %d times, want 1", calls)
	}
}

func TestWholeRequestRefusals(t *testing.T) {
	t.Run("unknown session", func(t *testing.T) {
		e := newEnv(t, spec{name: "a"})
		_, err := e.p.Make(Request{Session: "nope", Items: []string{e.id("a")}})
		if !errors.Is(err, ErrUnknownSession) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("empty", func(t *testing.T) {
		e := newEnv(t, spec{name: "a"})
		_, err := e.p.Make(Request{Session: e.sess.ID()})
		if !errors.Is(err, ErrEmpty) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		e := newEnv(t, spec{name: "a"})
		e.p.session = func(string) (source, bool) {
			return fakeSession{state: scanner.Cancelled, ended: t0}, true
		}
		_, err := e.p.Make(Request{Session: "s", Items: []string{"x"}})
		if !errors.Is(err, ErrScanNotFinished) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("failed", func(t *testing.T) {
		e := newEnv(t, spec{name: "a"})
		e.p.session = func(string) (source, bool) {
			return fakeSession{state: scanner.Failed, ended: t0}, true
		}
		_, err := e.p.Make(Request{Session: "s", Items: []string{"x"}})
		if !errors.Is(err, ErrScanNotFinished) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestRealCancelledSession(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	cat, err := catalogue.Load(cattest.FS(spec{name: "a"}.yaml()), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := (&scanner.Scanner{Catalogue: cat, Now: func() time.Time { return t0 }}).Scan(ctx, []string{"cleanup"}, nil)
	if err == nil || s.State() != scanner.Cancelled {
		t.Fatalf("scan: %v %v", err, s.State())
	}
	e.reg.Add(s)
	if _, err := e.p.Make(Request{Session: s.ID(), Items: []string{"x"}}); !errors.Is(err, ErrScanNotFinished) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestRunningSessionRefused(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	e.p.session = func(string) (source, bool) {
		return fakeSession{state: scanner.Running}, true
	}
	if _, err := e.p.Make(Request{Session: "s", Items: []string{"x"}}); !errors.Is(err, ErrScanNotFinished) {
		t.Fatalf("err = %v", err)
	}
}

func TestExpiry(t *testing.T) {
	for _, c := range []struct {
		name string
		age  time.Duration
		ok   bool
	}{
		{"14m59s", 14*time.Minute + 59*time.Second, true},
		{"15m00s", 15 * time.Minute, true},
		{"15m01s", 15*time.Minute + time.Second, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, spec{name: "a"})
			e.now = t0.Add(c.age)
			pl, err := e.make([]string{"a"})
			if c.ok {
				if err != nil || len(pl.Accepted) != 1 {
					t.Fatalf("%v %+v", err, pl)
				}
				return
			}
			if !errors.Is(err, ErrScanExpired) || pl != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestCheckerErrorIsAnError(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	e.p.d.NewChecker = func() (*paths.Checker, error) { return nil, errors.New("boom") }
	if _, err := e.make([]string{"a"}); err == nil {
		t.Fatal("plan made without a checker")
	}
}

func TestIgnoreListErrorIsAnError(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	e.p.d.Ignored = func() ([]string, error) { return nil, errors.New("damaged") }
	if _, err := e.make([]string{"a"}); err == nil {
		t.Fatal("plan made without the ignore list")
	}
}

func TestIgnoreListErrorEvenWhenItemRejectedEarlier(t *testing.T) {
	// A damaged list must stop the plan even if no item reaches that check.
	e := newEnv(t, spec{name: "a", risk: "never-auto"})
	e.p.d.Ignored = func() ([]string, error) { return nil, errors.New("damaged") }
	// The item would be rejected for want of confirmation, which comes after
	// the ignore check, but the read happens first.
	if _, err := e.make([]string{"a"}); err == nil {
		t.Fatal("plan made without the ignore list")
	}
}

func TestNewRejectsNilDependencies(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	for name, mut := range map[string]func(*Deps){
		"sessions":   func(d *Deps) { d.Sessions = nil },
		"ignored":    func(d *Deps) { d.Ignored = nil },
		"owners":     func(d *Deps) { d.Owners = nil },
		"newchecker": func(d *Deps) { d.NewChecker = nil },
		"now":        func(d *Deps) { d.Now = nil },
		"entry":      func(d *Deps) { d.Entry = nil },
	} {
		d := e.deps
		mut(&d)
		if p, err := New(d); err == nil || p != nil {
			t.Errorf("%s: New accepted a nil dependency", name)
		}
	}
}

func TestTakeOnce(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	got, err := e.p.Take(pl.ID)
	if err != nil || got.ID != pl.ID || len(got.Accepted) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := e.p.Take(pl.ID); !errors.Is(err, ErrPlanUsed) {
		t.Fatalf("second take: %v", err)
	}
	if _, err := e.p.Take("nope"); !errors.Is(err, ErrUnknownPlan) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestTakeRace(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	var wins, used atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch _, err := e.p.Take(pl.ID); {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrPlanUsed):
				used.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 || used.Load() != 49 {
		t.Fatalf("wins %d used %d, want 1 and 49", wins.Load(), used.Load())
	}
}

func TestPlanIDsAreRandomHex(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		id := e.mustMake([]string{"a"}).ID
		if len(id) != 32 || seen[id] {
			t.Fatalf("bad or repeated id %q", id)
		}
		seen[id] = true
	}
}

func TestReturnedPlanIsACopy(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	pl.Accepted[0].Action = "tampered"
	pl.Accepted = nil
	got, err := e.p.Take(pl.ID)
	if err != nil || len(got.Accepted) != 1 || got.Accepted[0].Action != ActionDelete {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestConcurrentMake(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.make([]string{"a"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestSnapshotOwners(t *testing.T) {
	f, err := SnapshotOwners()
	if err != nil {
		t.Skipf("no process list: %v", err)
	}
	if running, _, err := f(nil); running || err != nil {
		t.Errorf("no owners: %v %v", running, err)
	}
	if _, _, err := f([]string{"not-a-bundle-id-or-path"}); err == nil {
		t.Error("a bare name was accepted as an owner")
	}
}

func TestIgnoreWrittenThroughALink(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	lnk := filepath.Join(t.TempDir(), "lnk")
	if err := os.Symlink(filepath.Join(e.home, "Library", "Caches"), lnk); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.AddIgnore("cleanup", filepath.Join(lnk, "a")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
}

func TestIgnoreWithResolvedSpellingOfTheHome(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	res, err := filepath.EvalSymlinks(e.home)
	if err != nil {
		t.Fatal(err)
	}
	if res == e.home {
		t.Skip("the temporary folder is not behind a link here")
	}
	if _, err := e.store.AddIgnore("cleanup", filepath.Join(res, "Library", "Caches", "a")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
}

func TestIgnoreOfNonexistentPathBehindALink(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	lnk := filepath.Join(t.TempDir(), "lnk")
	if err := os.Symlink(filepath.Join(e.home, "Library", "Caches", "a"), lnk); err != nil {
		t.Fatal(err)
	}
	// Does not exist below the link: the existing ancestor is resolved.
	if _, err := e.store.AddIgnore("cleanup", filepath.Join(lnk, "not", "there")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
}

func TestIgnoreOfAnotherModuleStillCounts(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	if _, err := e.store.AddIgnore("other", filepath.Join(e.home, "Library", "Caches", "a")); err != nil {
		t.Fatal(err)
	}
	wantRejected(t, e.mustMake([]string{"a"}), ReasonIgnored)
}

func TestScanEndedInTheFutureIsRefused(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	e.now = t0.Add(-time.Second)
	if _, err := e.make([]string{"a"}); !errors.Is(err, ErrScanExpired) {
		t.Fatalf("err = %v", err)
	}
}

func TestTakeRefusesAnOldOrFuturePlan(t *testing.T) {
	for _, c := range []struct {
		name string
		move time.Duration
		ok   bool
	}{
		{"14m59s", 14*time.Minute + 59*time.Second, true},
		{"15m01s", 15*time.Minute + time.Second, false},
		{"clock went back", -time.Second, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, spec{name: "a"})
			pl := e.mustMake([]string{"a"})
			e.now = t0.Add(c.move)
			got, err := e.p.Take(pl.ID)
			if c.ok {
				if err != nil || got == nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if !errors.Is(err, ErrPlanExpired) || got != nil {
				t.Fatalf("err = %v", err)
			}
			// Dead, not used: it never becomes takeable, nor "used".
			if _, err := e.p.Take(pl.ID); !errors.Is(err, ErrPlanExpired) {
				t.Errorf("second Take err = %v", err)
			}
			e.now = t0
			if _, err := e.p.Take(pl.ID); !errors.Is(err, ErrPlanExpired) {
				t.Errorf("Take with the clock back in range: %v", err)
			}
		})
	}
}

func TestModules(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	m, ok := e.p.Modules(pl.ID)
	if !ok || len(m) != 1 || m[0] != "cleanup" {
		t.Fatalf("Modules = %v, %v", m, ok)
	}
	if _, err := e.p.Take(pl.ID); err != nil {
		t.Fatal(err)
	}
	if m, ok := e.p.Modules(pl.ID); !ok || len(m) != 1 {
		t.Errorf("Modules after Take = %v, %v", m, ok)
	}
	if _, ok := e.p.Modules("nope"); ok {
		t.Error("unknown plan reported")
	}
}

func TestOwnersOfReturnedPlansAreCopies(t *testing.T) {
	e := newEnv(t, spec{name: "a", owners: []string{"com.example.app"}})
	pl := e.mustMake([]string{"a"})
	if len(pl.Accepted[0].Item.Owners) != 1 {
		t.Fatalf("owners = %v", pl.Accepted[0].Item.Owners)
	}
	pl.Accepted[0].Item.Owners[0] = "tampered"
	got, err := e.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if o := got.Accepted[0].Item.Owners[0]; o != "com.example.app" {
		t.Fatalf("Take returned tampered owners: %q", o)
	}
	got.Accepted[0].Item.Owners[0] = "tampered-again"
	if o := e.p.plans[pl.ID].plan.Accepted[0].Item.Owners[0]; o != "com.example.app" {
		t.Fatalf("stored plan changed: %q", o)
	}
}
