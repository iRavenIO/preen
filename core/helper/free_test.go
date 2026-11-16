//go:build preentest

package helper

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameKeys(t *testing.T, what string, got map[string]any, want ...string) {
	t.Helper()
	sort.Strings(want)
	if g, w := strings.Join(keysOf(got), ","), strings.Join(want, ","); g != w {
		t.Errorf("%s has the fields %s, want %s", what, g, w)
	}
}

// free_done has the fields of the engine protocol's free_done (package serve),
// with the request's id as id, so that a relay passes it through.
func TestFreeDoneHasTheFieldsOfTheEngineProtocol(t *testing.T) {
	e := newEnv(t)
	before := memory.Stats{Installed: 16 << 30, App: 1, Wired: 2, Compressed: 3, Cached: 4, Free: 5, Used: 6, SwapUsed: 7, SwapTotal: 8,
		Pressure: "normal", PageSize: 16384}
	after := before
	after.Free, after.Cached = 50, 0
	e.fe.free = func(ctx context.Context, p root.Person) (memory.FreeResult, error) {
		return memory.FreeResult{State: memory.StateDone, Exit: 0, Before: &before, After: &after}, nil
	}
	e.start()
	m := e.call(e.dial(502), `{"id":"f1","op":"free"}`)
	wantType(t, m, "free_done")
	sameKeys(t, "free_done", m, "id", "type", "state", "exit", "before", "after")
	if m["id"] != "f1" || m["state"] != "done" || m["exit"].(float64) != 0 {
		t.Errorf("free_done %v", m)
	}
	body := []string{"installed", "app", "wired", "compressed", "cached", "free", "used", "swap_used", "swap_total", "pressure", "page_size"}
	sameKeys(t, "before", m["before"].(map[string]any), body...)
	if a := m["after"].(map[string]any); a["free"].(float64) != 50 || a["cached"].(float64) != 0 || a["pressure"] != "normal" || a["page_size"].(float64) != 16384 {
		t.Errorf("after %v", a)
	}
	// The engine acted for the peer's person.
	if len(e.fe.people) != 1 || e.fe.people[0] != 502 || e.fe.count("free") != 1 {
		t.Errorf("calls %v people %v", e.fe.calls, e.fe.people)
	}
}

// A refusal or a failure of the command is still free_done, with the reason,
// the detail and the exit status of the command (-1 when it did not run).
func TestFreeDoneForARefusalAndAFailure(t *testing.T) {
	e := newEnv(t)
	results := []memory.FreeResult{
		{State: memory.StateRefused, Reason: "needs-root", Detail: "no root", Exit: -1},
		{State: "failed", Reason: "exit-status", Detail: "the command ended with status 3", Exit: 3},
	}
	n := 0
	e.fe.free = func(ctx context.Context, p root.Person) (memory.FreeResult, error) {
		r := results[n]
		n++
		return r, nil
	}
	e.start()
	c := e.dial(502)
	m := e.call(c, `{"op":"free"}`)
	wantType(t, m, "free_done")
	sameKeys(t, "refused free_done", m, "type", "state", "reason", "detail", "exit")
	if m["state"] != "refused" || m["reason"] != "needs-root" || m["exit"].(float64) != -1 {
		t.Errorf("refused %v", m)
	}
	m = e.call(c, `{"op":"free"}`)
	wantType(t, m, "free_done")
	if m["state"] != "failed" || m["reason"] != "exit-status" || m["exit"].(float64) != 3 {
		t.Errorf("failed %v", m)
	}
}

// An error with no result is an error reply with its code.
func TestFreeEngineErrorsBecomeCodes(t *testing.T) {
	e := newEnv(t)
	var err error
	e.fe.free = func(ctx context.Context, p root.Person) (memory.FreeResult, error) { return memory.FreeResult{}, err }
	e.start()
	c := e.dial(502)
	for want, ee := range map[string]error{
		CodeBusy:     engine.ErrBusy,
		CodeNotAdmin: root.ErrNotAdmin,
		CodeNoPerson: root.ErrNoPerson,
		CodeFailed:   errors.New("something else"),
	} {
		err = ee
		wantErr(t, e.call(c, `{"op":"free"}`), want)
	}
}

// The request has no fields.
func TestFreeTakesNoFields(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{`{"op":"free","dry_run":true}`, `{"op":"free","modules":[]}`, `{"op":"free","uid":501}`, `{"op":"free","path":"/"}`} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.count("free") != 0 {
		t.Error("a bad request reached the engine")
	}
	wantType(t, e.call(c, `{"id":"x","op":"free"}`), "free_done") // the id is allowed on every request
}

func TestFreeIsRefusedLikeOtherOps(t *testing.T) {
	e := newEnv(t)
	e.start()
	wantErr(t, e.call(e.dial(700), `{"op":"free"}`), CodeNotAdmin)
	wantErr(t, e.call(e.dial(500), `{"op":"free"}`), CodeNoPerson)
	wantErr(t, e.call(e.dial(0), `{"op":"free"}`), CodeNoPerson)
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
}

func TestFreeBelowTheFloorIsRefused(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) { c.Floor = FloorState{Floor: 300, Older: true} })
	wantErr(t, e.call(e.dial(502), `{"op":"free"}`), CodeOlderThanBefore)
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
}

// Free takes the same slot as a scan or a run, both ways round.
func TestFreeAndAScanExcludeEachOther(t *testing.T) {
	e := newEnv(t)
	releaseScan, releaseFree := make(chan struct{}), make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-releaseScan:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.fe.free = func(ctx context.Context, p root.Person) (memory.FreeResult, error) {
		<-releaseFree
		return memory.FreeResult{State: memory.StateDone}, nil
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	scan := a.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan", func() bool { return e.fe.count("scan") == 1 })
	wantErr(t, e.call(b, `{"op":"free"}`), CodeBusy)
	if e.fe.count("free") != 0 {
		t.Error("a busy free reached the engine")
	}
	close(releaseScan)
	if _, _, err := scan.Wait(); err != nil {
		t.Fatal(err)
	}
	free := a.Go([]byte(`{"op":"free"}`))
	waitFor(t, "the free", func() bool { return e.fe.count("free") == 1 })
	wantErr(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"free"}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"restore","record":"`+hex32+`","dry_run":true}`), CodeBusy)
	wantType(t, e.call(b, `{"op":"hello"}`), "hello") // reads do not wait
	close(releaseFree)
	r, _, err := free.Wait()
	if err != nil {
		t.Fatal(err)
	}
	wantType(t, parse(t, r), "free_done")
	wantType(t, e.call(b, `{"op":"free"}`), "free_done")
}

// A cancel by request id stops a free that waits.
func TestFreeCanBeCancelledByRequestID(t *testing.T) {
	e := newEnv(t)
	e.fe.free = func(ctx context.Context, p root.Person) (memory.FreeResult, error) {
		<-ctx.Done()
		return memory.FreeResult{State: "failed", Reason: "cancelled", Exit: -1}, nil
	}
	e.start()
	c := e.dial(502)
	f := c.Go([]byte(`{"id":"free1","op":"free"}`))
	waitFor(t, "the free", func() bool { return e.fe.count("free") == 1 })
	wantType(t, e.call(c, `{"op":"cancel","request":"free1"}`), "ok")
	r, _, err := f.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if m := parse(t, r); m["type"] != "free_done" || m["reason"] != "cancelled" {
		t.Errorf("free %v", m)
	}
}

// ---- over the real root engine ----

// freeMac makes memory's seams answer as a Mac with root and a purge that is
// counted; nothing real runs.
type freeMac struct {
	mu    sync.Mutex
	runs  int
	block chan struct{}
}

func installFreeMac(t *testing.T) *freeMac {
	t.Helper()
	m := &freeMac{}
	var reads uint64
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		reads++
		return memory.Raw{PageSize: 16384, Installed: 16 << 30, Internal: 400000, Purgeable: 50000, Wired: 150000,
			Compressor: 100000, External: 200000, Free: 20000 + reads*1000, Level: 1}, nil
	}))
	t.Cleanup(memory.SetSelfForTest(180, 1, "/Library/PrivilegedHelperTools/preen-helper"))
	t.Cleanup(memory.SetUserForTest(0, 0))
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
	t.Cleanup(memory.SetPurgeForTest(func(ctx context.Context) (int, string, error) {
		m.mu.Lock()
		m.runs++
		b := m.block
		m.mu.Unlock()
		if b != nil {
			select {
			case <-b:
			case <-ctx.Done():
			}
		}
		return 0, "", nil
	}))
	return m
}

func (m *freeMac) ran() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runs
}

func TestFreeOverTheRealRootEngine(t *testing.T) {
	r := newRealEnv(t)
	mac := installFreeMac(t)
	uid := uint32(os.Getuid())
	c := r.dial(uid)

	m := r.call(c, `{"id":"f","op":"free"}`)
	wantType(t, m, "free_done")
	if m["state"] != "done" || m["id"] != "f" || m["exit"].(float64) != 0 || m["before"] == nil || m["after"] == nil || mac.ran() != 1 {
		t.Fatalf("free_done %v, purge %d", m, mac.ran())
	}
	sameKeys(t, "free_done", m, "id", "type", "state", "exit", "before", "after")
	if b := m["before"].(map[string]any); b["installed"].(float64) != 16<<30 || b["page_size"].(float64) != 16384 {
		t.Errorf("before %v", b)
	}

	// Root's log has the person's lines, from the helper's person and not from SUDO_UID.
	var persons []uint32
	err := r.re.Records().ReadEntries(func(e records.Entry) error {
		if e.Root != nil && e.Root.Action == "free" {
			persons = append(persons, e.Root.Person)
		}
		return nil
	})
	if err != nil || len(persons) != 2 || persons[0] != uid || persons[1] != uid {
		t.Errorf("log lines for persons %v (%v)", persons, err)
	}

	// Not an administrator: the helper's own check and the engine's say no, and
	// nothing runs.
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	wantErr(t, r.call(c, `{"op":"free"}`), CodeNotAdmin)
	root.SetAdminForTest(func(uint32) (bool, error) { return true, nil })
	// A user id with no person.
	wantErr(t, r.call(r.dial(uid+1), `{"op":"free"}`), CodeNoPerson)
	if mac.ran() != 1 {
		t.Errorf("purge ran %d times", mac.ran())
	}
}

// A second free while one runs is busy at the helper, and the first one ends
// normally; then free works again.
func TestFreeOverTheRealRootEngineIsBusyWhileItRuns(t *testing.T) {
	r := newRealEnv(t)
	mac := installFreeMac(t)
	mac.block = make(chan struct{})
	c1, c2 := r.dial(uint32(os.Getuid())), r.dial(uint32(os.Getuid()))
	first := c1.Go([]byte(`{"op":"free"}`))
	waitFor(t, "purge", func() bool { return mac.ran() == 1 })
	wantErr(t, r.call(c2, `{"op":"free"}`), CodeBusy)
	wantErr(t, r.call(c2, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	close(mac.block)
	raw, _, err := first.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if m := parse(t, raw); m["type"] != "free_done" || m["state"] != "done" {
		t.Errorf("first free %v", m)
	}
	mac.mu.Lock()
	mac.block = nil
	mac.mu.Unlock()
	wantType(t, r.call(c2, `{"op":"free"}`), "free_done")
	if mac.ran() != 2 {
		t.Errorf("purge ran %d times", mac.ran())
	}
}

// A helper below the floor does not free, over the real engine either.
func TestFreeOverTheRealRootEngineBelowTheFloor(t *testing.T) {
	r := newRealEnv(t)
	mac := installFreeMac(t)
	r.h.cfg.Floor = FloorState{Floor: 300, Older: true}
	wantErr(t, r.call(r.dial(uint32(os.Getuid())), `{"op":"free"}`), CodeOlderThanBefore)
	if mac.ran() != 0 {
		t.Error("purge ran")
	}
}
