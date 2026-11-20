//go:build preentest

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

const rootYAML = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [any]
- id: sys.rootonly
  module: cleanup
  group: sysroot
  title: Root's logs
  scope: root
  paths: ["/Library/Logs/*"]
  risk: review
  remove: trash
  expected_owners: [root]
- id: person.caches
  module: cleanup
  group: pg
  title: Person caches
  paths: ["~/Library/Caches/*"]
  risk: safe
  remove: delete
`

// rworld is a fake machine for the root engine: a fake system root with the
// places of the allow-list, root's home with its log place, the person's home
// and Trash below it, and the calls that need root replaced by the seams.
type rworld struct {
	t      *testing.T
	sys    string
	home   string // the person's fake home (the engine's own, for the person's engine)
	pdir   string // the person's home folder below the fake system root
	uid    uint32
	gid    uint32
	person root.Person
	cat    *catalogue.Catalogue
	e      *RootEngine
}

func newRWorld(t *testing.T, yaml string) *rworld {
	t.Helper()
	if os.Getuid() < 501 {
		t.Skip("the person must have a user id of at least 501")
	}
	w := &rworld{t: t, uid: uint32(os.Getuid()), gid: uint32(os.Getgid())}
	w.home = fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w.sys = sys
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, d := range []string{"Library/Caches", "Library/Logs", "Applications", "Library/LaunchDaemons", "Library/LaunchAgents",
		"Library/PrivilegedHelperTools", "Library/Application Support", "Users/person/.Trash", "private/var/root"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(sys, "private/var/root"), 0o750)
	os.Chmod(filepath.Join(sys, "Users/person/.Trash"), 0o700)
	w.pdir = filepath.Join(sys, "Users/person")
	t.Cleanup(root.SetEffectiveUIDForTest(0))
	t.Cleanup(root.SetRealUIDForTest(w.uid))
	t.Cleanup(root.SetSudoUIDForTest(strconv.Itoa(int(w.uid)), true))
	t.Cleanup(root.SetPersonLookupForTest(func(uid uint32) (root.UserEntry, error) {
		return root.UserEntry{UID: uid, GID: w.gid, Name: "person", Home: "/Users/person"}, nil
	}))
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	t.Cleanup(root.SetRootHomeForTest("/var/root"))
	cat, err := catalogue.Load(cattest.FS(yaml), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	w.cat = cat
	t.Cleanup(SetRootCatalogueForTest(cat))
	w.person, err = root.FromSudo()
	if err != nil {
		t.Fatal(err)
	}
	w.e, err = NewRoot()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *rworld) file(rel, content string) string {
	w.t.Helper()
	p := filepath.Join(w.sys, rel)
	put(w.t, p, content)
	return p
}

func (w *rworld) trash(name string) string { return filepath.Join(w.pdir, ".Trash", name) }

func (w *rworld) scan(modules ...string) *scanner.Session {
	w.t.Helper()
	if len(modules) == 0 {
		modules = []string{"cleanup"}
	}
	s, err := w.e.Scan(context.Background(), w.person, modules, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func idOf(t *testing.T, s *scanner.Session, path string) string {
	t.Helper()
	for _, it := range s.Items() {
		if it.Path == path {
			return it.ID
		}
	}
	t.Fatalf("no item %s in %v", path, func() []string {
		var ps []string
		for _, it := range s.Items() {
			ps = append(ps, it.Path)
		}
		return ps
	}())
	return ""
}

func (w *rworld) plan(s *scanner.Session, paths ...string) *RootPlan {
	w.t.Helper()
	var ids []string
	for _, p := range paths {
		ids = append(ids, idOf(w.t, s, p))
	}
	rp, err := w.e.Plan(context.Background(), w.person, plan.Request{Session: s.ID(), Items: ids})
	if err != nil {
		w.t.Fatal(err)
	}
	return rp
}

func (w *rworld) approval(rp *RootPlan) *RootConfirm {
	return &RootConfirm{Digest: rp.Digest}
}

func (w *rworld) rootLines() []string {
	w.t.Helper()
	var out []string
	err := w.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			out = append(out, e.Root.Action+":"+string(e.Root.State)+":"+e.Root.Reason)
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

// The root engine is built only as root, and as root it opens root's own log at
// its fixed place, with the log of an engine that died settled first.
func TestNewRootNeedsRootAndOpensRootsLog(t *testing.T) {
	w := newRWorld(t, rootYAML)
	if got := w.e.Records().Dir(); got != filepath.Join(w.sys, "private/var/root/Library/Application Support/preen") {
		t.Errorf("the log is in %s", got)
	}
	restore := root.SetEffectiveUIDForTest(501)
	defer restore()
	e, err := NewRoot()
	if !errors.Is(err, ErrNotRoot) || e != nil {
		t.Fatalf("not root: %v %v", e, err)
	}
	// Without a log place that can be trusted, no engine.
	root.SetEffectiveUIDForTest(0)
	if err := os.Chmod(filepath.Join(w.sys, "private/var"), 0o777); err != nil {
		t.Fatal(err)
	}
	if e, err := NewRoot(); !errors.Is(err, root.ErrLogPlace) || e != nil {
		t.Errorf("an untrusted log place: %v %v", e, err)
	}
}

// A call needs a person that a constructor made, and an administrator, also for
// a scan and a dry run.
func TestRootEngineServesAdministratorsOnly(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/a/f", "x")
	ctx := context.Background()
	hand := root.Person{}
	if _, err := w.e.Scan(ctx, hand, []string{"cleanup"}, nil); !errors.Is(err, root.ErrNoPerson) {
		t.Errorf("a person built by hand: %v", err)
	}
	s := w.scan()
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	if _, err := w.e.Scan(ctx, w.person, []string{"cleanup"}, nil); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("scan by a standard user: %v", err)
	}
	if _, err := w.e.Plan(ctx, w.person, plan.Request{Session: s.ID(), Items: []string{idOf(t, s, "/Library/Caches/a")}}); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("a plan, with its dry run, by a standard user: %v", err)
	}
	if _, err := w.e.Restore(ctx, w.person, strings.Repeat("a", 32), RestoreOptions{DryRun: true}); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("a dry restore: %v", err)
	}
	if _, err := w.e.Moves(w.person); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("the list of moves: %v", err)
	}
	root.SetAdminForTest(func(uint32) (bool, error) { return true, errors.New("no group database") })
	if _, err := w.e.Scan(ctx, w.person, []string{"cleanup"}, nil); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("an unreadable group database: %v", err)
	}
	// The effective user is asked on every call, not only at the start.
	root.SetAdminForTest(func(uint32) (bool, error) { return true, nil })
	root.SetEffectiveUIDForTest(501)
	if _, err := w.e.Scan(ctx, w.person, []string{"cleanup"}, nil); !errors.Is(err, ErrNotRoot) {
		t.Errorf("not root any more: %v", err)
	}
}

// The root engine scans only entries of scope root, and the person's engine only
// the person's: a catalogue that holds both gives each its own.
func TestEachEngineSeesItsOwnEntriesOnly(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/a/f", "x")
	w.file("Library/Logs/l.log", "x")
	put(t, filepath.Join(w.home, "Library/Caches/p/f"), "x")
	s := w.scan()
	for _, it := range s.Items() {
		if it.RuleID == "person.caches" || strings.HasPrefix(it.Path, w.home) {
			t.Errorf("the root engine offers %+v", it)
		}
	}
	if len(s.Items()) != 2 {
		t.Errorf("items %d", len(s.Items()))
	}
	// The person's engine, over the same catalogue.
	f := newFakes()
	pe, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, f.seams())
	if err != nil {
		t.Fatal(err)
	}
	pe.cat, pe.scanner.Catalogue = w.cat, w.cat
	ps, err := pe.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps.Items()) != 1 || ps.Items()[0].RuleID != "person.caches" {
		t.Errorf("the person's engine offers %+v", ps.Items())
	}
	if _, ok := pe.cat.Entry("sys.caches"); ok {
		t.Error("the person's engine looks up a root entry")
	}
	// Nothing in an option or a request turns the person's engine into a root one.
	for _, typ := range []any{Options{}, ExecuteOptions{}, plan.Request{}} {
		rt := reflect.TypeOf(typ)
		for i := 0; i < rt.NumField(); i++ {
			// plan.Request.RootApps is the one allowed field: it names, for the relay,
			// an app that the root engine finishes (part 8, 6.2). It does not turn
			// the person's engine into a root one, and the root planner refuses it
			// (ErrRootAppRoot, below).
			if rt == reflect.TypeOf(plan.Request{}) && rt.Field(i).Name == "RootApps" {
				continue
			}
			// plan.Request.RootRefused names the apps whose bundle the root side
			// refused, so that the person's plan refuses every item of them (fixes
			// 0.2.1, rule 9). ExecuteOptions.RootStep is the function the relay hands
			// to a run, which the executor calls in the middle of its run to let the
			// root side move the bundles of the apps it finishes (rule 10). Neither
			// gives the person's engine a root power: the executor never moves a
			// bundle of a root app itself, and without the function no root part runs.
			if rt == reflect.TypeOf(plan.Request{}) && rt.Field(i).Name == "RootRefused" ||
				rt == reflect.TypeOf(ExecuteOptions{}) && rt.Field(i).Name == "RootStep" {
				continue
			}
			if n := strings.ToLower(rt.Field(i).Name); strings.Contains(n, "root") || strings.Contains(n, "admin") {
				t.Errorf("%s has the field %s", rt, rt.Field(i).Name)
			}
		}
	}
	// The root planner refuses a request that carries RootApps.
	if _, err := w.e.Plan(context.Background(), w.person, plan.Request{Session: s.ID(), Items: []string{s.Items()[0].ID},
		RootApps: []plan.RootApp{{AppKey: "k", Path: "/Applications/X.app"}}}); !errors.Is(err, plan.ErrRootAppRoot) {
		t.Errorf("a root request with RootApps: %v", err)
	}
	if _, ok := reflect.TypeOf(pe).Elem().FieldByName("mover"); ok {
		t.Error("the person's engine holds a mover")
	}
}

// The owner of an item is checked against its entry at scan time.
func TestRootScanListsAnUnexpectedOwnerAsBlocked(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Logs/l.log", "x") // owned by the test user, not by root
	w.file("Library/Caches/a/f", "x") // any: the person is allowed
	s := w.scan()
	got := map[string]scanner.Item{}
	for _, it := range s.Items() {
		got[it.Path] = it
	}
	if l := got["/Library/Logs/l.log"]; l.Blocked != scanner.BlockedOwnerUnexpected || !strings.HasPrefix(l.BlockedBy, "user ") {
		t.Errorf("an owner the entry does not expect: %+v", l)
	}
	if a := got["/Library/Caches/a"]; a.Blocked != "" || a.Preselected {
		t.Errorf("an owner it expects: %+v", a)
	}
	// It is not planned either, and the plan says why.
	ids := []string{got["/Library/Logs/l.log"].ID, got["/Library/Caches/a"].ID}
	rp, err := w.e.Plan(context.Background(), w.person, plan.Request{Session: s.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if rp.Items != 1 || len(rp.Plan.Rejected) != 1 || rp.Plan.Rejected[0].Reason != plan.ReasonPolicy ||
		!strings.Contains(rp.Plan.Rejected[0].Detail, scanner.BlockedOwnerUnexpected) {
		t.Errorf("plan %+v", rp.Plan.Rejected)
	}
}

// The whole way, as the command line goes: scan, plan with its dry run, run,
// list, restore. Everything root moves goes to the person's Trash; the lines
// are in root's log and none is in the person's.
func TestRootEngineScanPlanRunRestore(t *testing.T) {
	w := newRWorld(t, rootYAML)
	a := w.file("Library/Caches/com.example.a/data", "aaaa")
	w.file("Library/Caches/com.example.a/sub/more", "bb")
	b := w.file("Library/Caches/single", "cc")
	s := w.scan()
	rp := w.plan(s, "/Library/Caches/com.example.a", "/Library/Caches/single")
	if rp.Items != 2 || rp.Bytes <= 0 || len(rp.Dry) != 2 || !rp.Expires.After(rp.Plan.Created) {
		t.Fatalf("plan %+v", rp)
	}
	// Restore availability is in the plan, from the dry run.
	for _, ac := range rp.Plan.Accepted {
		if ac.Restore == nil || !ac.Restore.Available || ac.Restore.Entries == 0 {
			t.Errorf("no facts for %s: %+v", ac.Item.Path, ac.Restore)
		}
		if ac.Item.Path == "/Library/Caches/com.example.a" && (ac.Restore.Entries != 4 || ac.Restore.Bytes != 6) {
			t.Errorf("facts %+v, want 4 entries and 6 bytes", ac.Restore)
		}
	}
	for _, d := range rp.Dry {
		if !d.DryRun || d.State != executor.Trashed {
			t.Errorf("dry line %+v", d)
		}
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("the dry run moved something")
	}
	// A real run needs the approval of these figures; a wrong one spends the plan.
	ctx := context.Background()
	if _, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, &RootConfirm{Digest: strings.Repeat("0", 64)}, nil); !errors.Is(err, ErrRootConfirmMismatch) {
		t.Fatalf("a wrong approval: %v", err)
	}
	if _, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), nil); err == nil {
		t.Fatal("a spent plan ran")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("a refused run moved something")
	}
	rp = w.plan(w.scan(), "/Library/Caches/com.example.a", "/Library/Caches/single")
	if _, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, nil, nil); !errors.Is(err, ErrRootConfirmMismatch) {
		t.Fatalf("no approval: %v", err)
	}
	rp = w.plan(w.scan(), "/Library/Caches/com.example.a", "/Library/Caches/single")
	var lines []executor.Result
	out, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), func(r executor.Result) { lines = append(lines, r) })
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary.Trashed != 2 || out.Summary.Failed != 0 || len(lines) != 2 || len(out.Results) != 2 || out.Changed != 0 {
		t.Fatalf("run %+v", out)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s is still in its place", p)
		}
	}
	if !exists(w.trash("com.example.a")) || !exists(w.trash("single")) {
		t.Errorf("the Trash %v", func() []string {
			es, _ := os.ReadDir(filepath.Join(w.pdir, ".Trash"))
			var n []string
			for _, e := range es {
				n = append(n, e.Name())
			}
			return n
		}())
	}
	got := strings.Join(w.rootLines(), " ")
	if strings.Count(got, "move:asked:") != 2 || strings.Count(got, "move:done:") != 2 || strings.Count(got, "move:moved:") != 2 {
		t.Errorf("root's log: %s", got)
	}
	// The log has its run line, and the person's own log folder is untouched.
	var runs int
	w.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Run != nil {
			runs++
		}
		return nil
	})
	if runs != 1 {
		t.Errorf("run lines: %d", runs)
	}
	if exists(filepath.Join(w.home, "Library/Application Support/preen")) {
		t.Error("something was written in the person's home")
	}
	// What can be restored is listed, and Restore puts it back.
	moves, err := w.e.Moves(w.person)
	if err != nil || len(moves) != 2 {
		t.Fatalf("moves %+v %v", moves, err)
	}
	var id string
	for _, m := range moves {
		if !m.CanRestore || m.Status != root.MoveRestorable {
			t.Errorf("move %+v", m)
		}
		if m.Path == "/Library/Caches/com.example.a" {
			id = m.ID
		}
	}
	if _, err := w.e.Restore(ctx, w.person, id, RestoreOptions{}); !errors.Is(err, ErrRootConfirmMismatch) {
		t.Errorf("a real restore without the person's yes: %v", err)
	}
	dry, err := w.e.Restore(ctx, w.person, id, RestoreOptions{DryRun: true})
	if err != nil || dry.State != root.StateWould || exists(a) {
		t.Fatalf("dry restore %+v %v", dry, err)
	}
	res, err := w.e.Restore(ctx, w.person, id, RestoreOptions{Confirmed: id})
	if err != nil || res.State != root.StateDone || !exists(filepath.Join(w.sys, "Library/Caches/com.example.a/sub/more")) {
		t.Fatalf("restore %+v %v", res, err)
	}
	if !strings.Contains(res.Detail, "Extended attributes are not put back") {
		t.Errorf("the result does not say what is not put back: %q", res.Detail)
	}
}

// What the plan says about Restore is carried: an item that cannot be restored
// says so before the yes and why; extended attributes are said to be not put back.
func TestPlanCarriesWhetherRestoreIsAvailable(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/plain/f", "x")
	fifo := filepath.Join(w.sys, "Library/Caches/withfifo")
	os.MkdirAll(fifo, 0o755)
	if err := unix.Mkfifo(filepath.Join(fifo, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.file("Library/Caches/withfifo/data", "x") // a folder of only a pipe measures 0 bytes and is left out
	attr := w.file("Library/Caches/withattr/f", "x")
	if err := unix.Setxattr(attr, "dev.koushamad.test", []byte("v"), 0); err != nil {
		t.Skipf("extended attributes are not available here: %v", err)
	}
	rp := w.plan(w.scan(), "/Library/Caches/plain", "/Library/Caches/withfifo", "/Library/Caches/withattr")
	by := map[string]*plan.RestoreFacts{}
	for _, ac := range rp.Plan.Accepted {
		by[ac.Item.Path] = ac.Restore
	}
	if f := by["/Library/Caches/plain"]; f == nil || !f.Available {
		t.Errorf("plain %+v", f)
	}
	if f := by["/Library/Caches/withfifo"]; f == nil || f.Available || !strings.Contains(f.Why, "fifo") {
		t.Errorf("fifo %+v", f)
	}
	if f := by["/Library/Caches/withattr"]; f == nil || !f.Available || !f.Attributes {
		t.Errorf("attributes %+v", f)
	}
	// It is moved all the same, and the result says it cannot be put back.
	out, err := w.e.Execute(context.Background(), w.person, rp.Plan.ID, false, w.approval(rp), nil)
	if err != nil || out.Summary.Trashed != 3 {
		t.Fatalf("run %+v %v", out, err)
	}
	for _, r := range out.Results {
		if r.Path == "/Library/Caches/withfifo" && (r.Restore == nil || r.Restore.Available) {
			t.Errorf("result %+v", r)
		}
	}
}

// A change between the plan and the run is refused, item by item, against the
// dry run that was kept with the plan: anything that now says something else is
// skipped as changed, and the rest goes on.
func TestARunRefusesWhatChangedSinceTheDryRun(t *testing.T) {
	w := newRWorld(t, rootYAML)
	gone := w.file("Library/Caches/gone/f", "x")
	grown := w.file("Library/Caches/grown/f", "x")
	swapped := w.file("Library/Caches/swapped/f", "x")
	w.file("Library/Caches/same/f", "x")
	rp := w.plan(w.scan(), "/Library/Caches/gone", "/Library/Caches/grown", "/Library/Caches/swapped", "/Library/Caches/same")
	if rp.Items != 4 {
		t.Fatalf("items %d", rp.Items)
	}
	// Between the plan and the run.
	os.RemoveAll(filepath.Dir(gone))
	w.file("Library/Caches/grown/another", "y") // another entry: the answer about Restore changes
	_ = grown
	os.RemoveAll(filepath.Dir(swapped))
	w.file("Library/Caches/swapped/f", "x") // another object at the same place
	out, err := w.e.Execute(context.Background(), w.person, rp.Plan.ID, false, w.approval(rp), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Changed != 3 || out.Summary.Trashed != 1 || out.Summary.Skipped != 3 {
		t.Fatalf("run %+v", out)
	}
	for _, r := range out.Results {
		switch r.Path {
		case "/Library/Caches/same":
			if r.State != executor.Trashed {
				t.Errorf("%+v", r)
			}
		default:
			if r.State != executor.Skipped || r.Reason != executor.ReasonChanged {
				t.Errorf("%s: %+v", r.Path, r)
			}
		}
	}
	if exists(w.trash("grown")) || exists(w.trash("swapped")) || !exists(filepath.Dir(grown)) {
		t.Error("a changed item was moved")
	}
	if !exists(w.trash("same")) {
		t.Error("the unchanged item was not moved")
	}
	// The refusals are in the log like any other line.
	var changed int
	w.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Root == nil && e.Run == nil && e.Quit == nil && e.Free == nil && e.Startup == nil && e.Permission == nil && e.Record.Reason == executor.ReasonChanged {
			changed++
		}
		return nil
	})
	if changed != 3 {
		t.Errorf("changed lines %d", changed)
	}
}

// The caps are those of the design: 300 items go, 301 are refused before a dry
// run is made, and nothing is stored.
func TestRootEnginePlanCaps(t *testing.T) {
	w := newRWorld(t, rootYAML)
	for i := 0; i < 301; i++ {
		w.file(fmt.Sprintf("Library/Caches/c%03d/f", i), "x")
	}
	s := w.scan()
	var ids []string
	for _, it := range s.Items() {
		ids = append(ids, it.ID)
	}
	if len(ids) != 301 {
		t.Fatalf("items %d", len(ids))
	}
	sort := func(a []string) { sortStrings(a) }
	sort(ids)
	ctx := context.Background()
	if _, err := w.e.Plan(ctx, w.person, plan.Request{Session: s.ID(), Items: ids}); !errors.Is(err, plan.ErrRootTooLarge) {
		t.Fatalf("301 items: %v", err)
	}
	if lines := w.rootLines(); len(lines) != 0 {
		t.Errorf("a plan that is too large wrote lines: %v", lines)
	}
	rp, err := w.e.Plan(ctx, w.person, plan.Request{Session: s.ID(), Items: ids[:300]})
	if err != nil || rp.Items != 300 {
		t.Fatalf("300 items: %v %v", rp, err)
	}
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// Sessions, plans and moves are bound to the person that made them.
func TestIdsBelongToThePersonThatMadeThem(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/a/f", "x")
	w.file("Library/Caches/b/f", "x")
	other, err := root.NewPersonForTest(w.uid+1, w.gid, "other", "/Users/person")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := w.scan()
	rp := w.plan(s, "/Library/Caches/a")
	if _, err := w.e.Session(other, s.ID()); !errors.Is(err, ErrNotYours) {
		t.Errorf("session: %v", err)
	}
	if _, err := w.e.Plan(ctx, other, plan.Request{Session: s.ID(), Items: []string{idOf(t, s, "/Library/Caches/a")}}); !errors.Is(err, ErrNotYours) {
		t.Errorf("plan from another's session: %v", err)
	}
	if _, err := w.e.Execute(ctx, other, rp.Plan.ID, false, w.approval(rp), nil); !errors.Is(err, ErrNotYours) {
		t.Errorf("execute of another's plan: %v", err)
	}
	if _, err := w.e.Session(w.person, "nope"); !errors.Is(err, plan.ErrUnknownSession) {
		t.Errorf("unknown session: %v", err)
	}
	// The plan was not spent by the other's try.
	out, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), nil)
	if err != nil || out.Summary.Trashed != 1 {
		t.Fatalf("the owner's run: %+v %v", out, err)
	}
	moves, _ := w.e.Moves(w.person)
	if len(moves) != 1 {
		t.Fatalf("moves %+v", moves)
	}
	if list, err := w.e.Moves(other); err != nil || len(list) != 0 {
		t.Errorf("another person's list: %+v %v", list, err)
	}
	_, err = w.e.Restore(ctx, other, moves[0].ID, RestoreOptions{DryRun: true})
	var me *root.MoveError
	if !errors.As(err, &me) || me.Reason != root.ReasonNotYours {
		t.Errorf("restore of another's move: %v", err)
	}
	if _, err := w.e.Finish(ctx, other, moves[0].ID, RestoreOptions{DryRun: true}); err == nil {
		t.Error("finish of another's move")
	}
}

// One run at a time: while one holds the lock, another run, a Restore (dry too)
// and a run of another engine on the same log are busy, and nothing is spent.
func TestOnlyOneRunAtATime(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/a/f", "x")
	w.file("Library/Caches/b/f", "x")
	w.file("Library/Caches/c/f", "x")
	ctx := context.Background()
	s := w.scan()
	first := w.plan(s, "/Library/Caches/a", "/Library/Caches/b")
	second := w.plan(s, "/Library/Caches/c")
	inRun, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := w.e.Execute(ctx, w.person, first.Plan.ID, false, w.approval(first), func(executor.Result) {
			once.Do(func() { close(inRun) })
			<-release
		})
		done <- err
	}()
	select {
	case <-inRun:
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not start")
	}
	if _, err := w.e.Execute(ctx, w.person, second.Plan.ID, false, w.approval(second), nil); !errors.Is(err, ErrBusy) {
		t.Errorf("a second run: %v", err)
	}
	if _, err := w.e.Restore(ctx, w.person, strings.Repeat("a", 32), RestoreOptions{DryRun: true}); !errors.Is(err, ErrBusy) {
		t.Errorf("a dry restore during a run: %v", err)
	}
	// Another engine on the same log (another process): the system's lock.
	other, err := NewRoot()
	if err != nil {
		t.Fatal(err)
	}
	os3 := other.moverFor
	m, err := os3(w.person)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Begin(ctx); !errors.Is(err, root.ErrBusy) {
		t.Errorf("a run of another engine: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The second plan was not used up by the busy answer.
	out, err := w.e.Execute(ctx, w.person, second.Plan.ID, false, w.approval(second), nil)
	if err != nil || out.Summary.Trashed != 1 {
		t.Fatalf("the second run: %+v %v", out, err)
	}
	// And the lock is free: one Begin and one end per run.
	if _, end, err := m.Begin(ctx); err != nil {
		t.Errorf("the lock was kept: %v", err)
	} else {
		end()
	}
}

// A request that names far more items than a plan can hold is refused before a
// dry run is made.
func TestRootPlanRefusesAHugeRequest(t *testing.T) {
	w := newRWorld(t, rootYAML)
	w.file("Library/Caches/a/f", "x")
	s := w.scan()
	var ids []string
	for i := 0; i <= maxRootRequestIDs; i++ {
		ids = append(ids, fmt.Sprintf("id%d", i))
	}
	if _, err := w.e.Plan(context.Background(), w.person, plan.Request{Session: s.ID(), Items: ids}); !errors.Is(err, plan.ErrRootTooLarge) {
		t.Errorf("err %v", err)
	}
	if lines := w.rootLines(); len(lines) != 0 {
		t.Errorf("lines %v", lines)
	}
}

// The digest binds a run to the accepted items as they were shown: the same
// plan gives the same digest, and another id, identity or order gives another.
// Mutation caught: the digest covers counts only.
func TestRootDigestBindsIdsAndIdentities(t *testing.T) {
	item := func(id string, ino uint64) plan.Accepted {
		return plan.Accepted{Item: scanner.Item{ID: id, Identity: fsx.Identity{Dev: 1, Ino: ino, Type: 0x4000}}}
	}
	base := &plan.Plan{Accepted: []plan.Accepted{item("a", 1), item("b", 2)}}
	d := RootDigest(base)
	if len(d) != 64 || d != RootDigest(&plan.Plan{Accepted: []plan.Accepted{item("a", 1), item("b", 2)}}) {
		t.Fatalf("digest %q is not stable", d)
	}
	for name, other := range map[string]*plan.Plan{
		"other id":       {Accepted: []plan.Accepted{item("a", 1), item("c", 2)}},
		"other identity": {Accepted: []plan.Accepted{item("a", 1), item("b", 3)}},
		"other order":    {Accepted: []plan.Accepted{item("b", 2), item("a", 1)}},
		"fewer items":    {Accepted: []plan.Accepted{item("a", 1)}},
	} {
		if RootDigest(other) == d {
			t.Errorf("%s: the digest did not change", name)
		}
	}
}
