//go:build preentest

package engine

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/records"
)

// memMac is a machine of recorded figures and two apps. Nothing here reads
// the real process list or asks a real process to quit.
type memMac struct {
	mu    sync.Mutex
	live  map[int]memory.Process
	asks  []string
	purge int
	reads uint64
}

func memProc(pid int, exe string, mb uint64) memory.Process {
	return memory.Process{PID: pid, Start: time.Unix(int64(1000+pid), 0), UID: 501, Exe: exe, Footprint: mb << 20}
}

const (
	appNotes = "/Applications/Notes.app"
	appStay  = "/Applications/Stay.app"
)

func installMemMac(t *testing.T, root bool) *memMac {
	t.Helper()
	m := &memMac{live: map[int]memory.Process{}}
	procs := []memory.Process{
		memProc(100, appNotes+"/Contents/MacOS/Notes", 300),
		memProc(150, appStay+"/Contents/MacOS/Stay", 200),
		memProc(160, "/Applications/Terminal.app/Contents/MacOS/Terminal", 20),
		memProc(180, "/usr/local/bin/preen-engine", 20),
	}
	for _, p := range procs {
		m.live[p.PID] = p
	}
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.reads++
		return memory.Raw{PageSize: 16384, Installed: 16 << 30, Internal: 400000, Purgeable: 50000, Wired: 150000,
			Compressor: 100000, External: 200000, Free: 20000 + m.reads*1000, Level: 1}, nil
	}))
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return procs, 0, nil }))
	t.Cleanup(memory.SetBundleIDForTest(func(path string) string {
		return map[string]string{appNotes: "org.example.notes", appStay: "org.example.stay",
			"/Applications/Terminal.app": "org.example.terminal"}[path]
	}))
	t.Cleanup(memory.SetAppKindForTest(func(pid int) (bool, bool) { return pid != 180, pid != 180 }))
	t.Cleanup(memory.SetSelfForTest(180, 160, "/usr/local/bin/preen-engine"))
	if root {
		t.Cleanup(memory.SetUserForTest(0, 0))
	}
	t.Cleanup(memory.SetInspectForTest(func(pid int) (memory.Process, bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		p, ok := m.live[pid]
		return p, ok, nil
	}))
	t.Cleanup(memory.SetRequestQuitForTest(func(tg memory.QuitTarget, force bool) (bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.asks = append(m.asks, tg.BundlePath)
		// Notes ends at once; Stay ends only when forced.
		if tg.BundlePath == appNotes || force {
			delete(m.live, tg.PID)
		}
		return true, nil
	}))
	t.Cleanup(memory.SetQuitWaitsForTest(40*time.Millisecond, 20*time.Millisecond, 2*time.Millisecond))
	t.Cleanup(memory.SetFreePauseForTest(time.Millisecond))
	t.Cleanup(memory.SetFileMetaForTest(func(p string) (fs.FileMode, uint32, error) {
		switch p {
		case "/usr/sbin/purge":
			return 0o755, 0, nil
		case "/usr/sbin", "/usr", "/":
			return fs.ModeDir | 0o755, 0, nil
		}
		return 0, 0, fs.ErrNotExist
	}))
	t.Cleanup(memory.SetPurgeForTest(func(context.Context) (int, string, error) {
		m.mu.Lock()
		m.purge++
		m.mu.Unlock()
		return 0, "", nil
	}))
	return m
}

func memEngine(t *testing.T) *Engine {
	t.Helper()
	home := fakeHome(t)
	e, err := New(Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func logEntries(t *testing.T, e *Engine) []records.Entry {
	t.Helper()
	var out []records.Entry
	if err := e.Records().ReadEntries(func(en records.Entry) error { out = append(out, en); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMemorySnapshotListsRows(t *testing.T) {
	installMemMac(t, false)
	e := memEngine(t)
	snap, err := e.MemorySnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.ID == "" || len(snap.Rows) != 4 || snap.Rows[0].Key != appNotes || !snap.Rows[0].Quittable {
		t.Errorf("snapshot = %+v", snap)
	}
	if _, ok := memory.Find(snap.ID); !ok {
		t.Error("the snapshot was not kept for a later quit")
	}
}

// A snapshot is kept for a few quits only: the ninth one drops the first.
func TestMemorySnapshotsAreKeptBounded(t *testing.T) {
	installMemMac(t, false)
	e := memEngine(t)
	first, err := e.MemorySnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := e.MemorySnapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.MemoryQuit(context.Background(), first.ID, appNotes, false); !errors.Is(err, memory.ErrNoSnapshot) {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryQuitNamesASnapshotAndARow(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	ctx := context.Background()
	if _, err := e.MemoryQuit(ctx, "nosuch", appNotes, false); !errors.Is(err, memory.ErrNoSnapshot) {
		t.Errorf("unknown snapshot: %v", err)
	}
	snap, err := e.MemorySnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A pid, or a path that is no row key, names nothing.
	for _, row := range []string{"100", "pid:100", "/Applications/Nope.app", ""} {
		if _, err := e.MemoryQuit(ctx, snap.ID, row, false); !errors.Is(err, ErrUnknownRow) {
			t.Errorf("row %q: %v", row, err)
		}
	}
	if len(m.asks) != 0 || len(logEntries(t, e)) != 0 {
		t.Errorf("a refused name asked %v or wrote a line", m.asks)
	}
	res, err := e.MemoryQuit(ctx, snap.ID, appNotes, false)
	if err != nil || res.State != memory.StateQuit || res.Before == nil || res.After == nil {
		t.Fatalf("res = %+v, %v", res, err)
	}
	if len(m.asks) != 1 || m.asks[0] != appNotes {
		t.Errorf("requests = %v", m.asks)
	}
	en := logEntries(t, e)
	if len(en) != 2 || en[0].Quit == nil || en[0].Quit.State != records.QuitAsked || en[1].Quit.State != records.QuitDone {
		t.Errorf("log = %+v", en)
	}
}

func TestMemoryQuitRefusalsAreResults(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	ctx := context.Background()
	snap, _ := e.MemorySnapshot(ctx)
	// Preen's own row, and a force with no stay before it.
	for _, tt := range []struct {
		row, reason string
		force       bool
	}{
		{"/Applications/Terminal.app", memory.ReasonNotQuittable, false},
		{"pid:180", memory.ReasonNotQuittable, false},
		{appNotes, memory.ReasonForceNotAllowed, true},
	} {
		res, err := e.MemoryQuit(ctx, snap.ID, tt.row, tt.force)
		if err != nil || res.State != memory.StateRefused || res.Reason != tt.reason {
			t.Errorf("%s: res = %+v, %v", tt.row, res, err)
		}
	}
	if len(m.asks) != 0 {
		t.Errorf("a refusal asked %v", m.asks)
	}
}

func TestMemoryQuitStaysThenForce(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	ctx := context.Background()
	snap, _ := e.MemorySnapshot(ctx)
	res, err := e.MemoryQuit(ctx, snap.ID, appStay, false)
	if err != nil || res.State != memory.StateStillRunning {
		t.Fatalf("graceful: %+v, %v", res, err)
	}
	res, err = e.MemoryQuit(ctx, snap.ID, appStay, true)
	if err != nil || res.State != memory.StateQuit || !res.Force {
		t.Fatalf("force: %+v, %v", res, err)
	}
	if len(m.asks) != 2 {
		t.Errorf("requests = %v", m.asks)
	}
}

func TestMemoryFreeNeedsRoot(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	res, err := e.MemoryFree(context.Background())
	if err != nil || res.State != memory.StateRefused || res.Reason != memory.ReasonNeedsRoot || res.Before != nil {
		t.Fatalf("res = %+v, %v", res, err)
	}
	en := logEntries(t, e)
	if m.purge != 0 || len(en) != 1 || en[0].Free == nil || en[0].Free.Reason != memory.ReasonNeedsRoot || en[0].Free.FreeBefore != nil {
		t.Errorf("purge runs %d, log %+v", m.purge, en)
	}
}

// The figures around the command are in the result and in the log line, and
// the two agree.
func TestMemoryFreeAsRootLogsTheFigures(t *testing.T) {
	m := installMemMac(t, true)
	e := memEngine(t)
	res, err := e.MemoryFree(context.Background())
	if err != nil || res.State != memory.StateDone || res.Before == nil || res.After == nil || m.purge != 1 {
		t.Fatalf("res = %+v, %v, purge %d", res, err, m.purge)
	}
	en := logEntries(t, e)
	if len(en) != 2 || en[0].Free.State != records.FreeAsked || en[1].Free.State != records.FreeDone {
		t.Fatalf("log = %+v", en)
	}
	asked, done := en[0].Free, en[1].Free
	if asked.FreeBefore == nil || *asked.FreeBefore != res.Before.Free || asked.FreeAfter != nil {
		t.Errorf("asked line = %+v", asked)
	}
	if done.FreeBefore == nil || done.CachedBefore == nil || done.FreeAfter == nil || done.CachedAfter == nil ||
		*done.FreeBefore != res.Before.Free || *done.CachedBefore != res.Before.Cached ||
		*done.FreeAfter != res.After.Free || *done.CachedAfter != res.After.Cached {
		t.Errorf("done line = %+v, result %+v / %+v", done, res.Before, res.After)
	}
}

// A force is allowed only for two minutes after the "still running" result.
func TestMemoryForcePermissionExpires(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	ctx := context.Background()
	now := time.Now()
	t.Cleanup(memory.SetStayClockForTest(func() time.Time { return now }))
	snap, _ := e.MemorySnapshot(ctx)
	if res, err := e.MemoryQuit(ctx, snap.ID, appStay, false); err != nil || res.State != memory.StateStillRunning {
		t.Fatalf("graceful: %+v, %v", res, err)
	}
	now = now.Add(3 * time.Minute)
	res, err := e.MemoryQuit(ctx, snap.ID, appStay, true)
	if err != nil || res.State != memory.StateRefused || res.Reason != memory.ReasonForceNotAllowed {
		t.Fatalf("force after the limit: %+v, %v", res, err)
	}
	if len(m.asks) != 1 {
		t.Errorf("requests = %v", m.asks)
	}
}

// An engine that runs as root quits nothing, even for a row the snapshot
// calls quittable: the refusal is the root rule, not another one.
func TestMemoryQuitAsRootAsksNothing(t *testing.T) {
	m := installMemMac(t, false)
	e := memEngine(t)
	ctx := context.Background()
	// The apps belong to root too, so that only the root rule can refuse.
	asRoot := func(p memory.Process) memory.Process { p.UID = 0; return p }
	notes := asRoot(memProc(100, appNotes+"/Contents/MacOS/Notes", 300))
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) {
		return []memory.Process{notes, memProc(160, "/Applications/Terminal.app/Contents/MacOS/Terminal", 20)}, 0, nil
	}))
	t.Cleanup(memory.SetInspectForTest(func(pid int) (memory.Process, bool, error) { return notes, pid == 100, nil }))
	t.Cleanup(memory.SetUserForTest(0, 0))
	snap, err := e.MemorySnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r := snap.Rows[0]; r.Key != appNotes || !r.Quittable {
		t.Fatalf("row = %+v", r)
	}
	res, err := e.MemoryQuit(ctx, snap.ID, appNotes, false)
	if err != nil || res.State != memory.StateRefused || res.Reason != memory.ReasonNotQuittable || res.Detail != "root" {
		t.Errorf("res = %+v, %v", res, err)
	}
	if len(m.asks) != 0 {
		t.Errorf("a root engine asked %v", m.asks)
	}
}
