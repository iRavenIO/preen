package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/speedtest"
)

// cachedEnv gives e's store again with a cache.
func cachedEnv(e *env) *env {
	s := *e.Store
	s.o.Cache = &SessionCache{}
	return &env{t: e.t, Store: &s, dir: e.dir}
}

// same asks both stores, which must answer alike.
func same(t *testing.T, when string, anew, kept *env) string {
	t.Helper()
	ask := func(e *env) string {
		got, err := e.Programs(context.Background(), SessionKey{"A", "s"}, Span{}, nil)
		live, lerr := e.Living(context.Background(), SessionKey{"A", "s"},
			[]watcher.Program{{Folder: "/p", StartNS: t0.UnixNano()}})
		b, jerr := json.Marshal([]any{got, live, fmt.Sprint(err, lerr)})
		if jerr != nil {
			t.Fatal(jerr)
		}
		return string(b)
	}
	a, b := ask(anew), ask(kept)
	if a != b {
		t.Fatalf("%s:\nanew %s\nkept %s", when, a, b)
	}
	return a
}

// lines writes actions of session s and programs into the day of at, as a
// collection and a watch do.
func (e *env) lines(day time.Time, first, actions int, programs ...watcher.Program) {
	e.t.Helper()
	d, err := e.folder(false)
	if err != nil {
		e.t.Fatal(err)
	}
	defer d.Close()
	var out []byte
	for i := first; i < first+actions; i++ {
		at := day.Add(time.Duration(i) * time.Millisecond)
		a := &Action{}
		a.ID, a.Agent, a.Session, a.Project = fmt.Sprintf("a%d", i), "A", "s", "/p"
		a.Kind, a.Result, a.Start, a.End = agentlog.KindCommand, agentlog.ResultDone, at, at.Add(time.Second)
		enc, err := encode(&line{K: lineAction, At: at.UnixNano(), ID: a.ID, A: a})
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, enc...)
	}
	for _, g := range programs {
		enc, err := encode(&line{K: lineProgram, At: g.Start.UnixNano(), ID: g.ID, P: &programLine{
			Root: "root", Parent: g.Parent, PID: g.PID, Of: g.Agent, Path: g.Path, Folder: g.Folder, Args: g.Args,
			Start: g.Start, End: g.End}})
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, enc...)
	}
	if err := d.appendLines(dayName(day), out); err != nil {
		e.t.Fatal(err)
	}
}

func factProgram(id, parent string, at time.Time) watcher.Program {
	g := watcher.Program{ID: id, Parent: parent, PID: 7, Path: "/bin/" + id, Folder: "/p", Args: id, Start: at}
	if parent == "" {
		g.Agent = "A"
	}
	return g
}

func TestProgramFactsKeptAreTheSame(t *testing.T) {
	anew := newEnv(t, Options{}).on()
	kept := cachedEnv(anew)
	yesterday := t0.Add(-24 * time.Hour)
	anew.lines(yesterday, 0, 3, factProgram("root", "", yesterday), factProgram("old", "root", yesterday.Add(time.Second)))
	first := same(t, "first", anew, kept)

	anew.lines(yesterday, 3, 2, factProgram("more", "root", yesterday.Add(2*time.Second)))
	if same(t, "appended", anew, kept) == first {
		t.Fatal("nothing was added")
	}
	ended := factProgram("old", "root", yesterday.Add(time.Second))
	ended.End = yesterday.Add(time.Minute)
	anew.lines(yesterday, 0, 0, ended)
	same(t, "an ended line", anew, kept)

	anew.lines(t0, 100, 2, factProgram("today", "root", t0))
	two := same(t, "a new day", anew, kept)

	if err := os.Remove(filepath.Join(anew.dir, dayName(t0))); err != nil {
		t.Fatal(err)
	}
	if same(t, "a day removed", anew, kept) == two {
		t.Fatal("the removed day is still answered")
	}

	// A file that was replaced, and one that is shorter.
	p := filepath.Join(anew.dir, dayName(yesterday))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, int64(len(b)/2)); err != nil {
		t.Fatal(err)
	}
	same(t, "shorter", anew, kept)

	if err := anew.Clear(); err != nil {
		t.Fatal(err)
	}
	same(t, "cleared", anew, kept)
}

func TestProgramFactsAreQuickWhenKept(t *testing.T) {
	anew := newEnv(t, Options{}).on()
	kept := cachedEnv(anew)
	var programs []watcher.Program
	programs = append(programs, factProgram("root", "", t0))
	for i := 1; i < 5000; i++ {
		programs = append(programs, factProgram(fmt.Sprintf("p%d", i), "root", t0.Add(time.Duration(i)*time.Millisecond)))
	}
	for day := range 4 {
		at := t0.Add(time.Duration(day-3) * 24 * time.Hour)
		if day < 3 {
			anew.lines(at, day*5000, 5000)
		} else {
			anew.lines(at, day*5000, 5000, programs...)
		}
	}
	ask := func() time.Duration {
		began := time.Now()
		if _, err := kept.Living(context.Background(), SessionKey{"A", "s"}, nil); err != nil {
			t.Fatal(err)
		}
		return time.Since(began)
	}
	cold := ask()
	anew.lines(t0, 30000, 10)
	warm := ask()
	began := time.Now()
	got, err := kept.Programs(context.Background(), SessionKey{"A", "s"}, Span{}, nil)
	if err != nil || len(got.Programs) != 5000 {
		t.Fatal(len(got.Programs), err)
	}
	t.Logf("first %v, after 10 new lines %v, the whole list %v", cold, warm, time.Since(began))
	if speedtest.Over(warm, 500*time.Millisecond) && !raceOn {
		speedtest.Slow(t, "after 10 new lines it took %v", warm)
	}
}
