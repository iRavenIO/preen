//go:build preentest

package act

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// rootEnv is a fake root world: a home, a system folder outside it and a launch
// folder, all under the test's own temporary folder.
type rootEnv struct {
	*env
	base, sys, daemons string
	// rootQ is the helper's quarantine of this world.
	rootQ string
}

func newRootEnv(t *testing.T) *rootEnv {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	r := &rootEnv{env: e, base: base, sys: filepath.Join(base, "sys"), daemons: filepath.Join(base, "LaunchDaemons"),
		rootQ: filepath.Join(base, "Library", "Application Support", "Preen", "Quarantine")}
	for _, d := range []string{r.sys, r.daemons, filepath.Dir(filepath.Dir(r.rootQ))} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(SetRootCheckForTest(func(string) paths.RootVerdict { return paths.RootVerdict{Allowed: true} }))
	t.Cleanup(SetStarterDirsForTest([]string{r.daemons}))
	t.Cleanup(SetRootQuarantineForTest(func() string { return r.rootQ }))
	return r
}

func (r *rootEnv) sysFile(name, data string) string {
	r.t.Helper()
	p := filepath.Join(r.sys, name)
	if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rootEnv) daemon(label, program string) string {
	r.t.Helper()
	p := filepath.Join(r.daemons, label+".plist")
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>%s</string><key>Program</key><string>%s</string></dict></plist>
`, label, program)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *rootEnv) rootPlan(fs ...scan.Finding) *Plan {
	r.t.Helper()
	var ids []string
	for i, f := range fs {
		ids = append(ids, f.ID)
		// The helper's stand-in hash becomes the file's real one, as a scan gives it.
		if f.SHA256 == strings.Repeat("ab", 32) {
			if st, err := os.Lstat(f.Path); err == nil && st.Mode().IsRegular() {
				if data, err := os.ReadFile(f.Path); err == nil {
					sum := sha256.Sum256(data)
					fs[i].SHA256 = hex.EncodeToString(sum[:])
				}
			}
		}
	}
	p, err := BuildRootPlan(scan.Result{Findings: fs}, RootOptions{Home: r.home, PersonUID: uint32(os.Getuid()), Picks: ids})
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

// fakeOps records what a run asked of root.
type fakeOps struct {
	mu      sync.Mutex
	calls   []string
	order   *[]string
	turnErr error
}

func (o *fakeOps) note(s string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, s)
	if o.order != nil {
		*o.order = append(*o.order, s)
	}
}

func (o *fakeOps) TurnOff(_ context.Context, label, plist string, _ Ident, dry bool) error {
	o.note(fmt.Sprintf("turnoff %s dry=%v", label, dry))
	return o.turnErr
}

// quarantined lists the entry folders of the helper's quarantine.
func (r *rootEnv) quarantined() []string {
	r.t.Helper()
	es, err := os.ReadDir(r.rootQ)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range es {
		out = append(out, filepath.Join(r.rootQ, e.Name()))
	}
	return out
}

func (r *rootEnv) execRoot(p *Plan, ops RootOps, apply bool) []Result {
	r.t.Helper()
	rs, err := ExecuteRoot(context.Background(), p, ops, RunOptions{Apply: apply, Log: r.log})
	if err != nil {
		r.t.Fatal(err)
	}
	return rs
}

func TestRootPlanTakesATargetOutsideHome(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	p := r.rootPlan(finding("a1", f, scan.GroupMalware))
	it := p.Items[0]
	if it.Refused != "" || it.Target != f || it.Choice != Quarantine || len(it.Offers) != 1 || it.Offers[0] != Quarantine {
		t.Fatalf("%+v", it)
	}
	if !p.Expires.Equal(p.Created.Add(PlanLife)) || PlanLife != 10*time.Minute {
		t.Fatalf("expiry %v %v", p.Created, p.Expires)
	}
}

func TestRootPlanRefusesThePersonsOwnTarget(t *testing.T) {
	r := newRootEnv(t)
	f := r.write("Downloads/evil", 0o755, "payload")
	it := r.rootPlan(finding("a1", f, scan.GroupMalware)).Items[0]
	if it.Refused != ReasonNotRoot || it.Line != "Preen removes this without the helper." {
		t.Fatalf("%+v", it)
	}
	ops := &fakeOps{}
	r.execRoot(r.rootPlan(finding("a1", f, scan.GroupMalware)), ops, true)
	if len(ops.calls) != 0 {
		t.Fatalf("root acted on the person's own file: %v", ops.calls)
	}
}

func TestRootPlanRefusesDelete(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	p := r.rootPlan(finding("a1", f, scan.GroupMalware))
	// A plan altered to ask for Delete, with its digest made again, is still
	// refused: root never deletes.
	p.Items[0].Choice = Delete
	p.Digest = digestOf(p)
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateRefused || res.Reason != ReasonRoot || len(ops.calls) != 0 || !exists(f) {
		t.Fatalf("%+v %v", res, ops.calls)
	}
}

func TestRootPlanUnknownID(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	_, err := BuildRootPlan(scan.Result{Findings: []scan.Finding{finding("a1", f, scan.GroupMalware)}},
		RootOptions{Home: r.home, PersonUID: uint32(os.Getuid()), Picks: []string{"a1", "zz"}})
	if !errors.Is(err, ErrUnknownFinding) {
		t.Fatalf("%v", err)
	}
}

func TestRootPlanRefusesAppleAndSealed(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	defer SetSignerForTest(func(string) (codesigFacts, error) { return appleFacts(), nil })()
	if it := r.rootPlan(finding("a1", f, scan.GroupMalware)).Items[0]; it.Refused != ReasonApple {
		t.Fatalf("apple: %+v", it)
	}
	if it := r.rootPlan(finding("a2", "/System/Library/CoreServices/Finder.app", scan.GroupMalware)).Items[0]; it.Refused != ReasonProtected {
		t.Fatalf("sealed: %+v", it)
	}
	// A place the root lists refuse.
	defer SetRootCheckForTest(func(string) paths.RootVerdict { return paths.RootVerdict{Reason: "not-allowed"} })()
	defer SetSignerForTest(nil)()
	if it := r.rootPlan(finding("a3", f, scan.GroupMalware)).Items[0]; it.Refused != ReasonProtected {
		t.Fatalf("lists: %+v", it)
	}
}

func TestRootPlanRefusesNoFile(t *testing.T) {
	r := newRootEnv(t)
	fd := finding("a1", "", scan.GroupMalware)
	fd.NoFile = true
	it := r.rootPlan(fd).Items[0]
	if it.Refused != ReasonNoFile {
		t.Fatalf("%+v", it)
	}
}

// spawnAt copies the test binary to path and starts it as a harmless sleeper.
func (r *rootEnv) spawnAt(path string) *proc {
	r.t.Helper()
	// Copy the binary through a home path and a rename on the same volume.
	tmp := filepath.Join(r.home, "Downloads", "spawn-"+filepath.Base(path))
	exe, _ := os.Executable()
	src, err := os.Open(exe)
	if err != nil {
		r.t.Fatal(err)
	}
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		r.t.Fatal(err)
	}
	src.Close()
	dst.Close()
	if err := os.Rename(tmp, path); err != nil {
		r.t.Fatal(err)
	}
	return r.startAt(path)
}

// startAt starts the program at path as a sleeper and waits until it runs.
func (r *rootEnv) startAt(path string) *proc {
	r.t.Helper()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "PREEN_ACT_HELPER=sleep")
	out, err := cmd.StdoutPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "ready" {
		_ = cmd.Process.Kill()
		r.t.Fatal("the helper program did not start")
	}
	p := &proc{cmd: cmd, path: path, done: make(chan struct{})}
	var once sync.Once
	go func() { _ = cmd.Wait(); once.Do(func() { close(p.done) }) }()
	r.t.Cleanup(func() { _ = cmd.Process.Kill(); <-p.done })
	for i := 0; i < 200; i++ {
		if info, err := realLookup(cmd.Process.Pid, true); err == nil && info.Path == path {
			return p
		}
		time.Sleep(25 * time.Millisecond)
	}
	r.t.Fatal("the helper program did not start")
	return nil
}

func TestRootRunOrderIsTurnOffStopMove(t *testing.T) {
	r := newRootEnv(t)
	target := filepath.Join(r.sys, "evild")
	pr := r.spawnAt(target)
	plist := r.daemon("com.x.evild", target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
	var order []string
	ops := &fakeOps{order: &order}
	defer SetSignalForTest(func(pid int, s unix.Signal) error {
		order = append(order, "signal "+s.String())
		return unix.Kill(pid, s)
	})()
	p := r.rootPlan(fd)
	it := p.Items[0]
	if it.Refused != "" || it.Agent != plist || len(it.Procs) != 1 {
		t.Fatalf("%+v", it)
	}
	res := r.execRoot(p, ops, true)[0]
	want := []string{"turnoff com.x.evild dry=false", "signal terminated"}
	if res.State != StateDone || res.Line != "Moved to Preen's quarantine." || strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("%+v\n%v", res, order)
	}
	if !pr.ended() {
		t.Fatal("the program was not stopped")
	}
	// The program and the job's file are in one entry of the quarantine.
	if exists(target) || exists(plist) || len(r.quarantined()) != 1 || res.Quarantine == "" {
		t.Fatalf("not moved into one entry: %v %q", r.quarantined(), res.Quarantine)
	}
	acts := r.actions()
	if len(acts) == 0 {
		t.Fatal("nothing was logged")
	}
}

func TestRootRunTurnOffFailureMovesNothing(t *testing.T) {
	r := newRootEnv(t)
	target := r.sysFile("evild", "payload")
	plist := r.daemon("com.x.evild", target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
	ops := &fakeOps{turnErr: errors.New("launchctl said no.")}
	res := r.execRoot(r.rootPlan(fd), ops, true)[0]
	if res.State != StateFailed || res.Reason != ReasonTurnOffFailed || len(ops.calls) != 1 {
		t.Fatalf("%+v %v", res, ops.calls)
	}
	if strings.Contains(res.Line, "stays off") {
		t.Fatalf("nothing was turned off: %q", res.Line)
	}
}

func TestRootRunMoveFailureSaysWhatStaysOff(t *testing.T) {
	r := newRootEnv(t)
	target := r.sysFile("evild", "payload")
	plist := r.daemon("com.x.evild", target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
	// A plain file where the quarantine folder should be: the quarantine cannot be used.
	if err := os.MkdirAll(filepath.Dir(r.rootQ), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.rootQ, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ops := &fakeOps{}
	res := r.execRoot(r.rootPlan(fd), ops, true)[0]
	if res.State != StateFailed || res.Reason != ReasonMoveFailed || !strings.Contains(res.Line, "What was turned off stays off.") {
		t.Fatalf("%+v", res)
	}
	if !exists(target) || !exists(plist) {
		t.Fatal("a failed move changed the files")
	}
}

func TestRootRunChangedIdentityRefused(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	p := r.rootPlan(finding("a1", f, scan.GroupMalware))
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	r.sysFile("evil", "another payload")
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateRefused || res.Reason != ReasonChanged || len(ops.calls) != 0 {
		t.Fatalf("%+v %v", res, ops.calls)
	}
	// A link put at the place is refused and not followed.
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(r.sysFile("other", "x"), f); err != nil {
		t.Fatal(err)
	}
	if it := r.rootPlan(finding("a2", f, scan.GroupMalware)).Items[0]; it.Refused != ReasonLink {
		t.Fatalf("link: %+v", it)
	}
}

func TestRootRunOnce(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	p := r.rootPlan(finding("a1", f, scan.GroupMalware))
	r.execRoot(p, &fakeOps{}, false)
	ops := &fakeOps{}
	if _, err := ExecuteRoot(context.Background(), p, ops, RunOptions{Apply: true, Log: r.log}); err != ErrUsed || len(ops.calls) != 0 {
		t.Fatalf("%v %v", err, ops.calls)
	}
	// A plan with an item changed after it was made fails its digest.
	p2 := r.rootPlan(finding("a2", f, scan.GroupMalware))
	p2.Items[0].Target = "/etc/hosts"
	if _, err := ExecuteRoot(context.Background(), p2, ops, RunOptions{Apply: true, Log: r.log}); err != ErrDigest || len(ops.calls) != 0 {
		t.Fatalf("digest: %v %v", err, ops.calls)
	}
}

func TestRootRunExpired(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	p := r.rootPlan(finding("a1", f, scan.GroupMalware))
	defer SetNowForTest(func() time.Time { return time.Now().Add(PlanLife + time.Second) })()
	ops := &fakeOps{}
	if _, err := ExecuteRoot(context.Background(), p, ops, RunOptions{Apply: true, Log: r.log}); err != ErrExpired || len(ops.calls) != 0 {
		t.Fatalf("%v %v", err, ops.calls)
	}
}

func TestRootDryRunChangesNothing(t *testing.T) {
	r := newRootEnv(t)
	target := filepath.Join(r.sys, "evild")
	pr := r.spawnAt(target)
	plist := r.daemon("com.x.evild", target)
	fd := finding("a1", target, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	fd.StartedBy = "launch daemon com.x.evild (" + plist + ")"
	signalled := false
	defer SetSignalForTest(func(int, unix.Signal) error { signalled = true; return nil })()
	ops := &fakeOps{}
	res := r.execRoot(r.rootPlan(fd), ops, false)[0]
	want := "turnoff com.x.evild dry=true"
	if res.State != StateDryRun || strings.Join(ops.calls, "|") != want || signalled {
		t.Fatalf("%+v %v signalled=%v", res, ops.calls, signalled)
	}
	if !pr.alive() || !exists(target) || !exists(plist) || exists(r.rootQ) {
		t.Fatal("a dry run changed something")
	}
}

func TestRootStopNeverPidOneOrSelf(t *testing.T) {
	r := newRootEnv(t)
	f := r.sysFile("evil", "payload")
	signalled := false
	defer SetSignalForTest(func(int, unix.Signal) error { signalled = true; return nil })()
	for _, pid := range []int{1, 0, -1, os.Getpid()} {
		fd := finding(fmt.Sprintf("p%d", pid+10), f, scan.GroupMalware)
		fd.PIDs = []int{pid}
		p := r.rootPlan(fd)
		if it := p.Items[0]; it.Refused != ReasonProtected {
			t.Fatalf("pid %d: %+v", pid, it)
		}
		r.execRoot(p, &fakeOps{}, true)
	}
	// Even a plan that names them (made by hand, digest again) is refused
	// before any signal.
	p := r.rootPlan(finding("q1", f, scan.GroupMalware))
	p.Items[0].Procs = []Proc{{PID: 1, Path: f}, {PID: os.Getpid(), Path: f}}
	p.Digest = digestOf(p)
	defer SetLookupForTest(func(pid int, _ bool) (ProcInfo, error) {
		return ProcInfo{Exists: true, Path: f}, nil
	})()
	res := r.execRoot(p, &fakeOps{}, true)[0]
	if res.State != StateFailed || res.Reason != ReasonProtected || signalled {
		t.Fatalf("%+v signalled=%v", res, signalled)
	}
}

func TestRootPlanRefusesASwappedFolderLink(t *testing.T) {
	r := newRootEnv(t)
	victim := r.sysFile("victim", "payload")
	d := filepath.Join(r.base, "d")
	if err := os.Symlink(r.sys, d); err != nil {
		t.Fatal(err)
	}
	it := r.rootPlan(finding("a1", filepath.Join(d, "victim"), scan.GroupMalware)).Items[0]
	if it.Refused != ReasonLink || it.Target != "" {
		t.Fatalf("%+v", it)
	}
	if _, err := os.Lstat(victim); err != nil {
		t.Fatal(err)
	}
}

func TestRootPlanRefusesAChangedHash(t *testing.T) {
	r := newRootEnv(t)
	p := r.sysFile("evil", "payload")
	f := finding("a1", p, scan.GroupMalware)
	f.SHA256 = strings.Repeat("0", 64)
	if it := r.rootPlan(f).Items[0]; it.Refused != ReasonChanged {
		t.Fatalf("%+v", it)
	}
	sum := sha256.Sum256([]byte("payload"))
	f.SHA256 = hex.EncodeToString(sum[:])
	if it := r.rootPlan(f).Items[0]; it.Refused != "" {
		t.Fatalf("%+v", it)
	}
}

func TestPhysicalDir(t *testing.T) {
	for in, want := range map[string]string{"/tmp/a": "/private/tmp/a", "/var": "/private/var", "/etc/x": "/private/etc/x",
		"/tmpx/a": "/tmpx/a", "/Library/a": "/Library/a"} {
		if got := physicalDir(in); got != want {
			t.Fatalf("%s: %s", in, got)
		}
	}
}

// quarantinedRoot moves one system file into the helper's quarantine and
// returns its entry id.
func (r *rootEnv) quarantinedRoot(id, name string) (string, string) {
	r.t.Helper()
	f := r.sysFile(name, "payload")
	p := r.rootPlan(finding(id, f, scan.GroupMalware))
	rs := r.execRoot(p, &fakeOps{}, true)
	if rs[0].State != StateDone || rs[0].Quarantine == "" || exists(f) {
		r.t.Fatalf("%+v", rs[0])
	}
	return f, rs[0].Quarantine
}

func TestRootRestoreIsByIdOnly(t *testing.T) {
	r := newRootEnv(t)
	f, id := r.quarantinedRoot("r1", "evil")
	es, err := ListRoot()
	if err != nil || len(es) != 1 || !es[0].Root || es[0].ID != id || es[0].Path != f {
		t.Fatalf("list: %+v %v", es, err)
	}
	// A path, a traversal or a name that is not an id never reaches a folder.
	for _, bad := range []string{f, filepath.Join(r.rootQ, id), "../" + id, id + "/item", "", "0123456789abcdeg", strings.ToUpper(id)} {
		res, err := RestoreRoot(bad, true)
		if err != nil || res.Done || res.Reason == "" {
			t.Errorf("%q: %+v %v", bad, res, err)
		}
	}
	if exists(f) {
		t.Fatal("a bad id put something back")
	}
	res, err := RestoreRoot(id, true)
	if err != nil || !res.Done || !exists(f) {
		t.Fatalf("restore: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(f); string(b) != "payload" || mode(t, f) != 0o755 {
		t.Errorf("the item came back changed: %q %o", b, mode(t, f))
	}
	if es, _ := ListRoot(); len(es) != 0 {
		t.Errorf("the entry is still listed: %+v", es)
	}
}

func TestRootRestoreRefusesAChangedPlace(t *testing.T) {
	r := newRootEnv(t)
	// The name is taken again: nothing is overwritten.
	f, id := r.quarantinedRoot("r2", "evil")
	if err := os.WriteFile(f, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _ := RestoreRoot(id, true)
	if res.Done || res.Reason == "" {
		t.Fatalf("taken: %+v", res)
	}
	if b, _ := os.ReadFile(f); string(b) != "new" {
		t.Fatal("a file was overwritten")
	}
	if es, _ := ListRoot(); len(es) != 1 {
		t.Fatalf("the entry went: %+v", es)
	}
	// The folder was replaced by another one.
	os.Remove(f)
	if err := os.Rename(r.sys, r.sys+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(r.sys, 0o755); err != nil {
		t.Fatal(err)
	}
	res, _ = RestoreRoot(id, true)
	if res.Done || res.Reason != string(ReasonChanged) || exists(f) {
		t.Fatalf("replaced folder: %+v", res)
	}
	// A place the root rules refuse is not written to, whatever the record says.
	os.RemoveAll(r.sys)
	os.Rename(r.sys+".old", r.sys)
	defer SetRootCheckForTest(func(string) paths.RootVerdict { return paths.RootVerdict{} })()
	res, _ = RestoreRoot(id, true)
	if res.Done || res.Reason != string(ReasonProtected) || exists(f) {
		t.Fatalf("refused place: %+v", res)
	}
}

func TestRootRestoreDryRunChangesNothing(t *testing.T) {
	r := newRootEnv(t)
	f, id := r.quarantinedRoot("r3", "evil")
	res, _ := RestoreRoot(id, false)
	if !res.DryRun || res.Done || res.Reason != "" || exists(f) {
		t.Fatalf("%+v", res)
	}
	if es, _ := ListRoot(); len(es) != 1 {
		t.Fatalf("the entry went: %+v", es)
	}
}
