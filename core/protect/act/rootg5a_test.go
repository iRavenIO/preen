//go:build preentest

package act

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// bundle makes an app folder with an Info.plist (id given) and one program, and
// gives the path of the program.
func (r *rootEnv) bundle(name, id, data string) (bundle, inner string) {
	r.t.Helper()
	bundle = filepath.Join(r.sys, name+".app")
	for _, d := range []string{"Contents/MacOS"} {
		if err := os.MkdirAll(filepath.Join(bundle, d), 0o755); err != nil {
			r.t.Fatal(err)
		}
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string></dict></plist>
`
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		r.t.Fatal(err)
	}
	inner = filepath.Join(bundle, "Contents", "MacOS", "evil")
	if err := os.WriteFile(inner, []byte(data), 0o755); err != nil {
		r.t.Fatal(err)
	}
	return bundle, inner
}

func sumOf(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// rewriteSameShape changes a file's content, keeping its size and times, so only
// a new hash can tell.
func rewriteSameShape(t *testing.T, p, data string) {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != st.Size() {
		t.Fatal("the new content must have the same size")
	}
	if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// T071

func TestRootFindingWithChangedHashIsRefused(t *testing.T) {
	r := newRootEnv(t)
	bundle, inner := r.bundle("Evil", "com.example.evil", "payload-A")
	signalled := false
	defer SetSignalForTest(func(int, unix.Signal) error { signalled = true; return nil })()
	fd := finding("a1", inner, scan.GroupMalware)
	fd.SHA256 = sumOf("payload-A")
	p := r.rootPlan(fd)
	if it := p.Items[0]; it.Refused != "" || it.Target != bundle {
		t.Fatalf("%+v", it)
	}
	// The flagged file changes after the plan, to content of the same size.
	rewriteSameShape(t, inner, "payload-B")
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateRefused || res.Reason != ReasonChanged || len(ops.calls) != 0 || signalled {
		t.Fatalf("%+v %v signalled=%v", res, ops.calls, signalled)
	}
	if !exists(inner) || len(r.quarantined()) != 0 {
		t.Fatal("a file whose content changed was moved")
	}
	// A dry run refuses it too.
	fd.SHA256 = sumOf("payload-B")
	p3 := r.rootPlan(fd)
	rewriteSameShape(t, inner, "payload-C")
	if res := r.execRoot(p3, &fakeOps{}, false)[0]; res.State != StateRefused || res.Reason != ReasonChanged {
		t.Fatalf("dry run: %+v", res)
	}
	// At plan time a hash that is not the scan's is refused as well.
	fd.SHA256 = sumOf("payload-A")
	if it := r.rootPlan(fd).Items[0]; it.Refused != ReasonChanged {
		t.Fatalf("plan: %+v", it)
	}
}

func TestRootFindingHashIsOfTheFlaggedFile(t *testing.T) {
	r := newRootEnv(t)
	bundle, inner := r.bundle("Evil", "com.example.evil", "payload-A")
	fd := finding("a1", inner, scan.GroupMalware)
	fd.SHA256 = sumOf("payload-A")
	p := r.rootPlan(fd)
	it := p.Items[0]
	if it.Refused != "" || it.InnerPath != inner || it.InnerSHA256 != sumOf("payload-A") || it.SHA256 != "" {
		t.Fatalf("%+v", it)
	}
	// Another file of the bundle changes: the bundle is still the one the scan
	// flagged, because the hash is of the flagged file and not of the bundle.
	rewriteSameShape(t, filepath.Join(bundle, "Contents", "Info.plist"), strings.Repeat("x", len(mustRead(t, filepath.Join(bundle, "Contents", "Info.plist")))))
	res := r.execRoot(p, &fakeOps{}, true)[0]
	if res.State != StateDone || exists(bundle) || len(r.quarantined()) != 1 {
		t.Fatalf("%+v", res)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// T072

// preenApp makes a fake Preen app and gives the path of a program in it.
func (r *rootEnv) preenApp() string {
	r.t.Helper()
	_, inner := r.bundle("Preen", "dev.koushamad.preen", "engine")
	return inner
}

func TestStopNeverTouchesTheClientEngineOrPidOne(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	engine := r.preenApp()
	signalled := false
	defer SetSignalForTest(func(int, unix.Signal) error { signalled = true; return nil })()
	cases := map[string]Proc{
		"pid one":      {PID: 1, Path: f},
		"parent":       {PID: os.Getppid(), Path: f},
		"engine":       {PID: 4242, Path: engine},
		"helper":       {PID: 4243, Path: preenHelperPath},
		"own program":  {PID: 4244, Path: mustExe(t)},
		"window shell": {PID: 4245, Path: filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(engine))), "Contents", "MacOS", "Preen")},
	}
	for name, pr := range cases {
		p := r.rootPlan(finding("q-"+strings.ReplaceAll(name, " ", ""), f, scan.GroupMalware))
		p.Items[0].Procs = []Proc{pr}
		p.Digest = digestOf(p)
		defer SetLookupForTest(func(pid int, _ bool) (ProcInfo, error) {
			return ProcInfo{Exists: true, Path: pr.Path}, nil
		})()
		res := r.execRoot(p, &fakeOps{}, true)[0]
		if res.State != StateFailed || res.Reason != ReasonProtected || signalled {
			t.Fatalf("%s: %+v signalled=%v", name, res, signalled)
		}
		if !exists(f) || len(r.quarantined()) != 0 {
			t.Fatalf("%s: the item moved", name)
		}
	}
	// At plan time a finding run by the engine is refused too.
	defer SetLookupForTest(func(pid int, _ bool) (ProcInfo, error) {
		return ProcInfo{Exists: true, Path: engine}, nil
	})()
	fd := finding("z1", f, scan.GroupMalware)
	fd.PIDs = []int{4242}
	if it := r.rootPlan(fd).Items[0]; it.Refused != ReasonProtected || len(it.Procs) != 0 {
		t.Fatalf("%+v", it)
	}
}

func mustExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestStopSkipsProcessesOutsideTheFinding(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	other := filepath.Join(r.sys, "other")
	pr := r.spawnAt(other)
	signalled := false
	defer SetSignalForTest(func(int, unix.Signal) error { signalled = true; return nil })()
	fd := finding("a1", f, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	p := r.rootPlan(fd)
	if it := p.Items[0]; it.Refused != ReasonChanged || len(it.Procs) != 0 {
		t.Fatalf("%+v", it)
	}
	// A plan made by hand that names it is stopped at the run, before any signal.
	p = r.rootPlan(finding("a2", f, scan.GroupMalware))
	p.Items[0].Procs = []Proc{{PID: pr.cmd.Process.Pid, Path: other}}
	p.Digest = digestOf(p)
	res := r.execRoot(p, &fakeOps{}, true)[0]
	if res.State != StateFailed || res.Reason != ReasonChanged || signalled || !pr.alive() || !exists(f) {
		t.Fatalf("%+v signalled=%v", res, signalled)
	}
}

func TestPreenItselfIsRefused(t *testing.T) {
	r := newRootEnv(t)
	bundle, inner := r.bundle("Preen", "dev.koushamad.preen", "engine")
	for _, path := range []string{inner, filepath.Join(bundle, "Contents", "Info.plist")} {
		it := r.rootPlan(finding("a1", path, scan.GroupMalware)).Items[0]
		if it.Refused != ReasonProtected || it.Line != "This is Preen itself." {
			t.Fatalf("%s: %+v", path, it)
		}
	}
	// An app under Preen's id is Preen's too; another app is not.
	_, inner2 := r.bundle("Helper", "dev.koushamad.preen.helper", "x")
	if it := r.rootPlan(finding("a2", inner2, scan.GroupMalware)).Items[0]; it.Line != "This is Preen itself." {
		t.Fatalf("%+v", it)
	}
	_, inner3 := r.bundle("Other", "dev.koushamad.preenx", "y")
	if it := r.rootPlan(finding("a3", inner3, scan.GroupMalware)).Items[0]; it.Refused != "" {
		t.Fatalf("a look-alike id is not Preen: %+v", it)
	}
	if !preenItself(preenHelperPath) || !preenItself(preenHelperPath+"/x") {
		t.Fatal("the installed helper is Preen")
	}
	ops := &fakeOps{}
	r.execRoot(r.rootPlan(finding("a1", inner, scan.GroupMalware)), ops, true)
	if !exists(inner) || len(ops.calls) != 0 {
		t.Fatal("Preen was acted on")
	}
}

// T073

func TestFailedMoveNamesTheStoppedPrograms(t *testing.T) {
	r := newRootEnv(t)
	target := filepath.Join(r.sys, "evild")
	pr := r.spawnAt(target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	p := r.rootPlan(fd)
	if p.Items[0].Refused != "" {
		t.Fatalf("%+v", p.Items[0])
	}
	if err := os.MkdirAll(filepath.Dir(r.rootQ), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.rootQ, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.execRoot(p, &fakeOps{}, true)[0]
	if res.State != StateFailed || res.Line != "Could not move evild. Preen had stopped: evild." {
		t.Fatalf("%+v", res)
	}
	if !pr.ended() || !exists(target) {
		t.Fatal("the program should be stopped and the file still in place")
	}
	// Up to three are named, then the count of the rest.
	ps := []Proc{{Path: "/a/one"}, {Path: "/a/two"}, {Path: "/a/three"}, {Path: "/a/four"}, {Path: "/a/five"}}
	if got := stoppedNames(ps[:3]); got != "one, two, three" {
		t.Fatal(got)
	}
	if got := stoppedNames(ps); got != "one, two, three and 2 more" {
		t.Fatal(got)
	}
}

// T074

func TestRootFindingGoesToQuarantineWithoutExecuteBits(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	bundle, inner := r.bundle("Evil", "com.example.evil", "payload-A")
	fd := finding("b1", inner, scan.GroupMalware)
	fd.SHA256 = sumOf("payload-A")
	res := r.execRoot(r.rootPlan(finding("a1", f, scan.GroupMalware), fd), &fakeOps{}, true)
	for _, x := range res {
		if x.State != StateDone || x.Line != "Moved to Preen's quarantine." || x.Quarantine == "" {
			t.Fatalf("%+v", x)
		}
	}
	if exists(f) || exists(bundle) {
		t.Fatal("the items are still in place")
	}
	if got := mode(t, r.rootQ); got != 0o700 {
		t.Fatalf("the quarantine folder is %o", got)
	}
	if got := mode(t, filepath.Dir(r.rootQ)); got != 0o755 {
		t.Fatalf("the folder above it was changed to %o", got)
	}
	entry := filepath.Join(r.rootQ, res[0].Quarantine)
	if got := mode(t, filepath.Join(entry, slotItem)); got&0o111 != 0 {
		t.Fatalf("execute bits stay: %o", got)
	}
	if got := mode(t, filepath.Join(entry, "record.json")); got&0o077 != 0 {
		t.Fatalf("the record is open: %o", got)
	}
	// Inside the bundle too, and the record says where it came from.
	entry2 := filepath.Join(r.rootQ, res[1].Quarantine)
	if got := mode(t, filepath.Join(entry2, slotItem, "Contents", "MacOS", "evil")); got&0o111 != 0 {
		t.Fatalf("execute bits stay in the bundle: %o", got)
	}
	if rec := mustRead(t, filepath.Join(entry, "record.json")); !strings.Contains(rec, f) {
		t.Fatalf("the record does not say where it came from: %s", rec)
	}
	// The person's own quarantine and the Trash were not used.
	if exists(quarantineRootOf(r.home)) || exists(filepath.Join(r.home, ".Trash")) {
		t.Fatal("the person's quarantine or the Trash was used")
	}
}

func TestFailedQuarantineNeverDeletesOrTrashes(t *testing.T) {
	cases := map[string]func(t *testing.T, r *rootEnv){
		"a file in the way": func(t *testing.T, r *rootEnv) {
			_ = os.MkdirAll(filepath.Dir(r.rootQ), 0o755)
			_ = os.WriteFile(r.rootQ, []byte("x"), 0o600)
		},
		"a link": func(t *testing.T, r *rootEnv) {
			_ = os.MkdirAll(filepath.Dir(r.rootQ), 0o755)
			_ = os.Symlink(r.sys, r.rootQ)
		},
		"another owner": func(t *testing.T, r *rootEnv) {
			_ = os.MkdirAll(r.rootQ, 0o700)
			t.Cleanup(SetUIDForTest(uint32(os.Getuid()) + 1))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRootEnv(t)
			f := r.sysFile("evil", "payload")
			plist := r.daemon("com.x.evild", f)
			fd := finding("a1", f, scan.GroupMalware)
			fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
			p := r.rootPlan(fd)
			setup(t, r)
			ops := &fakeOps{}
			res := r.execRoot(p, ops, true)[0]
			if res.State != StateFailed || res.Quarantine != "" {
				t.Fatalf("%+v", res)
			}
			if mustRead(t, f) != "payload" || !exists(plist) {
				t.Fatal("a failed quarantine changed or removed a file")
			}
			if exists(filepath.Join(r.home, ".Trash")) {
				t.Fatal("a failed quarantine went to the Trash")
			}
			for _, c := range ops.calls {
				if strings.HasPrefix(c, "move") || strings.Contains(c, "delete") {
					t.Fatalf("a move or delete was asked: %v", ops.calls)
				}
			}
		})
	}
	t.Run("another volume", func(t *testing.T) {
		r := newRootEnv(t)
		f := r.sysFile("evil", "payload")
		defer SetVolumeForTest(func(a, b uint64) bool { return false })()
		it := r.rootPlan(finding("a1", f, scan.GroupMalware)).Items[0]
		if it.Refused != ReasonOtherVolume {
			t.Fatalf("%+v", it)
		}
		if mustRead(t, f) != "payload" || exists(r.rootQ) || exists(filepath.Join(r.home, ".Trash")) {
			t.Fatal("it was moved, deleted or trashed")
		}
	})
	t.Run("a dry run says so", func(t *testing.T) {
		r := newRootEnv(t)
		f := r.sysFile("evil", "payload")
		p := r.rootPlan(finding("a1", f, scan.GroupMalware))
		_ = os.MkdirAll(filepath.Dir(r.rootQ), 0o755)
		_ = os.Symlink(r.sys, r.rootQ)
		if res := r.execRoot(p, &fakeOps{}, false)[0]; res.State != StateRefused || res.Reason != ReasonLink {
			t.Fatalf("%+v", res)
		}
	})
}

// T077 (the act side): a job whose identity is not the plan's refuses the item
// before anything is stopped or moved.

func TestRootRunRefusesAChangedJob(t *testing.T) {
	r := newRootEnv(t)
	target := r.sysFile("evild", "payload")
	plist := r.daemon("com.x.evild", target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
	ops := &fakeOps{turnErr: fmt.Errorf("wrapped: %w", ErrChangedSinceScan)}
	for _, apply := range []bool{false, true} {
		res := r.execRoot(r.rootPlan(fd), ops, apply)[0]
		if res.State != StateRefused || res.Reason != ReasonChanged || !errors.Is(ops.turnErr, ErrChangedSinceScan) {
			t.Fatalf("apply=%v %+v", apply, res)
		}
		if !exists(target) || len(r.quarantined()) != 0 {
			t.Fatal("it was moved")
		}
		fd.ID += "x"
	}
}
