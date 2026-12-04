//go:build preentest

package act

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/protect/ignore"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/records"
)

func (e *env) editRecord(id string, f func(*Record)) {
	e.t.Helper()
	p := filepath.Join(quarantineRootOf(e.home), id, recordName)
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	var r Record
	if err := json.Unmarshal(b, &r); err != nil {
		e.t.Fatal(err)
	}
	f(&r)
	b, _ = json.Marshal(r)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) actions() map[string][]records.Record {
	out := map[string][]records.Record{}
	for _, l := range e.logged() {
		out[l.Action] = append(out[l.Action], l)
	}
	return out
}

// M1
func TestAPlainFolderNamedAppIsNotABundle(t *testing.T) {
	e := newEnv(t)
	f := e.write("Code/todo.app/node_modules/evil.js", 0o644, "x")
	e.write("Code/todo.app/README", 0o644, "mine")
	it := e.plan(Options{}, finding("b1", f, scan.GroupMalware)).Items[0]
	if it.Target != f {
		t.Fatalf("target = %s", it.Target)
	}
	e.run(e.plan(Options{}, finding("b1", f, scan.GroupMalware)), true)
	if !exists(filepath.Join(e.home, "Code/todo.app/README")) {
		t.Fatal("the project folder moved with it")
	}
	// Contents exists but holds no Info.plist.
	g := e.write("Code/two.app/Contents/x.js", 0o644, "x")
	if it := e.plan(Options{}, finding("b2", g, scan.GroupMalware)).Items[0]; it.Target != g {
		t.Fatalf("no Info.plist: %s", it.Target)
	}
	// Info.plist is a link.
	h := e.write("Code/three.app/Contents/x.js", 0o644, "x")
	if err := os.Symlink(g, filepath.Join(e.home, "Code/three.app/Contents/Info.plist")); err != nil {
		t.Fatal(err)
	}
	if it := e.plan(Options{}, finding("b3", h, scan.GroupMalware)).Items[0]; it.Target != h {
		t.Fatalf("linked Info.plist: %s", it.Target)
	}
	// A real bundle, but the finding is not under Contents.
	e.write("Code/four.app/Contents/Info.plist", 0o644, "<plist/>")
	k := e.write("Code/four.app/Other/x.js", 0o644, "x")
	if it := e.plan(Options{}, finding("b4", k, scan.GroupMalware)).Items[0]; it.Target != k {
		t.Fatalf("outside Contents: %s", it.Target)
	}
}

// M2
func TestDeleteRefusesATargetWithAPartThatCannotBeRemoved(t *testing.T) {
	e := newEnv(t)
	app := filepath.Join(e.home, "Downloads/Bad.app")
	e.write("Downloads/Bad.app/Contents/Info.plist", 0o644, "<plist/>")
	main := e.write("Downloads/Bad.app/Contents/MacOS/bad", 0o755, "payload")
	locked := e.write("Downloads/Bad.app/Contents/Resources/locked", 0o644, "x")
	if err := unix.Chflags(locked, unix.UF_IMMUTABLE); err != nil {
		t.Skip("cannot set uchg here: ", err)
	}
	t.Cleanup(func() { unix.Chflags(locked, 0) })
	p := e.plan(Options{Delete: true}, finding("r1", main, scan.GroupMalware))
	if p.Items[0].Refused != ReasonNotRemovable {
		t.Fatalf("%+v", p.Items[0])
	}
	if n, _ := p.DeleteCount(); n != 0 {
		t.Fatal("the confirmation would count it")
	}
	// At run time: the plan was fine, the flag came later. Nothing is switched off.
	unix.Chflags(locked, 0)
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("r2", main, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	called := false
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { called = true; return true, "" })()
	p = e.plan(Options{Delete: true}, fd)
	if p.Items[0].Refused != "" {
		t.Fatalf("%+v", p.Items[0])
	}
	if err := unix.Chflags(locked, unix.UF_IMMUTABLE); err != nil {
		t.Fatal(err)
	}
	one := 1
	rs, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one})
	if err != nil || rs[0].Reason != ReasonNotRemovable || called {
		t.Fatalf("%+v %v called=%v", rs, err, called)
	}
	if !exists(app) || !exists(main) || !exists(pl) {
		t.Fatal("something was removed")
	}
}

// M3
func TestRestoreDoesNotTrustTheRecord(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	e.run(e.plan(Options{}, finding("m1", f, scan.GroupMalware)), true)
	id := e.entries()[0].ID
	la := filepath.Join(e.home, "Library/LaunchAgents")
	os.MkdirAll(la, 0o755)
	st, _ := os.Stat(la)
	_ = st
	craft := func(fn func(p *Part)) {
		e.editRecord(id, func(r *Record) { fn(&r.Parts[0]) })
	}
	// Shown one place, written to another.
	craft(func(p *Part) { p.Parent, p.Name = la, "evil.plist" })
	res, _ := Restore(e.home, id, true)
	if res.Done || res.Reason == "" || exists(filepath.Join(la, "evil.plist")) {
		t.Fatalf("%+v", res)
	}
	// A folder outside the home.
	craft(func(p *Part) {
		p.Parent, p.Name, p.Original = filepath.Dir(e.home), "evil", filepath.Join(filepath.Dir(e.home), "evil")
	})
	if res, _ = Restore(e.home, id, true); res.Done || res.Reason != string(ReasonNeedsHelper) {
		t.Fatalf("outside: %+v", res)
	}
	// Preen's own quarantine.
	q := quarantineRootOf(e.home)
	craft(func(p *Part) { p.Parent, p.Name, p.Original = q, "evil", filepath.Join(q, "evil") })
	if res, _ = Restore(e.home, id, true); res.Done || res.Reason != string(ReasonProtected) {
		t.Fatalf("quarantine: %+v", res)
	}
	// A protected place.
	ssh := filepath.Join(e.home, ".ssh")
	craft(func(p *Part) { p.Parent, p.Name, p.Original = ssh, "evil", filepath.Join(ssh, "evil") })
	if res, _ = Restore(e.home, id, true); res.Done || res.Reason != string(ReasonProtected) {
		t.Fatalf("protected: %+v", res)
	}
	// Another volume.
	dl := filepath.Join(e.home, "Downloads")
	craft(func(p *Part) { p.Parent, p.Name, p.Original = dl, "evil", filepath.Join(dl, "evil") })
	restore := SetVolumeForTest(func(a, b uint64) bool { return false })
	if res, _ = Restore(e.home, id, true); res.Done || res.Reason != string(ReasonOtherVolume) {
		t.Fatalf("volume: %+v", res)
	}
	restore()
	// The list and the dry run show the place that would be written.
	craft(func(p *Part) { p.Original = "/somewhere/else" })
	if es := e.entries(); es[0].Path != filepath.Join(dl, "evil") {
		t.Fatalf("list shows %s", es[0].Path)
	}
	if res, _ = Restore(e.home, id, false); res.Done || res.Reason != string(ReasonChanged) {
		t.Fatalf("original mismatch: %+v", res)
	}
	if exists(filepath.Join(dl, "evil")) || len(e.entries()) != 1 {
		t.Fatal("something moved")
	}
}

// S1
func TestAFileSwappedBeforeTheRenameIsPutBack(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	p := e.plan(Options{}, finding("w1", f, scan.GroupMalware))
	defer SetBeforeRenameForTest(func(path string) {
		os.Rename(path, path+".orig")
		os.WriteFile(path, []byte("swapped"), 0o755)
	})()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonChanged {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(f); string(b) != "swapped" {
		t.Fatal("the swapped file is not back")
	}
	if len(e.entries()) != 0 {
		t.Fatal("an entry is left")
	}
}

// S3
func TestABrowserExtensionFolderMayBeActedOn(t *testing.T) {
	e := newEnv(t)
	ext := e.home + "/Library/Application Support/Google/Chrome/Default/Extensions/abcdefghijklmnopabcdefghijklmnop"
	e.write("Library/Application Support/Google/Chrome/Default/Extensions/abcdefghijklmnopabcdefghijklmnop/1.0_0/manifest.json", 0o644, "{}")
	fd := finding("x1", ext, scan.GroupAdware)
	p := e.plan(Options{}, fd)
	if p.Items[0].Refused != "" || p.Items[0].Browser != "com.google.Chrome" {
		t.Fatalf("%+v", p.Items[0])
	}
	// Nothing else of the browser folder is allowed.
	for _, rel := range []string{"Library/Application Support/Google/Chrome/Default/Cookies",
		"Library/Application Support/Google/Chrome/Default/Extensions/abcdefghijklmnopabcdefghijklmnop/1.0_0/manifest.json",
		"Library/Application Support/Firefox/Profiles/p.default/logins.json"} {
		f := e.write(rel, 0o644, "x")
		if it := e.plan(Options{}, finding("x2", f, scan.GroupAdware)).Items[0]; it.Refused != ReasonProtected && it.Target == f {
			t.Errorf("%s: %+v", rel, it)
		}
	}
	running := true
	defer SetBrowserRunningForTest(func(string) (bool, error) { return running, nil })()
	it := e.plan(Options{}, fd).Items[0]
	if it.Refused != ReasonBrowserOpen || it.Line != "Quit Google Chrome to remove it." {
		t.Fatalf("%+v", it)
	}
	// It starts after the plan was made.
	running = false
	p = e.plan(Options{}, fd)
	running = true
	if r := e.run(p, true)[0]; r.Reason != ReasonBrowserOpen || !exists(ext) {
		t.Fatalf("%+v", r)
	}
	running = false
	p = e.plan(Options{}, fd)
	if r := e.run(p, true)[0]; r.State != StateDone || exists(ext) {
		t.Fatalf("%+v", r)
	}
	if res, _ := Restore(e.home, e.entries()[0].ID, true); !res.Done || !exists(ext) {
		t.Fatalf("restore: %+v", res)
	}
}

func TestAFirefoxXpiMayBeActedOn(t *testing.T) {
	e := newEnv(t)
	x := e.write("Library/Application Support/Firefox/Profiles/p.default/extensions/evil@x.xpi", 0o644, "zip")
	it := e.plan(Options{}, finding("x3", x, scan.GroupAdware)).Items[0]
	if it.Refused != "" || it.Browser != "org.mozilla.firefox" {
		t.Fatalf("%+v", it)
	}
}

// S4
func TestDeleteSendsTheAgentPlistToItsOwnEntry(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("a1", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	p := e.plan(Options{Delete: true}, fd)
	one := 1
	rs, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one})
	if err != nil || rs[0].State != StateDone {
		t.Fatalf("%+v %v", rs, err)
	}
	if exists(f) || exists(pl) {
		t.Fatal("the file or the plist is still there")
	}
	es := e.entries()
	if len(es) != 1 || !exists(filepath.Join(quarantineRootOf(e.home), es[0].ID, slotAgent)) {
		t.Fatalf("entries = %+v", es)
	}
	if res, _ := Restore(e.home, es[0].ID, true); !res.Done || !exists(pl) {
		t.Fatalf("%+v", res)
	}
	// A finding that is the plist itself is never deleted.
	p = e.plan(Options{Delete: true}, finding("a2", pl, scan.GroupMalware))
	if it := p.Items[0]; it.Choice != Quarantine || it.Note == "" {
		t.Fatalf("%+v", it)
	}
	if n, _ := p.DeleteCount(); n != 0 {
		t.Fatal("counted as a delete")
	}
}

// S5
func TestAPartlyRestoredEntryKeepsOnlyWhatIsLeft(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("p1", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	e.run(e.plan(Options{}, fd), true)
	id := e.entries()[0].ID
	os.WriteFile(pl, []byte("taken"), 0o644)
	res, _ := Restore(e.home, id, true)
	if !res.Done || res.Reason != string(ReasonPartly) || !strings.Contains(res.Line, "Partly restored") || !strings.Contains(res.Line, "stays switched off") {
		t.Fatalf("%+v", res)
	}
	if !exists(f) || len(res.Left) != 1 {
		t.Fatalf("%+v", res)
	}
	os.Remove(pl)
	res, _ = Restore(e.home, id, true)
	if !res.Done || res.Reason != "" || !exists(pl) || len(e.entries()) != 0 {
		t.Fatalf("second: %+v", res)
	}
}

// S6
func TestEveryStepIsInTheRunLog(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "sleep")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("l1", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	nf := scan.Finding{ID: "l2", NoFile: true, Group: scan.GroupAdware, RuleID: "r9"}
	rs := e.run(e.plan(Options{}, fd, nf), true)
	if rs[0].State != StateDone || rs[1].State != StateRefused {
		t.Fatalf("%+v", rs)
	}
	a := e.actions()
	for _, k := range []string{"turn-off", "stop", "quarantine", "refuse"} {
		if len(a[k]) == 0 {
			t.Errorf("no %q line; have %v", k, a)
		}
	}
	if a["refuse"][0].Reason != string(ReasonNoFile) {
		t.Errorf("refusal reason = %q", a["refuse"][0].Reason)
	}
	if a["quarantine"][0].State != records.Quarantined {
		t.Errorf("state = %q", a["quarantine"][0].State)
	}
	// Order: turn-off before stop before quarantine.
	var order []string
	for _, l := range e.logged() {
		if l.Action == "turn-off" || l.Action == "stop" || l.Action == "quarantine" {
			order = append(order, l.Action)
		}
	}
	if strings.Join(order, ",") != "turn-off,stop,quarantine" {
		t.Errorf("order = %v", order)
	}
}

// 6a, S8
func TestKeepByKeyForAFindingWithNoFile(t *testing.T) {
	e := newEnv(t)
	nf := scan.Finding{ID: "k1", NoFile: true, Group: scan.GroupAdware, RuleID: "r9", Key: "r9|firefox|p|ext@x"}
	p := e.plan(Options{Keeps: []string{"k1"}}, nf)
	if p.Items[0].Refused != "" {
		t.Fatalf("%+v", p.Items[0])
	}
	if r := e.run(p, true)[0]; r.State != StateDone {
		t.Fatalf("%+v", r)
	}
	st, _ := ignore.OpenAt(e.home)
	m, err := st.Matcher()
	if err != nil || !m.HasKey(nf.Key) || m.HasKey("other") {
		t.Fatalf("matcher: %v", err)
	}
	// Without a key it cannot be kept, and the line is not about hashes only.
	bad := scan.Finding{ID: "k2", NoFile: true, Group: scan.GroupAdware}
	if it := e.plan(Options{Keeps: []string{"k2"}}, bad).Items[0]; it.Refused != ReasonNoFile {
		t.Fatalf("%+v", it)
	}
	// A folder with no hash and no key: its own reason and line.
	dir := e.write("Downloads/x/f", 0o644, "x")
	nh := scan.Finding{ID: "k3", Path: filepath.Dir(dir), Group: scan.GroupAdware}
	it := e.plan(Options{Keeps: []string{"k3"}}, nh).Items[0]
	if it.Refused != ReasonNoHash || strings.Contains(it.Line, "Firefox") {
		t.Fatalf("%+v", it)
	}
	// A folder with a key is kept by it.
	nh.Key = "r|x"
	if it := e.plan(Options{Keeps: []string{"k3"}}, nh).Items[0]; it.Refused != "" || it.FindingSHA256 != "" {
		t.Fatalf("%+v", it)
	}
}

// nits
func TestALargeQuarantineAttributeIsKeptAndEveryFileIsMarked(t *testing.T) {
	e := newEnv(t)
	e.write("Downloads/Bad.app/Contents/Info.plist", 0o644, "<plist/>")
	main := e.write("Downloads/Bad.app/Contents/MacOS/bad", 0o755, "payload")
	exo := e.write("Downloads/Bad.app/Contents/MacOS/exo", 0o111, "x")
	suid := e.write("Downloads/Bad.app/Contents/MacOS/suid", 0o755, "x")
	if err := os.Chmod(suid, 0o4755); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, 600)
	for i := range big {
		big[i] = 'a'
	}
	if err := unix.Setxattr(main, quarantineAttr, big, 0); err != nil {
		t.Skip("no large xattr here: ", err)
	}
	r := e.run(e.plan(Options{}, finding("n1", main, scan.GroupMalware)), true)[0]
	if r.State != StateDone || r.Reason != "" {
		t.Fatalf("%+v", r)
	}
	item := filepath.Join(quarantineRootOf(e.home), e.entries()[0].ID, slotItem)
	if n, _ := unix.Getxattr(filepath.Join(item, "Contents/MacOS/bad"), quarantineAttr, nil); n != 600 {
		t.Errorf("the attribute is %d bytes, want 600", n)
	}
	if !hasAttr(filepath.Join(item, "Contents/Info.plist")) {
		t.Error("a file inside is not marked")
	}
	rb, _ := os.ReadFile(filepath.Join(filepath.Dir(item), recordName))
	var rec Record
	if json.Unmarshal(rb, &rec) != nil || len(rec.Parts[0].Marked) != 3 {
		t.Errorf("marked = %v", rec.Parts[0].Marked)
	}
	if m := mode(t, filepath.Join(item, "Contents/MacOS/exo")); m != 0 {
		t.Errorf("exec-only file has %o", m)
	}
	if st, _ := os.Lstat(filepath.Join(item, "Contents/MacOS/suid")); st.Mode()&os.ModeSetuid != 0 || st.Mode().Perm()&0o111 != 0 {
		t.Errorf("suid file has %v", st.Mode())
	}
	if res, _ := Restore(e.home, e.entries()[0].ID, true); !res.Done {
		t.Fatalf("%+v", res)
	}
	if m := mode(t, exo); m != 0o111 {
		t.Errorf("exec-only file back as %o", m)
	}
	if st, _ := os.Lstat(suid); st.Mode()&os.ModeSetuid != 0 || st.Mode().Perm() != 0o755 {
		t.Errorf("suid restored as %v: setuid must never come back", st.Mode())
	}
	if n, _ := unix.Getxattr(main, quarantineAttr, nil); n != 600 {
		t.Errorf("the old attribute is %d bytes after restore", n)
	}
	if hasAttr(suid) || hasAttr(filepath.Join(e.home, "Downloads/Bad.app/Contents/Info.plist")) {
		t.Error("a mark of Preen stayed on a restored file")
	}
}

func TestACraftedRecordCannotSetTheSetuidBit(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	e.run(e.plan(Options{}, finding("n2", f, scan.GroupMalware)), true)
	id := e.entries()[0].ID
	e.editRecord(id, func(r *Record) { r.Parts[0].Modes = []ModeChange{{Rel: b64(""), Old: 0o4755}} })
	if res, _ := Restore(e.home, id, true); !res.Done {
		t.Fatalf("%+v", res)
	}
	if st, _ := os.Lstat(f); st.Mode()&os.ModeSetuid != 0 {
		t.Fatal("setuid came back")
	}
}

func TestTheQuarantinePrefixIsComparedWithoutCase(t *testing.T) {
	e := newEnv(t)
	q := quarantineRootOf(e.home)
	os.MkdirAll(q, 0o700)
	in := filepath.Join(q, "f")
	os.WriteFile(in, []byte("x"), 0o644)
	other := strings.Replace(in, "Library/Application Support/Preen", "LIBRARY/application support/PREEN", 1)
	if _, err := os.Lstat(other); err != nil {
		t.Skip("a case-sensitive volume")
	}
	if it := e.plan(Options{}, finding("n3", other, scan.GroupMalware)).Items[0]; it.Refused != ReasonProtected {
		t.Fatalf("%+v", it)
	}
}
