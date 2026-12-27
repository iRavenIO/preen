//go:build preentest

package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

func TestFollowKeepsFewVersionsOfAProcess(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	f := r.m.follow
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.users[cutUID]
	start := r.w.procs[101].start
	var v uint32
	for i := range 5000 {
		v = uint32(1000 + i)
		f.place(cutUID, u, followEvent{Kind: followExec, PID: 101, Version: v, Start: start})
	}
	kept := 0
	for k := range u.byVer {
		if k.pid == 101 {
			kept++
		}
	}
	if kept > maxFollowVersions {
		t.Errorf("%d versions of one process are kept", kept)
	}
	if n, _ := f.place(cutUID, u, followEvent{Kind: "fork", PID: 101, Version: v - 1}); n == nil || n.pid != 101 {
		t.Errorf("an event of the version before the last is not told: %v", n)
	}
}

func TestFollowQueueIsBoundedInBytes(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	big := strings.Repeat("a", 100<<10)
	events := make([]followEvent, 200)
	for i := range events {
		p := r.w.procs[101]
		events[i] = followEvent{Kind: "fork", PID: 101, Version: p.version, Path: big}
	}
	r.m.follow.take(r.c, r.m.follow.seq, 0, events)
	u := r.m.follow.users[cutUID]
	if u.size > maxFollowWaitingBytes || u.dropped == 0 {
		t.Fatalf("%d bytes wait, %d dropped", u.size, u.dropped)
	}
	n := len(u.queue)
	out := r.poll(cutUID, 0)
	r.poll(cutUID, out.Next)
	if len(u.queue) >= n {
		t.Fatal("nothing was freed")
	}
	size := 0
	for _, b := range u.queue {
		size += len(b)
	}
	if u.size != size {
		t.Errorf("size is %d, %d bytes wait", u.size, size)
	}
}

func TestFollowReadyOfAReplacedMonitorIsNotTaken(t *testing.T) {
	r := newFollowRig(t, false)
	r.c.dead.Store(true)
	r.m.follow.ready(r.c)
	if r.m.follow.conn != nil {
		t.Fatal("a connection that is gone follows")
	}
}

func TestFollowTellsOfATableThatCannotBeRead(t *testing.T) {
	r := newFollowRig(t, true)
	r.m.cfg.System.Table = func() ([]procs.Row, error) { return nil, errors.New("no") }
	r.follow(cutUID, 100)
	if out := r.poll(cutUID, 0); out.Dropped == 0 {
		t.Fatal("nothing is told as lost")
	}
}

func TestNothingStartsAfterExit(t *testing.T) {
	e, fw := fwEnv(t)
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, `{"op":"exit"}`), "ok")
	for _, raw := range []string{`{"op":"scan","modules":["cleanup"]}`,
		`{"op":"free"}`, `{"op":"fw_enable","on":true}`} {
		wantErr(t, e.call(c, raw), CodeBusy)
	}
	if e.fe.total() != 0 || fw.count() != 0 {
		t.Errorf("engine %d, firewall %d", e.fe.total(), fw.count())
	}
	wantType(t, e.call(c, `{"op":"exit"}`), "ok")
}

func TestExitIsBusyWhileATimedRuleOrACutIsInForce(t *testing.T) {
	w := newCutWorld(t)
	cuts := w.cutter()
	cut(t, cuts, w.named(100))
	e, fw := fwEnv(t)
	e.start(func(c *Config) { c.Cuts = cuts })
	c := e.dial(502)
	wantErr(t, e.call(c, `{"op":"exit"}`), CodeBusy)
	cuts.Uncut(cutUID, label)
	fw.timer = 1
	wantErr(t, e.call(c, `{"op":"exit"}`), CodeBusy)
	// A refused exit leaves the helper as it was.
	wantType(t, e.call(c, `{"op":"fw_enable","on":true}`), "fw_state")
	fw.mu.Lock()
	fw.timer = 0
	fw.mu.Unlock()
	wantType(t, e.call(c, `{"op":"exit"}`), "ok")
	if _, _, code := cuts.Cut(cutUID, 301, label, w.named(100)); code != CodeBusy {
		t.Errorf("a cut was taken after exit: %q", code)
	}
}

func TestACancelBeforeAChangeThatCannotBeCancelled(t *testing.T) {
	e, fw := fwEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{`{"id":"q","op":"fw_enable","on":false}`, `{"id":"q","op":"btm_reset","dry_run":false}`} {
		wantType(t, e.call(c, `{"op":"cancel","request":"q"}`), "ok")
		wantErr(t, e.call(c, raw), CodeCancelled)
	}
	if e.fe.total() != 0 || fw.count() != 0 {
		t.Errorf("engine %d, firewall %d", e.fe.total(), fw.count())
	}
}

// A part that is not the last follows its connection, so that a closed one
// leaves no staging file.
func TestAListPartFollowsItsConnection(t *testing.T) {
	e, fw := fwEnv(t)
	fw.enter, fw.hold = make(chan struct{}, 1), make(chan struct{})
	e.start()
	c := e.dial(502)
	go func() { _, _, _ = c.Call([]byte(partReq(0, false, listNames(2)))) }()
	recv(t, fw.enter)
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	waitFor(t, "the connection to end", func() bool { return e.fwCtxErr() != nil })
	close(fw.hold)
	recv(t, closed)
	fw.mu.Lock()
	defer fw.mu.Unlock()
	if fw.ctxErr == nil {
		t.Fatal("the part did not see its connection go")
	}
}

// The monotonic reading stands still while the Mac sleeps: ages are taken from
// the wall clock.
func TestTheClockOfTheHandlerIsTheWallClock(t *testing.T) {
	for _, h := range []*Handler{{}, {cfg: Config{Clock: time.Now}}} {
		if now := h.now(); now.String() != now.Round(0).String() {
			t.Errorf("a monotonic reading is kept: %v", now)
		}
	}
}

func TestAccessFollowsNoLinkAndTakesOnlyAFolder(t *testing.T) {
	dir := t.TempDir()
	file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{dir: AccessYes, file: AccessUnknown, link: AccessUnknown, dir + "/none": AccessUnknown} {
		if got := canOpenFolder(path); got != want {
			t.Errorf("%s: %s, want %s", filepath.Base(path), got, want)
		}
	}
}

func TestMonitorKeepOfAMovedFileIsWrittenWhenItIsBack(t *testing.T) {
	m, _, _, path, _ := recheckHub(t, MonitorConfig{Kept: &memKeep{}})
	find := items(t, m)[0]["id"].(string)
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	movedItems(t, m)
	wantType(t, appCall(t, m, OpMonitorKeep, find), "ok")
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	movedItems(t, m)
	settled(t, m)
	idle(t, m)
	got := movedItems(t, m)
	if st, err := m.held.store.Matcher(); err != nil || !st.Has(testSHA, path) {
		t.Fatalf("the keep list does not name the file: %v %v", err, got)
	}
	if len(got) != 1 || got[0]["kept_lasts"] != true {
		t.Fatalf("items %v", got)
	}
}

type failingHeld struct{ tried chan struct{} }

func (failingHeld) Load() ([]SavedFinding, error) { return nil, nil }
func (f failingHeld) Save([]SavedFinding) error {
	f.tried <- struct{}{}
	return errors.New("full")
}

func TestMonitorFailedSaveIsTriedAgain(t *testing.T) {
	store := failingHeld{make(chan struct{})}
	release := make(chan struct{})
	after := func(d time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		if d != saveRetry {
			c <- time.Time{}
			return c
		}
		go func() { <-release; c <- time.Time{} }()
		return c
	}
	m, _, _ := heldHub(t, MonitorConfig{Saved: store, SaveAfter: after})
	add(m, harm(scan.CheckMalware, "/x/1", scan.FileID{Ino: 1}))
	recv(t, store.tried)
	release <- struct{}{}
	recv(t, store.tried)
	// Close writes once more.
	go func() { <-store.tried }()
}

func TestMonitorFullListStillSavesWhatWaits(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	h := m.held
	h.mu.Lock()
	for range maxHeld {
		h.entries = append(h.entries, &heldEntry{id: newFindingID()})
	}
	h.restoring = []*SavedFinding{{ID: "waiting"}}
	h.gone = []goneEntry{{&heldEntry{id: "gone"}, time.Now()}}
	h.mu.Unlock()
	if got := len(h.snapshot()); got != maxHeld+2 {
		t.Fatalf("%d saved", got)
	}
}

func TestMonitorToldVersionsAreBounded(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	id := scan.FileID{Ino: 1}
	for i := range 200 {
		id.CtimeSec = int64(i)
		add(m, harm(scan.CheckMalware, "/x/1", id))
	}
	m.held.mu.Lock()
	defer m.held.mu.Unlock()
	if n := len(m.held.entries[0].told); n > maxToldVersions {
		t.Fatalf("%d versions", n)
	}
}

func TestMonitorMovedFileIsNotReadForAGoneClientOrWhenHuge(t *testing.T) {
	reads := 0
	old := hashOf
	hashOf = func(r io.Reader, size int64) string { reads++; return old(r, size) }
	t.Cleanup(func() { hashOf = old })
	m, _, _, path, _ := recheckHub(t, MonitorConfig{Kept: &memKeep{}})
	sum := sha256.Sum256([]byte("x"))
	m.held.mu.Lock()
	m.held.entries[0].sha256 = hex.EncodeToString(sum[:])
	m.held.mu.Unlock()
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	m.appRequestCtx(gone, Request{Op: OpMonitorFound, Moved: true})
	if reads != 0 {
		t.Errorf("read for a client that went: %d", reads)
	}
	// A sparse file: nothing of it is read.
	if err := os.Truncate(path+".away", maxMovedRead+1); err != nil {
		t.Fatal(err)
	}
	m.held.mu.Lock()
	m.held.entries[0].file.Size = maxMovedRead + 1
	m.held.mu.Unlock()
	if got := movedItems(t, m); len(got) != 1 || got[0]["moved_to"] != nil || reads != 0 {
		t.Errorf("reads %d, items %v", reads, got)
	}
}

func TestMonitorOneProgramCheckDoesNotHoldTheNext(t *testing.T) {
	f := newFake(1)
	open := f.gate("/large")
	defer open()
	_, c := checkHub(t, MonitorConfig{Load: loads(f)})
	monCall(t, c, monHello)
	later(t, c, checkReq("/large", 1))
	recv(t, f.started)
	recv(t, later(t, c, checkReq("/small", 2)))
}

// stuckCuts is a store whose writes fail, or wait to be let go.
type stuckCuts struct {
	mu            sync.Mutex
	saves         int
	in, let       chan struct{}
	fail, blocked bool
}

func (s *stuckCuts) Load() ([]byte, error) { return nil, nil }
func (s *stuckCuts) Save([]byte) error {
	s.mu.Lock()
	s.saves++
	fail, blocked := s.fail, s.blocked
	s.mu.Unlock()
	if blocked {
		s.in <- struct{}{}
		<-s.let
	}
	if fail {
		return errors.New("full")
	}
	return nil
}

func TestCutStoreThatFailsIsNotWrittenAtEveryLook(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	s := &stuckCuts{fail: true}
	c.cfg.Store = s
	cut(t, c, w.named(100))
	for range 10 {
		w.tick()
	}
	if s.saves != 1 || len(w.lines) != 1 {
		t.Fatalf("%d writes, log %q", s.saves, w.lines)
	}
	// A cut taken back is written too, later, with nothing cut.
	c.Uncut(cutUID, label)
	w.now = w.now.Add(cutSaveRetry)
	s.fail = false
	w.tick()
	if s.saves != 2 {
		t.Fatalf("%d writes", s.saves)
	}
}

func TestCutCheckDoesNotWaitForTheDisk(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	s := &stuckCuts{blocked: true, in: make(chan struct{}), let: make(chan struct{})}
	c.cfg.Store = s
	done := make(chan struct{})
	go func() { c.Cut(cutUID, 301, label, w.named(100)); close(done) }()
	recv(t, s.in)
	answer := make(chan bool, 1)
	go func() { answer <- c.Check(101, w.procs[101].version) }()
	if !recv(t, answer) {
		t.Error("101 is not cut")
	}
	close(s.let)
	recv(t, done)
}

func TestSendWaitsForRoomAndEndsWithTheConnection(t *testing.T) {
	w := newWindow()
	if !w.take(maxUnsent + 1) {
		t.Fatal("a message larger than the window does not go alone")
	}
	got := make(chan bool)
	go func() { got <- w.take(1) }()
	w.give(maxUnsent + 1)
	if !recv(t, got) {
		t.Fatal("room was not given")
	}
	go func() { got <- w.take(maxUnsent) }()
	w.close()
	if recv(t, got) {
		t.Fatal("a closed connection takes more")
	}
}

func TestSilentConnectionsOfAUserAreBounded(t *testing.T) {
	s := silent{}
	for i := range uintptr(maxSilent) {
		if _, full := s.add(501, i); full {
			t.Fatal("full too early")
		}
	}
	if _, full := s.add(502, 1000); full {
		t.Fatal("one user fills the room of another")
	}
	if oldest, full := s.add(501, 2000); !full || oldest != 0 {
		t.Fatalf("%d %v", oldest, full)
	}
	s.remove(501, 2000)
	if _, full := s.add(501, 2001); full {
		t.Fatal("a removed one still counts")
	}
}

func TestADuplicateKeyIsRefusedAtAnyDepth(t *testing.T) {
	for _, raw := range []string{
		`{"op":"plan","session":"s","items":["a"],"confirmed":{"a":false,"a":true}}`,
		`{"op":"fw_change","change":"add","rule":{"action":"allow","action":"block","kind":"ip","value":"203.0.113.7","direction":"out"}}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestTheQuarantineListSaysWhatItLeftOut(t *testing.T) {
	e := newEnv(t)
	e.fe.pquar = func(context.Context, root.Person) ([]act.ListEntry, error) {
		return make([]act.ListEntry, maxQuarantineEntries+1), nil
	}
	e.start()
	m := e.call(e.dial(502), `{"op":"protect_quarantine"}`)
	if m["more"] != 1.0 {
		t.Fatalf("more %v", m["more"])
	}
}
