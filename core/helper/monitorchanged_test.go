//go:build preentest

package helper

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// watched makes a real folder in a watched place.
func watched(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/private/tmp", "preen-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func files(t *testing.T, dir string, n int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func bare(path, extra string) string {
	return fmt.Sprintf(`{"op":"monitor_changed","path":%q%s}`, path, extra)
}

var flushes atomic.Int64

// flush is drain for a hub that is used more than once: the file it sends is a
// new version each time, so no remembered verdict answers for it.
func flush(t *testing.T, c *MonitorConn, f *fakeChecker) {
	t.Helper()
	monCall(t, c, changedReq(changedDir+"last", int(1000000+flushes.Add(1))))
	for recv(t, f.started) != changedDir+"last" {
	}
}

// checked is the paths the checker was asked about, without the last one of drain.
func checked(f *fakeChecker) (out []string) {
	for _, c := range f.seen() {
		if c.Path != changedDir+"last" {
			out = append(out, c.Path)
		}
	}
	return out
}

func TestMonitorGoneLinkAndSpecialFilesAreNotMissed(t *testing.T) {
	d := watched(t)
	link, pipe, sock := d+"/link", d+"/pipe", d+"/sock"
	if err := os.Symlink("/etc/hosts", link); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := newFake(1)
	paths := []string{d + "/gone", d + "/gonedir/x", link, pipe, sock}
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	// With no identity nothing is read.
	for _, p := range paths {
		monCall(t, c, bare(p, ""))
		monCall(t, c, bare(p, `,"program":true`))
	}
	flush(t, c, f)
	if got := checked(f); len(got) != 0 {
		t.Errorf("checked %v", got)
	}
	// With one the check cannot judge it, and that is no gap either.
	for i, p := range paths {
		f.answer(p, scan.CheckUnknown, "", "cannot be read")
		monCall(t, c, changedReq(p, i+1))
	}
	flush(t, c, f)
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
}

func TestMonitorUnreadableFileIsMissed(t *testing.T) {
	d := watched(t)
	files(t, d+"/in", 1)
	f := newFake(1)
	f.answer(d+"/in/f0", scan.CheckUnknown, "", "cannot be read")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	monCall(t, c, bare(d+"/in", ""))
	flush(t, c, f)
	if s := m.Status(); s.Missed != 1 {
		t.Errorf("missed %d", s.Missed)
	}
}

func TestMonitorFolderThatMovedInIsChecked(t *testing.T) {
	for _, k := range []struct {
		files, checks int
		missed        uint64
	}{{0, 0, 0}, {3, 3, 0}, {1001, 1000, 1}} {
		d := watched(t)
		files(t, d+"/in", k.files)
		if k.files == 0 {
			files(t, d+"/in/empty", 0)
		}
		f := newFake(1)
		m, c := checkHub(t, MonitorConfig{Load: loads(f)})
		monCall(t, c, bare(d+"/in", ""))
		flush(t, c, f)
		if got := checked(f); len(got) != k.checks || m.Status().Missed != k.missed {
			t.Errorf("%d files: %d checks, missed %d", k.files, len(got), m.Status().Missed)
		}
	}
}

func TestMonitorFolderWalkFollowsNoLinkAndIsOvertakenByAProgram(t *testing.T) {
	d, outside := watched(t), watched(t)
	files(t, outside, 2)
	files(t, d+"/in", 1)
	for name, target := range map[string]string{"/in/dir": outside, "/in/file": outside + "/f1"} {
		if err := os.Symlink(target, d+name); err != nil {
			t.Fatal(err)
		}
	}
	f := newFake(1)
	f.answer(d+"/in", scan.CheckUnknown, "", "cannot be read") // as the checker does for a folder
	open := f.gate(d + "/in/f0")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	defer open()
	monCall(t, c, changedReq(d+"/in", 1)) // an identity for a folder changes nothing
	for recv(t, f.started) != d+"/in" {
	}
	for recv(t, f.started) != d+"/in/f0" {
	}
	if r := parse(t, recv(t, later(t, c, checkReq("/program", 2)))); r["verdict"] != "clean" {
		t.Errorf("program during the walk: %v", r)
	}
	open()
	flush(t, c, f)
	for _, p := range checked(f) {
		if p == d+"/in" {
			continue
		}
		if strings.HasPrefix(p, outside) || strings.HasPrefix(p, d+"/in/dir") || p == d+"/in/file" {
			t.Errorf("followed a link: %s", p)
		}
	}
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
}

// moving is a file that changes during its first checks. The file's inode
// number stands for its version.
type moving struct {
	*fakeChecker
	mu      sync.Mutex
	version uint64 // what is on disk now
	until   uint64 // versions below this change during their check
	old     scan.CheckVerdict
}

func (v *moving) Check(ctx context.Context, path string, want scan.FileID, program bool) scan.CheckResult {
	res := v.fakeChecker.Check(ctx, path, want, program)
	if path == changedDir+"last" {
		return res
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if want.Ino < v.until {
		v.version = want.Ino + 1
		if v.old != "" {
			// It was read whole, and changed right after.
			return scan.CheckResult{Verdict: v.old}
		}
		return scan.CheckResult{Verdict: scan.CheckUnknown, Why: "the file changed"}
	}
	return res
}

func (v *moving) identity(string) (scan.FileID, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return scan.FileID{Ino: v.version}, nil
}

func TestMonitorFileThatChangesDuringItsCheckIsCheckedAgain(t *testing.T) {
	for name, k := range map[string]struct {
		until  uint64
		checks int
		missed uint64
	}{"once": {2, 2, 0}, "twice": {3, 3, 0}, "always": {100, 3, 1}} {
		f := &moving{fakeChecker: newFake(1), version: 1, until: k.until}
		m, c := checkHub(t, MonitorConfig{Load: loads(f)})
		m.checks.identity = f.identity
		monCall(t, c, changedReq(changedDir+"a", 1))
		flush(t, c, f.fakeChecker)
		calls := checked(f.fakeChecker)
		if len(calls) != k.checks || m.Status().Missed != k.missed {
			t.Errorf("%s: %d checks, missed %d", name, len(calls), m.Status().Missed)
		}
		for i, call := range f.seen()[:len(calls)] {
			if call.ID.Ino != uint64(i+1) {
				t.Errorf("%s: check %d of version %d", name, i, call.ID.Ino)
			}
		}
	}
}

func TestMonitorVerdictOfTheOldContentIsNotTheNew(t *testing.T) {
	for _, k := range []struct{ old, new scan.CheckVerdict }{
		{scan.CheckMalware, scan.CheckClean}, {scan.CheckClean, scan.CheckMalware},
	} {
		f := &moving{fakeChecker: newFake(1), version: 1, until: 2, old: k.old}
		f.answer(changedDir+"a", k.new, "New", "")
		m, c := checkHub(t, MonitorConfig{Load: loads(f)})
		m.checks.identity = f.identity
		monCall(t, c, changedReq(changedDir+"a", 1))
		flush(t, c, f.fakeChecker)
		req := strings.Replace(checkReq(changedDir+"a", 2), `"dev":1,"ino":2,"size":10,"ctime_sec":5,"ctime_nsec":6`,
			`"dev":0,"ino":2,"size":0,"ctime_sec":0,"ctime_nsec":0`, 1)
		if r := monCall(t, c, req); r["verdict"] != string(k.new) {
			t.Errorf("old %s: the new version answers %v", k.old, r["verdict"])
		}
	}
}

func TestMonitorQuarantineIsNotWatched(t *testing.T) {
	f := newFake(1)
	_, c := checkHub(t, MonitorConfig{Load: loads(f)})
	for i, p := range []string{scan.QuarantineDir("/Users/someone") + "/1/x", scan.QuarantineDir("/Users/other") + "/x", scan.RootQuarantineDir + "/x"} {
		monCall(t, c, changedReq(p, i+1))
	}
	near := scan.QuarantineDir("/Users/someone") + "2/x"
	monCall(t, c, changedReq(near, 9))
	flush(t, c, f)
	if got := checked(f); len(got) != 1 || got[0] != near {
		t.Errorf("checked %v", got)
	}
}

func TestMonitorProgramIsCheckedWhereverItLies(t *testing.T) {
	const tool = "/Users/someone/bin/tool"
	f := newFake(1)
	_, c := checkHub(t, MonitorConfig{Load: loads(f)})
	monCall(t, c, changedReq(tool, 1))
	monCall(t, c, strings.Replace(changedReq(tool, 2), "}", `,"program":false}`, 1))
	flush(t, c, f)
	if got := checked(f); len(got) != 0 {
		t.Fatalf("without the field: %v", got)
	}
	if r := monCall(t, c, strings.Replace(changedReq(tool, 3), "}", `,"program":true}`, 1)); r["type"] != "ok" {
		t.Fatalf("with the field: %v", r)
	}
	flush(t, c, f)
	if got := checked(f); len(got) != 1 || got[0] != tool {
		t.Errorf("with the field: %v", got)
	}
}

func TestMonitorProgramFieldIsStrictAndOnlyOfChanged(t *testing.T) {
	_, c := checkHub(t, MonitorConfig{})
	for _, raw := range []string{
		bare("/a", `,"program":null`), bare("/a", `,"program":1`), bare("/a", `,"program":"true"`),
		bare("/a", `,"Program":true`), bare("/a", `,"program":true,"program":true`), bare("a", `,"program":true`),
		bare("/a/../b", `,"program":true`),
		strings.Replace(checkReq("/a", 1), "}", `,"program":true}`, 1),
		`{"op":"monitor_state","state":"on","gaps":0,"program":true}`,
	} {
		if r := monCall(t, c, raw); r["code"] != CodeBadRequest {
			t.Errorf("%s: %v", raw, r)
		}
	}
}

func TestMonitorProgramFieldIsNotTakenFromTheApp(t *testing.T) {
	for _, raw := range []string{
		bare("/a", `,"program":true`),
		`{"id":"1","op":"hello","program":true}`,
		`{"id":"1","op":"monitor_status","program":true}`,
	} {
		if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s: %v", raw, e)
		}
	}
}
