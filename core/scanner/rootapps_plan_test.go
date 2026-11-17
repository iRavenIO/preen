//go:build preentest

package scanner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/startup"
)

type noSigner struct{}

func (noSigner) Bundle(string) (codesig.Facts, error) { return codesig.Facts{}, codesig.ErrBusy }

// Until step C4, the root planner refuses every item of the applications
// module: the root scan only lists. A root plan that holds one of the new items,
// a bundle or a file under /Library, is refused for it, and nothing is accepted.
func TestRootPlanStillRefusesTheApplicationsItems(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	// The folders every Mac has, so that the list of installed apps is complete.
	if err := os.MkdirAll(filepath.Join(sys, "System/Applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(sys, "Applications/Foo.app/Contents/Info.plist")
	if err := os.MkdirAll(filepath.Dir(app), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app, []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.acme.foo</string></dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(sys, "Library/Application Support/com.acme.foo/payload")
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-90 * 24 * time.Hour)
	_ = os.Chtimes(part, old, old)
	_ = os.Chtimes(filepath.Dir(part), old, old)

	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	checker := func() (*paths.RootChecker, error) {
		return paths.NewRootCheckerWith(func(string) (bool, error) { return false, nil })
	}
	person := apps.Subject{Home: home, UID: uint32(os.Getuid()) + 1, GIDs: []uint32{uint32(os.Getgid())}}
	sc := &scanner.RootScanner{Catalogue: cat, Checker: checker, Person: &person, Signer: noSigner{},
		OwnerOK:     func([]string, uint32) bool { return true },
		OtherPerson: func(uint32) bool { return false },
		SystemRows: func(context.Context, startup.Person) (startup.SystemList, error) {
			return startup.SystemList{}, nil
		}}
	sess, err := sc.Scan(context.Background(), []string{"applications"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range sess.Items() {
		if it.Preselected {
			t.Errorf("%s is preselected", it.Path)
		}
		ids = append(ids, it.ID)
	}
	if len(ids) != 2 {
		t.Fatalf("%d items, want the bundle and its support folder: %v", len(ids), sess.Items())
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
	made, err := pl.Make(plan.Request{Session: sess.ID(), Items: ids, Confirmed: map[string]bool{ids[0]: true, ids[1]: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(made.Accepted) != 0 || len(made.Rejected) != 2 {
		t.Fatalf("accepted %+v rejected %+v", made.Accepted, made.Rejected)
	}
	for _, r := range made.Rejected {
		if r.Reason != plan.ReasonPolicy {
			t.Errorf("%s refused as %s (%s), want the policy of the applications module", r.ItemID, r.Reason, r.Detail)
		}
	}
}
