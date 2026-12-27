package store

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

func use1(session, msg, model string, at time.Time, out int64) agentlog.Usage {
	return agentlog.Usage{ID: "A:" + session + ":" + msg, Agent: "A", Session: session, Project: "~/p",
		Model: model, End: at, Input: 1_000_000, Output: out}
}

func used(u ...agentlog.Usage) agentlog.Batch { return agentlog.Batch{Usages: u} }

func (e *env) sessions(f Filter) map[string]Session {
	e.t.Helper()
	got, err := e.Sessions(context.Background(), f)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]Session{}
	for _, v := range got {
		out[v.Session] = v
	}
	return out
}

func (e *env) today() Activity {
	e.t.Helper()
	got, err := e.Activity(context.Background(), time.UTC)
	if err != nil || len(got) != 1 {
		e.t.Fatal(got, err)
	}
	return got[0]
}

func TestUsageSums(t *testing.T) {
	f := newFake("A")
	b := news(act("A", "s", "1", t0), act("A", "bare", "2", t0))
	b.Usages = []agentlog.Usage{
		use1("s", "m1", "claude-sonnet-5-5", t0, 1_000_000),
		use1("s", "m2", "gpt-x", t0.Add(time.Second), 5),
		use1("talk", "m3", "claude-sonnet-5-5", t0, 0),
	}
	f.add("x", b)
	e := newEnv(t, Options{}, f).on()
	if r := e.collect(); r.Usages != 3 {
		t.Fatalf("%+v", r)
	}
	got := e.sessions(Filter{})
	s := got["s"].Tokens
	want := Tokens{Input: 2_000_000, Output: 1_000_005, Calls: 2, Cost: 12, Unpriced: 1, Recorded: true}
	if s != want {
		t.Fatalf("%+v", s)
	}
	m := got["s"].Models
	if len(m) != 2 || m[0].Model != "claude-sonnet-5-5" || m[0].Cost != 12 || m[1].Model != "gpt-x" || m[1].Cost != 0 || m[1].Unpriced != 1 {
		t.Fatalf("%+v", m)
	}
	// No tokens is not zero tokens.
	if bare := got["bare"].Tokens; bare.Recorded || bare.Calls != 0 {
		t.Fatalf("%+v", bare)
	}
	// Words alone make a session, but not for a filter on actions.
	if got["talk"].Tokens.Calls != 1 || got["talk"].Kinds == nil {
		t.Fatalf("%+v", got["talk"])
	}
	if only := e.sessions(Filter{Kind: agentlog.KindCommand}); len(only) != 2 || only["s"].Tokens != want {
		t.Fatalf("%+v", only)
	}
	if a := e.today(); a.Tokens.Calls != 3 || a.Tokens.Input != 3_000_000 || a.Today != 2 || len(a.Models) != 2 {
		t.Fatalf("%+v", a)
	}
}

func TestUsageOnlyAgentHasNoLastAction(t *testing.T) {
	f := newFake("A")
	f.add("x", used(use1("talk", "m1", "gpt-x", t0, 2)))
	e := newEnv(t, Options{}, f).on()
	e.collect()
	if a := e.today(); a.Last != nil || a.Tokens.Calls != 1 {
		t.Fatalf("%+v", a)
	}
}

// An update replaces: in the same day, in another day and after a second read.
func TestUsageUpdateReplaces(t *testing.T) {
	midnight := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	f := newFake("A")
	first := use1("s", "m1", "gpt-x", midnight.Add(-time.Second), 1)
	f.add("x", used(first))
	e := newEnv(t, Options{}, f).on()
	e.now = midnight.Add(time.Minute)
	e.collect()
	grown := first
	grown.Output = 7
	f.add("x", used(grown))
	e.collect()
	moved := grown
	moved.End, moved.Output = midnight.Add(time.Second), 9
	check := func(out int64) {
		t.Helper()
		s := e.sessions(Filter{})["s"].Tokens
		if s.Calls != 1 || s.Output != out || s.Input != 1_000_000 {
			t.Fatalf("%+v", s)
		}
		page, err := e.Usages(context.Background(), "", "s", Page{})
		if err != nil || len(page.Usages) != 1 || page.Usages[0].Output != out {
			t.Fatal(page, err)
		}
	}
	check(7)
	f.add("x", used(moved)) // a time in the next day
	e.collect()
	check(9)
	if a := e.today(); a.Tokens.Calls != 1 || a.Tokens.Output != 9 {
		t.Fatalf("%+v", a.Tokens)
	}
}

func TestUsageCrashAndClear(t *testing.T) {
	for _, step := range []string{"after-segment", "state-rename"} {
		t.Run(step, func(t *testing.T) {
			f := newFake("A")
			f.add("x", used(use1("s", "m1", "gpt-x", t0.Add(-time.Hour), 3)))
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
			e.o.fail = nil
			e.collect()
			if s := e.sessions(Filter{})["s"].Tokens; s.Calls != 1 || s.Output != 3 {
				t.Fatalf("%+v", s)
			}
			if err := e.Clear(); err != nil {
				t.Fatal(err)
			}
			f.add("x", used(use1("s", "m1", "gpt-x", t0.Add(-time.Hour), 4), use1("s", "m2", "gpt-x", t0.Add(time.Hour), 5)))
			e.collect()
			if s := e.sessions(Filter{})["s"].Tokens; s.Calls != 1 || s.Output != 5 {
				t.Fatalf("after clear: %+v", s)
			}
		})
	}
}

func TestUsagePages(t *testing.T) {
	f := newFake("A")
	var all []agentlog.Usage
	for i := range 5 {
		all = append(all, use1("s", "m"+strconv.Itoa(i), "gpt-x", t0.Add(time.Duration(i-2)*13*time.Hour), int64(i)))
	}
	f.add("x", used(all...))
	e := newEnv(t, Options{}, f).on()
	e.now = t0.Add(48 * time.Hour)
	e.collect()
	var got []int64
	p := Page{Size: 2}
	for {
		page, err := e.Usages(context.Background(), "A", "s", p)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range page.Usages {
			got = append(got, u.Output)
		}
		if p.Token = page.Next; p.Token == "" {
			break
		}
	}
	if len(got) != 5 || got[0] != 0 || got[4] != 4 {
		t.Fatal(got)
	}
	if _, err := e.Usages(context.Background(), "", "", Page{}); !errors.Is(err, ErrBadPage) {
		t.Fatal(err)
	}
	tail, _ := e.Tail(context.Background(), "")
	f.add("x", used(use1("s", "m9", "gpt-x", t0, 9)))
	e.collect()
	if c, err := e.Tail(context.Background(), tail.Token); err != nil || len(c.Usages) != 1 || len(c.Actions) != 0 {
		t.Fatal(c, err)
	}
}

func TestUsageWithControlCharactersIsRefused(t *testing.T) {
	f := newFake("A")
	f.add("x", used(use1("s", "m1", "bad\x1bmodel", t0, 1)))
	e := newEnv(t, Options{}, f).on()
	if r := e.collect(); r.Refused != 1 || r.Usages != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestUsageSince(t *testing.T) {
	since := func(e *env) time.Time {
		t.Helper()
		v, err := e.Status()
		if err != nil {
			t.Fatal(err)
		}
		return v.UsageSince
	}
	e := newEnv(t, Options{}).on()
	e.collect()
	if got := since(e); !got.Equal(t0.Add(-agentlog.FirstRead)) {
		t.Fatal("a new record", got)
	}
	e.now = t0.Add(time.Hour)
	e.collect()
	if got := since(e); !got.Equal(t0.Add(-agentlog.FirstRead)) {
		t.Fatal("it moved", got)
	}
	// A record from before: its state has no such time.
	old := newEnv(t, Options{}).on()
	if err := os.WriteFile(filepath.Join(old.dir, stateName), []byte(`{"version":1,"last_run":"2026-12-19T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old.collect()
	if got := since(old); !got.Equal(t0) {
		t.Fatal("an old record", got)
	}
}

// The real reader over written files: two reads, a forked session, and the
// choice of actions only.
func TestUsageFromClaudeFiles(t *testing.T) {
	line := func(session, msg string, out int) string {
		return `{"type":"assistant","sessionId":"` + session + `","cwd":"/work/demo","timestamp":"2026-12-20T11:00:00Z","message":{"id":"` +
			msg + `","model":"claude-opus-5-5","content":[],"usage":{"input_tokens":1000000,"output_tokens":` + strconv.Itoa(out) + `}}}` + "\n"
	}
	e := newEnv(t, Options{}, agentlog.NewClaude())
	if err := e.SetSetting(true, KeepActions); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(e.o.Home, ".claude/projects/-p", name+".jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, t0, t0); err != nil {
			t.Fatal(err)
		}
	}
	write("s1", line("s1", "msg_1", 10))
	e.collect()
	e.collect()
	write("s1", line("s1", "msg_1", 1_000_000))
	e.collect()
	// A resumed session copies the old lines and adds its own.
	write("s2", line("s2", "msg_1", 1_000_000)+line("s2", "msg_2", 0))
	if r := e.collect(); r.Duplicates != 1 || r.Usages != 1 {
		t.Fatalf("%+v", r)
	}
	got := e.sessions(Filter{})
	one, two := got["s1"].Tokens, got["s2"].Tokens
	if one.Calls != 1 || one.Output != 1_000_000 || math.Abs(one.Cost-24) > 1e-9 || two.Calls != 1 || two.Output != 0 || !two.Recorded {
		t.Fatalf("%+v %+v", one, two)
	}
}
