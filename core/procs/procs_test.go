package procs

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const marker = "PREEN_PROCS_TEST_SLEEP"

// ready is what a helper process writes once it runs.
const ready = "ready\n"

func TestMain(m *testing.M) {
	if tableHelper() {
		return
	}
	if os.Getenv(marker) != "" {
		// The line is written by the helper's own code, so it comes only after
		// the system has finished checking the new executable and let it run.
		os.Stdout.WriteString(ready)
		time.Sleep(10 * time.Minute)
		return
	}
	os.Exit(m.Run())
}

func randID(t *testing.T) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test.preen.fakeowner." + hex.EncodeToString(b)
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func writePlist(t *testing.T, dir, id string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "Info.plist")
	body := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleName</key><string>Fake</string>
</dict></plist>`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// start runs exe as a sleeper and registers cleanup.
func start(t *testing.T, exe string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), marker+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	// Wait until the helper itself runs. While the system still checks a new
	// executable, the process is listed but can be ended by that check when a
	// test renames or removes its files, which looks like a process that is
	// not matched.
	got := make([]byte, len(ready))
	if _, err := io.ReadFull(out, got); err != nil || string(got) != ready {
		t.Fatalf("helper did not start: %q, %v", got, err)
	}
	return cmd
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func resolved(t *testing.T, p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustRunning(t *testing.T, owner string) bool {
	t.Helper()
	ok, _, err := Running([]string{owner})
	// Other processes on a busy machine may be unreadable; that is not
	// what these tests check.
	if err != nil && err != ErrIncomplete {
		t.Fatalf("Running(%q): %v", owner, err)
	}
	return ok
}

func TestFakeApp(t *testing.T) {
	root := resolved(t, t.TempDir())
	id := randID(t)
	app := filepath.Join(root, "Fake.app")
	writePlist(t, filepath.Join(app, "Contents"), id)
	exe := filepath.Join(app, "Contents", "MacOS", "fake")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyFile(t, self, exe)

	cmd := start(t, exe)
	waitFor(t, "fake app in snapshot", func() bool { return mustRunning(t, id) })

	if !mustRunning(t, exe) {
		t.Error("path owner not matched")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if !mustRunning(t, link) {
		t.Error("symlinked path owner not matched")
	}
	if !mustRunning(t, "TEST.preen.FAKEOWNER."+id[len("test.preen.fakeowner."):]) {
		t.Error("bundle id match is not case-insensitive")
	}
	if mustRunning(t, "test.preen.other") {
		t.Error("different bundle id matched")
	}
	if ok, _, err := Running([]string{"fake"}); ok || err == nil || err == ErrIncomplete {
		t.Errorf("process name alone: ok=%v err=%v, want false and an error", ok, err)
	}
	ok, who, err := Running([]string{"test.preen.other", id})
	if err != nil || !ok || who != id {
		t.Errorf("Running = %v %q %v, want true %q", ok, who, err, id)
	}

	cmd.Process.Kill()
	cmd.Wait()
	waitFor(t, "fake app to leave snapshot", func() bool { return !mustRunning(t, id) })
	if mustRunning(t, exe) {
		t.Error("path owner still matched after exit")
	}
}

func TestNestedHelper(t *testing.T) {
	root := resolved(t, t.TempDir())
	outer, inner := randID(t), randID(t)
	app := filepath.Join(root, "Fake.app")
	writePlist(t, filepath.Join(app, "Contents"), outer)
	helper := filepath.Join(app, "Contents", "Frameworks", "Helper.app")
	writePlist(t, filepath.Join(helper, "Contents"), inner)
	exe := filepath.Join(helper, "Contents", "MacOS", "helper")
	self, _ := os.Executable()
	copyFile(t, self, exe)
	start(t, exe)

	waitFor(t, "helper in snapshot", func() bool { return mustRunning(t, inner) })
	if !mustRunning(t, outer) {
		t.Error("enclosing app id not matched")
	}
}

func TestBinaryPlist(t *testing.T) {
	root := resolved(t, t.TempDir())
	id := randID(t)
	app := filepath.Join(root, "Bin.app")
	plist := writePlist(t, filepath.Join(app, "Contents"), id)
	if out, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", plist).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v: %s", err, out)
	}
	head, _ := os.ReadFile(plist)
	if len(head) < 6 || string(head[:6]) != "bplist" {
		t.Fatal("plist was not converted to binary")
	}
	exe := filepath.Join(app, "Contents", "MacOS", "bin")
	self, _ := os.Executable()
	copyFile(t, self, exe)
	start(t, exe)

	waitFor(t, "binary plist app", func() bool { return mustRunning(t, id) })
}

func TestInvalidOwner(t *testing.T) {
	for _, o := range []string{"Chrome", "relative/path", "", "bad id.x", "a..", ".a"} {
		if _, _, err := Running([]string{o}); err == nil {
			t.Errorf("owner %q: want an error", o)
		}
	}
	if ok, _, err := Running(nil); ok || err != nil {
		t.Errorf("empty owners: ok=%v err=%v", ok, err)
	}
}

func TestSnapshotHasSelf(t *testing.T) {
	snap, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	want := resolved(t, self)
	for _, p := range snap.Procs {
		if p.PID == os.Getpid() {
			if resolved(t, p.Exe) != want {
				t.Errorf("Exe = %q, want %q", p.Exe, want)
			}
			return
		}
	}
	t.Error("test process not in snapshot")
}

func TestIncomplete(t *testing.T) {
	s := NewSet(Snap{Procs: []Process{{PID: 1, Exe: "/x/y", BundleIDs: []string{"test.preen.a"}}}, Unreadable: 1})
	if ok, _, err := s.Running([]string{"test.preen.b"}); ok || err != ErrIncomplete {
		t.Errorf("no match: ok=%v err=%v, want false ErrIncomplete", ok, err)
	}
	if ok, who, err := s.Running([]string{"test.preen.b", "test.preen.a"}); !ok || who != "test.preen.a" || err != nil {
		t.Errorf("match: ok=%v who=%q err=%v, want true nil", ok, who, err)
	}
	if ok, _, err := s.Running(nil); ok || err != nil {
		t.Errorf("empty owners: ok=%v err=%v", ok, err)
	}
}

func TestSetRejectsInvalidOwner(t *testing.T) {
	s := NewSet(Snap{})
	if _, _, err := s.Running([]string{"Chrome"}); err == nil {
		t.Error("want an error for a bare name")
	}
}

func TestDeletedExecutable(t *testing.T) {
	root := resolved(t, t.TempDir())
	id := randID(t)
	app := filepath.Join(root, "Gone.app")
	writePlist(t, filepath.Join(app, "Contents"), id)
	exe := filepath.Join(app, "Contents", "MacOS", "gone")
	self, _ := os.Executable()
	copyFile(t, self, exe)
	start(t, exe)
	waitFor(t, "app in snapshot", func() bool { return mustRunning(t, exe) })

	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if !mustRunning(t, exe) {
		t.Error("deleted executable not matched by path")
	}
}

func TestReplacedBundle(t *testing.T) {
	root := resolved(t, t.TempDir())
	id := randID(t)
	app := filepath.Join(root, "Swap.app")
	writePlist(t, filepath.Join(app, "Contents"), id)
	exe := filepath.Join(app, "Contents", "MacOS", "swap")
	self, _ := os.Executable()
	copyFile(t, self, exe)
	start(t, exe)
	waitFor(t, "app in snapshot", func() bool { return mustRunning(t, id) })

	if err := os.Rename(app, filepath.Join(root, "Old.app")); err != nil {
		t.Fatal(err)
	}
	writePlist(t, filepath.Join(app, "Contents"), id)
	copyFile(t, self, exe)
	if !mustRunning(t, exe) {
		t.Error("replaced bundle not matched by path")
	}
	if !mustRunning(t, id) {
		t.Error("replaced bundle not matched by id")
	}
}

func TestName(t *testing.T) {
	s := NewSet(Snap{Procs: []Process{
		{PID: 1, Exe: "/Applications/Firefox.app/Contents/MacOS/firefox", BundleIDs: []string{"org.mozilla.firefox"}},
		{PID: 2, Exe: "/Applications/Big.app/Contents/Frameworks/Helper.app/Contents/MacOS/helper",
			BundleIDs: []string{"com.example.helper", "com.example.big"}},
		{PID: 3, Exe: "/usr/local/bin/plain-tool"},
	}})
	for _, tt := range []struct{ owner, want string }{
		{"org.mozilla.firefox", "Firefox"},
		{"ORG.Mozilla.Firefox", "Firefox"},
		{"/Applications/Firefox.app/Contents/MacOS/firefox", "Firefox"},
		{"com.example.helper", "Big"}, // the outermost .app wins
		{"/usr/local/bin/plain-tool", "plain-tool"},
		{"com.example.notrunning", "com.example.notrunning"},
		{"/not/running", "/not/running"},
	} {
		if got := s.Name(tt.owner); got != tt.want {
			t.Errorf("Name(%q) = %q, want %q", tt.owner, got, tt.want)
		}
	}
	ok, who, err := s.Running([]string{"org.mozilla.firefox"})
	if err != nil || !ok || who != "org.mozilla.firefox" {
		t.Errorf("Running changed: %v %q %v", ok, who, err)
	}
}

func TestDisplayName(t *testing.T) {
	for exe, want := range map[string]string{
		"/Applications/Firefox.app/Contents/MacOS/firefox": "Firefox",
		"/Applications/X.APP/Contents/MacOS/x":             "X",
		"/usr/bin/tool":                                    "tool",
		"/a/.app/b":                                        "b", // ".app" alone is no bundle name
		"":                                                 "",
	} {
		if got := displayName(exe); got != want {
			t.Errorf("displayName(%q) = %q, want %q", exe, got, want)
		}
	}
}
