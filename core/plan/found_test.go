//go:build preentest

package plan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// A plan refuses an item of a found_in_roots entry whose path the entry may
// never produce, even when a scan offered it. The scan here uses ordinary
// path rules to offer such paths, and the planner is told that those rules
// are found_in_roots entries.
func TestPlanRefusesBuildFolderPathsTheScannerShouldNotOffer(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	good := []string{"Sites/ok/target"}
	bad := []string{
		"Sites/Ed.app/Contents/Resources/app/node_modules",
		"Sites/node_modules/pkg/node_modules",
		"Sites/x.framework/build",
		"Library/Caches/target",
		"Applications/tools/node_modules",
	}
	for _, rel := range append(append([]string{}, good...), bad...) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "f"), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	y := `- id: x.sites
  module: cleanup
  group: g
  title: Sites
  paths: ["~/Sites/*/target", "~/Sites/*/*/*/*/node_modules", "~/Sites/node_modules/*/node_modules", "~/Sites/*/build"]
  risk: safe
  remove: delete
- id: x.lib
  module: cleanup
  group: g
  title: Lib
  paths: ["~/Library/Caches/target"]
  risk: safe
  remove: delete
- id: x.apps
  module: cleanup
  group: g
  title: Apps
  paths: ["~/Applications/*/node_modules"]
  risk: safe
  remove: delete
`
	cat, err := catalogue.Load(cattest.FS(y), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: func() time.Time { return t0 }}
	sess, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil || sess.State() != scanner.Finished {
		t.Fatalf("scan: %v", err)
	}
	reg := &scanner.Registry{}
	reg.Add(sess)
	found := &catalogue.FoundRef{Names: []string{"x"}, Beside: []string{"y"}}
	p, err := New(Deps{
		Sessions:   reg,
		Ignored:    func() ([]string, error) { return nil, nil },
		Owners:     func([]string) (bool, string, error) { return false, "", nil },
		NewChecker: paths.NewChecker,
		Now:        func() time.Time { return t0 },
		Entry: func(id string) (catalogue.Entry, bool) {
			e, ok := cat.Entry(id)
			e.Found = found
			return e, ok
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	byPath := map[string]string{}
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
		byPath[it.Path] = it.ID
	}
	for _, rel := range append(append([]string{}, good...), bad...) {
		if byPath[filepath.Join(home, rel)] == "" {
			t.Fatalf("the scan did not offer %s (items: %v)", rel, byPath)
		}
	}
	pl, err := p.Make(Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	acc := map[string]bool{}
	for _, a := range pl.Accepted {
		acc[a.Item.Path] = true
	}
	for _, rel := range good {
		if !acc[filepath.Join(home, rel)] {
			t.Errorf("%s was refused: %+v", rel, pl.Rejected)
		}
	}
	rej := map[string]Rejected{}
	for _, r := range pl.Rejected {
		rej[r.Path] = r
	}
	for _, rel := range bad {
		r, ok := rej[filepath.Join(home, rel)]
		if !ok || r.Reason != ReasonProtected {
			t.Errorf("%s: %+v, accepted %v", rel, r, acc[filepath.Join(home, rel)])
		}
	}
	// The same paths from a rule that is not a found_in_roots entry are not
	// held to these rules.
	p2, err := New(Deps{
		Sessions: reg, Ignored: func() ([]string, error) { return nil, nil },
		Owners:     func([]string) (bool, string, error) { return false, "", nil },
		NewChecker: paths.NewChecker, Now: func() time.Time { return t0 },
		Entry: cat.Entry,
	})
	if err != nil {
		t.Fatal(err)
	}
	pl, err = p2.Make(Request{Session: sess.ID(), Items: ids})
	if err != nil || len(pl.Accepted) != len(ids) {
		t.Errorf("ordinary rules: %v, accepted %d of %d", err, len(pl.Accepted), len(ids))
	}
}
