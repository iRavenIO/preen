package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/speedtest"
)

func (e *env) runs(f RunFilter) []Run {
	e.t.Helper()
	got, err := e.Runs(sctx, f, Page{})
	if err != nil {
		e.t.Fatal(err)
	}
	return got.Runs
}

func runNames(runs []Run) string {
	var out []string
	for _, r := range runs {
		out = append(out, r.Session)
	}
	return strings.Join(out, " ")
}

func runNamed(t *testing.T, runs []Run, session string) Run {
	t.Helper()
	i := slices.IndexFunc(runs, func(r Run) bool { return r.Session == session })
	if i < 0 {
		t.Fatalf("no run %q in %q", session, runNames(runs))
	}
	return runs[i]
}

func inProject(p string) func(*agentlog.Action) {
	return func(a *agentlog.Action) { a.Project = p }
}

func ofKind(k agentlog.Kind) func(*agentlog.Action) {
	return func(a *agentlog.Action) { a.Kind = k }
}

// Helpers in two levels, a loop with a tail, and a helper of a session that is
// not in the log.
func TestRunsHelpers(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(10))
	k.act("h1", "s", "2", at(20), failed)
	k.act("h2", "h1", "3", at(30), highMark)
	k.call("h2", "m", at(30), at(31), 7)
	k.word("h2", "h1", "w", agentlog.EntryAnswer, at(90), "done")
	k.act("l2", "l1", "4", at(5))
	k.act("l1", "l2", "5", at(6))
	k.act("l0", "l2", "6", at(7)) // hangs on the loop, with the smallest name
	k.act("o", "gone", "7", at(1))
	k.put()
	runs := k.e.runs(RunFilter{})
	if got := runNames(runs); got != "s l1 o" {
		t.Fatalf("runs: %q", got)
	}
	s := runNamed(t, runs, "s")
	if s.Helpers != 2 || s.Kinds[agentlog.KindCommand] != 3 || s.Results[agentlog.ResultDone] != 2 ||
		s.Failed != 1 || s.Marked != 1 || s.High != 1 || s.Tokens.Input != 7 || len(s.Models) != 1 ||
		!s.First.Equal(at(10)) || !s.Last.Equal(at(90)) || s.Project != "~/p" || s.Parent != "" {
		t.Fatalf("s: %+v", s)
	}
	if l := runNamed(t, runs, "l1"); l.Helpers != 2 || l.Kinds[agentlog.KindCommand] != 3 {
		t.Fatalf("loop: %+v", l)
	}
	if o := runNamed(t, runs, "o"); o.Parent != "gone" || o.Helpers != 0 {
		t.Fatalf("orphan: %+v", o)
	}
	o := k.e.overview(keyS, Span{})
	if o.Figures.Actions != 3 || o.Figures.Tokens != s.Tokens || o.State != s.State {
		t.Fatalf("the page says %+v, the list %+v", o.Figures, s)
	}
}

func TestRunsTitle(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(10))
	k.act("h", "s", "2", at(10))
	// A request in a helper, asked by a person, is not the run's.
	k.word("h", "s", "w", agentlog.EntryRequest, at(1), "words of the helper")
	k.b.Entries[len(k.b.Entries)-1].By = agentlog.ByPerson
	k.act("q", "", "3", at(10))
	k.act("b", "", "4", at(10))
	k.word("q", "", "later", agentlog.EntryRequest, at(20), "the second thing")
	k.word("q", "", "blank", agentlog.EntryRequest, at(2), "  \n ")
	k.word("q", "", "first", agentlog.EntryRequest, at(3), "\n use token [masked] now \nand more")
	k.word("b", "", "a", agentlog.EntryAnswer, at(1), "an answer")
	k.put()
	runs := k.e.runs(RunFilter{})
	for s, want := range map[string]string{"s": "", "q": "use token [masked] now", "b": ""} {
		if got := runNamed(t, runs, s).Title; got != want {
			t.Errorf("%s: title %q", s, got)
		}
		if got := k.e.overview(SessionKey{"A", s}, Span{}).Title; got != want {
			t.Errorf("%s: title of the page %q", s, got)
		}
	}

	// With "Actions only" the readers give no words at all.
	only := newTalk(t, Options{})
	if err := only.e.SetSetting(true, KeepActions); err != nil {
		t.Fatal(err)
	}
	only.act("s", "", "1", at(1))
	only.put()
	if got := only.e.runs(RunFilter{}); len(got) != 1 || got[0].Title != "" {
		t.Fatalf("actions only: %+v", got)
	}
}

func TestRunsFilters(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100), inProject("/work/one"))
	k.act("h", "s", "2", at(200), inProject("/work/Two"), highMark, ofKind(agentlog.KindWeb))
	k.word("s", "", "r", agentlog.EntryRequest, at(100), "Fix the Parser")
	k.act("x", "", "3", at(1000), inProject("/work/three"), failed)
	k.put()
	span := func(from, to int) Span { return Span{From: at(from), To: at(to)} }
	for name, c := range map[string]struct {
		f    RunFilter
		want string
	}{
		"all":                   {RunFilter{}, "x s"},
		"agent":                 {RunFilter{Agent: "A"}, "x s"},
		"other agent":           {RunFilter{Agent: "B"}, ""},
		"project of the run":    {RunFilter{Project: "/work/one"}, "s"},
		"project of a helper":   {RunFilter{Project: "/work/Two"}, "s"},
		"project not there":     {RunFilter{Project: "/work"}, ""},
		"session":               {RunFilter{Session: "s"}, "s"},
		"helper as session":     {RunFilter{Session: "h"}, "s"},
		"look in a helper":      {RunFilter{NeedsLook: true}, "s"},
		"kind":                  {RunFilter{Kind: agentlog.KindWeb}, "s"},
		"result":                {RunFilter{Result: agentlog.ResultFailed}, "x"},
		"kind and result":       {RunFilter{Kind: agentlog.KindWeb, Result: agentlog.ResultDone}, "s"},
		"not the same action":   {RunFilter{Kind: agentlog.KindWeb, Result: agentlog.ResultFailed}, ""},
		"time of the helper":    {RunFilter{Span: span(150, 300)}, "s"},
		"time across":           {RunFilter{Span: span(201, 999)}, "s"},
		"time between":          {RunFilter{Span: span(300, 900)}, ""},
		"time after":            {RunFilter{Span: Span{From: at(500)}}, "x"},
		"time before":           {RunFilter{Span: Span{To: at(100)}}, ""},
		"search in the title":   {RunFilter{Text: "the parser"}, "s"},
		"search in the project": {RunFilter{Text: "THREE"}, "x"},
		"search finds nothing":  {RunFilter{Text: "ls 1"}, ""},
	} {
		got := k.e.runs(c.f)
		if runNames(got) != c.want {
			t.Errorf("%s: %q, want %q", name, runNames(got), c.want)
		}
		// The sums are those of the whole run.
		for _, r := range got {
			if r.Session == "s" && (r.Helpers != 1 || r.Results[agentlog.ResultDone] != 2 || r.Project != "/work/one") {
				t.Errorf("%s: %+v", name, r)
			}
		}
	}
}

func TestRunsShape(t *testing.T) {
	zero := strings.Repeat("0", shapeParts)
	with := func(at map[int]byte) string {
		b := []byte(zero)
		for i, v := range at {
			b[i] = v
		}
		return string(b)
	}
	k := newTalk(t, Options{})
	k.word("words", "", "r", agentlog.EntryRequest, at(1), "only words")
	noEnd := func(a *agentlog.Action) { a.End = time.Time{} }
	k.act("point", "", "p", at(5), noEnd)
	// 100 commands at the start, one in the middle, one file at the end, one
	// call, and one marked read.
	for i := range 100 {
		k.act("s", "", fmt.Sprint(i), at(0), noEnd)
	}
	k.act("s", "", "mid", at(200), noEnd)
	k.act("s", "", "file", at(400), noEnd, ofKind(agentlog.KindFileChange))
	k.act("h", "s", "read", at(399), noEnd, ofKind(agentlog.KindFileRead), highMark)
	k.call("h", "m", at(100), at(101), 1)
	k.put()
	runs := k.e.runs(RunFilter{})
	for s, want := range map[string]Shape{
		"words": {zero, zero, zero, zero},
		"point": {zero, with(map[int]byte{0: '9'}), zero, zero},
		"s": {
			Model:    with(map[int]byte{10: '1'}), // part 100*40/400
			Commands: with(map[int]byte{0: '9', 20: '1'}),
			Files:    with(map[int]byte{39: '1'}),
			Look:     with(map[int]byte{39: '1'}),
		},
	} {
		if got := runNamed(t, runs, s).Shape; got != want {
			t.Errorf("%s:\ngot  %+v\nwant %+v", s, got, want)
		}
	}
	for _, c := range []struct {
		n, most int
		want    byte
	}{{0, 5, '0'}, {1, 1, '9'}, {1, 100_000, '1'}, {50, 100, '5'}, {100, 100, '9'}} {
		if got := digit(c.n, c.most); got != c.want {
			t.Errorf("digit %d of %d: %c", c.n, c.most, got)
		}
	}
}

// Pages stay right while runs come and go on.
func TestRunsPages(t *testing.T) {
	k := newTalk(t, Options{Cache: &SessionCache{}})
	for i := range 7 {
		k.act(fmt.Sprint("s", i), "", fmt.Sprint("a", i), at(100+i/2*10))
	}
	k.put()
	if got := runNames(k.e.runs(RunFilter{})); got != "s6 s4 s5 s2 s3 s0 s1" {
		t.Fatalf("order: %q", got)
	}
	var seen []Run
	p := Page{Size: 2}
	for n := 0; ; n++ {
		got, err := k.e.Runs(sctx, RunFilter{}, p)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, got.Runs...)
		if p.Token = got.Next; p.Token == "" {
			break
		}
		// A new run, one that was given goes on, and one not yet given too.
		k.act(fmt.Sprint("new", n), "", fmt.Sprint("n", n), at(500+n))
		k.act("s6", "", fmt.Sprint("g", n), at(600+n))
		if n == 0 {
			k.act("s0", "", "moved", at(700))
		}
		k.put()
	}
	if got := runNames(seen); got != "s6 s4 s5 s2 s3 s1" {
		t.Fatalf("pages: %q", got)
	}
}

func TestRunsState(t *testing.T) {
	k := newTalk(t, Options{Cache: &SessionCache{}})
	k.act("open", "", "1", t0, stillOn)
	k.act("quiet", "", "2", t0.Add(-time.Second))
	k.act("s", "", "3", t0.Add(-3*time.Hour))
	k.act("h", "s", "4", t0, stillOn)
	k.put()
	for _, c := range []struct {
		later time.Duration
		want  [3]string
	}{
		{time.Minute, [3]string{StateWorking, StateWorking, StateWorking}},
		{30 * time.Minute, [3]string{StateWorking, StateEnded, StateWorking}},
		{time.Hour + time.Second, [3]string{StateEnded, StateEnded, StateEnded}},
	} {
		k.e.now = t0.Add(c.later)
		runs := k.e.runs(RunFilter{})
		for i, s := range []string{"open", "quiet", "s"} {
			if got := runNamed(t, runs, s).State; got != c.want[i] || k.e.overview(SessionKey{"A", s}, Span{}).State != got {
				t.Errorf("%s after %v: %s", s, c.later, got)
			}
		}
	}
}

func TestRunsKeptAndAnewAgree(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3, 4} {
		r := rand.New(rand.NewPCG(seed, seed))
		cache := &SessionCache{}
		k := newTalk(t, Options{})
		kept := *k.e.Store
		kept.o.Cache = cache
		sessions := []string{"s", "h1", "h2", "other", "late", "x"}
		parents := []string{"", "s", "h1", "", "gone", "other"}
		var made []string
		n := 0
		when := func() time.Time { return t0.Add(-time.Duration(r.IntN(40*60)) * time.Minute) }
		for round := range 10 {
			most := min(1+round/2, len(sessions))
			for range 5 + r.IntN(25) {
				n++
				i := r.IntN(most)
				s, p, id := sessions[i], parents[i], fmt.Sprint(n)
				project := inProject(fmt.Sprint("/w/", r.IntN(3)))
				switch r.IntN(6) {
				case 0:
					made = append(made, k.act(s, p, id, when(), project,
						ofKind([]agentlog.Kind{agentlog.KindCommand, agentlog.KindFileRead, agentlog.KindWeb}[r.IntN(3)])))
				case 1:
					made = append(made, k.act(s, p, id, when(), project, stillOn, highMark))
				case 2:
					if len(made) > 0 { // one that was written ends
						old := strings.Split(made[r.IntN(len(made))], ":")
						k.act(old[1], parents[slices.Index(sessions, old[1])], old[2], when(), failed, project)
					}
				case 3:
					k.word(s, p, "w"+id, []agentlog.EntryKind{agentlog.EntryRequest, agentlog.EntryAnswer}[r.IntN(2)], when(), "words "+id)
				case 4:
					if len(made) > 0 {
						old := made[r.IntN(len(made))]
						k.out(strings.Split(old, ":")[1], old, agentlog.EntryOutput, "said "+id)
					}
				case 5:
					k.call(s, fmt.Sprint("m", r.IntN(30)), when(), when(), int64(id[0]))
				}
			}
			k.put()
			segs, err := filepath.Glob(filepath.Join(k.e.dir, "*.jsonl"))
			if err != nil || len(segs) < 2 {
				t.Fatal(segs, err)
			}
			switch round {
			case 6: // a day goes
				os.Remove(segs[0])
			case 8: // a day is written again, as another file
				b, err := os.ReadFile(segs[0])
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(segs[0]+".new", b[:len(b)/2], 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(segs[0]+".new", segs[0]); err != nil {
					t.Fatal(err)
				}
			}
			ask := func(e *env) string {
				var out []any
				for _, f := range []RunFilter{{}, {NeedsLook: true}, {Project: "/w/1"}, {Text: "words"},
					{Span: Span{From: t0.Add(-30 * time.Hour), To: t0.Add(-5 * time.Hour)}}} {
					out = append(out, e.runs(f))
				}
				b, err := json.Marshal(out)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			keptEnv := &env{Store: &kept, t: t}
			if a, b := ask(k.e), ask(keptEnv); a != b {
				t.Fatalf("seed %d round %d:\nanew %s\nkept %s", seed, round, a, b)
			}
			// And the page of each run says the same.
			for _, run := range keptEnv.runs(RunFilter{}) {
				o := k.e.overview(SessionKey{run.Agent, run.Session}, Span{})
				f := o.Figures
				if o.Title != run.Title || o.State != run.State || !o.First.Equal(run.First) || !o.Last.Equal(run.Last) ||
					fmt.Sprint(f.Kinds, f.Results, f.Marked, f.High) != fmt.Sprint(run.Kinds, run.Results, run.Marked, run.High) ||
					f.Tokens.Total() != run.Tokens.Total() || math.Abs(f.Tokens.Cost-run.Tokens.Cost) > 1e-9 {
					t.Fatalf("seed %d round %d:\npage %+v\nlist %+v", seed, round, o, run)
				}
			}
		}
	}
}

func TestRunsClearAndRefusals(t *testing.T) {
	c := &SessionCache{}
	k := newTalk(t, Options{Cache: c})
	if got := k.e.runs(RunFilter{}); len(got) != 0 {
		t.Fatal(got)
	}
	k.act("s", "", "a", at(1))
	k.act("t", "", "b", at(2))
	k.put()
	page, err := k.e.Runs(sctx, RunFilter{}, Page{Size: 1})
	if err != nil || page.Next == "" || c.runs == nil {
		t.Fatal(page, err)
	}
	for _, p := range []Page{{Size: -1}, {Size: MaxPage + 1}, {Token: "nonsense"}, {Token: token(pos{At: 1, ID: 2})},
		{Token: token(map[string]any{"l": "x"})}, {Token: strings.Repeat("A", 1<<15)}} {
		if _, err := k.e.Runs(sctx, RunFilter{}, p); !errors.Is(err, ErrBadPage) {
			t.Errorf("%.20q %d: %v", p.Token, p.Size, err)
		}
	}
	// A clearing drops what was kept, and a token of before gives nothing.
	if err := k.e.Clear(); err != nil {
		t.Fatal(err)
	}
	if c.runs != nil {
		t.Fatal("kept after a clearing")
	}
	if got, err := k.e.Runs(sctx, RunFilter{}, Page{Token: page.Next}); err != nil || len(got.Runs) != 0 {
		t.Fatal(got, err)
	}
}

// bigLog writes 400 runs with 120,000 actions and 160,000 entries over seven
// days straight into the day files.
func bigLog(t *testing.T) *env {
	e := newEnv(t, Options{}).on()
	d, err := e.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	start := t0.Add(-6 * 24 * time.Hour)
	days := map[string][]byte{}
	write := func(when time.Time, l line) {
		l.At = when.UnixNano()
		b, err := encode(&l)
		if err != nil {
			t.Fatal(err)
		}
		days[dayName(when)] = append(days[dayName(when)], b...)
	}
	for i := range 160_000 {
		when := start.Add(time.Duration(i) * 3 * time.Second)
		s, p := fmt.Sprint("s", i%400), ""
		if i%5 == 0 {
			s, p = fmt.Sprint("h", i%400), fmt.Sprint("s", i%400)
		}
		if i < 120_000 {
			a := act("A", s, fmt.Sprint(i), when)
			a.ParentSession, a.End = p, when.Add(time.Second)
			write(when, line{K: lineAction, ID: a.ID, A: &Action{a}})
		}
		v := agentlog.Entry{ID: fmt.Sprint("A:", s, ":w", i), Agent: "A", Session: s, ParentSession: p, Time: when,
			Kind: agentlog.EntryAnswer, Text: strings.Repeat("an answer ", 20)}
		if i%50 < 2 && p == "" {
			v.Kind, v.By, v.Text = agentlog.EntryRequest, agentlog.ByPerson, "the next thing to do"
		}
		write(when, line{K: lineEntry, ID: v.ID, E: &v})
	}
	for name, b := range days {
		if err := d.appendLines(name, b); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestRunsSpeed(t *testing.T) {
	if raceOn || testing.Short() {
		t.Skip("the race detector slows all down")
	}
	e := bigLog(t)
	ask := func() {
		got, err := e.Runs(sctx, RunFilter{}, Page{})
		if err != nil || len(got.Runs) != MaxPage || got.Next == "" || got.Runs[0].Helpers > 1 {
			t.Fatal(len(got.Runs), err)
		}
	}
	// The least of several times, so that a busy computer does not fail the test.
	best := func(name string, limit time.Duration, run func()) {
		least, begun := time.Hour, time.Now()
		for i := 0; i < 3 || (least > limit && time.Since(begun) < 6*time.Second); i++ {
			start := time.Now()
			run()
			least = min(least, time.Since(start))
		}
		t.Logf("%s: %v", name, least)
		if speedtest.Over(least, limit) {
			speedtest.Slow(t, "%s: %v", name, least)
		}
	}
	best("first time", 6*time.Second, ask) // about 1 s alone, more on a shared build Mac
	e.o.Cache = &SessionCache{}
	ask()
	if e.o.Cache.runs == nil {
		t.Fatal("not kept")
	}
	t.Logf("kept: %d bytes", e.o.Cache.runs.size())
	best("again", 500*time.Millisecond, ask)
}
