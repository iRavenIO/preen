package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/speedtest"
)

var sctx = context.Background()

// talk is a session being written: what is added is collected by put.
type talk struct {
	e *env
	f *fake
	b agentlog.Batch
}

func newTalk(t *testing.T, o Options) *talk {
	t.Helper()
	f := newFake("A")
	return &talk{e: newEnv(t, o, f).on(), f: f}
}

func (k *talk) act(session, parent, call string, at time.Time, edit ...func(*agentlog.Action)) string {
	a := act("A", session, call, at)
	a.ParentSession, a.Version = parent, "1.0"
	if !at.IsZero() {
		a.End = at.Add(time.Second)
	}
	for _, f := range edit {
		f(&a)
	}
	k.b.New = append(k.b.New, a)
	return a.ID
}

func (k *talk) word(session, parent, id string, kind agentlog.EntryKind, at time.Time, text string) {
	e := agentlog.Entry{ID: "A:" + session + ":" + id, Agent: "A", Session: session, ParentSession: parent,
		Time: at, Kind: kind, Text: text, Length: int64(len(text))}
	if kind == agentlog.EntryRequest {
		e.By = agentlog.ByPerson
		if parent != "" {
			e.By = agentlog.ByAgent
		}
	}
	k.b.Entries = append(k.b.Entries, e)
}

func (k *talk) out(session, action string, kind agentlog.EntryKind, text string) {
	k.b.Entries = append(k.b.Entries, agentlog.Entry{ID: action + ":" + string(kind), Agent: "A", Session: session,
		Action: action, Time: t0, Kind: kind, Text: text, Length: int64(len(text))})
}

func (k *talk) call(session, id string, start, end time.Time, in int64) {
	k.b.Usages = append(k.b.Usages, agentlog.Usage{ID: "A:" + session + ":" + id, Agent: "A", Session: session,
		Model: "claude-sonnet-5-5", Start: start, End: end, Input: in, Output: 1})
}

func (k *talk) put() {
	k.e.t.Helper()
	k.f.add("x", k.b)
	k.b = agentlog.Batch{}
	k.e.collect()
}

var keyS = SessionKey{"A", "s"}

func at(sec int) time.Time { return t0.Add(time.Duration(sec-3600) * time.Second) }

func failed(a *agentlog.Action)  { a.Result = agentlog.ResultFailed }
func stillOn(a *agentlog.Action) { a.Result, a.End = agentlog.ResultOpen, time.Time{} }
func highMark(a *agentlog.Action) {
	a.Look = []look.Mark{{Rule: "r", High: true, Why: "why it needs a look"}}
}

func (e *env) overview(k SessionKey, span Span) Overview {
	e.t.Helper()
	o, err := e.Overview(sctx, k, span)
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func (e *env) rows(k SessionKey, f StepFilter, size int) []Row {
	e.t.Helper()
	var out []Row
	p := Page{Size: size}
	for {
		got, err := e.Steps(sctx, k, f, p)
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, got.Steps...)
		if got.Next == "" {
			return out
		}
		p.Token = got.Next
	}
}

func (e *env) lanes(k SessionKey, span Span) map[string][]Mark {
	e.t.Helper()
	got, err := e.Lanes(sctx, k, span)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string][]Mark{}
	for _, l := range got.Lanes {
		out[l.Lane] = l.Marks
	}
	return out
}

func ids(rows []Row) string {
	var out []string
	for _, r := range rows {
		s := r.ID[strings.LastIndex(r.ID, ":")+1:]
		if r.RequestID != "" {
			s += "@" + r.RequestID[strings.LastIndex(r.RequestID, ":")+1:]
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestSessionHelpers(t *testing.T) {
	k := newTalk(t, Options{})
	k.word("s", "", "r1", agentlog.EntryRequest, at(1), "fix the build\nand the rest")
	k.act("s", "", "own", at(2))
	k.act("h1", "s", "one", at(3), failed)
	k.word("h1", "s", "task", agentlog.EntryRequest, at(3), "a task for the helper")
	k.act("h2", "h1", "two", at(4), highMark)
	k.call("h2", "m1", at(4), at(5), 100)
	k.call("s", "m2", at(1), at(2), 10)
	// Two sessions that started each other, and one of another family.
	k.act("l1", "l2", "a", at(6))
	k.act("l2", "l1", "b", at(7))
	k.act("other", "", "x", at(8))
	k.put()

	o := k.e.overview(keyS, Span{})
	if o.Title != "fix the build" || o.Parent != "" || o.Project != "~/p" || o.Version != "1.0" || o.HelpersCut {
		t.Fatalf("%+v", o)
	}
	f := o.Figures
	if f.Actions != 3 || f.Helpers != 2 || f.Results[agentlog.ResultFailed] != 1 || f.High != 1 || f.Marked != 1 ||
		f.Tokens.Input != 110 || f.Tokens.Calls != 2 || f.Kinds[agentlog.KindCommand] != 3 {
		t.Fatalf("figures %+v", f)
	}
	if w := o.Own; w.Actions != 1 || w.Helpers != 0 || w.Tokens.Input != 10 || w.Results[agentlog.ResultFailed] != 0 {
		t.Fatalf("own %+v", w)
	}
	if len(o.Requests) != 1 || o.Requests[0].Actions != 3 || o.Requests[0].Failed != 1 || o.Requests[0].Tokens.Input != 110 {
		t.Fatalf("requests %+v", o.Requests)
	}
	if got := ids(k.e.rows(keyS, StepFilter{}, 0)); got != "own@r1 r1@r1" {
		t.Fatalf("own steps %q", got)
	}
	rows := k.e.rows(keyS, StepFilter{Helpers: true}, 0)
	if got := ids(rows); got != "two@r1 task@r1 one@r1 own@r1 r1@r1" && got != "two@r1 one@r1 task@r1 own@r1 r1@r1" {
		t.Fatalf("with helpers %q", got)
	}
	if rows[0].Session != "h2" || k.e.overview(SessionKey{"A", "h2"}, Span{}).Parent != "h1" {
		t.Fatalf("%+v", rows[0])
	}
	helpers := k.e.lanes(keyS, Span{})["helpers"]
	if len(helpers) != 2 || helpers[0].ID != "h1" || helpers[1].ID != "h2" || helpers[0].End.IsZero() {
		t.Fatalf("%+v", helpers)
	}
	loop := k.e.overview(SessionKey{"A", "l1"}, Span{})
	if loop.Figures.Actions != 2 || loop.Figures.Helpers != 1 || loop.Parent != "l2" {
		t.Fatalf("loop %+v", loop)
	}
}

func TestSessionMostHelpers(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "own", at(1))
	for i := range MaxHelpers + 5 {
		k.act(fmt.Sprintf("h%04d", i), "s", fmt.Sprint("c", i), at(2))
	}
	k.put()
	o := k.e.overview(keyS, Span{})
	if !o.HelpersCut || o.Figures.Helpers != MaxHelpers || o.Figures.Actions != MaxHelpers+1 {
		t.Fatalf("%v %d %d", o.HelpersCut, o.Figures.Helpers, o.Figures.Actions)
	}
}

func TestSessionGroupsAtOddTimes(t *testing.T) {
	k := newTalk(t, Options{})
	var none time.Time
	k.act("s", "", "early", at(1))
	k.word("s", "", "r1", agentlog.EntryRequest, at(10), "one")
	k.act("s", "", "same", at(10))
	k.act("s", "", "a", at(11))
	k.act("s", "", "lost", none) // no time: it stays behind its neighbour
	k.word("s", "", "r2", agentlog.EntryRequest, at(12), "two")
	k.word("s", "", "r3", agentlog.EntryRequest, at(12), "three")
	k.act("s", "", "b", at(12))
	k.word("s", "", "r4", agentlog.EntryRequest, at(5), "a clock went back")
	k.word("s", "", "r5", agentlog.EntryRequest, none, "five")
	k.act("s", "", "c", at(6))
	k.put()

	rows := k.e.rows(keyS, StepFilter{}, 2)
	// r5 has no time and takes that of r4, stored before it.
	want := "b@r3 r3@r3 r2@r2 lost@r1 a@r1 same@r1 r1@r1 c@r5 r5@r5 r4@r4 early"
	if got := ids(rows); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	for _, r := range rows {
		if (strings.HasSuffix(r.ID, ":lost") || strings.HasSuffix(r.ID, ":r5")) && !r.Time.IsZero() {
			t.Fatalf("a time was made up: %+v", r)
		}
	}
	o := k.e.overview(keyS, Span{})
	n := 0
	for _, r := range o.Requests {
		n += r.Actions
		if !r.End.IsZero() && r.End.Before(r.Start) {
			t.Fatalf("%+v", r)
		}
	}
	if len(o.Requests) != 6 || o.Requests[0].ID != "" || o.Title != "a clock went back" || n != o.Figures.Actions || n != 6 {
		t.Fatalf("%q %d %+v", o.Title, n, o.Requests)
	}
}

func TestSessionWithoutWords(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "a", at(1))
	k.act("s", "", "b", at(2))
	k.call("s", "m", at(1), at(1), 3)
	k.put()
	o := k.e.overview(keyS, Span{})
	if o.Title != "" || len(o.Requests) != 1 || o.Requests[0].ID != "" || o.Requests[0].Actions != 2 ||
		o.Requests[0].Tokens.Input != 3 {
		t.Fatalf("%+v", o)
	}
	if got := ids(k.e.rows(keyS, StepFilter{}, 0)); got != "b a" {
		t.Fatalf("%q", got)
	}
	if n := len(k.e.lanes(keyS, Span{})["requests"]); n != 0 {
		t.Fatal(n)
	}
}

func TestSessionState(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "a", at(1))
	k.put()
	if o := k.e.overview(keyS, Span{}); o.State != StateEnded {
		t.Fatal(o.State)
	}
	k.act("s", "", "new", t0.Add(-time.Minute))
	k.put()
	if o := k.e.overview(keyS, Span{}); o.State != StateWorking {
		t.Fatal(o.State)
	}
	k.e.now = t0.Add(time.Hour)
	if o := k.e.overview(keyS, Span{}); o.State != StateEnded {
		t.Fatal(o.State)
	}
	k.e.now = at(0).Add(30 * time.Minute)
	k.act("h", "s", "o", at(2), stillOn)
	k.word("s", "", "r", agentlog.EntryRequest, at(1), "go")
	k.put()
	o := k.e.overview(keyS, Span{})
	l := k.e.lanes(keyS, Span{})
	if o.State != StateWorking || !l["helpers"][0].End.IsZero() || !l["requests"][0].End.IsZero() {
		t.Fatalf("%s %+v", o.State, l)
	}
	open := l["commands"]
	i := slices.IndexFunc(open, func(m Mark) bool { return m.ID == "A:h:o" })
	if i < 0 || open[i].Result != "open" || !open[i].End.IsZero() {
		t.Fatalf("%+v", open)
	}
	// An agent that was ended in the middle leaves the call open for good.
	k.e.now = t0.Add(3 * time.Hour)
	if o := k.e.overview(keyS, Span{}); o.State != StateEnded {
		t.Fatal(o.State)
	}
}

func TestSessionSpan(t *testing.T) {
	k := newTalk(t, Options{})
	k.word("s", "", "r1", agentlog.EntryRequest, at(0), "one")
	for i := range 10 {
		k.act("s", "", fmt.Sprint(i), at(10*i+1))
		k.call("s", fmt.Sprint("m", i), at(10*i), at(10*i+1), 1)
	}
	k.word("s", "", "r2", agentlog.EntryRequest, at(200), "two")
	k.put()
	span := Span{From: at(11), To: at(31)}
	o := k.e.overview(keyS, span)
	if o.Figures.Actions != 2 || o.Own.Actions != 2 || o.Figures.Tokens.Calls != 2 || len(o.Requests) != 2 ||
		o.Requests[0].Actions != 10 {
		t.Fatalf("%+v", o)
	}
	if got := ids(k.e.rows(keyS, StepFilter{Span: span}, 0)); got != "2@r1 1@r1" {
		t.Fatalf("%q", got)
	}
	l := k.e.lanes(keyS, span)
	// The command that ran from 11 to 12 and the one from 21; calls that reach in too.
	if len(l["commands"]) != 2 || len(l["model"]) != 3 {
		t.Fatalf("%+v", l)
	}
}

func TestSessionJoinedMarks(t *testing.T) {
	k := newTalk(t, Options{})
	const n = 6000
	for i := range 3 {
		k.word("s", "", fmt.Sprint("r", i), agentlog.EntryRequest, at(i), "secret words of the person")
	}
	for i := range n {
		var edit []func(*agentlog.Action)
		if i == 1235 {
			edit = append(edit, failed)
		}
		if i == 4321 {
			edit = append(edit, highMark)
		}
		k.act("s", "", fmt.Sprint(i), at(5).Add(time.Duration(i)*time.Millisecond), edit...)
		if i%2 == 0 {
			k.call("s", fmt.Sprint("m", i), at(5), at(6), 1)
		}
	}
	k.put()
	l := k.e.lanes(keyS, Span{})
	total, held := 0, 0
	for _, marks := range l {
		total += len(marks)
	}
	bad, high := 0, 0
	for _, m := range l["commands"] {
		held += max(m.N, 1)
		if m.Result == "failed" {
			bad++
			if m.ID != "A:s:1235" {
				t.Fatalf("the joined mark does not name the failed one: %+v", m)
			}
		}
		if m.High {
			high++
		}
	}
	if total > MaxMarks || total < MaxMarks-10 || held != n || bad != 1 || high != 1 || len(l["requests"]) != 3 ||
		len(l["look"]) != 1 || len(l["model"]) < 1000 {
		t.Fatalf("total %d held %d failed %d high %d %d", total, held, bad, high, len(l["model"]))
	}
	a, _ := json.Marshal(l)
	b, _ := json.Marshal(k.e.lanes(keyS, Span{}))
	if string(a) != string(b) {
		t.Fatal("the same question gave another answer")
	}
	// No word of the person, no command and no reason of a rule.
	for _, text := range []string{"secret", "ls ", "why it needs", "Bash", "~/p"} {
		if strings.Contains(string(a), text) {
			t.Fatalf("a mark holds %q", text)
		}
	}
	// A failed one in the middle of its neighbours is not lost.
	m, show := join([]rawMark{{result: "done"}, {result: "failed", item: 7}, {result: "open", open: true}})
	if m.result != "failed" || show.item != 7 || !m.open || m.end != 0 {
		t.Fatalf("%+v %+v", m, show)
	}
	// Requests that alone are too many are joined too, and others keep a mark.
	lanes := [][]rawMark{make([]rawMark, MaxMarks+50), make([]rawMark, 10), nil}
	if q := quotas(lanes, MaxMarks); q[0]+q[1] > MaxMarks || q[1] < 1 {
		t.Fatal(q)
	}
}

func TestSessionPagesStayRight(t *testing.T) {
	k := newTalk(t, Options{Cache: &SessionCache{}})
	yesterday := t0.Add(-24 * time.Hour)
	for i := range 10 {
		k.act("s", "", fmt.Sprint("y", i), yesterday.Add(time.Duration(i)*time.Second))
		k.act("s", "", fmt.Sprint("t", i), at(i))
	}
	k.put()
	first, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 4})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(first.Steps); got != "t9 t8 t7 t6" {
		t.Fatal(got)
	}
	k.act("s", "", "n1", at(100))
	k.act("s", "", "n2", at(101))
	k.put()
	second, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 4, Token: first.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(second.Steps); got != "t5 t4 t3 t2" {
		t.Fatal(got)
	}
	// The older day goes, as the size limit would take it.
	if err := os.Remove(filepath.Join(k.e.dir, dayName(yesterday))); err != nil {
		t.Fatal(err)
	}
	third, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 4, Token: second.Next})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(third.Steps); got != "t1 t0" || third.Next != "" {
		t.Fatal(got, third.Next)
	}
	for _, bad := range []string{"x", "e30", token(stepToken{Of: 1, Some: true})} {
		if _, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 4, Token: bad}); !errors.Is(err, ErrBadPage) {
			t.Fatal(bad, err)
		}
	}
}

// A kept form that is brought up to date answers as one read anew does.
func TestSessionKeptAndAnewAgree(t *testing.T) {
	for _, seed := range []uint64{1, 2, 3} {
		r := rand.New(rand.NewPCG(seed, seed))
		cache := &SessionCache{}
		k := newTalk(t, Options{})
		kept := *k.e.Store
		kept.o.Cache = cache
		sessions := []string{"s", "h1", "h2", "other"}
		parents := []string{"", "s", "h1", ""}
		var made []string
		n := 0
		when := func() time.Time {
			if r.IntN(8) == 0 {
				return time.Time{}
			}
			return t0.Add(-time.Duration(r.IntN(40)) * time.Hour)
		}
		for round := range 12 {
			// The helpers come only after some rounds.
			most := min(1+round/3, len(sessions))
			for range 5 + r.IntN(20) {
				n++
				i := r.IntN(most)
				s, p, id := sessions[i], parents[i], fmt.Sprint(n)
				switch r.IntN(6) {
				case 0:
					made = append(made, k.act(s, p, id, when()))
				case 1:
					made = append(made, k.act(s, p, id, when(), stillOn, highMark))
				case 2:
					if len(made) > 0 { // one that was written ends
						old := made[r.IntN(len(made))]
						part := strings.Split(old, ":")
						j := slices.Index(sessions, part[1])
						k.act(part[1], parents[j], part[2], when(), failed)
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
			if round == 8 { // a day goes
				segs, err := filepath.Glob(filepath.Join(k.e.dir, "*.jsonl"))
				if err != nil || len(segs) < 2 {
					t.Fatal(segs, err)
				}
				os.Remove(segs[0])
			}
			compareKept(t, seed, round, k.e, &env{Store: &kept, t: t})
		}
	}
}

func compareKept(t *testing.T, seed uint64, round int, anew, kept *env) {
	t.Helper()
	ask := func(e *env) string {
		var out []any
		span := Span{From: t0.Add(-30 * time.Hour), To: t0.Add(-5 * time.Hour)}
		for _, f := range []Span{{}, span} {
			o, err := e.Overview(sctx, keyS, f)
			l, lerr := e.Lanes(sctx, keyS, f)
			out = append(out, o, o.Requests, fmt.Sprint(err), l, fmt.Sprint(lerr))
		}
		if _, err := e.Overview(sctx, keyS, Span{}); err == nil {
			rows := e.rows(keyS, StepFilter{Helpers: true}, 7)
			out = append(out, rows, e.rows(keyS, StepFilter{Text: "said", InOutput: true, Helpers: true}, 0))
			for i := 0; i < len(rows); i += 11 {
				step, err := e.Step(sctx, keyS, rows[i].ID)
				out = append(out, step, fmt.Sprint(err))
			}
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if a, b := ask(anew), ask(kept); a != b {
		t.Fatalf("seed %d round %d:\nanew %s\nkept %s", seed, round, a, b)
	}
}

func TestSessionSearchAndStep(t *testing.T) {
	k := newTalk(t, Options{})
	k.word("s", "", "r1", agentlog.EntryRequest, at(1), "Change the File")
	edit := k.act("s", "", "e", at(2), func(a *agentlog.Action) {
		a.Kind, a.Tool, a.Target = agentlog.KindFileChange, "Edit", "/p/a.go"
	})
	k.b.Entries = append(k.b.Entries, agentlog.Entry{ID: edit + ":change", Agent: "A", Session: "s", Action: edit,
		Time: at(2), Kind: agentlog.EntryChange, Path: "/p/a.go", Removed: "old line", Added: "new line", Length: 16})
	k.out("s", edit, agentlog.EntryOutput, "The NEEDLE is here")
	run := k.act("s", "", "run", at(3), failed, highMark)
	k.out("s", run, agentlog.EntryCommand, "make a very long needle2 command")
	k.word("s", "", "a1", agentlog.EntryAnswer, at(4), strings.Repeat("é", 500))
	k.call("s", "m1", at(1), at(2), 7)
	k.call("s", "m2", at(2), at(3), 9)
	k.call("s", "m3", at(2), at(3), 9)
	k.put()

	for _, c := range []struct {
		f    StepFilter
		want string
	}{
		{StepFilter{Text: "needle"}, "run@r1"},
		{StepFilter{Text: "needle", InOutput: true}, "run@r1 e@r1"},
		{StepFilter{Text: "change the file"}, "r1@r1"},
		{StepFilter{Kinds: []string{"file_change", "answer"}}, "a1@r1 e@r1"},
		{StepFilter{Failed: true}, "run@r1"},
		{StepFilter{Look: true}, "run@r1"},
		{StepFilter{Path: "/p/a.go"}, "e@r1"},
		{StepFilter{Path: "/p/a"}, ""},
	} {
		if got := ids(k.e.rows(keyS, c.f, 0)); got != c.want {
			t.Fatalf("%+v: %q", c.f, got)
		}
	}
	rows := k.e.rows(keyS, StepFilter{}, 0)
	if len([]rune(rows[0].Line)) != maxRow || !rows[0].Cut || rows[1].Look[0].Why != "why it needs a look" {
		t.Fatalf("%+v", rows[:2])
	}
	got, err := k.e.Step(sctx, keyS, edit)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "/p/a.go" || got.Folder != "~/p" || got.Version != "1.0" || got.RequestID != "A:s:r1" ||
		len(got.Changes) != 1 || got.Changes[0].Removed != "old line" || got.Changes[0].Added != "new line" ||
		got.Output == nil || got.Output.Text != "The NEEDLE is here" || got.Previous != "A:s:r1" || got.Next != run {
		t.Fatalf("%+v", got)
	}
	// Only the call that ended when the step began is certain.
	if got.Tokens == nil || got.Tokens.Input != 7 || got.Tokens.Cost == nil {
		t.Fatalf("%+v", got.Tokens)
	}
	if two, err := k.e.Step(sctx, keyS, run); err != nil || two.Tokens != nil || two.Command == nil {
		t.Fatalf("%+v %v", two, err)
	}
	for _, id := range []string{"", "nope", edit + ":output", "A:s:m1", "A:other:e"} {
		if _, err := k.e.Step(sctx, keyS, id); !errors.Is(err, ErrNoStep) {
			t.Fatal(id, err)
		}
	}
	for _, key := range []SessionKey{{"A", "nope"}, {"B", "s"}, {"A", ""}, {"", "s"}, {"A", `s","agent":"A`}} {
		if _, err := k.e.Overview(sctx, key, Span{}); !errors.Is(err, ErrNoSession) {
			t.Fatal(key, err)
		}
	}
	if with, err := k.e.AgentsWith(sctx, "s"); err != nil || !slices.Equal(with, []string{"A"}) {
		t.Fatal(with, err)
	}
}

func TestSessionLongStepIsCut(t *testing.T) {
	k := newTalk(t, Options{})
	edit := k.act("s", "", "e", at(1))
	long := strings.Repeat("x", 16<<10)
	for i := range maxChanges + 3 {
		k.b.Entries = append(k.b.Entries, agentlog.Entry{ID: fmt.Sprint(edit, ":change", i), Agent: "A", Session: "s",
			Action: edit, Time: at(1), Kind: agentlog.EntryChange, Path: "/p", Added: long, Length: int64(len(long))})
	}
	k.put()
	got, err := k.e.Step(sctx, keyS, edit)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	last := got.Changes[len(got.Changes)-1]
	if len(got.Changes) != maxChanges || got.ChangesLeft != 3 || len(b) > 2<<20 || !last.Cut || last.Length != int64(len(long)) {
		t.Fatal(len(got.Changes), got.ChangesLeft, len(b), last.Cut)
	}
}

func TestSessionClearAndCancel(t *testing.T) {
	k := newTalk(t, Options{Cache: &SessionCache{}})
	k.act("s", "", "a", at(1))
	k.put()
	page, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	done, cancel := context.WithCancel(sctx)
	cancel()
	for _, ctx := range []context.Context{done} {
		if _, err := k.e.Overview(ctx, keyS, Span{}); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		fresh := *k.e.Store
		fresh.o.Cache = nil
		if _, err := fresh.Lanes(ctx, keyS, Span{}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if err := k.e.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := k.e.Steps(sctx, keyS, StepFilter{}, Page{Size: 1, Token: page.Next}); !errors.Is(err, ErrNoSession) {
		t.Fatal(err)
	}
	if n := len(k.e.o.Cache.kept); n != 0 {
		t.Fatal("kept after a clearing:", n)
	}
}

func TestSessionCacheKeepsTwo(t *testing.T) {
	c := &SessionCache{}
	k := newTalk(t, Options{Cache: c})
	for _, s := range []string{"a", "b", "c"} {
		k.act(s, "", "x"+s, at(1))
	}
	k.put()
	for _, s := range []string{"a", "b", "c"} {
		k.e.overview(SessionKey{"A", s}, Span{})
	}
	if len(c.kept) != maxKept || c.kept[0].x.session != "c" || c.kept[1].x.session != "b" {
		t.Fatalf("%+v", c.kept)
	}
}

// bigTalk writes 20,000 actions with 40,000 entries and 20 helpers over three
// days, in a store with 100,000 other actions.
func bigTalk(t *testing.T) *talk {
	k := newTalk(t, Options{})
	start := t0.Add(-70 * time.Hour)
	for i := range 20_000 {
		s, p := "s", ""
		if i%4 == 0 {
			s, p = fmt.Sprint("h", i%80/4), "s"
		}
		when := start.Add(time.Duration(i) * 12 * time.Second)
		id := k.act(s, p, fmt.Sprint(i), when)
		k.b.Entries = append(k.b.Entries, agentlog.Entry{ID: id + ":output", Agent: "A", Session: s, ParentSession: p,
			Action: id, Time: when, Kind: agentlog.EntryOutput, Text: strings.Repeat("out ", 100)})
		k.word(s, p, fmt.Sprint("w", i), agentlog.EntryAnswer, when, "an answer of some length about the work")
		if i%200 == 0 {
			k.word("s", "", fmt.Sprint("r", i), agentlog.EntryRequest, when, "the next thing to do")
		}
		for j := range 5 {
			k.act(fmt.Sprint("o", i%50), "", fmt.Sprint(i, "-", j), when)
		}
		if len(k.b.New) >= 12_000 {
			k.put()
		}
	}
	k.put()
	return k
}

func TestSessionSpeed(t *testing.T) {
	if raceOn || testing.Short() {
		t.Skip("the race detector slows all down")
	}
	k := bigTalk(t)
	// The least of several times, so that a busy computer does not fail the test.
	best := func(name string, limit time.Duration, run func()) {
		least, begun := time.Hour, time.Now()
		for i := 0; i < 5 || (least > limit && time.Since(begun) < 4*time.Second); i++ {
			start := time.Now()
			run()
			least = min(least, time.Since(start))
		}
		t.Logf("%s: %v", name, least)
		if speedtest.Over(least, limit) {
			speedtest.Slow(t, "%s: %v", name, least)
		}
	}
	best("first open", 4*time.Second, func() {
		if o := k.e.overview(keyS, Span{}); o.Figures.Actions != 20_000 || o.Figures.Helpers != 20 {
			t.Fatalf("%d %d", o.Figures.Actions, o.Figures.Helpers)
		}
	})
	k.e.o.Cache = &SessionCache{}
	k.e.overview(keyS, Span{})
	t.Logf("kept: %d bytes", k.e.o.Cache.kept[0].x.size())
	best("lanes", 500*time.Millisecond, func() { k.e.lanes(keyS, Span{}) })
	best("page of 100", 100*time.Millisecond, func() {
		if got, err := k.e.Steps(sctx, keyS, StepFilter{Helpers: true}, Page{Size: 100}); err != nil || len(got.Steps) != 100 {
			t.Fatal(len(got.Steps), err)
		}
	})
}

func TestShortLanesStayWhole(t *testing.T) {
	lanes := make([][]rawMark, len(laneNames))
	for i, n := range []int{20, 4000, 6000, 700, 0, 90, 40, 3} {
		lanes[i] = make([]rawMark, n)
	}
	got := quotas(lanes, 5000)
	total := 0
	for i, q := range got {
		total += q
		if i != laneModel && i != laneCommands && q != len(lanes[i]) {
			t.Errorf("%s: %d of %d", laneNames[i], q, len(lanes[i]))
		}
	}
	if total != 5000 || got[laneModel] < 2000 || got[laneCommands] < 2000 {
		t.Fatal(got)
	}
}
