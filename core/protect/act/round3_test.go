//go:build preentest

package act

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/protect/scan"
)

// M-a
func TestEdgeAndBraveExtensionsGetTheBrowserCheck(t *testing.T) {
	for _, c := range []struct{ rel, owner, name string }{
		{"Microsoft Edge", "com.microsoft.edgemac", "Microsoft Edge"},
		{"BraveSoftware/Brave-Browser", "com.brave.Browser", "Brave"},
		{"Google/Chrome", "com.google.Chrome", "Google Chrome"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			rel := "Library/Application Support/" + c.rel + "/Default/Extensions/abcdefghijklmnopabcdefghijklmnop"
			e.write(rel+"/1.0_0/manifest.json", 0o644, "{}")
			ext := filepath.Join(e.home, rel)
			fd := finding("e1", ext, scan.GroupAdware)
			var asked []string
			running := true
			defer SetBrowserRunningForTest(func(o string) (bool, error) { asked = append(asked, o); return running, nil })()
			it := e.plan(Options{}, fd).Items[0]
			if it.Refused != ReasonBrowserOpen || it.Line != "Quit "+c.name+" to remove it." || len(asked) == 0 || asked[0] != c.owner {
				t.Fatalf("%+v asked=%v", it, asked)
			}
			running = false
			p := e.plan(Options{}, fd)
			if p.Items[0].Refused != "" {
				t.Fatalf("%+v", p.Items[0])
			}
			running = true
			if r := e.run(p, true)[0]; r.Reason != ReasonBrowserOpen || !exists(ext) {
				t.Fatalf("run: %+v", r)
			}
			// Another folder of the browser is not an extension target: no browser check.
			asked = nil
			other := e.write("Library/Application Support/"+c.rel+"/Default/Preferences", 0o644, "{}")
			e.plan(Options{}, finding("e2", other, scan.GroupAdware))
			if len(asked) != 0 {
				t.Errorf("the check ran for %s", other)
			}
		})
	}
}

// S-a
func TestAStrandedObjectKeepsItsEntryAndRecord(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	p := e.plan(Options{}, finding("sa", f, scan.GroupMalware))
	defer SetBeforeRenameForTest(func(path string) {
		os.Rename(path, path+".orig")
		os.WriteFile(path, []byte("swapped"), 0o755)
	})()
	defer SetAfterRenameForTest(func(path string) { os.WriteFile(path, []byte("recreated"), 0o644) })()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonStranded || r.Quarantine == "" {
		t.Fatalf("%+v", r)
	}
	es := e.entries()
	if len(es) != 1 || es[0].Damaged != "" || es[0].ID != r.Quarantine {
		t.Fatalf("entries = %+v", es)
	}
	slot := filepath.Join(quarantineRootOf(e.home), r.Quarantine, slotItem)
	if b, _ := os.ReadFile(slot); string(b) != "swapped" {
		t.Fatalf("slot holds %q", b)
	}
	if mode(t, slot) != 0o755 || hasAttr(slot) {
		t.Error("the stranded object was stripped or marked")
	}
	rec, err := func() (Record, error) {
		fd, err := openAbs(filepath.Join(quarantineRootOf(e.home), r.Quarantine))
		if err != nil {
			return Record{}, err
		}
		defer closeFd(fd)
		return readRecord(fd)
	}()
	if err != nil || len(rec.Parts) != 1 || rec.Parts[0].Note == "" {
		t.Fatalf("record: %+v %v", rec, err)
	}
	// The name is taken, so Restore says so; once it is free the object goes back.
	if res, _ := Restore(e.home, r.Quarantine, true); res.Done || !strings.Contains(res.Line, "taken") {
		t.Fatalf("%+v", res)
	}
	os.Remove(f)
	if res, _ := Restore(e.home, r.Quarantine, true); !res.Done {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(f); string(b) != "swapped" {
		t.Fatal("not restored")
	}
}

// S-b
func TestListShowsThePlaceOfAPlistOnlyEntry(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("sb", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	one := 1
	if _, err := Execute(context.Background(), e.plan(Options{Delete: true}, fd), RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one}); err != nil {
		t.Fatal(err)
	}
	es := e.entries()
	if len(es) != 1 || es[0].Path != pl {
		t.Fatalf("%+v", es)
	}
}

// Nit 2, 3
func TestKeepRefusalsHavePlainLines(t *testing.T) {
	e := newEnv(t)
	f := scan.Finding{ID: "kn", Path: "/tmp/x\ny", Group: scan.GroupMalware, SHA256: strings.Repeat("ab", 32)}
	r := e.run(e.plan(Options{Keeps: []string{"kn"}}, f), true)[0]
	if r.State != StateFailed || !strings.HasPrefix(r.Line, "Preen cannot keep it") {
		t.Fatalf("%+v", r)
	}
	file := e.write("Downloads/unreadable", 0o644, "x")
	h := scan.Finding{ID: "kh", Path: file, Group: scan.GroupMalware, Key: "k1:abc"}
	it := e.plan(Options{Keeps: []string{"kh"}}, h).Items[0]
	if it.Refused != ReasonNoHash || it.Line != "Preen could not read it, so it cannot be kept by content." {
		t.Fatalf("%+v", it)
	}
}

// Nit 4
func TestAStartupPlistIsNeverDeletedWhateverTheCase(t *testing.T) {
	e := newEnv(t)
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	alt := strings.Replace(pl, "Library/LaunchAgents", "library/launchagents", 1)
	if _, err := os.Lstat(alt); err != nil {
		t.Skip("a case-sensitive volume")
	}
	it := e.plan(Options{Delete: true}, finding("c1", alt, scan.GroupMalware)).Items[0]
	if it.Choice != Quarantine {
		t.Fatalf("%+v", it)
	}
}

// Nit 5
func TestRestoreOfAnExtensionWaitsForTheBrowser(t *testing.T) {
	e := newEnv(t)
	rel := "Library/Application Support/Microsoft Edge/Default/Extensions/abcdefghijklmnopabcdefghijklmnop"
	e.write(rel+"/1.0_0/manifest.json", 0o644, "{}")
	ext := filepath.Join(e.home, rel)
	e.run(e.plan(Options{}, finding("r5", ext, scan.GroupAdware)), true)
	id := e.entries()[0].ID
	running := true
	defer SetBrowserRunningForTest(func(string) (bool, error) { return running, nil })()
	res, _ := Restore(e.home, id, true)
	if res.Done || !strings.Contains(res.Line, "Quit Microsoft Edge to put it back") || exists(ext) {
		t.Fatalf("%+v", res)
	}
	running = false
	if res, _ = Restore(e.home, id, true); !res.Done || !exists(ext) {
		t.Fatalf("%+v", res)
	}
}
