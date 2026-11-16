//go:build preentest

package executor

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
)

// fakeRootMover records what a root executor asks of it.
type fakeRootMover struct {
	mu      sync.Mutex
	moves   []root.MoveRequest
	begins  int
	ends    int
	beginEr error
	err     error
	answer  *root.MoveResult
	inRun   []bool // whether each move came with the run's context
}

type runMark struct{}

func (f *fakeRootMover) Begin(ctx context.Context) (context.Context, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.beginEr != nil {
		return ctx, nil, f.beginEr
	}
	f.begins++
	return context.WithValue(ctx, runMark{}, true), func() { f.mu.Lock(); f.ends++; f.mu.Unlock() }, nil
}

func (f *fakeRootMover) Move(ctx context.Context, req root.MoveRequest) (root.MoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, req)
	f.inRun = append(f.inRun, ctx.Value(runMark{}) != nil)
	if f.err != nil {
		return root.MoveResult{}, f.err
	}
	if f.answer != nil {
		return *f.answer, nil
	}
	return root.MoveResult{TrashedTo: "/Users/person/.Trash/x", ID: strings.Repeat("a", 32)}, nil
}

const rootRule = "sys.caches"

func rootEntry(ruleID string) (catalogue.Entry, bool) {
	if ruleID == rootRule {
		return catalogue.Entry{ID: rootRule, Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"root"}}, true
	}
	if ruleID == "person.rule" {
		return catalogue.Entry{ID: "person.rule", Scope: catalogue.ScopePerson}, true
	}
	return catalogue.Entry{}, false
}

func rootExec(t *testing.T, m RootMover, logged *[]records.Record) *Executor {
	t.Helper()
	e, err := New(Deps{
		RootMover: m,
		Log:       func(r records.Record) error { *logged = append(*logged, r); return nil },
		Owners:    func([]string) (bool, string, error) { return false, "", nil },
		Ignored:   func() ([]string, error) { return nil, nil },
		Now:       func() time.Time { return time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC) },
		Entry:     rootEntry,
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func rootItem(path string) scanner.Item {
	return scanner.Item{ID: "i1", Path: path, RuleID: rootRule, Module: "cleanup", Group: "sysg",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: 4096,
		Identity: fsx.Identity{Dev: 1, Ino: 2, Type: 0o100000, Birth: time.Unix(5, 6)}}
}

// The walk of the design: every action a plan can carry, every kind of item, with
// the engine built as a root engine. The only call that reaches the mover is a
// move to the Trash; nothing else is done; no removal of the executor is reached
// (beforeRemove, which stands right before a delete or a Trash move of the
// person's executor, is never called); and the tree is as it was.
func TestRootExecutorReachesNoDelete(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("v"), 0o644)
	before := snap(t, dir, true)
	prev := beforeRemove
	beforeRemove = func(p string) { t.Errorf("a removal was reached for %s", p) }
	defer func() { beforeRemove = prev }()

	actions := []plan.Action{plan.ActionDelete, plan.ActionDeletePermanently, plan.ActionRecycle, plan.ActionCommand,
		plan.ActionTrash, "weird", ""}
	for _, dry := range []bool{false, true} {
		for _, act := range actions {
			for _, remove := range []catalogue.Remove{catalogue.RemoveDelete, catalogue.RemoveTrash, catalogue.RemoveCommand} {
				m := &fakeRootMover{}
				var logged []records.Record
				e := rootExec(t, m, &logged)
				it := rootItem(victim)
				it.Remove = remove
				p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: act}}}
				var got []Result
				sum, err := e.Run(context.Background(), p, dry, func(r Result) { got = append(got, r) })
				if err != nil {
					t.Fatal(err)
				}
				moved := act == plan.ActionTrash && remove == catalogue.RemoveTrash
				if (len(m.moves) == 1) != moved {
					t.Errorf("dry %v action %q remove %q: %d moves", dry, act, remove, len(m.moves))
				}
				if len(got) != 1 {
					t.Fatalf("results %+v", got)
				}
				switch {
				case moved:
					want(t, got[0], Trashed, "")
					if m.moves[0].DryRun != dry || m.moves[0].Path != victim || len(m.moves[0].ExpectedOwners) != 1 {
						t.Errorf("the request: %+v", m.moves[0])
					}
				default:
					want(t, got[0], Failed, ReasonPolicy)
					if sum.Deleted != 0 || sum.Trashed != 0 {
						t.Errorf("summary %+v", sum)
					}
				}
				if (act == plan.ActionDelete || act == plan.ActionDeletePermanently) && got[0].Detail != DetailRootNeverDeletes {
					t.Errorf("the refusal of a delete does not say why: %q", got[0].Detail)
				}
			}
		}
	}
	after := snap(t, dir, true)
	if len(after) != len(before) || after["victim"] != before["victim"] {
		t.Errorf("the tree changed: %v -> %v", before, after)
	}
}

func TestRootExecutorLeavesItemsOfOtherKindsAlone(t *testing.T) {
	cases := []struct {
		name string
		edit func(*scanner.Item)
	}{
		{"an entry of scope person", func(it *scanner.Item) { it.RuleID = "person.rule" }},
		{"an unknown entry", func(it *scanner.Item) { it.RuleID = "nobody" }},
		{"a bundle", func(it *scanner.Item) {
			it.RuleID, it.Module, it.Part = plan.RuleBundle, "applications", plan.PartBundle
		}},
		{"unknown risk", func(it *scanner.Item) { it.Risk = "wild" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &fakeRootMover{}
			var logged []records.Record
			it := rootItem("/Library/Caches/x")
			c.edit(&it)
			p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: plan.ActionTrash}}}
			var got []Result
			if _, err := rootExec(t, m, &logged).Run(context.Background(), p, false, func(r Result) { got = append(got, r) }); err != nil {
				t.Fatal(err)
			}
			want(t, only(t, got), Failed, ReasonPolicy)
			if len(m.moves) != 0 {
				t.Error("the mover was asked")
			}
		})
	}
}

func TestRootExecutorWorksTheLockAroundARun(t *testing.T) {
	m := &fakeRootMover{}
	var logged []records.Record
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: rootItem("/Library/Caches/x"), Action: plan.ActionTrash}}}
	if _, err := rootExec(t, m, &logged).Run(context.Background(), p, false, nil); err != nil {
		t.Fatal(err)
	}
	if m.begins != 1 || m.ends != 1 {
		t.Errorf("begin %d end %d", m.begins, m.ends)
	}
	if len(m.inRun) != 1 || !m.inRun[0] {
		t.Errorf("the move was not made with the run's context: %v", m.inRun)
	}
	// A dry run takes no lock.
	m2 := &fakeRootMover{}
	if _, err := rootExec(t, m2, &logged).Run(context.Background(), p, true, nil); err != nil {
		t.Fatal(err)
	}
	if m2.begins != 0 {
		t.Error("a dry run took the lock")
	}
	// A run that is busy moves nothing and reports nothing as moved.
	m3 := &fakeRootMover{beginEr: root.ErrBusy}
	var got []Result
	_, err := rootExec(t, m3, &logged).Run(context.Background(), p, false, func(r Result) { got = append(got, r) })
	if !errors.Is(err, root.ErrBusy) || len(m3.moves) != 0 || len(got) != 0 {
		t.Errorf("busy: err %v moves %d results %d", err, len(m3.moves), len(got))
	}
}

func TestRootExecutorMapsTheMoversAnswers(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		state State
		why   string
	}{
		{"refused", &root.MoveError{State: root.StateRefused, Reason: root.ReasonHardLinks, Detail: "d"}, Skipped, root.ReasonHardLinks},
		{"failed", &root.MoveError{State: root.StateFailed, Reason: root.ReasonNoTrash, Detail: "d"}, Failed, root.ReasonNoTrash},
		{"other", errors.New("boom"), Failed, ReasonTrashFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &fakeRootMover{err: c.err}
			var logged []records.Record
			p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: rootItem("/Library/Caches/x"), Action: plan.ActionTrash}}}
			var got []Result
			if _, err := rootExec(t, m, &logged).Run(context.Background(), p, false, func(r Result) { got = append(got, r) }); err != nil {
				t.Fatal(err)
			}
			want(t, only(t, got), c.state, c.why)
		})
	}
	// Root's own log failing stops the run.
	m := &fakeRootMover{err: errors.Join(root.ErrLog, &root.MoveError{State: root.StateFailed, Reason: root.ReasonLogFailed})}
	var logged []records.Record
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: rootItem("/Library/Caches/x"), Action: plan.ActionTrash}, {Item: rootItem("/Library/Caches/y"), Action: plan.ActionTrash}}}
	p.Accepted[1].Item.ID = "i2"
	var got []Result
	_, err := rootExec(t, m, &logged).Run(context.Background(), p, false, func(r Result) { got = append(got, r) })
	if err == nil || len(m.moves) != 1 || len(got) != 2 || got[1].Reason != ReasonLogFailed {
		t.Errorf("err %v moves %d results %+v", err, len(m.moves), got)
	}
}

func TestARootExecutorHasNoTrashMoverNorRecycler(t *testing.T) {
	base := Deps{
		Log:     func(records.Record) error { return nil },
		Owners:  func([]string) (bool, string, error) { return false, "", nil },
		Ignored: func() ([]string, error) { return nil, nil },
		Now:     time.Now,
	}
	d := base
	d.RootMover, d.Trash = &fakeRootMover{}, trash.Default()
	if _, err := New(d); err == nil {
		t.Error("a root executor was built with a Trash mover")
	}
	d = base
	d.RootMover = &fakeRootMover{}
	d.Recycler = recyclerStub{}
	if _, err := New(d); err == nil {
		t.Error("a root executor was built with a recycler")
	}
	d = base
	d.RootMover = &fakeRootMover{}
	if _, err := New(d); err != nil {
		t.Errorf("a root executor needs no path checker: %v", err)
	}
	if _, err := New(base); err == nil {
		t.Error("an executor with no mover was built")
	}
	// A plan with quits or settings is not a root plan.
	e := rootExec(t, &fakeRootMover{}, new([]records.Record))
	if _, err := e.Run(context.Background(), &plan.Plan{ID: "p", Quits: []plan.QuitPlan{{}}}, false, nil); err == nil {
		t.Error("a root executor ran a plan with quits")
	}
}

type recyclerStub struct{}

func (recyclerStub) Recycle(string) (string, error) { return "", errors.New("no") }

// The source of the root branch has no way to delete: no call of the removal of
// package fsx, no unlink, rmdir or removefile, no os removal, and it is the
// first thing item() does.
func TestRootBranchHasNoDeleteInItsSource(t *testing.T) {
	banned := map[string]bool{"RemoveItem": true, "remove": true, "Unlink": true, "Unlinkat": true, "Rmdir": true,
		"Removefile": true, "RemoveAll": true, "RemoveContents": true, "Delete": true,
		"Rename": true, "Renameat": true, "RenameatxNp": true}
	src, err := os.ReadFile("root.go")
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "root.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p == "golang.org/x/sys/unix" || p == "os" || p == "syscall" || p == "gitlab.com/koushamad/preen/core/trash" {
			t.Errorf("root.go imports %s", p)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok && banned[s.Sel.Name] {
			t.Errorf("root.go uses %s", s.Sel.Name)
		}
		return true
	})
	// item() hands every item of a root executor to rootItem before anything else.
	src, _ = os.ReadFile("executor.go")
	file, err := parser.ParseFile(token.NewFileSet(), "executor.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "item" || fd.Recv == nil {
			continue
		}
		found = true
		if len(fd.Body.List) < 2 {
			t.Fatal("item is empty")
		}
		ifs, ok := fd.Body.List[1].(*ast.IfStmt)
		if !ok || !strings.Contains(string(src[ifs.Pos()-1:ifs.End()-1]), "RootMover != nil") {
			t.Error("the second statement of item is not the root branch")
		}
	}
	if !found {
		t.Error("item not found")
	}
}

// A root executor with the real root mover, on a fake machine: an item of
// /Library/Caches goes to the person's Trash, is given to the person, and the
// two logs say so. As the test user is both the person and, here, root, the
// entry expects "any".
func TestRootExecutorMovesThroughTheRealMover(t *testing.T) {
	if os.Getuid() < 501 {
		t.Skip("the person needs a user id of at least 501")
	}
	sys, _ := filepath.EvalSymlinks(t.TempDir())
	eng, _ := filepath.EvalSymlinks(t.TempDir())
	t.Cleanup(paths.SetSystemRootForTest(sys))
	t.Cleanup(paths.SetRootForTest(eng))
	for _, d := range []string{"Library/Caches", "Users/person/.Trash"} {
		os.MkdirAll(filepath.Join(sys, d), 0o755)
	}
	os.Chmod(filepath.Join(sys, "Users/person/.Trash"), 0o700)
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	t.Cleanup(root.SetEffectiveUIDForTest(0))
	t.Cleanup(root.SetRealUIDForTest(uid))
	t.Cleanup(root.SetSudoUIDForTest(strconv.Itoa(int(uid)), true))
	t.Cleanup(root.SetPersonLookupForTest(func(u uint32) (root.UserEntry, error) {
		return root.UserEntry{UID: u, GID: gid, Home: "/Users/person"}, nil
	}))
	store, err := records.Open(filepath.Join(eng, "root-records"))
	if err != nil {
		t.Fatal(err)
	}
	mover, err := root.NewMover(store)
	if err != nil {
		t.Fatal(err)
	}
	item := filepath.Join(sys, "Library/Caches/com.example.cache")
	os.MkdirAll(item, 0o755)
	os.WriteFile(filepath.Join(item, "f"), []byte("data"), 0o644)
	d, err := fsx.OpenRoot(filepath.Dir(item))
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := d.Lstat("com.example.cache")
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	it := rootItem("/Library/Caches/com.example.cache")
	it.Identity = id
	var logged []records.Record
	e, err := New(Deps{
		RootMover: mover,
		Log:       func(r records.Record) error { logged = append(logged, r); return nil },
		Owners:    func([]string) (bool, string, error) { return false, "", nil },
		Ignored:   func() ([]string, error) { return nil, nil },
		Now:       time.Now,
		Entry: func(string) (catalogue.Entry, bool) {
			return catalogue.Entry{ID: rootRule, Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"any"}}, true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: plan.ActionTrash}}}
	var got []Result
	sum, err := e.Run(context.Background(), p, false, func(r Result) { got = append(got, r) })
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, got), Trashed, "")
	if got[0].TrashedTo != "/Users/person/.Trash/com.example.cache" || sum.Trashed != 1 {
		t.Errorf("result %+v summary %+v", got[0], sum)
	}
	if exists(item) || !exists(filepath.Join(sys, "Users/person/.Trash/com.example.cache/f")) {
		t.Error("the item did not move")
	}
	var lines []string
	store.ReadEntries(func(en records.Entry) error {
		if en.Root != nil {
			lines = append(lines, en.Root.Action+":"+string(en.Root.State))
		}
		return nil
	})
	if strings.Join(lines, " ") != "move:asked move:moved move:done" {
		t.Errorf("root's log: %v", lines)
	}
	if len(logged) != 1 || logged[0].State != records.Trashed {
		t.Errorf("the person's log: %+v", logged)
	}
	// And the lock was given up at the end of the run.
	_, end, err := mover.Begin(context.Background())
	if err != nil {
		t.Fatalf("the lock was not given up: %v", err)
	}
	end()
	// A dry run of an item that is gone is a refusal and writes nothing.
	got = nil
	if _, err := e.Run(context.Background(), p, true, func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	want(t, only(t, got), Skipped, root.ReasonGone)
}

// S7 of the R3 review: the root mover's dry run says whether Restore will be
// available, and the result carries it, so that the plan (R4) can show it before
// the yes; a plan that says it is available makes the run ask for it.
// Mutation caught: the facts are dropped from the result; NeedRestore is not set
// from the plan, or is set when the plan did not say Restore is available.
func TestRootExecutorCarriesWhetherRestoreIsAvailable(t *testing.T) {
	m := &fakeRootMover{answer: &root.MoveResult{Entries: 7, Bytes: 4096, Restorable: false, Why: "too big", Attributes: true}}
	it := rootItem("/Library/Caches/x")
	var got []Result
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: plan.ActionTrash}}}
	if _, err := rootExec(t, m, new([]records.Record)).Run(context.Background(), p, true, func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	r := only(t, got)
	if r.Restore == nil || r.Restore.Available || r.Restore.Entries != 7 || r.Restore.Bytes != 4096 || r.Restore.Why != "too big" || !r.Restore.Attributes {
		t.Errorf("facts %+v", r.Restore)
	}
	if m.moves[0].NeedRestore {
		t.Error("a plan without facts asked for Restore")
	}
	m2 := &fakeRootMover{answer: &root.MoveResult{TrashedTo: "/Users/person/.Trash/x", Entries: 1, Restorable: true}}
	p.Accepted[0].Restore = &plan.RestoreFacts{Available: true, Entries: 1}
	got = nil
	if _, err := rootExec(t, m2, new([]records.Record)).Run(context.Background(), p, false, func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	if !m2.moves[0].NeedRestore {
		t.Error("the plan said Restore is available and the run did not ask for it")
	}
	if r := only(t, got); r.Restore == nil || !r.Restore.Available {
		t.Errorf("facts %+v", r.Restore)
	}
	p.Accepted[0].Restore = &plan.RestoreFacts{Available: false}
	m3 := &fakeRootMover{}
	rootExec(t, m3, new([]records.Record)).Run(context.Background(), p, false, nil)
	if m3.moves[0].NeedRestore {
		t.Error("a plan that said no Restore asked for it")
	}
}

// S8 of the R3 review: as root, an executor with the person's Trash mover or the
// recycler is refused, so sudo preen clean can never fill root's Trash; a root
// executor is still built.
// Mutation caught: the check of the effective user is dropped, or it refuses the
// root executor too.
func TestNoPersonMoverOrRecyclerAsRoot(t *testing.T) {
	prev := effectiveUID
	effectiveUID = func() int { return 0 }
	defer func() { effectiveUID = prev }()
	base := Deps{
		Log:        func(records.Record) error { return nil },
		Owners:     func([]string) (bool, string, error) { return false, "", nil },
		Ignored:    func() ([]string, error) { return nil, nil },
		NewChecker: func() (*paths.Checker, error) { return nil, errors.New("not used") },
		Now:        time.Now,
	}
	d := base
	d.Trash = trash.Default()
	if _, err := New(d); err == nil || !strings.Contains(err.Error(), "never used as root") {
		t.Errorf("a Trash mover as root: %v", err)
	}
	d = base
	d.Trash, d.Recycler = trash.Default(), recyclerStub{}
	if _, err := New(d); err == nil {
		t.Error("a recycler as root was accepted")
	}
	d = base
	d.RootMover, d.NewChecker = &fakeRootMover{}, nil
	if _, err := New(d); err != nil {
		t.Errorf("a root executor as root: %v", err)
	}
	effectiveUID = func() int { return 501 }
	d = base
	d.Trash = trash.Default()
	if _, err := New(d); err != nil {
		t.Errorf("the person's executor as the person: %v", err)
	}
}
