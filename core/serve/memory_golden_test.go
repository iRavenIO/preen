//go:build preentest

package serve

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/memory"
)

// fakeMac is a machine made of recorded figures and a fixed process list. No
// test here reads the real process list or asks a real process to quit.
type fakeMac struct {
	mu   sync.Mutex
	live map[int]memory.Process
	asks []string
	// quits lists the pids that end when they are asked to quit gracefully.
	// A force request ends every process of the app.
	quits map[int]bool
	// shift moves the start time that a later look at a process reports, so
	// that the process is no longer the one the snapshot saw.
	shift time.Duration
	reads uint64
}

const macos = "/Contents/MacOS/"

func proc(pid int, exe string, mb uint64) memory.Process {
	return memory.Process{PID: pid, Start: time.Unix(int64(1000+pid), 0), UID: 501, Exe: exe, Footprint: mb << 20}
}

func fixtureProcesses() []memory.Process {
	return []memory.Process{
		proc(100, "/Applications/Notes.app"+macos+"Notes", 300),
		proc(101, "/Applications/Notes.app/Contents/Frameworks/H.app"+macos+"H", 100),
		proc(110, "/Applications/Agent.app"+macos+"Agent", 10),
		proc(120, "/System/Library/CoreServices/Finder.app"+macos+"Finder", 50),
		proc(140, "/usr/bin/lone", 10),
		proc(150, "/Applications/Other.app"+macos+"Other", 200),
		proc(160, "/Applications/Terminal.app"+macos+"Terminal", 20),
		proc(180, "/usr/local/bin/preen-engine", 20),
	}
}

// installMac sets every memory seam. root says whether the engine runs as
// root; purge is what the command does when it is run.
func installMac(t *testing.T, root bool) *fakeMac {
	t.Helper()
	m := &fakeMac{live: map[int]memory.Process{}, quits: map[int]bool{100: true}}
	procs := fixtureProcesses()
	for _, p := range procs {
		m.live[p.PID] = p
	}
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.reads++
		return memory.Raw{
			PageSize: 16384, Installed: 16 << 30, Internal: 400000, Purgeable: 50000, Wired: 150000,
			Compressor: 100000, External: 200000, Free: 20000 + m.reads*1000,
			SwapUsed: 1 << 30, SwapTotal: 2 << 30, Level: 1,
		}, nil
	}))
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return procs, 3, nil }))
	t.Cleanup(memory.SetBundleIDForTest(func(path string) string {
		return map[string]string{
			"/Applications/Notes.app":                 "org.example.notes",
			"/Applications/Agent.app":                 "org.example.agent",
			"/System/Library/CoreServices/Finder.app": "com.apple.finder",
			"/Applications/Other.app":                 "org.example.other",
			"/Applications/Terminal.app":              "org.example.terminal",
		}[path]
	}))
	t.Cleanup(memory.SetAppKindForTest(func(pid int) (bool, bool) {
		switch pid {
		case 100, 120, 150, 160:
			return true, true
		case 110:
			return false, true
		}
		return false, false
	}))
	t.Cleanup(memory.SetSelfForTest(180, 160, "/usr/local/bin/preen-engine"))
	if root {
		t.Cleanup(memory.SetUserForTest(0, 0))
	}
	t.Cleanup(memory.SetInspectForTest(func(pid int) (memory.Process, bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		p, ok := m.live[pid]
		p.Start = p.Start.Add(m.shift)
		return p, ok, nil
	}))
	t.Cleanup(memory.SetRequestQuitForTest(func(tg memory.QuitTarget, force bool) (bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		verb := "quit"
		if force {
			verb = "force"
		}
		m.asks = append(m.asks, verb+" "+tg.BundlePath)
		if force || m.quits[tg.PID] {
			for pid, p := range m.live {
				if strings.HasPrefix(p.Exe, tg.BundlePath+"/") {
					delete(m.live, pid)
				}
			}
		}
		return true, nil
	}))
	t.Cleanup(memory.SetQuitWaitsForTest(60*time.Millisecond, 30*time.Millisecond, 2*time.Millisecond))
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
		m.asks = append(m.asks, "purge")
		m.mu.Unlock()
		return 0, "", nil
	}))
	return m
}

func (m *fakeMac) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.asks...)
}

func TestGoldenMemory(t *testing.T) {
	m := installMac(t, false)
	runGolden(t, "memory/read", nil)
	if a := m.asked(); len(a) != 0 {
		t.Errorf("reading memory asked something: %v", a)
	}
}

func TestGoldenMemoryQuit(t *testing.T) {
	m := installMac(t, false)
	home := runGolden(t, "memory/quit", nil)
	if a := m.asked(); len(a) != 1 || a[0] != "quit /Applications/Notes.app" {
		t.Errorf("requests = %v", a)
	}
	log, err := os.ReadFile(filepath.Join(home, "records", "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(log), `"state":"asked"`); n != 1 {
		t.Errorf("the log has %d asked lines:\n%s", n, log)
	}
}

func TestGoldenMemoryStayThenForce(t *testing.T) {
	m := installMac(t, false)
	runGolden(t, "memory/stay", nil)
	if a := m.asked(); len(a) != 2 || a[0] != "quit /Applications/Other.app" || a[1] != "force /Applications/Other.app" {
		t.Errorf("requests = %v", a)
	}
}

// Every refusal is an answer and asks nothing of any app.
func TestGoldenMemoryRefusals(t *testing.T) {
	m := installMac(t, false)
	runGolden(t, "memory/refused", nil)
	if a := m.asked(); len(a) != 0 {
		t.Errorf("a refusal asked something: %v", a)
	}
}

func TestGoldenMemoryChangedRow(t *testing.T) {
	m := installMac(t, false)
	m.shift = time.Second
	runGolden(t, "memory/changed", nil)
	if a := m.asked(); len(a) != 0 {
		t.Errorf("a changed row was asked: %v", a)
	}
}

func TestGoldenFreeNeedsRoot(t *testing.T) {
	m := installMac(t, false)
	home := runGolden(t, "memory/freeuser", nil)
	if a := m.asked(); len(a) != 0 {
		t.Errorf("free ran a command without root: %v", a)
	}
	log, err := os.ReadFile(filepath.Join(home, "records", "operations.jsonl"))
	if err != nil || !strings.Contains(string(log), `"kind":"free"`) || !strings.Contains(string(log), `"reason":"needs-root"`) {
		t.Errorf("the refusal is not in the log: %v\n%s", err, log)
	}
}

func TestGoldenFreeAsRoot(t *testing.T) {
	m := installMac(t, true)
	home := runGolden(t, "memory/freeroot", nil)
	if a := m.asked(); len(a) != 1 || a[0] != "purge" {
		t.Errorf("commands = %v", a)
	}
	log, err := os.ReadFile(filepath.Join(home, "records", "operations.jsonl"))
	if err != nil || !strings.Contains(string(log), `"memory_free_before"`) || !strings.Contains(string(log), `"cached_after"`) {
		t.Errorf("the figures are not in the log: %v\n%s", err, log)
	}
}
