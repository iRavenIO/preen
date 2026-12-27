//go:build preentest

package executor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/trash"
)

// The rules the tests scan with. Each lives in its own folder so that the
// rules never overlap.
const rulesYAML = `
- id: t.safe
  module: cleanup
  group: user-caches
  title: Safe
  paths: ["~/Library/Caches/*"]
  risk: safe
  remove: delete
- id: t.owned
  module: cleanup
  group: user-logs
  title: Owned
  paths: ["~/Library/Logs/*"]
  risk: safe
  remove: delete
  owners: ["com.example.app"]
- id: t.nested
  module: cleanup
  group: nested
  title: Nested
  paths: ["~/Library/Application Support/Nest/*"]
  risk: safe
  remove: delete
- id: t.review
  module: cleanup
  group: downloads
  title: Review
  paths: ["~/Downloads/*"]
  risk: review
  remove: trash
- id: t.never
  module: cleanup
  group: backups
  title: Never
  paths: ["~/Library/Application Support/MobileSync/Backup/*"]
  risk: never-auto
  remove: trash
  kind: dir
- id: t.trash
  module: cleanup
  group: trash
  title: Trash
  paths: ["~/.Trash/*"]
  risk: review
  remove: delete
`

func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func cat(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	c, err := catalogue.Load(cattest.FS(rulesYAML), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// scanAll scans the fake home and returns the items by path relative to it.
func scanAll(t *testing.T, home string) map[string]scanner.Item {
	t.Helper()
	sc := &scanner.Scanner{Catalogue: cat(t)}
	sess, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		rel, _ := filepath.Rel(home, it.Path)
		out[rel] = it
	}
	return out
}

func accept(items ...scanner.Item) *plan.Plan {
	p := &plan.Plan{ID: "plan-1"}
	for _, it := range items {
		act := plan.ActionTrash
		if it.Remove == catalogue.RemoveDelete {
			act = plan.ActionDelete
		}
		p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: act})
	}
	return p
}

// harness holds the fakes of one executor.
type harness struct {
	t        *testing.T
	logged   []records.Record
	logErr   func(n int) error // called with the 1-based count of log calls
	ownerRun map[string]bool
	ownerErr error
	ignored  []string
	ignErr   error
	owners   int // calls to the owner check
	mover    trash.Mover
	now      time.Time
	tweak    func(*Deps) // for tests of command items: catalogue lookups and seams
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, ownerRun: map[string]bool{}, mover: trash.Default(),
		now: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)}
}

func (h *harness) executor() *Executor {
	d := Deps{
		Trash: h.mover,
		Log: func(r records.Record) error {
			if h.logErr != nil {
				if err := h.logErr(len(h.logged) + 1); err != nil {
					return err
				}
			}
			h.logged = append(h.logged, r)
			return nil
		},
		Owners: func(o []string) (bool, string, error) {
			h.owners++
			if h.ownerErr != nil {
				return false, "", h.ownerErr
			}
			for _, x := range o {
				if h.ownerRun[x] {
					return true, x, nil
				}
			}
			return false, "", nil
		},
		Ignored:    func() ([]string, error) { return h.ignored, h.ignErr },
		NewChecker: paths.NewChecker,
		Now:        func() time.Time { return h.now },
	}
	if h.tweak != nil {
		h.tweak(&d)
	}
	e, err := New(d)
	if err != nil {
		h.t.Fatal(err)
	}
	return e
}

// outcomes is the log without the asked lines that come before a delete.
func (h *harness) outcomes() []records.Record {
	var out []records.Record
	for _, r := range h.logged {
		if r.State != records.Asked {
			out = append(out, r)
		}
	}
	return out
}

func (h *harness) run(p *plan.Plan, dry bool) ([]Result, Summary, error) {
	return h.runCtx(context.Background(), p, dry, nil)
}

func (h *harness) runCtx(ctx context.Context, p *plan.Plan, dry bool, each func(Result)) ([]Result, Summary, error) {
	var got []Result
	emit := func(r Result) {
		got = append(got, r)
		if each != nil {
			each(r)
		}
	}
	// A plan with quits or settings runs only through RunWith, restating its own.
	if p != nil && (len(p.QuitApps) > 0 || len(p.SettingsApps) > 0 || len(p.Quits) > 0 || len(p.Settings) > 0) {
		sum, err := h.executor().RunWith(ctx, p, Restated{QuitApps: p.QuitApps, SettingsApps: p.SettingsApps}, dry, emit)
		return got, sum, err
	}
	sum, err := h.executor().Run(ctx, p, dry, emit)
	return got, sum, err
}

func only(t *testing.T, rs []Result) Result {
	t.Helper()
	if len(rs) != 1 {
		t.Fatalf("got %d results, want 1: %+v", len(rs), rs)
	}
	return rs[0]
}

func want(t *testing.T, r Result, st State, reason string) {
	t.Helper()
	if r.State != st || r.Reason != reason {
		t.Fatalf("result = %s/%q, want %s/%q (%+v)", r.State, r.Reason, st, reason, r)
	}
}

// snap describes every path below root. Files carry size, mode, mtime and
// content; links their target; folders their mode, and their mtime only when
// withDirTimes is set (removing an entry changes its folder's mtime).
func snap(t *testing.T, root string, withDirTimes bool) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		d := fmt.Sprintf("%v", fi.Mode())
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			d += " -> " + l
		case fi.Mode().IsRegular():
			b, _ := os.ReadFile(p)
			d += fmt.Sprintf(" %d %s %s", fi.Size(), fi.ModTime().Format(time.RFC3339Nano), b)
		case withDirTimes:
			d += " " + fi.ModTime().Format(time.RFC3339Nano)
		}
		out[rel] = d
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeletesSafeAndTrashesReviewAndNeverAuto(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/cachedir/f"), "cache")
	put(t, filepath.Join(home, "Downloads/installer"), "review")
	put(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/dev1/f"), "backup")
	put(t, filepath.Join(home, ".Trash/old/f"), "old")
	items := scanAll(t, home)
	h := newHarness(t)
	p := accept(items["Library/Caches/cachedir"], items["Downloads/installer"],
		items["Library/Application Support/MobileSync/Backup/dev1"], items[".Trash/old"])
	if len(p.Accepted) != 4 {
		t.Fatalf("scanned %d items, want 4: %v", len(p.Accepted), items)
	}
	res, sum, err := h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string]Result{}
	for _, r := range res {
		byRule[r.RuleID] = r
	}
	want(t, byRule["t.safe"], Deleted, "")
	want(t, byRule["t.trash"], Deleted, "")
	want(t, byRule["t.review"], Trashed, "")
	want(t, byRule["t.never"], Trashed, "")
	for _, rel := range []string{"Library/Caches/cachedir", ".Trash/old"} {
		if exists(filepath.Join(home, rel)) {
			t.Errorf("%s still exists", rel)
		}
	}
	for _, r := range []Result{byRule["t.review"], byRule["t.never"]} {
		if r.TrashedTo == "" || !exists(r.TrashedTo) || !strings.HasPrefix(r.TrashedTo, filepath.Join(home, ".Trash")+"/") {
			t.Errorf("TrashedTo = %q", r.TrashedTo)
		}
		if r.Bytes == 0 {
			t.Error("trashed item has no bytes")
		}
	}
	for _, rel := range []string{"Downloads/installer", "Library/Application Support/MobileSync/Backup/dev1"} {
		if exists(filepath.Join(home, rel)) {
			t.Errorf("%s was not moved", rel)
		}
	}
	if sum.Deleted != 2 || sum.Trashed != 2 || sum.Skipped != 0 || sum.Failed != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if sum.FreedBytes != byRule["t.safe"].Bytes+byRule["t.trash"].Bytes || sum.FreedBytes == 0 {
		t.Errorf("FreedBytes = %d", sum.FreedBytes)
	}
	if sum.TrashedBytes != byRule["t.review"].Bytes+byRule["t.never"].Bytes {
		t.Errorf("TrashedBytes = %d", sum.TrashedBytes)
	}
	// Every result is in the log, in order, with the plan and session.
	logged := h.outcomes()
	if len(logged) != len(res) {
		t.Fatalf("logged %d, results %d", len(logged), len(res))
	}
	for i, r := range res {
		l := logged[i]
		if l.Item != r.ItemID || l.Path != r.Path || l.Rule != r.RuleID || string(l.State) != string(r.State) ||
			l.Reason != r.Reason || l.Bytes != r.Bytes || l.DryRun != r.DryRun || l.TrashedTo != r.TrashedTo ||
			l.Plan != "plan-1" || l.Session == "" || !l.Time.Equal(h.now) {
			t.Errorf("log %d = %+v, result %+v", i, l, r)
		}
	}
}

// The folder is swapped for a link to a victim folder after every check of
// the executor has passed. The removal must not follow it.
func TestFolderSwappedForLinkDoesNotRedirectDelete(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/target/f"), "f")
	victim := filepath.Join(home, "victim")
	put(t, filepath.Join(victim, "a/precious"), "precious")
	put(t, filepath.Join(victim, "top"), "top")
	it := scanAll(t, home)["Library/Caches/target"]
	before := snap(t, victim, true)

	beforeRemove = func(path string) {
		os.Rename(path, filepath.Join(home, "moved"))
		os.Symlink(victim, path)
	}
	t.Cleanup(func() { beforeRemove = nil })

	res, sum, err := newHarness(t).run(accept(it), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Skipped, ReasonChanged)
	if sum.Skipped != 1 || sum.Deleted != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if !reflect.DeepEqual(snap(t, victim, true), before) {
		t.Error("the victim folder changed")
	}
	if !exists(filepath.Join(home, "moved/f")) {
		t.Error("the original folder was touched")
	}
}

func TestItemReplacedByDifferentFileIsRefused(t *testing.T) {
	home := fakeHome(t)
	p := filepath.Join(home, "Library/Caches/thing")
	put(t, p, "scanned")
	it := scanAll(t, home)["Library/Caches/thing"]
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	put(t, p, "replacement with other content")
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "replacement with other content" {
		t.Error("replacement was touched")
	}
}

func TestFolderReplacedByLinkAfterScanIsRefused(t *testing.T) {
	home := fakeHome(t)
	p := filepath.Join(home, "Library/Caches/dir")
	put(t, filepath.Join(p, "f"), "f")
	victim := filepath.Join(home, "victim")
	put(t, filepath.Join(victim, "precious"), "precious")
	it := scanAll(t, home)["Library/Caches/dir"]
	os.RemoveAll(p)
	os.Symlink(victim, p)
	before := snap(t, victim, true)
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !reflect.DeepEqual(snap(t, victim, true), before) {
		t.Error("victim changed")
	}
}

func TestLinkInsideItemRemovedAsLinkTargetSurvives(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/withlinks/real"), "real")
	victim := filepath.Join(home, "Documents/victim")
	put(t, filepath.Join(victim, "precious"), "precious")
	put(t, filepath.Join(home, "Documents/file"), "file")
	os.Symlink(victim, filepath.Join(home, "Library/Caches/withlinks/dirlink"))
	os.Symlink(filepath.Join(home, "Documents/file"), filepath.Join(home, "Library/Caches/withlinks/filelink"))
	it := scanAll(t, home)["Library/Caches/withlinks"]
	before := snap(t, filepath.Join(home, "Documents"), true)
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Deleted, "")
	if exists(filepath.Join(home, "Library/Caches/withlinks")) {
		t.Error("item remains")
	}
	if !reflect.DeepEqual(snap(t, filepath.Join(home, "Documents"), true), before) {
		t.Error("a link target changed")
	}
}

func TestOneFailingItemDoesNotStopTheRest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores modes")
	}
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	put(t, filepath.Join(home, "Library/Caches/b2/locked/f"), "b")
	put(t, filepath.Join(home, "Library/Caches/c3/f"), "c")
	locked := filepath.Join(home, "Library/Caches/b2/locked")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	items := scanAll(t, home)
	a, b, c := items["Library/Caches/a1"], items["Library/Caches/b2"], items["Library/Caches/c3"]
	if a.ID == "" || b.ID == "" || c.ID == "" {
		t.Fatal("the unreadable folder was not offered: ", items)
	}
	// The scanner marks b2 partial in real use; the plan would refuse it.
	// Here the item is handed over directly to see how removal copes.
	res, sum, err := newHarness(t).run(accept(a, b, c), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 {
		t.Fatalf("results = %+v", res)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Failed, ReasonIncomplete)
	want(t, res[2], Deleted, "")
	if sum.Deleted != 2 || sum.Failed != 1 {
		t.Errorf("summary = %+v", sum)
	}
	if !exists(locked) {
		t.Error("locked folder gone")
	}
}

func TestDryRunChangesNothingAndStillLogs(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/c1/f"), strings.Repeat("c", 5000))
	put(t, filepath.Join(home, "Downloads/inst"), "installer")
	put(t, filepath.Join(home, ".Trash/old"), "old")
	os.Symlink(filepath.Join(home, "Downloads"), filepath.Join(home, "Library/Caches/c1/lnk"))
	items := scanAll(t, home)
	p := accept(items["Library/Caches/c1"], items["Downloads/inst"], items[".Trash/old"])
	h := newHarness(t)
	h.mover = failingMover{t}
	before := snap(t, home, true)

	res, sum, err := h.run(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap(t, home, true), before) {
		t.Fatal("a dry run changed the fake home")
	}
	if len(res) != 3 || len(h.logged) != 3 {
		t.Fatalf("results %d, logged %d", len(res), len(h.logged))
	}
	for i, r := range res {
		if !r.DryRun || !h.logged[i].DryRun || r.Bytes != p.Accepted[i].Item.SizeOnDisk {
			t.Errorf("result %d = %+v, log %+v", i, r, h.logged[i])
		}
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Trashed, "")
	want(t, res[2], Deleted, "")
	if !sum.DryRun || sum.Deleted != 2 || sum.Trashed != 1 {
		t.Errorf("summary = %+v", sum)
	}
}

// failingMover fails the test if it is called.
type failingMover struct{ t *testing.T }

func (m failingMover) Move(p string) (string, error) {
	m.t.Errorf("Trash.Move(%q) was called", p)
	return "", errors.New("must not be called")
}

// A whole run on a home full of decoys: only the accepted items go.
func TestNothingOutsideAcceptedItemsChanges(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/target/f"), "target")
	put(t, filepath.Join(home, "Library/Caches/target/sub/g"), "g")
	// Siblings with a shared name prefix.
	put(t, filepath.Join(home, "Library/Caches/target2/f"), "sibling")
	put(t, filepath.Join(home, "Library/Caches/targ/f"), "sibling")
	// A protected folder and files that links inside the item point at.
	put(t, filepath.Join(home, ".ssh/id_ed25519"), "secret")
	put(t, filepath.Join(home, "Library/Keychains/login.keychain-db"), "kc")
	put(t, filepath.Join(home, "Documents/doc.txt"), "doc")
	os.Symlink(filepath.Join(home, "Documents"), filepath.Join(home, "Library/Caches/target/docs"))
	os.Symlink(filepath.Join(home, ".ssh"), filepath.Join(home, "Library/Caches/target/ssh"))
	os.Symlink(filepath.Join(home, "Documents/doc.txt"), filepath.Join(home, "Library/Caches/target/doclink"))
	// A hard link to a file outside the item.
	put(t, filepath.Join(home, "Documents/shared.bin"), strings.Repeat("s", 10000))
	if err := os.Link(filepath.Join(home, "Documents/shared.bin"), filepath.Join(home, "Library/Caches/target/sub/hard")); err != nil {
		t.Fatal(err)
	}
	// A review item that goes to the Trash, and a decoy beside it.
	put(t, filepath.Join(home, "Downloads/inst"), "installer")
	put(t, filepath.Join(home, "Downloads/keep"), "keep")

	items := scanAll(t, home)
	target := items["Library/Caches/target"]
	inst := items["Downloads/inst"]
	if target.ID == "" || inst.ID == "" {
		t.Fatalf("items missing: %v", items)
	}
	before := snap(t, home, false)

	res, _, err := newHarness(t).run(accept(target, inst), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Trashed, "")

	after := snap(t, home, false)
	// Expected: before, without the two items and everything below them, plus
	// the Trash with the moved installer.
	exp := map[string]string{}
	for k, v := range before {
		if k == "Library/Caches/target" || strings.HasPrefix(k, "Library/Caches/target/") ||
			k == "Downloads/inst" {
			continue
		}
		exp[k] = v
	}
	exp[".Trash"] = after[".Trash"]
	exp[".Trash/inst"] = before["Downloads/inst"]
	if !reflect.DeepEqual(after, exp) {
		var diff []string
		for k := range exp {
			if after[k] != exp[k] {
				diff = append(diff, "exp "+k+": "+exp[k]+" got: "+after[k])
			}
		}
		for k := range after {
			if _, ok := exp[k]; !ok {
				diff = append(diff, "extra "+k)
			}
		}
		sort.Strings(diff)
		t.Fatalf("home differs from the expected one:\n%s", strings.Join(diff, "\n"))
	}
	// The shared inode keeps its content.
	if b, _ := os.ReadFile(filepath.Join(home, "Documents/shared.bin")); string(b) != strings.Repeat("s", 10000) {
		t.Error("hard-linked file damaged")
	}
	// The hard link was not counted as freed space.
	if res[0].Bytes >= 10000+3*4096 {
		t.Errorf("freed %d bytes: the file with a link outside was counted", res[0].Bytes)
	}
}

func TestSkipParentPathHasALink(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Application Support/Nest/item/f"), "f")
	it := scanAll(t, home)["Library/Application Support/Nest/item"]
	other := filepath.Join(home, "elsewhere")
	put(t, filepath.Join(other, "item/f"), "other")
	nest := filepath.Join(home, "Library/Application Support/Nest")
	os.Rename(nest, filepath.Join(home, "moved"))
	os.Symlink(other, nest)
	before := snap(t, other, true)
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonLink)
	if !reflect.DeepEqual(snap(t, other, true), before) {
		t.Error("link target changed")
	}
}

func TestSkipGone(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/x1/f"), "f")
	put(t, filepath.Join(home, "Library/Application Support/Nest/y1/f"), "f")
	items := scanAll(t, home)
	os.RemoveAll(filepath.Join(home, "Library/Caches/x1"))
	os.RemoveAll(filepath.Join(home, "Library/Application Support/Nest"))
	res, _, _ := newHarness(t).run(accept(items["Library/Caches/x1"], items["Library/Application Support/Nest/y1"]), false)
	want(t, res[0], Skipped, ReasonGone) // the item is missing
	want(t, res[1], Skipped, ReasonGone) // its parent is missing
}

func TestSkipProtectedPaths(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, ".ssh/id_ed25519"), "secret")
	put(t, filepath.Join(home, "Library/Keychains/k"), "kc")
	put(t, filepath.Join(home, "Library/Caches/ok/f"), "f")
	items := scanAll(t, home)
	base := items["Library/Caches/ok"]

	mk := func(path string, id fsx.Identity) scanner.Item {
		it := base
		it.Path, it.Identity = path, id
		return it
	}
	ident := func(p string) fsx.Identity {
		d, err := fsx.OpenRoot(filepath.Dir(p))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		id, _, err := d.Lstat(filepath.Base(p))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	put(t, filepath.Join(outside, "victim"), "keep")
	cases := map[string]scanner.Item{
		"inside subtree":  mk(filepath.Join(home, ".ssh/id_ed25519"), ident(filepath.Join(home, ".ssh/id_ed25519"))),
		"keychains":       mk(filepath.Join(home, "Library/Keychains/k"), ident(filepath.Join(home, "Library/Keychains/k"))),
		"the folder":      mk(filepath.Join(home, "Library/Keychains"), ident(filepath.Join(home, "Library/Keychains"))),
		"root protected":  mk(filepath.Join(home, "Library/Caches"), ident(filepath.Join(home, "Library/Caches"))),
		"outside home":    mk(filepath.Join(outside, "victim"), ident(filepath.Join(outside, "victim"))),
		"relative":        mk("Library/Caches/ok", base.Identity),
		"with dotdot":     mk(home+"/Library/Caches/ok/../ok", base.Identity),
		"the home itself": mk(home, ident(home)),
	}
	for name, it := range cases {
		t.Run(name, func(t *testing.T) {
			before := snap(t, home, true)
			h := newHarness(t)
			h.mover = failingMover{t}
			res, _, _ := h.run(accept(it), false)
			want(t, only(t, res), Skipped, ReasonProtected)
			if !reflect.DeepEqual(snap(t, home, true), before) {
				t.Error("something changed")
			}
			if !exists(filepath.Join(outside, "victim")) {
				t.Error("outside file gone")
			}
		})
	}
}

func TestSkipOtherDevice(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/x1/f"), "f")
	it := scanAll(t, home)["Library/Caches/x1"]
	// A real mount point cannot be made in a test: say the parent is on
	// another device than the item.
	parentDevice = func(p fsx.Identity) uint64 { return p.Dev + 1 }
	t.Cleanup(func() { parentDevice = func(p fsx.Identity) uint64 { return p.Dev } })
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonOtherDevice)
	if !exists(filepath.Join(home, "Library/Caches/x1/f")) {
		t.Error("item touched")
	}
}

func TestSkipOwnerRunningAndUnknown(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Logs/l1/f"), "f")
	it := scanAll(t, home)["Library/Logs/l1"]
	if len(it.Owners) == 0 {
		t.Fatalf("item has no owners: %+v", it)
	}

	h := newHarness(t)
	h.ownerRun["com.example.app"] = true
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonOwnerRunning)

	h = newHarness(t)
	h.ownerErr = errors.New("no snapshot")
	res, _, _ = h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonOwnerUnknown)
	if !exists(filepath.Join(home, "Library/Logs/l1/f")) {
		t.Error("item touched")
	}
}

// The owner check happens just before each item, with a call of its own.
func TestOwnerStartsRunningBetweenPlanAndExecute(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Logs/l1/f"), "f")
	put(t, filepath.Join(home, "Library/Logs/l2/f"), "f")
	items := scanAll(t, home)
	h := newHarness(t)
	// l1 ends, then the app starts while the run is going on.
	res, _, _ := h.runCtx(context.Background(), accept(items["Library/Logs/l1"], items["Library/Logs/l2"]), false,
		func(r Result) { h.ownerRun["com.example.app"] = true })
	want(t, res[0], Deleted, "")
	want(t, res[1], Skipped, ReasonOwnerRunning)
	if h.owners != 2 {
		t.Errorf("owner check called %d times, want once per item", h.owners)
	}
	if !exists(filepath.Join(home, "Library/Logs/l2/f")) {
		t.Error("second item removed")
	}
}

func TestPolicyIsCheckedAgain(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "installer")
	put(t, filepath.Join(home, "Library/Caches/c1/f"), "f")
	put(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/d1/f"), "b")
	items := scanAll(t, home)
	review, safe, never := items["Downloads/inst"], items["Library/Caches/c1"], items["Library/Application Support/MobileSync/Backup/d1"]

	badRisk := safe
	badRisk.Risk = "weird"
	toTrash := safe
	toTrash.Remove = catalogue.RemoveTrash
	neverInTrash := never
	neverInTrash.Group = catalogue.GroupTrash
	cases := map[string]plan.Accepted{
		"delete a never-auto item of the trash group": {Item: neverInTrash, Action: plan.ActionDelete},
		"delete a review item":                        {Item: review, Action: plan.ActionDelete},
		"delete a never-auto item":                    {Item: never, Action: plan.ActionDelete},
		"delete an item that goes to the Trash":       {Item: toTrash, Action: plan.ActionDelete},
		"unknown action":                              {Item: safe, Action: "shred"},
		"empty action":                                {Item: safe},
		"trash with an unknown risk":                  {Item: badRisk, Action: plan.ActionTrash},
	}
	for name, a := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.mover = failingMover{t}
			before := snap(t, home, true)
			res, sum, _ := h.run(&plan.Plan{ID: "p", Accepted: []plan.Accepted{a}}, false)
			want(t, only(t, res), Failed, ReasonPolicy)
			if sum.Failed != 1 || !reflect.DeepEqual(snap(t, home, true), before) {
				t.Error("something changed")
			}
		})
	}
}

func TestTrashGroupIsDeletedEvenThoughReview(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, ".Trash/old/f"), "x")
	it := scanAll(t, home)[".Trash/old"]
	if it.Risk != catalogue.RiskReview || it.Group != catalogue.GroupTrash {
		t.Fatalf("item = %+v", it)
	}
	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Deleted, "")
}

type errMover struct{}

func (errMover) Move(string) (string, error) { return "", errors.New("Finder says no") }

func TestFailedTrashMoveLeavesItemAndNeverDeletes(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst/f"), "installer")
	it := scanAll(t, home)["Downloads/inst"]
	h := newHarness(t)
	h.mover = errMover{}
	before := snap(t, home, true)
	res, sum, _ := h.run(accept(it), false)
	want(t, only(t, res), Failed, ReasonTrashFailed)
	if sum.Failed != 1 || sum.Deleted != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if !reflect.DeepEqual(snap(t, home, true), before) {
		t.Error("the item was touched after a failed Trash move")
	}
}

// swapMover moves the item as the test mover would, but names another
// object as the place it went, as when the wrong thing was trashed.
type swapMover struct{ decoy string }

func (m swapMover) Move(p string) (string, error) {
	if _, err := trash.Default().Move(p); err != nil {
		return "", err
	}
	return m.decoy, nil
}

func TestWrongObjectInTrashIsFailedChangedDuringTrash(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "installer")
	decoy := filepath.Join(home, "decoy")
	put(t, decoy, "other object")
	it := scanAll(t, home)["Downloads/inst"]
	h := newHarness(t)
	h.mover = swapMover{decoy}
	res, sum, _ := h.run(accept(it), false)
	want(t, only(t, res), Failed, ReasonChangedDuringTrash)
	if sum.Failed != 1 || sum.Trashed != 0 || sum.TrashedBytes != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if !exists(decoy) {
		t.Error("decoy touched")
	}
	if h.logged[0].State != records.Failed {
		t.Errorf("logged %+v", h.logged[0])
	}
}

func TestCancelAfterItemSkipsTheRest(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"a1", "b2", "c3", "d4"} {
		put(t, filepath.Join(home, "Library/Caches", n, "f"), n)
	}
	items := scanAll(t, home)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHarness(t)
	p := accept(items["Library/Caches/a1"], items["Library/Caches/b2"], items["Library/Caches/c3"], items["Library/Caches/d4"])
	res, sum, err := h.runCtx(ctx, p, false, func(r Result) {
		if r.ItemID == p.Accepted[1].Item.ID {
			cancel() // while the second item is being reported
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Deleted, "") // the current item is finished
	want(t, res[2], Skipped, ReasonCancelled)
	want(t, res[3], Skipped, ReasonCancelled)
	if sum.Deleted != 2 || sum.Skipped != 2 {
		t.Errorf("summary = %+v", sum)
	}
	for _, n := range []string{"c3", "d4"} {
		if !exists(filepath.Join(home, "Library/Caches", n, "f")) {
			t.Errorf("%s removed after cancel", n)
		}
	}
	if got := h.outcomes(); len(got) != 4 || got[3].Reason != ReasonCancelled || got[3].State != records.Skipped {
		t.Errorf("log = %+v", h.logged)
	}
}

func TestCancelledBeforeStart(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	it := scanAll(t, home)["Library/Caches/a1"]
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, _, _ := newHarness(t).runCtx(ctx, accept(it), false, nil)
	want(t, only(t, res), Skipped, ReasonCancelled)
	if !exists(filepath.Join(home, "Library/Caches/a1/f")) {
		t.Error("item removed")
	}
}

func TestLogFailureStopsTheRun(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"a1", "b2", "c3", "d4"} {
		put(t, filepath.Join(home, "Library/Caches", n, "f"), n)
	}
	items := scanAll(t, home)
	h := newHarness(t)
	h.logErr = func(n int) error {
		// Calls: asked a1, outcome a1, asked b2, outcome b2.
		if n == 4 {
			return errors.New("disk full")
		}
		return nil
	}
	res, sum, err := h.run(accept(items["Library/Caches/a1"], items["Library/Caches/b2"],
		items["Library/Caches/c3"], items["Library/Caches/d4"]), false)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Deleted, "") // done, but its log line failed
	want(t, res[2], Skipped, ReasonLogFailed)
	want(t, res[3], Skipped, ReasonLogFailed)
	if sum.Deleted != 2 || sum.Skipped != 2 {
		t.Errorf("summary = %+v", sum)
	}
	for _, n := range []string{"c3", "d4"} {
		if !exists(filepath.Join(home, "Library/Caches", n, "f")) {
			t.Errorf("%s removed after the log failed", n)
		}
	}
	if got := h.outcomes(); len(got) != 1 {
		t.Errorf("logged %d outcomes, want 1", len(got))
	}
}

func TestNewRefusesNilDependencies(t *testing.T) {
	ok := Deps{
		Trash:      trash.Default(),
		Log:        func(records.Record) error { return nil },
		Owners:     func([]string) (bool, string, error) { return false, "", nil },
		Ignored:    func() ([]string, error) { return nil, nil },
		NewChecker: paths.NewChecker,
		Now:        time.Now,
	}
	if _, err := New(ok); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*Deps){
		"trash":   func(d *Deps) { d.Trash = nil },
		"log":     func(d *Deps) { d.Log = nil },
		"owners":  func(d *Deps) { d.Owners = nil },
		"checker": func(d *Deps) { d.NewChecker = nil },
		"clock":   func(d *Deps) { d.Now = nil },
		"ignored": func(d *Deps) { d.Ignored = nil },
	} {
		d := ok
		mod(&d)
		if _, err := New(d); err == nil {
			t.Errorf("New without %s succeeded", name)
		}
	}
}

func TestCheckerFailureRefusesTheRun(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	it := scanAll(t, home)["Library/Caches/a1"]
	h := newHarness(t)
	e, _ := New(Deps{Trash: h.mover, Log: func(records.Record) error { return nil },
		Owners:     func([]string) (bool, string, error) { return false, "", nil },
		Ignored:    func() ([]string, error) { return nil, nil },
		NewChecker: func() (*paths.Checker, error) { return nil, errors.New("no lists") },
		Now:        time.Now})
	_, err := e.Run(context.Background(), accept(it), false, nil)
	if err == nil {
		t.Fatal("run went on without a checker")
	}
	if !exists(filepath.Join(home, "Library/Caches/a1/f")) {
		t.Error("item removed")
	}
}

func TestNoRemovalByPathInSources(t *testing.T) {
	banned := []string{"os.RemoveAll", "os.Remove(", "os.Rename(", "filepath.Walk", "os.ReadDir"}
	for _, dir := range []string{".", "../engine", "../fsx", "../trash"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			base := filepath.Base(f)
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			if dir == "../trash" && base == "trash_test_tag.go" {
				continue // the test-build mover, the one place a rename by path is allowed
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range banned {
				if strings.Contains(string(b), s) {
					t.Errorf("%s contains %s", f, s)
				}
			}
		}
	}
}

func TestTrashItemReplacedAfterScanIsRefusedBeforeTheMove(t *testing.T) {
	home := fakeHome(t)
	p := filepath.Join(home, "Downloads/inst")
	put(t, p, "scanned")
	it := scanAll(t, home)["Downloads/inst"]
	os.Remove(p)
	put(t, p, "a different file")
	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "a different file" {
		t.Error("replacement touched")
	}
}

func TestIgnoreAddedAfterThePlanSkipsTheItem(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	put(t, filepath.Join(home, "Downloads/inst"), "i")
	put(t, filepath.Join(home, "Library/Caches/b2/f"), "b")
	items := scanAll(t, home)
	p := accept(items["Library/Caches/a1"], items["Downloads/inst"], items["Library/Caches/b2"])
	lnk := filepath.Join(t.TempDir(), "lnk")
	os.Symlink(filepath.Join(home, "Downloads"), lnk)
	h := newHarness(t)
	h.mover = failingMover{t}
	// Written plainly, and through a link.
	h.ignored = []string{filepath.Join(home, "Library/Caches/a1"), filepath.Join(lnk, "inst")}
	res, _, err := h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, res[0], Skipped, ReasonIgnored)
	want(t, res[1], Skipped, ReasonIgnored)
	want(t, res[2], Deleted, "")
	if !exists(filepath.Join(home, "Library/Caches/a1/f")) || !exists(filepath.Join(home, "Downloads/inst")) {
		t.Error("an ignored item was removed")
	}
}

func TestIgnoreListErrorRefusesTheRun(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	it := scanAll(t, home)["Library/Caches/a1"]
	h := newHarness(t)
	h.ignErr = errors.New("damaged")
	res, _, err := h.run(accept(it), false)
	if err == nil || len(res) != 0 || len(h.logged) != 0 {
		t.Fatalf("err = %v, results %v", err, res)
	}
	if !exists(filepath.Join(home, "Library/Caches/a1/f")) {
		t.Error("item removed")
	}
}

// fixedMover moves the item with the test mover and then names where.
type fixedMover struct{ to func() string }

func (m fixedMover) Move(p string) (string, error) {
	if _, err := trash.Default().Move(p); err != nil {
		return "", err
	}
	return m.to(), nil
}

func trashCase(t *testing.T, to func(home string) string) (Result, string) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "installer")
	it := scanAll(t, home)["Downloads/inst"]
	h := newHarness(t)
	h.mover = fixedMover{func() string { return to(home) }}
	res, _, _ := h.run(accept(it), false)
	return only(t, res), home
}

func TestTrashLocationNotReadableIsTrashedUnverified(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores modes")
	}
	var locked string
	r, _ := trashCase(t, func(home string) string {
		locked = filepath.Join(home, "locked")
		put(t, filepath.Join(locked, "x"), "x")
		os.Chmod(locked, 0)
		return filepath.Join(locked, "x")
	})
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	want(t, r, Trashed, ReasonUnverified)
	if r.Bytes == 0 || r.TrashedTo == "" {
		t.Errorf("result = %+v", r)
	}
}

func TestTrashLocationMissingOrEmptyIsFailedChangedDuringTrash(t *testing.T) {
	r, _ := trashCase(t, func(home string) string { return filepath.Join(home, "no-such-place") })
	want(t, r, Failed, ReasonChangedDuringTrash)
	r, _ = trashCase(t, func(string) string { return "" })
	want(t, r, Failed, ReasonChangedDuringTrash)
}

func TestTrashLocationReadableButOtherObjectIsFailed(t *testing.T) {
	r, _ := trashCase(t, func(home string) string {
		put(t, filepath.Join(home, "other"), "other")
		return filepath.Join(home, "other")
	})
	want(t, r, Failed, ReasonChangedDuringTrash)
}

// After every check has passed, the parent folder is swapped for a link to a
// folder that has an entry of the same name. The move works by path and would
// take that entry; the second look at the parent must stop it.
func TestTrashParentSwappedForLinkBeforeTheMoveIsCaught(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "scanned")
	victim := filepath.Join(home, "victim")
	put(t, filepath.Join(victim, "inst"), "victim entry")
	put(t, filepath.Join(victim, "other"), "other")
	it := scanAll(t, home)["Downloads/inst"]
	before := snap(t, victim, true)

	beforeTrashRecheck = func(string) {
		os.Rename(filepath.Join(home, "Downloads"), filepath.Join(home, "moved"))
		os.Symlink(victim, filepath.Join(home, "Downloads"))
	}
	t.Cleanup(func() { beforeTrashRecheck = nil })

	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !reflect.DeepEqual(snap(t, victim, true), before) {
		t.Error("the victim folder changed")
	}
	if !exists(filepath.Join(home, "moved/inst")) || exists(filepath.Join(home, ".Trash")) {
		t.Error("the original item was moved or the Trash was used")
	}
}

// The item itself is swapped after the checks but before the second look.
func TestTrashItemSwappedBeforeTheMoveIsCaught(t *testing.T) {
	home := fakeHome(t)
	p := filepath.Join(home, "Downloads/inst")
	put(t, p, "scanned")
	it := scanAll(t, home)["Downloads/inst"]
	beforeTrashRecheck = func(string) {
		os.Remove(p)
		put(t, p, "new file")
	}
	t.Cleanup(func() { beforeTrashRecheck = nil })
	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "new file" {
		t.Error("replacement touched")
	}
}

// The scan saw one creation time; the object now has another. The inode, the
// device and the type are the same, so only the creation time tells them apart.
func TestTrashItemWithOtherCreationTimeIsRefused(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "x")
	it := scanAll(t, home)["Downloads/inst"]
	it.Identity.Birth = it.Identity.Birth.Add(-time.Hour)
	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(filepath.Join(home, "Downloads/inst")) {
		t.Error("item moved")
	}
}

// The owner check comes before the identity check: a changed item whose
// owner runs is reported as owner-running.
func TestOwnersAreAskedBeforeTheIdentityCheck(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Logs/l1/f"), "f")
	it := scanAll(t, home)["Library/Logs/l1"]
	it.Identity.Ino++
	h := newHarness(t)
	h.ownerRun["com.example.app"] = true
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonOwnerRunning)
}

// Each part of the after-Trash comparison on its own.
func TestAfterTrashCheckComparesDeviceTypeAndCreationTime(t *testing.T) {
	for name, tweak := range map[string]func(st *unix.Stat_t){
		"device":        func(st *unix.Stat_t) { st.Dev++ },
		"type":          func(st *unix.Stat_t) { st.Mode = st.Mode&^unix.S_IFMT | unix.S_IFDIR },
		"creation time": func(st *unix.Stat_t) { st.Btim.Sec++ },
	} {
		t.Run(name, func(t *testing.T) {
			home := fakeHome(t)
			put(t, filepath.Join(home, "Downloads/inst"), "x")
			it := scanAll(t, home)["Downloads/inst"]
			lstatTrashed = func(p string, st *unix.Stat_t) error {
				err := unix.Lstat(p, st)
				tweak(st)
				return err
			}
			t.Cleanup(func() { lstatTrashed = unix.Lstat })
			res, _, _ := newHarness(t).run(accept(it), false)
			want(t, only(t, res), Failed, ReasonChangedDuringTrash)
		})
	}
}

func TestAfterTrashCheckAcceptsTheRightObject(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "x")
	it := scanAll(t, home)["Downloads/inst"]
	res, _, _ := newHarness(t).run(accept(it), false)
	want(t, only(t, res), Trashed, "")
}

type panicMover struct{}

func (panicMover) Move(p string) (string, error) {
	if _, err := trash.Default().Move(p); err != nil {
		return "", err
	}
	panic("mover blew up")
}

func TestPanicInsideAnItemIsLoggedThenRaisedAgain(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "x")
	put(t, filepath.Join(home, "Library/Caches/c1/f"), "c")
	items := scanAll(t, home)
	h := newHarness(t)
	h.mover = panicMover{}
	var got []Result
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		h.executor().Run(context.Background(), accept(items["Downloads/inst"], items["Library/Caches/c1"]), false,
			func(r Result) { got = append(got, r) })
	}()
	if recovered != "mover blew up" {
		t.Fatalf("recovered = %v, want the original panic value", recovered)
	}
	if len(h.logged) != 1 || h.logged[0].State != records.Failed || h.logged[0].Reason != ReasonPanic {
		t.Fatalf("log = %+v", h.logged)
	}
	if len(got) != 1 || got[0].State != Failed || got[0].Reason != ReasonPanic {
		t.Errorf("emitted = %+v", got)
	}
	if !exists(filepath.Join(home, "Library/Caches/c1/f")) {
		t.Error("the run went on after the panic")
	}
}

// The parent is swapped for another real folder that holds a hard link to
// the very same file. The item looks identical through the new handle, so
// only the comparison of the two parent handles tells them apart.
func TestTrashParentSwappedForAnotherFolderIsCaught(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Downloads/inst"), "scanned")
	it := scanAll(t, home)["Downloads/inst"]
	beforeTrashRecheck = func(string) {
		os.Rename(filepath.Join(home, "Downloads"), filepath.Join(home, "moved"))
		os.Mkdir(filepath.Join(home, "Downloads"), 0o755)
		if err := os.Link(filepath.Join(home, "moved/inst"), filepath.Join(home, "Downloads/inst")); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { beforeTrashRecheck = nil })
	h := newHarness(t)
	h.mover = failingMover{t}
	res, _, _ := h.run(accept(it), false)
	want(t, only(t, res), Skipped, ReasonChanged)
}
