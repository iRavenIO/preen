//go:build preentest

package scanner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// endsNow is a context a test ends when it likes, with the error it likes.
type endsNow struct {
	context.Context
	done chan struct{}
	err  error
}

func (c *endsNow) Done() <-chan struct{} { return c.done }

func (c *endsNow) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// The real root scanner is cut while it measures the second item. Out of time,
// the whole item is planned and the cut one refused; cancelled, nothing is.
func TestAScanOutOfTimeCanBePlannedForItsWholeItems(t *testing.T) {
	for _, end := range []error{context.DeadlineExceeded, context.Canceled} {
		home := t.TempDir()
		t.Cleanup(paths.SetRootForTest(home))
		sys, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(paths.SetSystemRootForTest(sys))
		for _, name := range []string{"a", "b"} {
			dir := filepath.Join(sys, "Library/Caches", name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "f"), make([]byte, 4096), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cat, err := catalogue.Load(cattest.FS(`- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [root]
`), catalogue.Options{Expand: paths.Expand,
			CheckItem: func(string) error { return nil }, CheckParent: func(string) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		checker := func() (*paths.RootChecker, error) {
			return paths.NewRootCheckerWith(func(string) (bool, error) { return false, nil })
		}
		ctx := &endsNow{Context: context.Background(), done: make(chan struct{}), err: end}
		seen := 0
		sc := &scanner.RootScanner{Catalogue: cat, Checker: checker,
			OwnerOK: func([]string, uint32) bool { return true },
			OwnerOf: func(st *unix.Stat_t) uint32 {
				if seen++; seen == 2 {
					close(ctx.done)
				}
				return st.Uid
			}}
		sess, _ := sc.Scan(ctx, []string{"cleanup"}, nil)
		ids := map[string]scanner.Item{}
		for _, it := range sess.Items() {
			ids[filepath.Base(it.Path)] = it
		}
		reg := &scanner.Registry{}
		reg.Add(sess)
		rc, err := checker()
		if err != nil {
			t.Fatal(err)
		}
		pl, err := plan.New(plan.Deps{
			Sessions: reg, Ignored: func() ([]string, error) { return nil, nil },
			Owners: func([]string) (bool, string, error) { return false, "", nil },
			Now:    time.Now, Entry: cat.RootEntry, RootEngine: true,
			RootCheck: rc.CheckAct, IsRoot: func() bool { return true },
		})
		if err != nil {
			t.Fatal(err)
		}
		made, err := pl.Make(plan.Request{Session: sess.ID(), Items: []string{ids["a"].ID}})
		if end == context.Canceled {
			if err == nil {
				t.Errorf("a cancelled scan was planned: %+v", made)
			}
			continue
		}
		if err != nil || len(made.Accepted) != 1 {
			t.Fatalf("the whole item: %+v %v", made, err)
		}
		cut, ok := ids["b"]
		if !ok || !cut.Partial || cut.Blocked == "" {
			t.Fatalf("the cut item: %+v", cut)
		}
		if made, err := pl.Make(plan.Request{Session: sess.ID(), Items: []string{cut.ID}}); err == nil && len(made.Accepted) != 0 {
			t.Errorf("the cut item was planned: %+v", made.Accepted)
		}
	}
}
