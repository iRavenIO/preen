package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// fake is a reader with written batches: a file is a list of batches, and the
// cursor offset counts those given.
type fake struct {
	name  string
	files map[string][]agentlog.Batch
	mod   map[string]time.Time
	err   map[string]error
	calls int
	froms []int64
	since []time.Time
	cut   bool // the search did not give every file
	// before runs ahead of each Read.
	before func(path string)
}

func newFake(name string) *fake {
	return &fake{name: name, files: map[string][]agentlog.Batch{}, mod: map[string]time.Time{}, err: map[string]error{}}
}

func (f *fake) Agent() string { return f.name }

func (f *fake) add(path string, b ...agentlog.Batch) {
	f.files[path] = append(f.files[path], b...)
	f.mod[path] = t0.Add(time.Duration(len(f.files[path])) * time.Second)
}

func (f *fake) Discover(_ context.Context, _ string, since time.Time) (agentlog.Found, error) {
	f.calls++
	f.since = append(f.since, since)
	var out agentlog.Found
	for p, b := range f.files {
		out.Files = append(out.Files, agentlog.File{Path: p, Size: int64(len(b)), ModTime: f.mod[p]})
	}
	slices.SortFunc(out.Files, func(a, b agentlog.File) int { return strings.Compare(a.Path, b.Path) })
	out.Cut = f.cut
	return out, f.err["discover"]
}

func (f *fake) Read(ctx context.Context, _, path string, from agentlog.Cursor, _ agentlog.Keep) (agentlog.Batch, error) {
	f.calls++
	f.froms = append(f.froms, from.Offset)
	if f.before != nil {
		f.before(path)
	}
	if err := ctx.Err(); err != nil {
		return agentlog.Batch{Cursor: from}, err
	}
	if err := f.err[path]; err != nil {
		return agentlog.Batch{Cursor: from}, err
	}
	all := f.files[path]
	if from.Offset >= int64(len(all)) {
		return agentlog.Batch{Cursor: from}, nil
	}
	b := all[from.Offset]
	b.Cursor = agentlog.Cursor{Offset: from.Offset + 1, Open: b.Cursor.Open, Project: b.Cursor.Project}
	b.More = b.Cursor.Offset < int64(len(all))
	return b, nil
}

func act(agent, session, call string, at time.Time) agentlog.Action {
	return agentlog.Action{ID: agent + ":" + session + ":" + call, Agent: agent, Session: session, Project: "~/p",
		Kind: agentlog.KindCommand, Tool: "Bash", Target: "ls " + call, Start: at, Result: agentlog.ResultDone}
}

func news(a ...agentlog.Action) agentlog.Batch { return agentlog.Batch{New: a} }

type env struct {
	*Store
	t   *testing.T
	dir string
	now time.Time
}

func newEnv(t *testing.T, o Options, readers ...agentlog.Reader) *env {
	t.Helper()
	e := &env{t: t, dir: filepath.Join(t.TempDir(), "preen", "agentlog"), now: t0}
	if o.Now == nil {
		o.Now = func() time.Time { return e.now }
	}
	o.Home = t.TempDir()
	o.Readers = append([]agentlog.Reader{}, readers...)
	s, err := Open(e.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = s
	return e
}

func (e *env) on() *env {
	e.t.Helper()
	if err := e.SetSetting(true, KeepEverything); err != nil {
		e.t.Fatal(err)
	}
	return e
}

func (e *env) collect() Report {
	e.t.Helper()
	r, err := e.Collect(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) all(f Filter) []Action {
	e.t.Helper()
	var out []Action
	p := Page{}
	for {
		a, err := e.Actions(context.Background(), f, p)
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, a.Actions...)
		if a.Next == "" {
			return out
		}
		p.Token = a.Next
	}
}

func calls(a []Action) string {
	var s []string
	for _, v := range a {
		s = append(s, v.ID[strings.LastIndex(v.ID, ":")+1:])
	}
	return strings.Join(s, " ")
}

func want1(t *testing.T, got []Action, want string) {
	t.Helper()
	if calls(got) != want {
		t.Fatalf("actions = %q, want %q", calls(got), want)
	}
}

func TestOffReadsAndWritesNothing(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f)
	check := func() {
		t.Helper()
		if _, err := e.Collect(context.Background()); !errors.Is(err, ErrOff) {
			t.Fatalf("Collect = %v, want ErrOff", err)
		}
		if f.calls != 0 {
			t.Fatalf("an agent was read %d times while off", f.calls)
		}
	}
	check()
	if _, err := os.Lstat(e.dir); !os.IsNotExist(err) {
		t.Fatal("the folder was made while off")
	}
	if err := e.SetSetting(false, KeepActions); err != nil {
		t.Fatal(err)
	}
	e.on()
	if err := e.SetSetting(false, KeepEverything); err != nil {
		t.Fatal(err)
	}
	check()
	if names, _ := filepath.Glob(filepath.Join(e.dir, "*")); len(names) != 2 { // setting and write lock
		t.Fatalf("files while off: %v", names)
	}
	// What was stored still leaves by age, and no agent is read for it.
	e.on()
	e.collect()
	want1(t, e.all(Filter{}), "1")
	if err := e.SetSetting(false, KeepEverything); err != nil {
		t.Fatal(err)
	}
	e.now = t0.AddDate(0, 0, Days+1)
	f.calls = 0
	check()
	if days, _ := filepath.Glob(filepath.Join(e.dir, "*.jsonl")); len(days) != 0 {
		t.Fatalf("past its age while off: %v", days)
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, stateName)); bytes.Contains(b, []byte("ls 1")) {
		t.Fatal("the state still holds the last action")
	}
}

func TestOnOffKeepsLogAndSince(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	since := func() time.Time { s, _ := e.Setting(); return s.Since }
	first := since()
	e.now = t0.Add(time.Hour)
	if err := e.SetSetting(true, KeepActions); err != nil {
		t.Fatal(err)
	}
	if !since().Equal(first) || !first.Equal(t0) {
		t.Fatal("changing the choice moved since")
	}
	if err := e.SetSetting(false, KeepActions); err != nil {
		t.Fatal(err)
	}
	want1(t, e.all(Filter{}), "1")
	os.WriteFile(filepath.Join(e.dir, settingName), []byte("{"), 0o600)
	if s, _ := e.Setting(); s.On || !s.Damaged {
		t.Fatalf("a damaged setting = %+v", s)
	}
}

func TestPrivateFiles(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	check := func() {
		t.Helper()
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			t.Fatal(err)
		}
		if st, _ := os.Stat(e.dir); st.Mode().Perm() != 0o700 {
			t.Fatalf("folder mode %v", st.Mode())
		}
		for _, v := range entries {
			info, _ := v.Info()
			if info.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %v", v.Name(), info.Mode())
			}
		}
	}
	check()
	// Loosened by someone: made private again when used.
	os.Chmod(e.dir, 0o755)
	seg := filepath.Join(e.dir, dayName(t0))
	os.Chmod(seg, 0o644)
	e.all(Filter{})
	check()
}

func TestLinksAreNotFollowed(t *testing.T) {
	for _, what := range []string{"folder", "support", "segment", "state", "setting", "lock", "hardlink", "notfolder"} {
		t.Run(what, func(t *testing.T) {
			f := newFake("A")
			f.add("x", news(act("A", "s", "1", t0)))
			e := newEnv(t, Options{}, f)
			outside := t.TempDir()
			target := filepath.Join(outside, "victim")
			os.WriteFile(target, []byte("untouched"), 0o600)
			switch what {
			case "folder":
				os.MkdirAll(filepath.Dir(e.dir), 0o700)
				os.Symlink(outside, e.dir)
			case "support":
				os.Symlink(outside, filepath.Dir(e.dir))
			case "notfolder":
				os.MkdirAll(filepath.Dir(e.dir), 0o700)
				os.WriteFile(e.dir, nil, 0o600)
			default:
				e.on()
				name := map[string]string{"segment": dayName(t0), "state": stateName, "setting": settingName,
					"lock": collectLock, "hardlink": dayName(t0)}[what]
				p := filepath.Join(e.dir, name)
				os.Remove(p)
				if what == "hardlink" {
					os.Link(target, p)
				} else {
					os.Symlink(target, p)
				}
			}
			err := e.SetSetting(true, KeepEverything)
			_, cerr := e.Collect(context.Background())
			switch what {
			case "folder", "support", "notfolder":
				if err == nil {
					t.Fatal("the link was accepted")
				}
			case "segment", "lock", "hardlink":
				if cerr == nil {
					t.Fatal("the link was accepted")
				}
			case "setting":
				if !errors.Is(cerr, ErrOff) && err != nil {
					t.Fatal(err, cerr)
				}
			}
			if b, _ := os.ReadFile(target); string(b) != "untouched" {
				t.Fatalf("the target was written: %q", b)
			}
			if names, _ := os.ReadDir(outside); len(names) != 1 {
				t.Fatalf("something was made outside: %v", names)
			}
		})
	}
}

func TestWrongOwnerAndRoot(t *testing.T) {
	e := newEnv(t, Options{}).on()
	e.o.euid = func() int { return os.Geteuid() + 1 }
	if err := e.SetSetting(true, KeepEverything); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("other owner: %v", err)
	}
	if _, err := e.Collect(context.Background()); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("other owner: %v", err)
	}
	e.o.euid = func() int { return 0 }
	if err := e.SetSetting(true, KeepEverything); !errors.Is(err, ErrRoot) {
		t.Fatalf("root: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "preen", "agentlog")
	if _, err := Open(dir, Options{euid: func() int { return 0 }}); !errors.Is(err, ErrRoot) {
		t.Fatalf("root: %v", err)
	}
}

func TestCrashLosesNothing(t *testing.T) {
	for _, step := range []string{"before-segment", "after-segment", "after-seen", "state-rename"} {
		t.Run(step, func(t *testing.T) {
			f := newFake("A")
			f.add("x", news(act("A", "s", "1", t0)), news(act("A", "s", "2", t0.Add(time.Second))))
			e := newEnv(t, Options{saveEvery: time.Nanosecond}, f).on()
			dead := errors.New("crash")
			e.o.fail = func(at string) error {
				if at == step {
					return dead
				}
				return nil
			}
			if _, err := e.Collect(context.Background()); !errors.Is(err, dead) {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(e.dir, stateName)); !os.IsNotExist(err) {
				t.Errorf("cursors were written: %v", err)
			}
			e.o.fail = nil
			e.collect()
			want1(t, e.all(Filter{}), "2 1") // twice in the file is one
		})
	}
}

// The segment is on the disk whenever the cursors say it was read.
func TestSegmentBeforeCursor(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{saveEvery: time.Nanosecond}, f).on()
	dead := errors.New("crash")
	e.o.fail = func(at string) error {
		if at == "after-segment" {
			return dead
		}
		return nil
	}
	e.Collect(context.Background())
	want1(t, e.all(Filter{}), "1")
}

func TestBrokenLastLine(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	seg := filepath.Join(e.dir, dayName(t0))
	w, _ := os.OpenFile(seg, os.O_WRONLY|os.O_APPEND, 0)
	w.WriteString(`{"k":"a","at":1,"id":"A:s:cut","a":{"id":`)
	w.Close()
	a, _ := e.Actions(context.Background(), Filter{}, Page{})
	if a.Unreadable != 1 {
		t.Fatalf("unreadable = %d", a.Unreadable)
	}
	f.add("x", news(act("A", "s", "2", t0.Add(time.Second))))
	e.collect()
	a, _ = e.Actions(context.Background(), Filter{}, Page{})
	want1(t, a.Actions, "2 1")
	if a.Unreadable != 1 {
		t.Fatalf("unreadable = %d", a.Unreadable)
	}
}

func TestForkedSessionIsNotStoredTwice(t *testing.T) {
	f := newFake("A")
	first := act("A", "s", "1", t0)
	f.add("x", news(first))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	// Another process of the program: the memory is on the disk.
	copied, mine := act("A", "fork", "1", t0), act("A", "fork", "2", t0.Add(time.Second))
	b := news(copied, mine)
	b.Updates = []agentlog.Action{copied}
	b.Entries = []agentlog.Entry{
		{ID: copied.ID + ":output", Agent: "A", Session: "fork", Action: copied.ID, Time: t0, Kind: agentlog.EntryOutput},
		{ID: mine.ID + ":output", Agent: "A", Session: "fork", Action: mine.ID, Time: t0, Kind: agentlog.EntryOutput},
	}
	f.add("y", b)
	r := e.collect()
	if r.Duplicates != 3 {
		t.Fatalf("duplicates = %d", r.Duplicates)
	}
	want1(t, e.all(Filter{}), "2 1")
	got, _ := e.Entries(context.Background(), EntryQuery{Session: "fork"}, Page{})
	if len(got.Entries) != 1 || got.Entries[0].Action != mine.ID {
		t.Fatalf("entries = %+v", got.Entries)
	}
}

func TestSeenIsBounded(t *testing.T) {
	f := newFake("A")
	e := newEnv(t, Options{maxSeen: 4}, f).on()
	for i := range 20 {
		f.add("x", news(act("A", "s", strconv.Itoa(i), t0.Add(time.Duration(i)*time.Second))))
		e.collect()
	}
	st, _ := os.Stat(filepath.Join(e.dir, seenName))
	if st.Size() > 8*seenRecord {
		t.Fatalf("memory file of %d bytes", st.Size())
	}
	// The oldest is forgotten and stored again, a late one is not.
	f.add("y", news(act("A", "fork", "0", t0), act("A", "fork", "19", t0.Add(19*time.Second))))
	if r := e.collect(); r.Duplicates != 1 || r.Actions != 1 {
		t.Fatalf("report = %+v", r)
	}
}

func TestUpdateAfterTheDayChanged(t *testing.T) {
	f := newFake("A")
	open := act("A", "s", "1", t0)
	open.Result = agentlog.ResultOpen
	f.add("x", news(open))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	e.now = t0.Add(36 * time.Hour)
	done := open
	done.Result, done.End = agentlog.ResultFailed, e.now
	f.add("x", agentlog.Batch{Updates: []agentlog.Action{done}})
	e.collect()
	got := e.all(Filter{})
	if len(got) != 1 || got[0].Result != agentlog.ResultFailed {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(filepath.Join(e.dir, dayName(e.now))); err == nil {
		t.Fatal("the update went to the day it was read")
	}
	if len(e.all(Filter{Result: agentlog.ResultOpen})) != 0 {
		t.Fatal("the old line still counts")
	}
}

func TestLimitByDays(t *testing.T) {
	f := newFake("A")
	var old []agentlog.Action
	for _, d := range []int{40, 30, 29, 1, 0} {
		old = append(old, act("A", "s", strconv.Itoa(d), t0.AddDate(0, 0, -d)))
	}
	f.add("x", news(old...))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	want1(t, e.all(Filter{}), "0 1 29")
	// The days go by; the check at the start removes them.
	e.now = t0.AddDate(0, 0, 2)
	e.collect()
	want1(t, e.all(Filter{}), "0 1")
}

func TestLimitByBytes(t *testing.T) {
	f := newFake("A")
	var list []agentlog.Action
	for d := 5; d >= 0; d-- {
		list = append(list, act("A", "s", strconv.Itoa(d), t0.AddDate(0, 0, -d)))
	}
	f.add("x", news(list...))
	e := newEnv(t, Options{maxBytes: 900}, f).on()
	e.collect()
	got := calls(e.all(Filter{}))
	if !strings.HasPrefix("0 1 2 3 4 5", got) || got == "" || got == "0 1 2 3 4 5" {
		t.Fatalf("kept %q", got)
	}
	// Today alone at the limit: nothing more, and the cursor waits.
	for i := range 10 {
		f.add("y", news(act("A", "s", fmt.Sprintf("t%d", i), t0.Add(time.Duration(i)*time.Second))))
	}
	if _, err := e.Collect(context.Background()); !errors.Is(err, ErrFull) {
		t.Fatalf("err = %v", err)
	}
	if st, _ := e.Status(); !st.Full || st.Bytes > 900+600 {
		t.Fatalf("status = %+v", st)
	}
	e.o.maxBytes = 1 << 20
	e.collect()
	if n := len(e.all(Filter{Text: "ls t"})); n != 10 {
		t.Fatalf("%d of today's came later", n)
	}
}

func TestLimitsByChoice(t *testing.T) {
	e := newEnv(t, Options{})
	if e.limit(KeepEverything) != 1<<30 || e.limit(KeepActions) != 200<<20 {
		t.Fatal("limits")
	}
}

func TestLowDisk(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	disk := func(free, total uint64) {
		e.o.free = func(int) (uint64, uint64, error) { return free, total, nil }
	}
	disk(1<<30, 1<<40)
	if _, err := e.Collect(context.Background()); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("err = %v", err)
	}
	for _, name := range []string{stateName, seenName, dayName(t0)} {
		if _, err := os.Stat(filepath.Join(e.dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was written", name)
		}
	}
	if st, _ := e.Status(); !st.NoRoom {
		t.Fatal("the state does not say so")
	}
	disk(30<<20, 1<<30) // a small disk: 2% is 21 MB
	e.collect()
	want1(t, e.all(Filter{}), "1")
	e.o.free = func(int) (uint64, uint64, error) { return 0, 0, errors.New("no figure") }
	if st, _ := e.Status(); !st.NoRoom {
		t.Fatal("unknown space counts as none")
	}
}

func TestControlCharactersAreRefused(t *testing.T) {
	f := newFake("A")
	bad, ok := act("A", "s", "1", t0), act("A", "s", "2", t0)
	bad.Target, ok.Target = "a\x1b[2J", "a\n\tb"
	cr := act("A", "s", "3", t0)
	cr.Project = "a\rb"
	b := news(bad, ok, cr)
	b.Entries = []agentlog.Entry{{ID: "A:s:w", Agent: "A", Session: "s", Text: "\x00", Time: t0}}
	f.add("x", b)
	e := newEnv(t, Options{}, f).on()
	if r := e.collect(); r.Refused != 3 {
		t.Fatalf("refused = %d", r.Refused)
	}
	want1(t, e.all(Filter{}), "2")
	if st, _ := e.Status(); st.Agents["A"].Refused != 3 {
		t.Fatalf("status = %+v", st.Agents)
	}
}

func TestRoundRobin(t *testing.T) {
	a, b := newFake("A"), newFake("B")
	for i := range 4 {
		a.add("x", news(act("A", "s", strconv.Itoa(i), t0)))
	}
	b.add("y", news(act("B", "s", "b", t0)))
	var order []string
	a.before = func(string) { order = append(order, "A") }
	b.before = func(string) { order = append(order, "B") }
	var last Progress
	e := newEnv(t, Options{Progress: func(p Progress) { last = p }}, a, b).on()
	e.collect()
	if got := strings.Join(order, ""); got != "ABAAA" {
		t.Fatalf("order %s", got)
	}
	if last.FilesDone != 2 || last.FilesTotal != 2 || last.BytesDone != last.BytesTotal {
		t.Fatalf("progress %+v", last)
	}
}

func TestCancelAndGoOn(t *testing.T) {
	f := newFake("A")
	for i := range 4 {
		f.add("x", news(act("A", "s", strconv.Itoa(i), t0.Add(time.Duration(i)*time.Second))))
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	f.before = func(string) {
		if n++; n == 3 {
			cancel()
		}
	}
	e := newEnv(t, Options{}, f).on()
	if _, err := e.Collect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	want1(t, e.all(Filter{}), "1 0")
	f.froms = nil
	e.now = t0.Add(time.Hour)
	e.collect()
	want1(t, e.all(Filter{}), "3 2 1 0")
	if f.froms[0] != 2 {
		t.Fatalf("read again from %v", f.froms)
	}
	// The window of the first run did not move while it was not finished.
	if !f.since[0].Equal(f.since[1]) || !f.since[0].Equal(t0.Add(-agentlog.FirstRead)) {
		t.Fatalf("since %v", f.since)
	}
	e.now = t0.Add(time.Hour + time.Minute)
	f.froms = nil
	e.collect()
	if len(f.froms) != 0 || !f.since[2].Equal(t0.Add(time.Hour-time.Minute)) {
		t.Fatalf("unchanged files read %v, since %v", f.froms, f.since)
	}
}

func TestGaps(t *testing.T) {
	e := newEnv(t, Options{}).on()
	e.collect()
	e.now = t0.Add(time.Minute)
	e.collect()
	e.now = t0.Add(time.Hour)
	e.collect()
	st, _ := e.Status()
	if len(st.Gaps) != 1 || !st.Gaps[0].From.Equal(t0.Add(time.Minute)) || !st.Gaps[0].To.Equal(e.now) {
		t.Fatalf("gaps %+v", st.Gaps)
	}
}

func TestOneFailingReader(t *testing.T) {
	a, b, c := newFake("A"), newFake("B"), newFake("C")
	a.add("x", news(act("A", "s", "1", t0)))
	a.add("z", news(act("A", "s", "2", t0)))
	a.err["x"] = fmt.Errorf("open /secret/path: %w", os.ErrPermission)
	b.err["discover"] = errors.New("boom /secret")
	c.add("y", news(act("C", "s", "3", t0)))
	e := newEnv(t, Options{}, a, b, c).on()
	e.collect()
	got := e.all(Filter{})
	if len(got) != 2 {
		t.Fatalf("%q", calls(got))
	}
	st, _ := e.Status()
	for _, name := range []string{"A", "B"} {
		if msg := st.Agents[name].Error; msg == "" || strings.Contains(msg, "secret") {
			t.Fatalf("%s: %q", name, msg)
		}
	}
	if st.Agents["C"].Error != "" {
		t.Fatal(st.Agents["C"].Error)
	}
	delete(a.err, "x")
	e.collect()
	if st, _ := e.Status(); st.Agents["A"].Error != "" || len(e.all(Filter{})) != 3 {
		t.Fatal("the failed file did not come back")
	}
}

func TestOffWhileCollecting(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)), news(act("A", "s", "2", t0)))
	e := newEnv(t, Options{}, f).on()
	n := 0
	f.before = func(string) {
		if n++; n == 2 {
			if err := e.SetSetting(false, KeepEverything); err != nil {
				t.Error(err)
			}
		}
	}
	if _, err := e.Collect(context.Background()); !errors.Is(err, ErrOff) {
		t.Fatal(err)
	}
	want1(t, e.all(Filter{}), "1")
}

// TestHelperLock holds a collection open in another process until its input
// closes.
func TestHelperLock(t *testing.T) {
	dir := os.Getenv("AGENTLOG_HELPER_DIR")
	if dir == "" {
		t.Skip("a helper of TestLockBetweenProcesses")
	}
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", time.Now())))
	f.before = func(string) {
		fmt.Println("holding")
		io.Copy(io.Discard, os.Stdin)
	}
	s, err := Open(dir, Options{Readers: []agentlog.Reader{f}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLockBetweenProcesses(t *testing.T) {
	f := newFake("A")
	e := newEnv(t, Options{}, f).on()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLock$", "-test.v")
	cmd.Env = append(os.Environ(), "AGENTLOG_HELPER_DIR="+e.dir)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Wait() }()
	lines := bufio.NewScanner(out)
	for lines.Scan() && lines.Text() != "holding" {
	}
	if _, err := e.Collect(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("second collector: %v", err)
	}
	if f.calls != 0 {
		t.Fatal("the second one read")
	}
	// The other one holds no write lock while it reads.
	if err := e.Clear(); err != nil {
		t.Fatal(err)
	}
	in.Close()
	io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	e.collect()
}

func TestClear(t *testing.T) {
	f := newFake("A")
	open := act("A", "s", "open", t0.Add(-time.Minute))
	open.Result, open.Target = agentlog.ResultOpen, "private words"
	open.Project, open.Created = "/w/secretfolder", []string{"/w/madefile"}
	b := news(act("A", "s", "1", t0.Add(-time.Hour)), open)
	b.Cursor.Open = []agentlog.OpenCall{{Call: "open", Action: open}}
	b.Cursor.Project = "/w/cursorfolder"
	f.add("x", b)
	e := newEnv(t, Options{}, f).on()
	e.collect()
	tail, _ := e.Tail(context.Background(), "")
	if err := e.Clear(); err != nil {
		t.Fatal(err)
	}
	if got := e.all(Filter{}); len(got) != 0 {
		t.Fatalf("left %q", calls(got))
	}
	if _, err := os.Stat(filepath.Join(e.dir, seenName)); !os.IsNotExist(err) {
		t.Fatal("the memory of duplicates stayed")
	}
	if s, _ := e.Setting(); !s.On {
		t.Fatal("the setting went")
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, stateName)); bytes.Contains(b, []byte("private words")) {
		t.Fatal("the cursors still hold text")
	}
	st, _ := os.ReadFile(filepath.Join(e.dir, stateName))
	for _, path := range []string{"secretfolder", "madefile", "cursorfolder"} {
		if bytes.Contains(st, []byte(path)) {
			t.Fatalf("the state still names %s: %s", path, st)
		}
	}
	// The open call ends, a fork copies old lines, and new work comes.
	e.now = t0.Add(time.Minute)
	done := open
	done.Result = agentlog.ResultDone
	f.add("x", agentlog.Batch{Updates: []agentlog.Action{done}, New: []agentlog.Action{act("A", "s", "2", e.now)}})
	f.add("y", news(act("A", "fork", "1", t0.Add(-time.Hour))))
	f.froms = nil
	e.collect()
	if f.froms[0] != 1 {
		t.Fatalf("the cursor was reset: %v", f.froms)
	}
	want1(t, e.all(Filter{}), "2")
	after, _ := e.Tail(context.Background(), tail.Token)
	if !after.Reset || calls(after.Actions) != "2" {
		t.Fatalf("tail %+v", after)
	}
}

func TestClearWhileCollecting(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0.Add(-time.Hour))), news(act("A", "s", "2", t0.Add(-time.Minute))))
	e := newEnv(t, Options{}, f).on()
	n := 0
	f.before = func(string) {
		if n++; n == 2 {
			if err := e.Clear(); err != nil {
				t.Error(err)
			}
		}
	}
	e.collect()
	want1(t, e.all(Filter{}), "")
}

func TestPagingWhileLinesCome(t *testing.T) {
	f := newFake("A")
	var list []agentlog.Action
	for i := range 25 {
		// Several of one time, over three days.
		list = append(list, act("A", "s", fmt.Sprintf("%02d", i), t0.AddDate(0, 0, -2+i/10).Add(time.Duration(i/3)*time.Second)))
	}
	f.add("x", news(list...))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	seen := map[string]int{}
	p := Page{Size: 7}
	for round := 0; ; round++ {
		a, err := e.Actions(context.Background(), Filter{}, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range a.Actions {
			seen[v.ID]++
		}
		if a.Next == "" {
			break
		}
		p.Token = a.Next
		f.add("x", news(act("A", "s", fmt.Sprintf("new%d", round), t0.AddDate(0, 0, 1).Add(time.Duration(round)*time.Second))))
		e.now = t0.AddDate(0, 0, 1)
		e.collect()
	}
	for _, v := range list {
		if seen[v.ID] != 1 {
			t.Fatalf("%s seen %d times", v.ID, seen[v.ID])
		}
	}
	if len(seen) != len(list) {
		t.Fatalf("seen %d", len(seen))
	}
	for _, bad := range []Page{{Size: 201}, {Size: -1}, {Token: "!!"}} {
		if _, err := e.Actions(context.Background(), Filter{}, bad); !errors.Is(err, ErrBadPage) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
}

func queryEnv(t *testing.T) *env {
	f, g := newFake("A"), newFake("B")
	one := act("A", "s1", "1", t0.AddDate(0, 0, -1))
	two := act("A", "s2", "2", t0)
	two.Kind, two.Result, two.Project, two.Target, two.ParentSession = agentlog.KindWeb, agentlog.ResultFailed, "~/q", "https://Example.org", "s1"
	three := act("B", "s3", "3", t0.Add(time.Minute))
	three.Tool, three.Detail, three.Result = "Edit", "Needle here", agentlog.ResultOpen
	b := news(one)
	// The output of the first stands in the day after it.
	b.Entries = []agentlog.Entry{
		{ID: one.ID + ":output", Agent: "A", Session: "s1", Action: one.ID, Time: t0, Kind: agentlog.EntryOutput, Text: "the HAYSTACK"},
		{ID: "A:s1:w:0", Agent: "A", Session: "s1", Time: one.Start, Kind: agentlog.EntryRequest, Text: "do it"},
	}
	f.add("x", b)
	f.add("y", news(two))
	g.add("z", news(three))
	e := newEnv(t, Options{}, f, g).on()
	e.collect()
	return e
}

func TestFilters(t *testing.T) {
	e := queryEnv(t)
	for _, c := range []struct {
		f    Filter
		want string
	}{
		{Filter{}, "3 2 1"},
		{Filter{Agent: "A"}, "2 1"},
		{Filter{Project: "~/q"}, "2"},
		{Filter{Session: "s1"}, "1"},
		{Filter{Kind: agentlog.KindWeb}, "2"},
		{Filter{Result: agentlog.ResultOpen}, "3"},
		{Filter{From: t0}, "3 2"},
		{Filter{To: t0}, "1"},
		{Filter{Text: "example.ORG"}, "2"},
		{Filter{Text: "needle"}, "3"},
		{Filter{Text: "edit"}, "3"},
		{Filter{Text: "haystack"}, ""},
		{Filter{Text: "haystack", InEntries: true}, "1"},
		{Filter{NeedsLook: true}, ""},
	} {
		if got := calls(e.all(c.f)); got != c.want {
			t.Errorf("%+v = %q, want %q", c.f, got, c.want)
		}
	}
	// A marked line, as the rules will write it.
	d, _ := e.folder(false)
	defer d.Close()
	a := &Action{Action: act("A", "s9", "9", t0.Add(time.Hour))}
	a.Look = []look.Mark{{Rule: look.Admin, Why: "Runs a command as the administrator with sudo."}}
	line, _ := encode(&line{K: lineAction, At: a.Start.UnixNano(), ID: a.ID, A: a})
	if err := d.appendLines(dayName(t0), line); err != nil {
		t.Fatal(err)
	}
	want1(t, e.all(Filter{NeedsLook: true}), "9")
}

func TestMarksStay(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, Options{})
	e.on()
	d, err := e.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	a := &Action{Action: act("A", "s1", "1", t0)}
	a.Look = []look.Mark{{Rule: look.BigDelete, High: true, Why: "Deletes a home folder."},
		{Rule: look.Admin, Why: "Runs a command as the administrator with sudo."}}
	new, err := encode(&line{K: lineAction, At: a.Start.UnixNano(), ID: a.ID, A: a})
	if err != nil {
		t.Fatal(err)
	}
	// A line written before there were marks.
	old := []byte(`{"k":"a","at":` + strconv.FormatInt(t0.UnixNano(), 10) +
		`,"id":"A:s1:0","a":{"id":"A:s1:0","agent":"A","session":"s1","kind":"command","tool":"Bash","result":"done","start":"` +
		t0.Format(time.RFC3339Nano) + `"}}` + "\n")
	if err := d.appendLines(dayName(t0), append(old, new...)); err != nil {
		t.Fatal(err)
	}
	all := e.all(Filter{})
	if len(all) != 2 {
		t.Fatalf("%+v", all)
	}
	marked := e.all(Filter{NeedsLook: true})
	if len(marked) != 1 || !slices.Equal(marked[0].Look, a.Look) {
		t.Fatalf("%+v", marked)
	}
	got, err := e.Activity(ctx, time.UTC)
	if err != nil || len(got) != 1 || got[0].Today != 2 || got[0].Marked != 1 || got[0].High != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	// A mark with a control character is a fault, as in any other string.
	a.Look[0].Why = "x\x1b"
	if plainAction(a) {
		t.Error("a control character in a mark passes")
	}
}

func TestEntries(t *testing.T) {
	e := queryEnv(t)
	ctx := context.Background()
	first, err := e.Entries(ctx, EntryQuery{Session: "s1"}, Page{Size: 1})
	if err != nil || len(first.Entries) != 1 || first.Entries[0].Kind != agentlog.EntryRequest || first.Next == "" {
		t.Fatalf("%+v %v", first, err)
	}
	second, _ := e.Entries(ctx, EntryQuery{Session: "s1"}, Page{Size: 1, Token: first.Next})
	if len(second.Entries) != 1 || second.Entries[0].Kind != agentlog.EntryOutput || second.Next != "" {
		t.Fatalf("%+v", second)
	}
	one, _ := e.Entries(ctx, EntryQuery{Action: "A:s1:1"}, Page{})
	if len(one.Entries) != 1 {
		t.Fatalf("%+v", one)
	}
	if _, err := e.Entries(ctx, EntryQuery{}, Page{}); !errors.Is(err, ErrBadPage) {
		t.Fatal(err)
	}
}

func TestSessionsActivityExport(t *testing.T) {
	e := queryEnv(t)
	ctx := context.Background()
	s, err := e.Sessions(ctx, Filter{})
	if err != nil || len(s) != 3 || s[0].Session != "s3" || s[1].Parent != "s1" || s[1].Project != "~/q" ||
		s[1].Kinds[agentlog.KindWeb] != 1 || s[1].Results[agentlog.ResultFailed] != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	e.now = t0.Add(5 * time.Minute)
	got, err := e.Activity(ctx, time.UTC)
	if err != nil || len(got) != 2 || got[0].Today != 1 || got[1].Today != 1 || len(got[1].Open) != 1 || got[0].Last.ID != "A:s2:2" {
		t.Fatalf("%+v %v", got, err)
	}
	// East of here the first of A is of today too, and much later nothing is open.
	got, _ = e.Activity(ctx, time.FixedZone("east", 13*3600))
	if got[0].Today != 0 && got[0].Today != 1 {
		t.Fatalf("%+v", got)
	}
	west := time.FixedZone("west", -11*3600)
	e.now = t0.Add(-30 * time.Minute).Add(time.Hour)
	if got, _ = e.Activity(ctx, west); got[0].Today != 1 {
		t.Fatalf("west: %+v", got[0])
	}
	e.now = t0.AddDate(0, 0, 3)
	got, _ = e.Activity(ctx, time.UTC)
	if len(got) != 2 || got[0].Today != 0 || got[0].Last == nil || len(got[1].Open) != 0 {
		t.Fatalf("%+v", got)
	}
	var j, txt strings.Builder
	if err := e.Export(ctx, &j, Filter{Agent: "A"}, FormatJSON); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(j.String()), "\n")
	var a Action
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &a) != nil || a.ID != "A:s1:1" {
		t.Fatal(j.String())
	}
	e.Export(ctx, &txt, Filter{}, FormatText)
	if strings.Count(txt.String(), "\n") != 3 || !strings.Contains(txt.String(), "\tweb\t") {
		t.Fatal(txt.String())
	}
	if e.Export(ctx, io.Discard, Filter{}, "xml") == nil {
		t.Fatal("unknown format")
	}
}

func TestTail(t *testing.T) {
	f := newFake("A")
	e := newEnv(t, Options{}, f).on()
	ctx := context.Background()
	start, err := e.Tail(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var list []agentlog.Action
	for i := range MaxPage + 5 {
		list = append(list, act("A", "s", strconv.Itoa(i), t0.AddDate(0, 0, -(i%2))))
	}
	f.add("x", news(list...))
	e.collect()
	one, _ := e.Tail(ctx, start.Token)
	two, _ := e.Tail(ctx, one.Token)
	three, _ := e.Tail(ctx, two.Token)
	if !one.More || len(one.Actions) != MaxPage || len(two.Actions) != 5 || two.More || len(three.Actions) != 0 {
		t.Fatalf("%d %d %d", len(one.Actions), len(two.Actions), len(three.Actions))
	}
}

func TestSearchStopsAtItsTime(t *testing.T) {
	f := newFake("A")
	var list []agentlog.Action
	for i := range 500 {
		list = append(list, act("A", "s", strconv.Itoa(i), t0.AddDate(0, 0, -(i/100)).Add(time.Duration(i)*time.Millisecond)))
	}
	list[499].Target = "needle"
	f.add("x", news(list...))
	e := newEnv(t, Options{searchTime: time.Nanosecond}, f).on()
	e.collect()
	p := Page{}
	cuts, found := 0, 0
	for range 100 {
		a, err := e.Actions(context.Background(), Filter{Text: "needle"}, p)
		if err != nil {
			t.Fatal(err)
		}
		found += len(a.Actions)
		if a.Cut {
			cuts++
		}
		if a.Next == "" {
			break
		}
		p.Token = a.Next
	}
	if cuts == 0 || found != 1 {
		t.Fatalf("cuts %d, found %d", cuts, found)
	}
}

// claudeHome writes session files of about size bytes, as Claude Code does.
func claudeHome(t *testing.T, size int, at time.Time) string {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude/projects/-p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	out := strings.Repeat("output line of a build that goes on\n", 100)
	n, written := 0, 0
	for file := 0; written < size; file++ {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		for b.Len() < 5<<20 && written+b.Len() < size {
			n++
			id := fmt.Sprintf("toolu_%08d", n)
			ts := at.Add(-time.Duration(n) * time.Second).Format(time.RFC3339Nano)
			enc.Encode(map[string]any{"type": "assistant", "sessionId": fmt.Sprint("s", file), "timestamp": ts, "cwd": "/p",
				"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id,
					"name": "Bash", "input": map[string]any{"command": "make build " + id}}}}})
			enc.Encode(map[string]any{"type": "user", "sessionId": fmt.Sprint("s", file), "timestamp": ts,
				"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result",
					"tool_use_id": id, "content": out}}}})
		}
		written += b.Len()
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("s%d.jsonl", file)), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// peak runs do and gives the most the heap grew while it ran. The figure is
// read without stopping the program, so that the time stays true.
func peak(do func()) uint64 {
	heap := func() uint64 {
		v := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		metrics.Read(v)
		return v[0].Value.Uint64()
	}
	runtime.GC()
	base := heap()
	most := base
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			most = max(most, heap())
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	do()
	close(stop)
	<-done
	return most - base
}

func TestSpeedAndMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("100 MB")
	}
	const size = 100 << 20
	e := newEnv(t, Options{}).on()
	e.o.Home, e.o.Readers = claudeHome(t, size, t0), []agentlog.Reader{agentlog.NewClaude()}
	ctx := context.Background()
	measure := func(what string, do func()) {
		t.Helper()
		start := time.Now()
		mem := peak(do)
		t.Logf("%s: %v, heap +%d MB", what, time.Since(start).Round(time.Millisecond), mem>>20)
		if mem > 64<<20 {
			t.Errorf("%s took %d MB", what, mem>>20)
		}
	}
	var r Report
	measure("collect 100 MB", func() { r = e.collect() })
	st, _ := e.Status()
	t.Logf("%d action lines, %d entries, store %d MB", r.Actions, r.Entries, st.Bytes>>20)
	measure("first page", func() { e.Actions(ctx, Filter{}, Page{}) })
	measure("search, no hit", func() { e.Actions(ctx, Filter{Text: "absent", InEntries: true}, Page{}) })
	measure("entries of a session", func() { e.Entries(ctx, EntryQuery{Session: "s0"}, Page{}) })
	measure("sessions", func() { e.Sessions(ctx, Filter{}) })
	measure("activity", func() { e.Activity(ctx, time.UTC) })
	measure("tail token", func() { e.Tail(ctx, "") })
	measure("export", func() { e.Export(ctx, io.Discard, Filter{}, FormatJSON) })
}

func TestFilterMatches(t *testing.T) {
	a := Action{Action: act("fake", "s1", "c1", time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))}
	a.Target = "make test"
	out := []agentlog.Entry{{Action: a.ID, Text: "Segmentation fault"}}
	for _, c := range []struct {
		f       Filter
		entries []agentlog.Entry
		want    bool
	}{
		{Filter{}, nil, true},
		{Filter{Agent: "fake", Text: "MAKE"}, nil, true},
		{Filter{Agent: "other"}, nil, false},
		{Filter{Text: "segmentation"}, out, false},
		{Filter{Text: "segmentation", InEntries: true}, out, true},
		{Filter{From: a.Start.Add(time.Second)}, nil, false},
	} {
		if got := c.f.Matches(a, c.entries); got != c.want {
			t.Errorf("%+v: %v", c.f, got)
		}
	}
}

// Both files are new to the log, and the fork is the newer one.
func TestForkReadTogetherWithItsOriginalOwnsNothingOfIt(t *testing.T) {
	f := newFake("A")
	said := func(session, msg string) agentlog.Entry {
		return agentlog.Entry{ID: "A:" + session + ":" + msg + ":0", Agent: "A", Session: session, Time: t0, Kind: agentlog.EntryAnswer, Text: msg}
	}
	orig := news(act("A", "s", "1", t0))
	orig.Entries = []agentlog.Entry{said("s", "m1")}
	fork := news(act("A", "fork", "1", t0), act("A", "fork", "2", t0.Add(time.Second)))
	fork.Entries = []agentlog.Entry{said("fork", "m1"), said("fork", "m2")}
	f.add("afork", fork)
	f.add("original", orig)
	f.mod["afork"], f.mod["original"] = t0.Add(time.Minute), t0
	e := newEnv(t, Options{}, f).on()
	e.collect()
	for session, want := range map[string]int{"s": 1, "fork": 1} {
		got, err := e.Entries(context.Background(), EntryQuery{Session: session}, Page{})
		if err != nil || len(got.Entries) != want {
			t.Errorf("%s: %v %+v", session, err, got.Entries)
		}
	}
	for _, a := range e.all(Filter{}) {
		if a.Target == "ls 1" && a.Session != "s" {
			t.Errorf("the copied call is on %s", a.Session)
		}
	}
}

func TestNothingNewWritesNothing(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	info := func() os.FileInfo {
		v, err := os.Stat(filepath.Join(e.dir, stateName))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := info()
	e.now = t0.Add(10 * time.Second)
	e.collect()
	if !os.SameFile(before, info()) {
		t.Fatal("the state was written with nothing new")
	}
	// The time of the last run still moves, or a gap would be told.
	e.now = t0.Add(2 * time.Minute)
	e.collect()
	if st, _ := e.Status(); !st.LastRun.Equal(e.now) {
		t.Fatalf("last run %v", st.LastRun)
	}
}

func TestCutSearchIsToldAndStartsAtTheSamePlace(t *testing.T) {
	f := newFake("A")
	f.cut = true
	f.add("x", news(act("A", "s", "1", t0)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	e.now = t0.Add(time.Hour)
	e.collect()
	if len(f.since) != 2 || !f.since[0].Equal(f.since[1]) {
		t.Fatalf("since moved: %v", f.since)
	}
	if st, _ := e.Status(); st.Agents["A"].Error != tooManyText {
		t.Fatalf("%q", st.Agents["A"].Error)
	}
}

func TestAnIdleAgentOpensNoOldDay(t *testing.T) {
	a, b := newFake("A"), newFake("B")
	a.add("x", news(act("A", "s", "old", t0.AddDate(0, 0, -25))))
	b.add("y", news(act("B", "s", "1", t0)))
	var days []string
	e := newEnv(t, Options{opened: func(d string) { days = append(days, d) }}, a, b).on()
	e.collect()
	got, err := e.Activity(context.Background(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Last == nil || got[1].Last == nil {
		t.Fatalf("%+v", got)
	}
	old := dayName(t0.AddDate(0, 0, -25))
	if slices.Contains(days, old) || len(days) == 0 {
		t.Fatalf("days opened: %v", days)
	}
}

func TestANewerSessionMakesTheNamedProcessShared(t *testing.T) {
	f := newFake("A")
	f.add("x", news(act("A", uuidA, "1", t0.Add(-time.Hour)), act("A", uuidB, "2", t0.Add(-time.Second))))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	start := t0.Add(-2 * time.Hour).UnixNano()
	living := func(session string, p watcher.Program) Living {
		p.PID, p.StartNS, p.Folder = 7, start, "~/p"
		got, err := e.Living(context.Background(), SessionKey{"A", session}, []watcher.Program{p})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	named := watcher.Program{SessionIDs: []string{uuidA}}
	if got := living(uuidA, named); len(got.ByID) != 1 || !slices.Contains(got.Rivals, uuidB) {
		t.Errorf("the named one: %+v", got)
	}
	if got := living(uuidB, named); len(got.ByID)+len(got.Fits) != 1 || len(got.Rivals) == 0 {
		t.Errorf("the newer one: %+v", got)
	}
	// An id in a prompt ties the process to nothing.
	prompt := watcher.Program{Args: "claude -p 'compare with " + uuidA + "'"}
	if got := living(uuidA, prompt); len(got.ByID) != 0 {
		t.Errorf("a prompt: %+v", got)
	}
}
