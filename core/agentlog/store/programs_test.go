package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/speedtest"
)

const (
	uuidA = "3f2b8c1e-9a4d-4f7b-b1c2-0d9e8f7a6b5c"
	uuidB = "019a2b3c-4d5e-7f80-9a1b-2c3d4e5f6a7b"
)

// proc is a program that ran from the second from to the second to, 0 while it
// runs. A parent "" makes it the agent "A".
func proc(id, parent string, from, to int, edit ...func(*watcher.Program)) watcher.Program {
	g := watcher.Program{ID: id, Parent: parent, PID: len(id) + from, Path: "/bin/" + id, Folder: "~/p",
		Args: id, Start: at(from)}
	if parent == "" {
		g.Agent = "A"
	}
	if to != 0 {
		g.End = at(to)
	}
	for _, f := range edit {
		f(&g)
	}
	return g
}

func args(s string) func(*watcher.Program)  { return func(g *watcher.Program) { g.Args = s } }
func inDir(s string) func(*watcher.Program) { return func(g *watcher.Program) { g.Folder = s } }
func agentOf(s string) func(*watcher.Program) {
	return func(g *watcher.Program) { g.Agent = s }
}

func (e *env) put(g ...watcher.Program) {
	e.t.Helper()
	if err := e.PutPrograms(sctx, watcher.Changes{New: g}, nil); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) programs(session string, live ...string) Programs {
	e.t.Helper()
	got, err := e.Programs(sctx, SessionKey{"A", session}, Span{},
		func(id string) bool { return slices.Contains(live, id) })
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

// short is each program as id, then what was found of it.
func short(p Programs) []string {
	var out []string
	for _, v := range p.Programs {
		s := v.ID
		if v.Parent != "" {
			s += "<" + v.Parent
		}
		if v.Action != "" {
			s += " =" + v.Action[strings.LastIndex(v.Action, ":")+1:]
		}
		if v.Unlogged {
			s += " unlogged"
		}
		if len(v.Shared) > 0 {
			s += " shared:" + strings.Join(v.Shared, ",")
		}
		if v.Running {
			s += " running"
		}
		if v.EndUnknown {
			s += " unknown"
		}
		out = append(out, s)
	}
	return out
}

func wantPrograms(t *testing.T, p Programs, want ...string) {
	t.Helper()
	if got := short(p); !slices.Equal(got, want) {
		t.Fatalf("programs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestProgramsFindTheirSessionByID(t *testing.T) {
	k := newTalk(t, Options{})
	k.act(uuidA, "", "1", at(10))
	k.act(uuidB, "", "2", at(10))
	k.act("ses_6a1f3c9d2ffeJk3mQ8vZ", "", "3", at(10), func(a *agentlog.Action) { a.Project = "~/other" })
	k.put()
	k.e.put(proc("root", "", 5, 50, args("claude --resume "+uuidB)), proc("sh", "root", 500, 501),
		// The mask hid the id in the arguments; the field holds it.
		proc("oc", "", 6, 50, args("opencode --session '…(masked)'"),
			func(g *watcher.Program) { g.SessionIDs = []string{"ses_6a1f3c9d2ffeJk3mQ8vZ"} }))
	wantPrograms(t, k.e.programs(uuidB), "root", "sh<root unlogged")
	wantPrograms(t, k.e.programs("ses_6a1f3c9d2ffeJk3mQ8vZ"), "oc")
	wantPrograms(t, k.e.programs(uuidA))
}

func TestProgramsFindTheirSessionByFolder(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(1000))
	k.act("elsewhere", "", "2", at(1000), func(a *agentlog.Action) { a.Project = "~/q" })
	k.act("old", "", "3", at(10))
	k.put()
	// 120 s before the first line and after the last one, and a second more.
	k.e.put(proc("root", "", 500, 3000, inDir("~/p/")),
		proc("before", "root", 880, 881), proc("early", "root", 879, 880),
		proc("after", "root", 1121, 1122), proc("late", "root", 1122, 1123),
		proc("moved", "root", 1000, 1001, inDir("~/elsewhere")))
	wantPrograms(t, k.e.programs("s"), "root", "before<root unlogged", "moved<root =1", "after<root unlogged")
	wantPrograms(t, k.e.programs("elsewhere"))
	if _, err := k.e.Programs(sctx, SessionKey{"A", "none"}, Span{}, nil); err != ErrNoSession {
		t.Fatalf("%v", err)
	}
}

func TestTwoSessionsShareAProgram(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.act("t", "", "2", at(130))
	k.act("helper", "t", "3", at(131))
	k.put()
	k.e.put(proc("root", "", 90, 200), proc("sh", "root", 104, 105))
	wantPrograms(t, k.e.programs("s"), "root shared:s,t", "sh<root =1 shared:s,t")
	wantPrograms(t, k.e.programs("t"), "root shared:s,t", "sh<root unlogged shared:s,t")
}

func TestNestedAgentHasItsOwnSession(t *testing.T) {
	k := newTalk(t, Options{})
	k.act(uuidA, "", "1", at(100))
	k.act(uuidB, "", "2", at(3000), func(a *agentlog.Action) { a.Project = "~/q" })
	k.put()
	k.e.put(proc("root", "", 90, 4000, args("claude --resume "+uuidA)),
		proc("sh", "root", 100, 3500),
		proc("sub", "sh", 2900, 3400, agentOf("A"), args("claude"), inDir("~/q")),
		proc("make", "sub", 3000, 3001),
		proc("codex", "root", 200, 300, agentOf("Codex")), proc("cx", "codex", 201, 202))
	wantPrograms(t, k.e.programs(uuidA), "root", "sh<root =1")
	wantPrograms(t, k.e.programs(uuidB), "sub", "make<sub =2")
}

func TestProgramExplainedByACommand(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "start", at(105)) // 5 s after the program
	k.act("s", "", "ended", at(200), func(a *agentlog.Action) { a.End = at(210) })
	k.act("s", "", "open", at(1000), stillOn)
	k.act("helper", "s", "h", at(2000))
	k.act("s", "", "file", at(400), reads("/w/p/a"))
	k.act("s", "", "tool", at(500), func(a *agentlog.Action) { a.Kind = agentlog.KindToolServer })
	k.act("s", "", "last", at(2500))
	k.put()
	k.e.now = at(99000) // nothing works any more
	one := func(id string, from int) watcher.Program { return proc(id, "root", from, from+1) }
	k.e.put(proc("root", "", 50, 2600), one("a", 100), one("b", 99), one("c", 215), one("d", 216),
		one("e", 1300), one("f", 1301), one("g", 400), one("h", 2000), one("i", 500), proc("child", "a", 1500, 1501))
	wantPrograms(t, k.e.programs("s"), "root", "b<root unlogged", "a<root =start", "child<a =start",
		"c<root =ended", "d<root unlogged", "g<root unlogged", "i<root =tool", "e<root =open", "f<root unlogged",
		"h<root =h")
	// While the session works, an open action explains what starts long after.
	k.e.now = at(2500)
	got := k.e.programs("s")
	if i := slices.IndexFunc(got.Programs, func(p Program) bool { return p.ID == "f" }); got.Programs[i].Unlogged {
		t.Fatalf("working: %v", short(got))
	}
}

func TestUnloggedProgram(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.put()
	k.e.put(proc("root", "", 90, 500), proc("lsp", "root", 96, 97), proc("x", "lsp", 96, 97))
	wantPrograms(t, k.e.programs("s"), "root", "lsp<root =1", "x<lsp =1")
	k.e.put(proc("own", "root", 150, 151), proc("y", "own", 150, 151))
	wantPrograms(t, k.e.programs("s"), "root", "lsp<root =1", "x<lsp =1", "own<root unlogged", "y<own unlogged")
}

func TestProgramRunningOrEndUnknown(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.put()
	k.e.put(proc("root", "", 90, 0), proc("on", "root", 100, 0), proc("lost", "root", 101, 0))
	wantPrograms(t, k.e.programs("s", "root", "on"), "root running", "on<root =1 running", "lost<root =1 unknown")
	got, err := k.e.Programs(sctx, keyS, Span{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantPrograms(t, got, "root unknown", "on<root =1 unknown", "lost<root =1 unknown")
	// The end is written as a second line of the same ID.
	if err := k.e.PutPrograms(sctx, watcher.Changes{Ended: []watcher.Program{proc("on", "root", 100, 102)}}, nil); err != nil {
		t.Fatal(err)
	}
	p := k.e.programs("s", "root").Programs[1]
	if p.ID != "on" || !p.End.Equal(at(102)) || p.Running || p.EndUnknown {
		t.Fatalf("%+v", p)
	}
}

func TestProgramHostsAndConnections(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.put()
	a1, a2 := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")
	conn := func(a netip.Addr) watcher.Conn {
		return watcher.Conn{Proto: "tcp", Addr: a, Port: 443, First: at(100), Last: at(101)}
	}
	with := func(c ...watcher.Conn) func(*watcher.Program) {
		return func(g *watcher.Program) { g.Conns = c }
	}
	names := func(a netip.Addr) string {
		if a == a1 {
			return "api.example"
		}
		return "bad\x1b name"
	}
	put := func(ch watcher.Changes) {
		t.Helper()
		if err := k.e.PutPrograms(sctx, ch, names); err != nil {
			t.Fatal(err)
		}
	}
	lines := func() int {
		b, err := os.ReadFile(filepath.Join(k.e.dir, dayName(k.e.now)))
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(b, []byte(`"id":"one"`))
	}
	put(watcher.Changes{New: []watcher.Program{proc("root", "", 90, 0), proc("one", "root", 100, 0, with(conn(a1)))}})
	k.e.now = k.e.now.Add(9 * time.Second)
	put(watcher.Changes{Conns: []watcher.Program{proc("one", "root", 100, 0, with(conn(a1), conn(a2)))}})
	if lines() != 1 {
		t.Fatalf("written within 10 s: %d", lines())
	}
	k.e.now = k.e.now.Add(time.Second)
	put(watcher.Changes{})
	if got := k.e.programs("s"); lines() != 2 || len(got.Programs[1].Hosts) != 2 ||
		got.Programs[1].Hosts[0].Host != "api.example" || got.Programs[1].Hosts[1].Host != "" {
		t.Fatalf("after 10 s: %d %+v", lines(), got.Programs[1].Hosts)
	}
	put(watcher.Changes{New: []watcher.Program{proc("two", "root", 101, 102, with(conn(a1)))}})
	got := k.e.programs("s")
	if len(got.Hosts) != 2 || got.Hosts[0].Programs+got.Hosts[1].Programs != 3 {
		t.Fatalf("sum: %+v", got.Hosts)
	}
}

func TestProgramsAreNotActions(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.word("s", "", "w", agentlog.EntryRequest, at(99), "go")
	k.put()
	look := func() string {
		t.Helper()
		var b bytes.Buffer
		if err := k.e.Export(sctx, &b, Filter{}, FormatJSON); err != nil {
			t.Fatal(err)
		}
		list, err := k.e.Actions(sctx, Filter{}, Page{})
		if err != nil {
			t.Fatal(err)
		}
		today, err := k.e.Activity(sctx, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		sessions, err := k.e.Sessions(sctx, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		rest, err := json.Marshal([]any{list, today, sessions, k.e.runs(RunFilter{}), k.e.overview(keyS, Span{}).Figures})
		if err != nil {
			t.Fatal(err)
		}
		return b.String() + string(rest)
	}
	before := look()
	tail, err := k.e.Tail(sctx, "")
	if err != nil {
		t.Fatal(err)
	}
	k.e.put()
	if c, err := k.e.Tail(sctx, tail.Token); err != nil || c.Programs {
		t.Fatalf("a mark of the watch is no program: %v %v", c, err)
	}
	var many []watcher.Program
	many = append(many, proc("root", "", 90, 500))
	for i := range 2 * MaxPage {
		many = append(many, proc(fmt.Sprint("p", i), "root", 100, 101))
	}
	k.e.put(many...)
	if after := look(); after != before {
		t.Fatalf("changed:\n%s\n%s", before, after)
	}
	c, err := k.e.Tail(sctx, tail.Token)
	if err != nil || !c.Programs || c.More || len(c.Actions)+len(c.Entries) != 0 {
		t.Fatalf("tail: %+v %v", c, err)
	}
	st, err := k.e.Status()
	if err != nil || st.Agents["A"].Unreadable != 0 {
		t.Fatalf("damage: %+v %v", st.Agents, err)
	}
}

func TestActionsOnlyKeepsNoArguments(t *testing.T) {
	k := newTalk(t, Options{})
	k.act(uuidA, "", "1", at(100))
	k.put()
	if err := k.e.SetSetting(true, KeepActions); err != nil {
		t.Fatal(err)
	}
	k.e.put(proc("root", "", 90, 500, args("claude words-of-the-person"),
		func(g *watcher.Program) { g.SessionIDs, g.Cut = []string{uuidA}, true }))
	p := k.e.programs(uuidA).Programs[0]
	b, err := os.ReadFile(filepath.Join(k.e.dir, dayName(k.e.now)))
	if err != nil || p.Args != "" || p.Cut || p.Folder == "" || bytes.Contains(b, []byte("words-of-the-person")) {
		t.Fatalf("%v %+v", err, p)
	}
}

func TestProgramsGoWithTheirDay(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100))
	k.put()
	long := func(g *watcher.Program) { g.Start, g.Early = t0.AddDate(0, 0, -40), true }
	gone := func(g *watcher.Program) { g.Start = t0.AddDate(0, 0, -40) }
	k.e.put(proc("root", "", 90, 500, long), proc("old", "root", 100, 101, gone), proc("new", "root", 100, 101))
	// The one that ran before the kept days is kept from when it was seen.
	wantPrograms(t, k.e.programs("s"), "root", "new<root =1")
	day := filepath.Join(k.e.dir, dayName(k.e.now))
	b, err := os.ReadFile(day)
	if err != nil || !bytes.Contains(b, []byte(`"id":"root"`)) || bytes.Contains(b, []byte(`"id":"old"`)) {
		t.Fatalf("%v %s", err, b)
	}
	if fi, err := os.Stat(day); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	k.e.now = k.e.now.AddDate(0, 0, Days)
	k.collect(t)
	if _, err := os.Lstat(day); !os.IsNotExist(err) {
		t.Fatalf("after the keeping time: %v", err)
	}

	k.e.now = t0
	gen, err := k.e.Generation()
	if err != nil {
		t.Fatal(err)
	}
	k.e.now = k.e.now.Add(time.Minute)
	if err := k.e.Clear(); err != nil {
		t.Fatal(err)
	}
	if after, _ := k.e.Generation(); after != gen+1 {
		t.Fatalf("generation %d %d", gen, after)
	}
	// What was read before the Clear is not stored.
	k.e.put(proc("stale", "", 100, 101))
	if _, err := os.Lstat(day); !os.IsNotExist(err) {
		t.Fatalf("stale: %v", err)
	}
	// What runs is recorded anew, what had ended is not.
	k.e.put(proc("root", "", 90, 0, func(g *watcher.Program) { g.Early = true }), proc("done", "root", 100, 101))
	b, err = os.ReadFile(day)
	if err != nil || !bytes.Contains(b, []byte(`"id":"root"`)) || bytes.Contains(b, []byte(`"id":"done"`)) {
		t.Fatalf("%v %s", err, b)
	}
	if err := k.e.SetSetting(false, KeepEverything); err != nil {
		t.Fatal(err)
	}
	if err := k.e.PutPrograms(sctx, watcher.Changes{}, nil); err != ErrOff {
		t.Fatalf("off: %v", err)
	}
}

func (k *talk) collect(t *testing.T) {
	t.Helper()
	k.f.add("y", news(act("A", "s", "later", k.e.now)))
	k.e.collect()
}

func TestProgramsPastTheDaysMostAreCounted(t *testing.T) {
	k := newTalk(t, Options{maxPrograms: 3})
	k.act("s", "", "1", at(100))
	k.put()
	k.e.put(proc("root", "", 90, 500), proc("a", "root", 100, 101), proc("b", "root", 100, 101), proc("c", "root", 100, 101))
	if err := k.e.PutPrograms(sctx, watcher.Changes{LeftOut: 2, Ended: []watcher.Program{proc("a", "root", 100, 102)}}, nil); err != nil {
		t.Fatal(err)
	}
	got := k.e.programs("s")
	if len(got.Programs) != 3 || got.LeftOut != 3 || !got.Since.Equal(t0) {
		t.Fatalf("%v left %d since %v", short(got), got.LeftOut, got.Since)
	}
}

func TestProgramsAreCutWithTheirParents(t *testing.T) {
	k := newTalk(t, Options{})
	k.act(uuidA, "", "1", at(100))
	k.put()
	all := []watcher.Program{proc("old", "", 50, 60, args("claude -r "+uuidA))}
	all = append(all, proc("old-child", "old", 55, 56))
	all = append(all, proc("new", "", 90, 500, args("claude -r "+uuidA)))
	up := "new"
	for i := range maxShownPrograms {
		id := fmt.Sprintf("p%d", i)
		all = append(all, proc(id, up, 100, 101))
		up = id
		if i%3 == 0 {
			up = "new"
		}
	}
	k.e.put(all...)
	got := k.e.programs(uuidA)
	seen := map[string]bool{}
	for _, p := range got.Programs {
		if p.Parent != "" && !seen[p.Parent] {
			t.Fatalf("%s before its parent %s", p.ID, p.Parent)
		}
		seen[p.ID] = true
	}
	if !got.Cut || len(got.Programs) != maxShownPrograms || !seen["new"] || seen["old"] {
		t.Fatalf("cut %v, %d", got.Cut, len(got.Programs))
	}
}

func TestProgramsSpeed(t *testing.T) {
	if raceOn || testing.Short() {
		t.Skip("a time limit means nothing here")
	}
	k := newTalk(t, Options{})
	for i := range 20000 {
		k.act("s", "", fmt.Sprint(i), at(100).Add(time.Duration(i)*100*time.Millisecond))
	}
	k.put()
	all := []watcher.Program{proc("root", "", 90, 3000)}
	for i := range 4999 {
		from := 100 + i%2000
		all = append(all, proc(fmt.Sprintf("p%d", i), "root", from, from+1, args(strings.Repeat("x", 100))))
	}
	k.e.put(all...)
	best := time.Hour
	for range 3 {
		start := time.Now()
		if got := k.e.programs("s"); len(got.Programs) != 5000 {
			t.Fatalf("%d", len(got.Programs))
		}
		best = min(best, time.Since(start))
	}
	t.Logf("5,000 programs and 20,000 actions: %v", best)
	const limit = 2 * time.Second
	if speedtest.Over(best, limit) {
		speedtest.Slow(t, "%v, limit %v", best, limit)
	}
}

// A time is given only when the monitor was heard without a loss from then to
// the end of the session: a gap before the end gives none.
func TestMonitorSinceIsTheStartOfWhatReachesTheEnd(t *testing.T) {
	for _, c := range []struct {
		name  string
		heard [][2]int
		since int // 0 for none
	}{
		{"to the end", [][2]int{{150, 205}}, 150},
		{"a gap at the end", [][2]int{{120, 160}}, 0},
		{"a restart in between", [][2]int{{110, 140}, {170, 200}}, 170},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newTalk(t, Options{})
			k.act("s", "", "1", at(100))
			k.act("s", "", "2", at(200))
			k.put()
			for _, p := range c.heard {
				if err := k.e.PutPrograms(sctx, watcher.Changes{CoveredFrom: at(p[0]), CoveredTo: at(p[1])}, nil); err != nil {
					t.Fatal(err)
				}
			}
			var want time.Time
			if c.since != 0 {
				want = at(c.since)
			}
			if got := k.e.programs("s"); got.Source != SourceBoth || !got.MonitorSince.Equal(want) {
				t.Fatalf("%s since %v, want %v", got.Source, got.MonitorSince, want)
			}
		})
	}
}
