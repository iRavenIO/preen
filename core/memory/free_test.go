//go:build preentest

package memory

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/records"
)

var _ FreeLogger = (*records.Store)(nil)

// freeLog notes each line and the order of events shared with the command.
type freeLog struct {
	mu     sync.Mutex
	events *[]string
	failOn int // the call number that fails, from 1; 0 for none
	calls  int
	lines  []records.FreeRecord
}

func (l *freeLog) AppendFree(f records.FreeRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.events != nil {
		*l.events = append(*l.events, "log:"+string(f.State))
	}
	if l.calls == l.failOn {
		return errors.New("disk full")
	}
	l.lines = append(l.lines, f)
	return nil
}

func (l *freeLog) states() string {
	var out []string
	for _, f := range l.lines {
		out = append(out, string(f.State))
	}
	return strings.Join(out, ",")
}

// freeWorld is a fake machine for Free: who the engine is, what the file
// system says about purge and its folders, and what the command does.
type freeWorld struct {
	runs   atomic.Int32
	reads  atomic.Int32
	events []string
	meta   map[string]fileMetaFake
	run    func(ctx context.Context) (int, string, error)
}

type fileMetaFake struct {
	mode fs.FileMode
	uid  uint32
	err  error
}

func trustedMeta() map[string]fileMetaFake {
	return map[string]fileMetaFake{
		"/usr/sbin/purge": {mode: 0o755, uid: 0},
		"/usr/sbin":       {mode: fs.ModeDir | 0o755, uid: 0},
		"/usr":            {mode: fs.ModeDir | 0o755, uid: 0},
		"/":               {mode: fs.ModeDir | 0o755, uid: 0},
	}
}

// newFreeWorld sets the seams for a root engine and a trusted purge that ends
// with status 0. Nothing here can reach a real command or a real file.
func newFreeWorld(t *testing.T) *freeWorld {
	t.Helper()
	w := &freeWorld{meta: trustedMeta()}
	t.Cleanup(SetSelfForTest(100, 1, "/x/preen"))
	t.Cleanup(SetUserForTest(0, 0))
	t.Cleanup(SetFreePauseForTest(time.Millisecond))
	t.Cleanup(SetKernelForTest(func() (Raw, error) {
		n := w.reads.Add(1)
		r := recorded()
		// The figures change once the command has run.
		if w.runs.Load() > 0 {
			r.External += 1000
			r.Free += uint64(n)
		}
		return r, nil
	}))
	t.Cleanup(SetFileMetaForTest(func(p string) (fs.FileMode, uint32, error) {
		m, ok := w.meta[p]
		if !ok {
			return 0, 0, fs.ErrNotExist
		}
		return m.mode, m.uid, m.err
	}))
	t.Cleanup(SetPurgeForTest(func(ctx context.Context) (int, string, error) {
		w.runs.Add(1)
		w.events = append(w.events, "run")
		if w.run != nil {
			return w.run(ctx)
		}
		return 0, "", nil
	}))
	return w
}

func TestFreeNotRootIsRefusedAndLogged(t *testing.T) {
	for _, ids := range [][2]uint32{{501, 501}, {0, 501}, {501, 502}} {
		w := newFreeWorld(t)
		defer SetUserForTest(ids[0], ids[1])()
		l := &freeLog{}
		res, err := Free(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		if res.State != StateRefused || res.Reason != ReasonNeedsRoot || res.Exit != -1 || res.Before != nil || res.After != nil {
			t.Errorf("uid %v: res = %+v", ids, res)
		}
		if w.runs.Load() != 0 {
			t.Errorf("uid %v: the command ran", ids)
		}
		if l.states() != "refused" || l.lines[0].Reason != ReasonNeedsRoot || l.lines[0].Exit != -1 {
			t.Errorf("uid %v: log = %+v", ids, l.lines)
		}
	}
}

// Only the effective user counts: a real user of root with another effective
// user is not root, and the reverse is.
func TestFreeUsesTheEffectiveUser(t *testing.T) {
	w := newFreeWorld(t)
	defer SetUserForTest(501, 0)()
	res, err := Free(context.Background(), &freeLog{})
	if err != nil || res.State != StateDone || w.runs.Load() != 1 {
		t.Errorf("res = %+v, %v, runs %d", res, err, w.runs.Load())
	}
}

func TestFreeRunsOnceWithBeforeAndAfter(t *testing.T) {
	w := newFreeWorld(t)
	l := &freeLog{events: &w.events}
	res, err := Free(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != StateDone || res.Reason != "" || res.Exit != 0 || w.runs.Load() != 1 {
		t.Fatalf("res = %+v, runs %d", res, w.runs.Load())
	}
	if res.Before == nil || res.After == nil || res.Before.Free == res.After.Free {
		t.Errorf("before %+v after %+v", res.Before, res.After)
	}
	if got := strings.Join(w.events, " "); got != "log:asked run log:done" {
		t.Errorf("order = %s", got)
	}
	if l.states() != "asked,done" || l.lines[1].Exit != 0 {
		t.Errorf("log = %+v", l.lines)
	}
}

func TestFreeUntrustedToolRunsNothing(t *testing.T) {
	cases := map[string]func(m map[string]fileMetaFake){
		"missing":          func(m map[string]fileMetaFake) { delete(m, "/usr/sbin/purge") },
		"lookup error":     func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{err: errors.New("denied")} },
		"link":             func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: fs.ModeSymlink | 0o755} },
		"folder":           func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: fs.ModeDir | 0o755} },
		"wrong owner":      func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: 0o755, uid: 501} },
		"group writable":   func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: 0o775} },
		"other writable":   func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: 0o757} },
		"not executable":   func(m map[string]fileMetaFake) { m["/usr/sbin/purge"] = fileMetaFake{mode: 0o644} },
		"sbin writable":    func(m map[string]fileMetaFake) { m["/usr/sbin"] = fileMetaFake{mode: fs.ModeDir | 0o775} },
		"sbin other write": func(m map[string]fileMetaFake) { m["/usr/sbin"] = fileMetaFake{mode: fs.ModeDir | 0o757} },
		"sbin owner":       func(m map[string]fileMetaFake) { m["/usr/sbin"] = fileMetaFake{mode: fs.ModeDir | 0o755, uid: 501} },
		"sbin link":        func(m map[string]fileMetaFake) { m["/usr/sbin"] = fileMetaFake{mode: fs.ModeSymlink | 0o755} },
		"sbin file":        func(m map[string]fileMetaFake) { m["/usr/sbin"] = fileMetaFake{mode: 0o755} },
		"sbin missing":     func(m map[string]fileMetaFake) { delete(m, "/usr/sbin") },
		"usr writable":     func(m map[string]fileMetaFake) { m["/usr"] = fileMetaFake{mode: fs.ModeDir | 0o775} },
		"usr owner":        func(m map[string]fileMetaFake) { m["/usr"] = fileMetaFake{mode: fs.ModeDir | 0o755, uid: 501} },
		"usr link":         func(m map[string]fileMetaFake) { m["/usr"] = fileMetaFake{mode: fs.ModeSymlink | 0o755} },
		"root writable":    func(m map[string]fileMetaFake) { m["/"] = fileMetaFake{mode: fs.ModeDir | 0o777} },
		"root owner":       func(m map[string]fileMetaFake) { m["/"] = fileMetaFake{mode: fs.ModeDir | 0o755, uid: 501} },
	}
	for name, mod := range cases {
		w := newFreeWorld(t)
		mod(w.meta)
		l := &freeLog{}
		res, err := Free(context.Background(), l)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.State != StateFailed || res.Reason != ReasonToolUntrusted || res.Detail == "" || res.Exit != -1 {
			t.Errorf("%s: res = %+v", name, res)
		}
		if w.runs.Load() != 0 || w.reads.Load() != 0 {
			t.Errorf("%s: something ran (runs %d, reads %d)", name, w.runs.Load(), w.reads.Load())
		}
		if l.states() != "failed" || l.lines[0].Reason != ReasonToolUntrusted {
			t.Errorf("%s: log = %+v", name, l.lines)
		}
	}
}

// Without any file lookup in the seam, nothing is trusted and nothing runs.
func TestFreeWithNoLookupRunsNothing(t *testing.T) {
	w := newFreeWorld(t)
	seamMu.Lock()
	prev := statStub
	statStub = nil
	seamMu.Unlock()
	defer func() { seamMu.Lock(); statStub = prev; seamMu.Unlock() }()
	res, err := Free(context.Background(), &freeLog{})
	if err != nil || res.Reason != ReasonToolUntrusted || w.runs.Load() != 0 {
		t.Errorf("res = %+v, %v, runs %d", res, err, w.runs.Load())
	}
}

func TestFreeCommandFailures(t *testing.T) {
	cases := map[string]struct {
		run    func(ctx context.Context) (int, string, error)
		reason string
		exit   int
		inText string
	}{
		"non-zero":  {func(context.Context) (int, string, error) { return 1, "purge: no", nil }, ReasonExitStatus, 1, "purge: no"},
		"signalled": {func(context.Context) (int, string, error) { return -1, "", nil }, ReasonExitStatus, -1, "ended from outside"},
		"error":     {func(context.Context) (int, string, error) { return -1, "", errors.New("start failed") }, ReasonRunError, -1, "start failed"},
		"timeout":   {func(context.Context) (int, string, error) { return -1, "partial", ErrPurgeTimeout }, ReasonTimeout, -1, "partial"},
	}
	for name, c := range cases {
		w := newFreeWorld(t)
		w.run = c.run
		l := &freeLog{}
		res, err := Free(context.Background(), l)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.State != StateFailed || res.Reason != c.reason || res.Exit != c.exit || !strings.Contains(res.Detail, c.inText) {
			t.Errorf("%s: res = %+v", name, res)
		}
		if res.Before == nil || res.After == nil {
			t.Errorf("%s: figures missing", name)
		}
		if l.states() != "asked,failed" || l.lines[1].Reason != c.reason || l.lines[1].Exit != c.exit {
			t.Errorf("%s: log = %+v", name, l.lines)
		}
	}
}

func TestFreeCancelledDuringTheRun(t *testing.T) {
	w := newFreeWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.run = func(ctx context.Context) (int, string, error) {
		cancel()
		<-ctx.Done()
		return -1, "", ctx.Err()
	}
	l := &freeLog{}
	res, err := Free(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != StateFailed || res.Reason != ReasonCancelled || l.states() != "asked,failed" {
		t.Errorf("res = %+v, log = %+v", res, l.lines)
	}
}

func TestFreeCancelledBeforeAnythingRunsNothing(t *testing.T) {
	w := newFreeWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l := &freeLog{}
	if _, err := Free(ctx, l); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if w.runs.Load() != 0 || l.calls != 0 {
		t.Errorf("runs %d, log calls %d", w.runs.Load(), l.calls)
	}
}

func TestFreeFirstLogLineFailingRunsNothing(t *testing.T) {
	w := newFreeWorld(t)
	l := &freeLog{failOn: 1}
	res, err := Free(context.Background(), l)
	if !errors.Is(err, ErrLog) {
		t.Fatalf("err = %v", err)
	}
	if res.State != StateFailed || res.Reason != ReasonLogFailed || w.runs.Load() != 0 {
		t.Errorf("res = %+v, runs %d", res, w.runs.Load())
	}
	if l.calls != 1 {
		t.Errorf("log calls = %d, want 1", l.calls)
	}
}

func TestFreeOutcomeLineFailingIsReported(t *testing.T) {
	w := newFreeWorld(t)
	l := &freeLog{failOn: 2}
	res, err := Free(context.Background(), l)
	if !errors.Is(err, ErrLog) {
		t.Fatalf("err = %v", err)
	}
	if res.State != StateDone || w.runs.Load() != 1 || !strings.Contains(res.Detail, "could not be written") {
		t.Errorf("res = %+v", res)
	}
}

func TestFreeRefusalLogFailureIsReported(t *testing.T) {
	newFreeWorld(t)
	defer SetUserForTest(501, 501)()
	res, err := Free(context.Background(), &freeLog{failOn: 1})
	if !errors.Is(err, ErrLog) || res.State != StateRefused || res.Reason != ReasonNeedsRoot {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

func TestFreeNoIdentityFailsClosed(t *testing.T) {
	w := newFreeWorld(t)
	seamMu.Lock()
	prev := selfStub
	selfStub = nil
	seamMu.Unlock()
	defer func() { seamMu.Lock(); selfStub = prev; seamMu.Unlock() }()
	l := &freeLog{}
	res, err := Free(context.Background(), l)
	if err != nil || res.State != StateFailed || res.Reason != ReasonNoIdentity || w.runs.Load() != 0 || l.states() != "failed" {
		t.Errorf("res = %+v, %v, runs %d, log %v", res, err, w.runs.Load(), l.lines)
	}
}

func TestFreeNoLogger(t *testing.T) {
	w := newFreeWorld(t)
	if _, err := Free(context.Background(), nil); err == nil || w.runs.Load() != 0 {
		t.Errorf("err = %v, runs %d", err, w.runs.Load())
	}
}

func TestFreeBusy(t *testing.T) {
	w := newFreeWorld(t)
	started, release := make(chan struct{}), make(chan struct{})
	w.run = func(ctx context.Context) (int, string, error) {
		close(started)
		<-release
		return 0, "", nil
	}
	first := make(chan FreeResult, 1)
	go func() {
		res, _ := Free(context.Background(), &freeLog{})
		first <- res
	}()
	<-started
	l := &freeLog{}
	res, err := Free(context.Background(), l)
	if err != nil || res.State != StateRefused || res.Reason != ReasonBusy || l.states() != "refused" {
		t.Errorf("second: res = %+v, %v, log %+v", res, err, l.lines)
	}
	close(release)
	if r := <-first; r.State != StateDone {
		t.Errorf("first: %+v", r)
	}
	if w.runs.Load() != 1 {
		t.Errorf("runs = %d, want 1", w.runs.Load())
	}
	// Free again once the first has ended.
	w.run = nil
	if r, _ := Free(context.Background(), &freeLog{}); r.State != StateDone {
		t.Errorf("after: %+v", r)
	}
}

func TestFreeWithUnreadableFiguresStillRuns(t *testing.T) {
	w := newFreeWorld(t)
	defer SetKernelForTest(func() (Raw, error) { return Raw{}, errors.New("no figures") })()
	res, err := Free(context.Background(), &freeLog{})
	if err != nil || res.State != StateDone || res.Before != nil || res.After != nil || w.runs.Load() != 1 {
		t.Errorf("res = %+v, %v", res, err)
	}
}

// Only our own limit is a timeout, and only while the caller is still waiting.
func TestFreeTimeoutOnlyWhenTheCallerIsAlive(t *testing.T) {
	cases := map[string]struct {
		err    error
		reason string
		stop   bool // the caller cancels while the command runs
	}{
		"own limit, caller alive":   {ErrPurgeTimeout, ReasonTimeout, false},
		"caller deadline":           {context.DeadlineExceeded, ReasonCancelled, false},
		"caller cancel":             {context.Canceled, ReasonCancelled, true},
		"own limit, caller cancels": {ErrPurgeTimeout, ReasonCancelled, true},
	}
	for name, c := range cases {
		w := newFreeWorld(t)
		ctx, cancel := context.WithCancel(context.Background())
		w.run = func(context.Context) (int, string, error) {
			if c.stop {
				cancel()
			}
			return -1, "", c.err
		}
		res, err := Free(ctx, &freeLog{})
		cancel()
		if err != nil || res.State != StateFailed || res.Reason != c.reason {
			t.Errorf("%s: res = %+v, %v, want reason %s", name, res, err, c.reason)
		}
	}
}
