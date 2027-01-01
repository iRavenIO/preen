package store

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/speedtest"
)

func on(kind agentlog.Kind, target string) func(*agentlog.Action) {
	return func(a *agentlog.Action) { a.Kind, a.Target, a.Project = kind, target, "/w/p" }
}

func reads(target string) func(*agentlog.Action)  { return on(agentlog.KindFileRead, target) }
func writes(target string) func(*agentlog.Action) { return on(agentlog.KindFileChange, target) }
func refusedByPerson(a *agentlog.Action)          { a.Result = agentlog.ResultRefused }

func (k *talk) change(session, action, n, path, removed, added string, cut bool) {
	k.b.Entries = append(k.b.Entries, agentlog.Entry{ID: action + ":change:" + n, Agent: "A", Session: session,
		Action: action, Time: t0, Kind: agentlog.EntryChange, Path: path, Removed: removed, Added: added, Cut: cut})
}

func (e *env) files(k SessionKey, span Span) Files {
	e.t.Helper()
	got, err := e.Files(sctx, k, span)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

// line is a file in short: path, reads, changes, failed, added, removed.
func fileLines(f Files) []string {
	var out []string
	for _, v := range f.Files {
		s := fmt.Sprintf("%s r%d c%d f%d +%d -%d", v.Path, v.Reads, v.Changes, v.Failed, v.Added, v.Removed)
		if v.Outside {
			s += " outside"
		}
		if v.AtLeast {
			s += " atleast"
		}
		out = append(out, s)
	}
	return out
}

func wantFiles(t *testing.T, f Files, want ...string) {
	t.Helper()
	if got := fileLines(f); !slices.Equal(got, want) {
		t.Fatalf("files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFilesInsideAndOutside(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(1), reads("/w/p/a.go"))
	k.act("s", "", "2", at(2), reads("src/../a.go"))
	k.act("s", "", "3", at(3), reads("/w/pq/b.go"))
	k.act("s", "", "4", at(4), reads("/w/p/A.go"))
	k.act("s", "", "5", at(5), reads("../c.go"))
	k.act("s", "", "6", at(6), reads("~/notes"), highMark)
	k.act("s", "", "7", at(7), reads("/w/p"))
	k.put()
	got := k.e.files(keyS, Span{})
	wantFiles(t, got, "A.go r1 c0 f0 +0 -0", "a.go r2 c0 f0 +0 -0", "/w/c.go r1 c0 f0 +0 -0 outside",
		"/w/p r1 c0 f0 +0 -0 outside", "/w/pq/b.go r1 c0 f0 +0 -0 outside", "~/notes r1 c0 f0 +0 -0 outside")
	a := got.Files[1]
	if !a.First.Equal(at(1)) || !a.Last.Equal(at(2)) || got.Files[5].High != 1 || got.Files[5].Marked != 1 {
		t.Fatalf("%+v %+v", a, got.Files[5])
	}
	wantFiles(t, k.e.files(keyS, Span{From: at(2), To: at(3)}), "a.go r1 c0 f0 +0 -0")

	// Without a project nothing is inside.
	k = newTalk(t, Options{})
	k.act("s", "", "1", at(1), func(a *agentlog.Action) { a.Kind, a.Target, a.Project = agentlog.KindFileRead, "x/a.go", "" })
	k.put()
	wantFiles(t, k.e.files(keyS, Span{}), "x/a.go r1 c0 f0 +0 -0 outside")
}

func TestFilesCountLines(t *testing.T) {
	k := newTalk(t, Options{})
	id := k.act("s", "", "1", at(1), writes("/w/p/trim"))
	k.change("s", id, "0", "/w/p/trim", "a\nb\nc\nd\n", "a\nx\ny\nd", false)
	id = k.act("s", "", "2", at(2), writes("/w/p/cut"))
	k.change("s", id, "0", "/w/p/cut", "", "one\ntwo", true)
	id = k.act("s", "", "3", at(3), writes("/w/p/failed"), failed)
	k.change("s", id, "0", "/w/p/failed", "a", "b\nc", false)
	id = k.act("s", "", "4", at(4), writes("/w/p/refused"), refusedByPerson)
	k.change("s", id, "0", "/w/p/refused", "a", "b", true)
	id = k.act("s", "", "5", at(5), writes("/w/p/open"), stillOn)
	k.change("s", id, "0", "/w/p/open", "a", "b", false)
	id = k.act("s", "", "6", at(6), writes("/w/p/one, /w/p/two"))
	k.change("s", id, "0", "/w/p/one", "", "1\n2\n3\n", false)
	k.change("s", id, "1", "two", "gone\n", "", false)
	k.change("s", id, "2", "two", "", "new", false)
	k.act("s", "", "7", at(7), writes("/w/p/unknown"))
	id = k.act("s", "", "8", at(8), writes("/w/p/empty"))
	k.change("s", id, "0", "", "", "", false)
	k.put()
	wantFiles(t, k.e.files(keyS, Span{}),
		"cut r0 c1 f0 +2 -0 atleast",
		"empty r0 c1 f0 +0 -0",
		"failed r0 c1 f1 +0 -0",
		"one r0 c1 f0 +3 -0",
		"open r0 c1 f0 +0 -0",
		"refused r0 c1 f1 +0 -0",
		"trim r0 c1 f0 +2 -2",
		"two r0 c1 f0 +1 -1",
		"unknown r0 c1 f0 +0 -0 atleast")
}

func TestFilesFindTheirSteps(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(1), reads("/w/p/a.go"))
	k.act("s", "", "2", at(2), reads("./a.go"))
	k.act("h", "s", "3", at(3), writes("a.go"), failed)
	k.act("s", "", "4", at(4), reads("/x//y"))
	id := k.act("s", "", "5", at(5), writes("a.go, b.go"))
	k.change("s", id, "0", "a.go", "", "x", false)
	k.change("s", id, "1", "b.go", "", "x", false)
	k.act("s", "", "6", at(6), func(a *agentlog.Action) { a.Target, a.Project = "/w/p/a.go", "/w/p" })
	k.put()
	for _, c := range []*SessionCache{nil, {}} {
		k.e.o.Cache = c
		got := k.e.files(keyS, Span{})
		if len(got.Files) != 3 {
			t.Fatalf("%v", fileLines(got))
		}
		for _, f := range got.Files {
			path := f.Path
			if !f.Outside {
				path = "/w/p/" + f.Path
			}
			if n := len(k.e.rows(keyS, StepFilter{Helpers: true, Path: path}, 2)); n != f.Reads+f.Changes {
				t.Fatalf("%s: %d steps, %d reads and %d changes", path, n, f.Reads, f.Changes)
			}
		}
	}
}

func TestFilesOfHelpers(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(1), reads("/w/p/a"))
	k.act("h1", "s", "2", at(2), writes("/w/p/a"))
	k.act("h2", "h1", "3", at(3), reads("/w/p/b"))
	k.act("other", "", "4", at(4), reads("/w/p/c"))
	k.put()
	wantFiles(t, k.e.files(keyS, Span{}), "a r1 c1 f0 +0 -0 atleast", "b r1 c0 f0 +0 -0")
}

func TestFilesAreCut(t *testing.T) {
	k := newTalk(t, Options{})
	for i := range MaxFiles + 3 {
		k.act("s", "", fmt.Sprint("r", i), at(1), reads(fmt.Sprintf("/w/p/f%05d", i)))
	}
	k.act("s", "", "c", at(2), writes("/w/p/zz-changed"))
	k.act("s", "", "again", at(2), reads(fmt.Sprintf("/w/p/f%05d", MaxFiles+2)))
	k.put()
	got := k.e.files(keyS, Span{})
	names := fileLines(got)
	if !got.Cut || len(got.Files) != MaxFiles || got.Files[MaxFiles-1].Path != "zz-changed" ||
		got.Files[MaxFiles-2].Path != fmt.Sprintf("f%05d", MaxFiles+2) || got.Files[MaxFiles-3].Path != fmt.Sprintf("f%05d", MaxFiles-3) {
		t.Fatalf("%v %d %v", got.Cut, len(got.Files), names[len(names)-4:])
	}
	if !slices.Equal(names, fileLines(k.e.files(keyS, Span{}))) {
		t.Fatal("not the same twice")
	}
}

// The files are only names: what stands at them does not matter.
func TestFilesNeverTouchDisk(t *testing.T) {
	dir := t.TempDir()
	pipe, shut := filepath.Join(dir, "pipe"), filepath.Join(dir, "shut")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(shut, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	k := newTalk(t, Options{})
	for i, p := range []string{pipe, shut + "/in", dir + "/link/hosts", dir + "/gone"} {
		id := k.act("s", "", fmt.Sprint(i), at(i), writes(p))
		k.change("s", id, "0", p, "", "x", false)
	}
	k.put()
	for _, f := range k.e.files(keyS, Span{}).Files {
		if !strings.HasPrefix(f.Path, dir) || f.Added != 1 {
			t.Fatalf("%+v", f)
		}
	}
}

func (k *talk) context(session, id string, sec int, used int64, edit ...func(*agentlog.Usage)) {
	u := agentlog.Usage{ID: "A:" + session + ":" + id, Agent: "A", Session: session, Model: "m", End: at(sec),
		Input: 1, CacheRead: used - 3, CacheWrite: 2, Output: 7}
	if session != "s" {
		u.ParentSession = "s"
	}
	for _, f := range edit {
		f(&u)
	}
	k.b.Usages = append(k.b.Usages, u)
}

func compacted(u *agentlog.Usage) { u.Compacted = true }

func (e *env) contextOf(k SessionKey, span Span) Context {
	e.t.Helper()
	got, err := e.Context(sctx, k, span)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func TestContextKeepsPeaks(t *testing.T) {
	k := newTalk(t, Options{})
	const n = 5000
	for i := range n {
		used := int64(100 + i%7)
		var edit []func(*agentlog.Usage)
		switch i {
		case 1001, 3333:
			used = 9000 + int64(i)
		case 2000, 2001, 4000:
			edit = append(edit, compacted)
		}
		if i >= 4500 {
			edit = append(edit, func(u *agentlog.Usage) { u.Model, u.Window = "n", 1000 })
		}
		k.context("s", fmt.Sprint(i), i, used, edit...)
	}
	k.put()
	got := k.e.contextOf(keyS, Span{})
	if got.Calls != n || !got.Recorded || len(got.Points) > MaxPoints || len(got.Points) < MaxPoints-10 {
		t.Fatal(got.Calls, got.Recorded, len(got.Points))
	}
	ids := map[string]Point{}
	var models []string
	for _, p := range got.Points {
		ids[p.ID] = p
		if p.Model != "" {
			models = append(models, fmt.Sprint(p.Model, p.Window))
		}
	}
	for _, i := range []int{0, 1001, 2000, 2001, 3333, 4000, n - 1} {
		if _, ok := ids[fmt.Sprint("A:s:", i)]; !ok {
			t.Errorf("call %d is left out", i)
		}
	}
	if ids["A:s:1001"].Used != 10001 || !ids["A:s:2000"].Compacted || !slices.Equal(models, []string{"m0", "n1000"}) {
		t.Fatal(ids["A:s:1001"], ids["A:s:2000"], models)
	}

	// Compacted calls alone can be too many: then the newest stay.
	k = newTalk(t, Options{})
	for i := range MaxPoints + 10 {
		k.context("s", fmt.Sprint(i), i, 100, compacted)
	}
	k.put()
	got = k.e.contextOf(keyS, Span{})
	if len(got.Points) != MaxPoints || got.Points[0].ID != "A:s:0" || got.Points[1].ID != "A:s:11" ||
		got.Points[MaxPoints-1].ID != fmt.Sprint("A:s:", MaxPoints+9) {
		t.Fatal(len(got.Points), got.Points[0].ID, got.Points[1].ID)
	}
}

func TestContextLeavesHelpersOut(t *testing.T) {
	k := newTalk(t, Options{})
	k.context("s", "1", 1, 100)
	k.context("h", "2", 2, 900, compacted)
	k.context("s", "3", 3, 200)
	// A later line of a call without the mark does not take it away.
	k.context("s", "4", 4, 50, compacted)
	k.put()
	k.context("s", "4", 4, 60)
	k.put()
	got := k.e.contextOf(keyS, Span{})
	if got.Calls != 3 || len(got.Points) != 3 || got.Points[1].Used != 200 || got.Points[2].Used != 60 || !got.Points[2].Compacted ||
		got.Points[1].Compacted || !got.Points[0].Time.Equal(at(1)) {
		t.Fatalf("%+v", got)
	}
	if none := k.e.contextOf(keyS, Span{From: at(100)}); none.Recorded || none.Calls != 0 || none.Points == nil {
		t.Fatalf("%+v", none)
	}
}

func TestHelperListAddsUp(t *testing.T) {
	k := newTalk(t, Options{})
	k.act("s", "", "own", at(1))
	k.context("s", "m", 1, 10)
	k.word("h1", "s", "task", agentlog.EntryRequest, at(2), "look around\nand more")
	k.act("h1", "s", "a", at(2), failed)
	k.context("h1", "1", 3, 100)
	k.context("h1", "2", 4, 1000, func(u *agentlog.Usage) { u.Model = "claude-sonnet-5-5" })
	k.act("h2", "s", "b", at(5), stillOn, highMark)
	k.put()
	k.e.o.Now = func() time.Time { return at(10) }
	o := k.e.overview(keyS, Span{})
	list := o.HelperList
	if len(list) != 2 || list[0].Session != "h2" || list[1].Session != "h1" || list[1].Title != "look around" || list[0].Title != "" ||
		list[0].State != StateWorking || list[0].Marked != 1 || list[1].Failed != 1 || list[1].Actions != 1 ||
		list[1].Model != "claude-sonnet-5-5" || !list[1].Start.Equal(at(2)) {
		t.Fatalf("%+v", list)
	}
	sum := o.Own.Tokens
	for _, h := range list {
		sum.Input += h.Tokens.Input
		sum.CacheRead += h.Tokens.CacheRead
		sum.CacheWrite += h.Tokens.CacheWrite
		sum.Output += h.Tokens.Output
		sum.Calls += h.Tokens.Calls
		sum.Unpriced += h.Tokens.Unpriced
		sum.Cost += h.Tokens.Cost
	}
	all := o.Figures.Tokens
	if math.Abs(sum.Cost-all.Cost) > 1e-9 {
		t.Fatal(sum.Cost, all.Cost)
	}
	sum.Cost = all.Cost
	if sum != all {
		t.Fatalf("%+v %+v", sum, all)
	}
	if in := k.e.overview(keyS, Span{From: at(5)}).HelperList; len(in) != 1 || in[0].Session != "h2" {
		t.Fatalf("%+v", in)
	}

	k = newTalk(t, Options{})
	k.act("s", "", "own", at(1))
	for i := range MaxHelperList + 3 {
		k.act(fmt.Sprintf("h%04d", i), "s", fmt.Sprint("c", i), at(i))
	}
	k.put()
	list = k.e.overview(keyS, Span{}).HelperList
	b, _ := json.Marshal(list)
	if len(list) != MaxHelperList || list[0].Session != "h0202" || len(b) > 200<<10 {
		t.Fatal(len(list), list[0].Session, len(b))
	}
}

func TestFilesAndContextSpeed(t *testing.T) {
	if raceOn || testing.Short() {
		t.Skip("the race detector slows all down")
	}
	k := newTalk(t, Options{})
	for i := range 20_000 {
		kind := reads
		if i%3 == 0 {
			kind = writes
		}
		id := k.act("s", "", fmt.Sprint(i), at(i), kind(fmt.Sprintf("/w/p/dir%d/file%d.go", i%40, i%3000)))
		if i%3 == 0 {
			k.change("s", id, "0", fmt.Sprintf("/w/p/dir%d/file%d.go", i%40, i%3000),
				strings.Repeat("old line\n", 10), strings.Repeat("new line\n", 10), false)
		}
		if i%4 == 0 {
			k.context("s", fmt.Sprint("m", i), i, int64(i))
		}
		if len(k.b.New) >= 12_000 {
			k.put()
		}
	}
	k.put()
	// The least of several times, so that a busy computer does not fail the test.
	best := func(name string, run func()) {
		// About 95 ms alone, and many times that on a shared build Mac. Work that
		// grows with the square of the actions takes longer still.
		const limit = 2 * time.Second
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
	best("files", func() { k.e.files(keyS, Span{}) })
	best("context", func() { k.e.contextOf(keyS, Span{}) })
}
