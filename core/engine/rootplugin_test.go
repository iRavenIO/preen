//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

func TestRootEnginePluginScanPlanRunRestore(t *testing.T) {
	w := newRWorld(t, rootYAML)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootCatalogueForTest(cat))
	if w.e, err = NewRoot(); err != nil {
		t.Fatal(err)
	}
	const logical = "/Library/Audio/Plug-Ins/HAL/X.driver"
	w.file(logical[1:]+"/Contents/binary", "x")
	disk := filepath.Join(w.sys, logical)
	ctx := context.Background()
	s := w.scan(scanner.ExtensionsModule)
	id := idOf(t, s, logical)
	it, _ := s.Item(id)
	if it.Blocked != "" || it.Kind != "audio-driver" || it.Preselected {
		t.Fatalf("%+v", it)
	}
	mk := func(items []string, yes bool, removal plan.Removal) (*RootPlan, error) {
		return w.e.Plan(ctx, w.person, plan.Request{Session: s.ID(), Items: items, Confirmed: map[string]bool{id: yes}, Removal: removal})
	}
	rp, err := mk([]string{id}, false, "")
	if err != nil || rp.Items != 0 || rp.Plan.Rejected[0].Reason != plan.ReasonNeedsConfirmation {
		t.Fatalf("no yes: %v %+v", err, rp)
	}
	if rp, err = mk([]string{logical}, true, ""); err == nil && rp.Items != 0 {
		t.Fatal("a path was taken for an id")
	}
	if _, err := mk([]string{id}, true, plan.RemovalDeletePermanently); !errors.Is(err, plan.ErrPermanentAsRoot) {
		t.Fatalf("permanent: %v", err)
	}
	// A dry run moves nothing.
	rp, err = mk([]string{id}, true, "")
	if err != nil || rp.Items != 1 || rp.Plan.Accepted[0].Action != plan.ActionTrash {
		t.Fatalf("%v %+v", err, rp)
	}
	if notes := rp.Plan.Accepted[0].Notes; len(notes) != 3 || notes[1] != plan.NotePluginSound {
		t.Errorf("notes %v", notes)
	}
	if _, err := w.e.Execute(ctx, w.person, rp.Plan.ID, true, nil, nil); err != nil || !there(disk) {
		t.Fatalf("dry run: %v", err)
	}
	// The plug-in changes between the plan and the run.
	rp, err = mk([]string{id}, true, "")
	if err != nil || rp.Items != 1 {
		t.Fatalf("%v %+v", err, rp)
	}
	if err := os.Rename(disk, disk+".old"); err != nil {
		t.Fatal(err)
	}
	w.file(logical[1:]+"/Contents/binary", "other")
	out, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), nil)
	if err != nil || out.Summary.Trashed != 0 || !there(disk) || there(w.trash("X.driver")) {
		t.Fatalf("swapped: %v %+v", err, out.Summary)
	}
	// And the real run of a fresh scan.
	s = w.scan(scanner.ExtensionsModule)
	id = idOf(t, s, logical)
	rp, err = mk([]string{id}, true, "")
	if err != nil || rp.Items != 1 {
		t.Fatalf("%v %+v", err, rp)
	}
	out, err = w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), nil)
	if err != nil || out.Summary.Trashed != 1 || there(disk) || !there(w.trash("X.driver")) || out.Results[0].State != executor.Trashed {
		t.Fatalf("run: %v %+v", err, out)
	}
	if _, err := w.e.Execute(ctx, w.person, rp.Plan.ID, false, w.approval(rp), nil); err == nil {
		t.Error("a plan ran twice")
	}
	moves, err := w.e.Moves(w.person)
	if err != nil || len(moves) != 1 {
		t.Fatalf("%v %+v", err, moves)
	}
	if _, err := w.e.Restore(ctx, w.person, moves[0].ID, RestoreOptions{Confirmed: moves[0].ID}); err != nil || !there(disk) {
		t.Fatalf("restore: %v", err)
	}
	// The ignore list, and a person who is not an administrator.
	if _, err := w.e.Records().AddIgnore("extensions", logical); err != nil {
		t.Fatal(err)
	}
	s = w.scan(scanner.ExtensionsModule)
	id = idOf(t, s, logical)
	if rp, err = mk([]string{id}, true, ""); err != nil || rp.Items != 0 || rp.Plan.Rejected[0].Reason != plan.ReasonIgnored {
		t.Fatalf("ignored: %v %+v", err, rp)
	}
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	if _, err := w.e.Scan(ctx, w.person, []string{scanner.ExtensionsModule}, nil); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("not an administrator: %v", err)
	}
}

func there(p string) bool { _, err := os.Lstat(p); return err == nil }

// The root scan lists what it never removes, each with its reason.
func TestRootEnginePluginsThatAreRefusedAreRows(t *testing.T) {
	w := newRWorld(t, rootYAML)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootCatalogueForTest(cat))
	if w.e, err = NewRoot(); err != nil {
		t.Fatal(err)
	}
	const open, apple, link = "/Library/Internet Plug-Ins/Open.plugin", "/Library/Spotlight/Apple.mdimporter", "/Library/Spotlight/Link.mdimporter"
	w.file(open[1:]+"/Contents/binary", "x")
	w.file(apple[1:]+"/Contents/Info.plist", `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.apple.x</string></dict></plist>`)
	if err := os.Symlink(filepath.Join(w.sys, apple), filepath.Join(w.sys, link)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(w.sys, filepath.Dir(open)), 0o777); err != nil {
		t.Fatal(err)
	}
	s := w.scan(scanner.ExtensionsModule)
	for path, want := range map[string]string{open: "A folder above it can be written by everybody.",
		apple: scanner.BlockedWordsAppleName, link: "It is reached through a link."} {
		id := idOf(t, s, path)
		it, _ := s.Item(id)
		if it.Blocked == "" || it.BlockedBy != want {
			t.Errorf("%s: %q %q", path, it.Blocked, it.BlockedBy)
		}
		rp, err := w.e.Plan(context.Background(), w.person, plan.Request{Session: s.ID(), Items: []string{id}, Confirmed: map[string]bool{id: true}})
		if err == nil && rp.Items != 0 {
			t.Errorf("%s was planned", path)
		}
	}
}
