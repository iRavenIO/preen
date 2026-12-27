package nethist

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const day = int64(86400)

var base = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Unix()

// clock is a time a test moves by hand.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock(at int64) *clock { return &clock{t: time.Unix(at, 0)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func openStore(t *testing.T, dir string, o Options) *Store {
	t.Helper()
	s, err := Open(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func storeDir(t *testing.T) string {
	return filepath.Join(t.TempDir(), "nethist")
}

func mustAppend(t *testing.T, s *Store, r Request) {
	t.Helper()
	if err := s.Append(r); err != nil {
		t.Fatal(err)
	}
}

func seqs(rs []Request) []uint64 {
	out := []uint64{}
	for _, r := range rs {
		out = append(out, r.Seq)
	}
	return out
}

func TestAppendAndHistoryNewestFirst(t *testing.T) {
	dir := storeDir(t)
	s := openStore(t, dir, Options{Now: newClock(base + 2*day).Now})
	mustAppend(t, s, goodReq(1, base, "a"))
	mustAppend(t, s, goodReq(2, base+10, "b"))
	mustAppend(t, s, goodReq(3, base+day, "a"))
	mustAppend(t, s, goodReq(4, base+day+5, "a"))
	mustAppend(t, s, goodReq(5, base+2*day, "a"))
	p, err := s.History("a", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := seqs(p.Requests), []uint64{5, 4, 3, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("seqs %v, want %v", got, want)
	}
	if p.Next != "" || p.Unreadable != 0 {
		t.Fatalf("next %q unreadable %d", p.Next, p.Unreadable)
	}
	if !reflect.DeepEqual(p.Requests[3], goodReq(1, base, "a")) {
		t.Fatalf("stored %+v", p.Requests[3])
	}
	st, err := os.Stat(filepath.Join(dir, "2026-12-01.jsonl"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("day file: %v %v", st, err)
	}
	dst, _ := os.Stat(dir)
	if dst.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", dst.Mode())
	}
	tot := s.Totals()
	if tot.Requests != 5 || tot.Since != base || len(tot.Apps) != 2 || tot.BytesIn != 500 {
		t.Fatalf("totals %+v", tot)
	}
}

func TestHistoryPaging(t *testing.T) {
	s := openStore(t, storeDir(t), Options{Now: newClock(base + 3*day).Now})
	var want []uint64
	seq := uint64(0)
	for d := int64(0); d < 3; d++ {
		for i := int64(0); i < 9; i++ {
			seq++
			app := "a"
			if i%3 == 0 {
				app = "b"
			}
			mustAppend(t, s, goodReq(seq, base+d*day+i, app))
			if app == "a" {
				want = append([]uint64{seq}, want...)
			}
		}
	}
	var got []uint64
	cur := Cursor("")
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging does not end")
		}
		p, err := s.History("a", cur, 5)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Requests) > 5 {
			t.Fatalf("page of %d", len(p.Requests))
		}
		got = append(got, seqs(p.Requests)...)
		if p.Next == "" {
			break
		}
		cur = p.Next
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestHistoryBadCursor(t *testing.T) {
	s := openStore(t, storeDir(t), Options{Now: newClock(base).Now})
	mustAppend(t, s, goodReq(1, base, "a"))
	mustAppend(t, s, goodReq(2, base+1, "a"))
	p, err := s.History("a", "", 1)
	if err != nil || p.Next == "" {
		t.Fatalf("first page: %v %+v", err, p)
	}
	if _, err := s.History("a", p.Next, 1); err != nil {
		t.Fatalf("a good cursor refused: %v", err)
	}
	for _, c := range []Cursor{
		"x", "2026-12-01", "2026-12-01:", "2026-12-01:-1", "2026-12-01:01", "2026-13-01:0", "2026-02-30:0",
		"2026-12-01:0 ", " 2026-12-01:0", "2026-12-01:999999", "2026-12-01:5", "2026-12-01.jsonl:0",
		"../x:0", "2026-12-01:1234567890123",
	} {
		if _, err := s.History("a", c, 10); !errors.Is(err, ErrBadCursor) {
			t.Errorf("cursor %q: %v, want ErrBadCursor", c, err)
		}
	}
	for _, l := range []int{0, -1, 201} {
		if _, err := s.History("a", "", l); !errors.Is(err, ErrBadLimit) {
			t.Errorf("limit %d: %v", l, err)
		}
	}
	for _, k := range []string{"", "a\nb", strings.Repeat("k", 256)} {
		if _, err := s.History(k, "", 10); !errors.Is(err, ErrBadApp) {
			t.Errorf("app %q: %v", k, err)
		}
	}
}

func appendRaw(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func lineOf(t *testing.T, r Request) string {
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHistorySkipsBadLines(t *testing.T) {
	dir := storeDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	good1, good2 := goodReq(1, base, "a"), goodReq(2, base+1, "a")
	unknown := strings.Replace(lineOf(t, goodReq(3, base+2, "a")), `{"seq"`, `{"extra":1,"seq"`, 1)
	private := goodReq(4, base+3, "a")
	private.IP = "10.0.0.1"
	padded := goodReq(5, base+4, "a")
	padded.Host = strings.Repeat("h", 200)
	tooLong := strings.Replace(lineOf(t, padded), `"seq"`, `"x":"`+strings.Repeat("y", 5000)+`","seq"`, 1)
	huge := strings.Repeat("z", 300<<10) // longer than the reading window
	trailing := lineOf(t, goodReq(6, base+5, "a")) + " {}"
	appendRaw(t, filepath.Join(dir, "2026-12-01.jsonl"),
		lineOf(t, good1), "not json", unknown, lineOf(t, private), tooLong, huge, trailing, "", lineOf(t, good2))
	s := openStore(t, dir, Options{Now: newClock(base).Now})
	p, err := s.History("a", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if got := seqs(p.Requests); !reflect.DeepEqual(got, []uint64{2, 1}) {
		t.Fatalf("seqs %v", got)
	}
	if p.Unreadable != 7 {
		t.Fatalf("unreadable %d, want 7", p.Unreadable)
	}
	// The totals were rebuilt from the same lines.
	if tot := s.Totals(); tot.Requests != 2 {
		t.Fatalf("rebuilt totals %+v", tot)
	}
	// Paging one at a time crosses the bad lines too.
	p, err = s.History("a", "", 1)
	if err != nil || len(p.Requests) != 1 || p.Next == "" {
		t.Fatalf("%v %+v", err, p)
	}
	p, err = s.History("a", p.Next, 1)
	if err != nil || len(p.Requests) != 1 || p.Requests[0].Seq != 1 {
		t.Fatalf("%v %+v", err, p)
	}
}

func TestStoreRefusesSymlinkDir(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(link, Options{}); !errors.Is(err, ErrUnsafeDir) {
		t.Fatalf("symlink folder: %v, want ErrUnsafeDir", err)
	}
	if names, _ := os.ReadDir(real); len(names) != 0 {
		t.Fatalf("wrote through the link: %v", names)
	}
	file := filepath.Join(root, "file")
	os.WriteFile(file, []byte("x"), 0o600)
	if _, err := Open(file, Options{}); err == nil {
		t.Fatal("a file as the folder was taken")
	}
	if _, err := Open("relative/dir", Options{}); err == nil {
		t.Fatal("a relative folder was taken")
	}
	old := euid
	euid = func() int { return old() + 1 }
	defer func() { euid = old }()
	if _, err := Open(filepath.Join(root, "other"), Options{}); !errors.Is(err, ErrUnsafeDir) {
		t.Fatalf("folder of another owner: %v, want ErrUnsafeDir", err)
	}
}

func TestStoreNeverFollowsLinkedFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "nethist")
	victim := filepath.Join(root, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, "2026-12-01.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, totalsName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(victim, filepath.Join(dir, "2026-12-02.jsonl")); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, dir, Options{Now: newClock(base).Now})
	if err := s.Append(goodReq(1, base, "a")); err == nil {
		t.Fatal("appended through a symbolic link")
	}
	if err := s.Append(goodReq(2, base+day, "a")); err == nil {
		t.Fatal("appended to a file with a second link")
	}
	if p, err := s.History("a", "", 10); err != nil || len(p.Requests) != 0 {
		t.Fatalf("history read a linked file: %v %+v", err, p)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("the linked file changed: %q", b)
	}
	if fi, err := os.Lstat(filepath.Join(dir, totalsName)); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("totals.json is not a plain file now: %v %v", fi, err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("Clear changed the linked file: %q", b)
	}
}

func TestTotalsSurviveReopen(t *testing.T) {
	dir := storeDir(t)
	s, err := Open(dir, Options{Now: newClock(base).Now})
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, goodReq(1, base, "a"))
	mustAppend(t, s, goodReq(7, base+5, "b"))
	s.AddOpen("a", 30, 3)
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	want := s.Totals()
	s.Close()
	if _, err := s.History("a", "", 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed store: %v", err)
	}
	s2 := openStore(t, dir, Options{Now: newClock(base).Now})
	if got := s2.Totals(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if s2.LastSeq() != 7 {
		t.Fatalf("last seq %d", s2.LastSeq())
	}
	if s2.Size() <= 0 {
		t.Fatal("size 0")
	}
}

func TestTotalsRebuiltWhenBroken(t *testing.T) {
	for _, c := range []struct {
		name   string
		break_ func(t *testing.T, path string)
	}{
		{"not json", func(t *testing.T, p string) { os.WriteFile(p, []byte("{"), 0o600) }},
		{"unknown field", func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p, bytes.Replace(b, []byte(`{"version"`), []byte(`{"x":1,"version"`), 1), 0o600)
		}},
		{"sums do not add up", func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p, bytes.Replace(b, []byte(`"requests":3`), []byte(`"requests":9`), 1), 0o600)
		}},
		{"bad version", func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p, bytes.Replace(b, []byte(`"version":1`), []byte(`"version":2`), 1), 0o600)
		}},
		{"trailing data", func(t *testing.T, p string) {
			b, _ := os.ReadFile(p)
			os.WriteFile(p, append(b, []byte(" {}")...), 0o600)
		}},
		{"missing", func(t *testing.T, p string) { os.Remove(p) }},
		{"a link", func(t *testing.T, p string) {
			other := filepath.Join(t.TempDir(), "t.json")
			b, _ := os.ReadFile(p)
			os.WriteFile(other, b, 0o600)
			os.Remove(p)
			os.Symlink(other, p)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := storeDir(t)
			s, err := Open(dir, Options{Now: newClock(base).Now})
			if err != nil {
				t.Fatal(err)
			}
			mustAppend(t, s, goodReq(1, base, "a"))
			mustAppend(t, s, goodReq(2, base+1, "a"))
			mustAppend(t, s, goodReq(3, base+day, "b"))
			// A count that the day files do not hold, so a trusted file shows.
			s.AddOpen("a", 1000, 0)
			if err := s.Flush(); err != nil {
				t.Fatal(err)
			}
			s.Close()
			c.break_(t, filepath.Join(dir, totalsName))
			s2 := openStore(t, dir, Options{Now: newClock(base).Now})
			got := s2.Totals()
			if got.Requests != 3 || got.BytesIn != 300 || got.BytesOut != 30 || got.Since != base || len(got.Apps) != 2 {
				t.Fatalf("rebuilt totals %+v", got)
			}
			if s2.LastSeq() != 3 {
				t.Fatalf("last seq %d", s2.LastSeq())
			}
		})
	}
}

func TestOldestDayDroppedAtLimit(t *testing.T) {
	dir := storeDir(t)
	clk := newClock(base + 3*day)
	line := int64(len(lineOf(t, goodReq(1, base, "a"))) + 1)
	s := openStore(t, dir, Options{MaxBytes: 5 * line, Now: clk.Now})
	seq := uint64(0)
	add := func(at int64) {
		seq++
		mustAppend(t, s, goodReq(seq, at, "a"))
	}
	add(base)
	add(base + 1)
	add(base + day)
	add(base + day + 1)
	add(base + 3*day)
	if _, err := os.Stat(filepath.Join(dir, "2026-12-01.jsonl")); err != nil {
		t.Fatalf("dropped too early: %v", err)
	}
	add(base + 3*day + 1)
	if _, err := os.Stat(filepath.Join(dir, "2026-12-01.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("the oldest day is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-12-02.jsonl")); err != nil {
		t.Fatalf("the second day was dropped too: %v", err)
	}
	wantDrop := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC).Unix()
	if s.DroppedBefore() != wantDrop {
		t.Fatalf("dropped before %d, want %d", s.DroppedBefore(), wantDrop)
	}
	if tot := s.Totals(); tot.Requests != 6 || tot.Since != base {
		t.Fatalf("totals were reduced: %+v", tot)
	}
	p, err := s.History("a", "", 200)
	if err != nil || p.DroppedBefore != wantDrop || len(p.Requests) != 4 {
		t.Fatalf("%v %+v", err, p)
	}
	// Today is never dropped, even alone over the limit.
	for i := 0; i < 10; i++ {
		add(base + 3*day + 10 + int64(i))
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-12-04.jsonl")); err != nil {
		t.Fatalf("today was dropped: %v", err)
	}
	s.Close()
	s2 := openStore(t, dir, Options{MaxBytes: 5 * line, Now: clk.Now})
	if s2.DroppedBefore() < wantDrop {
		t.Fatalf("dropped_before lost on reopen: %d", s2.DroppedBefore())
	}
}

func TestClearRemovesOnlyOwnFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "nethist")
	s := openStore(t, dir, Options{Now: newClock(base).Now})
	mustAppend(t, s, goodReq(1, base, "a"))
	mustAppend(t, s, goodReq(2, base+day, "a"))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.jsonl")
	os.WriteFile(outside, []byte("keep"), 0o600)
	keep := []string{"notes.txt", "2026-12-01.jsonl.bak", "totals.json.old", "x2026-12-01.jsonl", ".totals.json.zz.tmp"}
	for _, n := range keep {
		os.WriteFile(filepath.Join(dir, n), []byte("keep"), 0o600)
	}
	os.Mkdir(filepath.Join(dir, "2026-11-30.jsonl"), 0o700)
	os.WriteFile(filepath.Join(dir, "2026-11-30.jsonl", "inner"), []byte("keep"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "2026-11-29.jsonl"))
	os.WriteFile(filepath.Join(dir, ".totals.json.0123456789abcdef.tmp"), []byte("x"), 0o600)
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	want := append([]string{"2026-11-30.jsonl"}, keep...)
	if len(names) != len(want) {
		t.Fatalf("left %v, want %v", names, want)
	}
	for _, n := range want {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s was removed", n)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatal("the target of a link changed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "2026-11-30.jsonl", "inner")); string(b) != "keep" {
		t.Fatal("a folder's content changed")
	}
	if tot := s.Totals(); tot.Requests != 0 || len(tot.Apps) != 0 || tot.Since != 0 {
		t.Fatalf("totals after clear %+v", tot)
	}
	if s.Size() != 0 {
		t.Fatalf("size after clear %d", s.Size())
	}
	mustAppend(t, s, goodReq(3, base, "a"))
	p, err := s.History("a", "", 10)
	if err != nil || len(p.Requests) != 1 || p.Requests[0].Seq != 3 {
		t.Fatalf("after clear: %v %+v", err, p)
	}
}

func TestOpenBytesCountedOnce(t *testing.T) {
	dir := storeDir(t)
	s, err := Open(dir, Options{Now: newClock(base).Now})
	if err != nil {
		t.Fatal(err)
	}
	s.AddOpen("a", 100, 10)
	if tot := s.Totals(); tot.BytesIn != 100 || tot.BytesOut != 10 || tot.Requests != 0 {
		t.Fatalf("after AddOpen %+v", tot)
	}
	r := goodReq(1, base, "a")
	r.BytesIn, r.BytesOut = 150, 15
	mustAppend(t, s, r)
	tot := s.Totals()
	if tot.BytesIn != 150 || tot.BytesOut != 15 || tot.Requests != 1 || tot.Apps[0].BytesIn != 150 {
		t.Fatalf("after Append %+v", tot)
	}
	r2 := goodReq(2, base+1, "a")
	r2.BytesIn, r2.BytesOut = 20, 2
	mustAppend(t, s, r2)
	if tot := s.Totals(); tot.BytesIn != 170 || tot.BytesOut != 17 {
		t.Fatalf("a request not counted ahead %+v", tot)
	}
	// A crash with bytes counted ahead: they stay once, and a new Open does
	// not take them back from a later request.
	s.AddOpen("a", 40, 4)
	s.Flush()
	s.Close()
	s2 := openStore(t, dir, Options{Now: newClock(base).Now})
	r3 := goodReq(3, base+2, "a")
	r3.BytesIn, r3.BytesOut = 5, 1
	mustAppend(t, s2, r3)
	if tot := s2.Totals(); tot.BytesIn != 215 || tot.BytesOut != 22 {
		t.Fatalf("after reopen %+v", tot)
	}
}

func TestAppLimitFoldsIntoOther(t *testing.T) {
	s := openStore(t, storeDir(t), Options{Now: newClock(base).Now})
	for i := 0; i <= maxApps; i++ {
		mustAppend(t, s, goodReq(uint64(i+1), base+int64(i), fmt.Sprintf("app%04d", i)))
	}
	tot := s.Totals()
	if len(tot.Apps) != maxApps {
		t.Fatalf("%d apps", len(tot.Apps))
	}
	var other *AppTotal
	var req uint64
	for i, a := range tot.Apps {
		req += a.Requests
		if a.Key == "app0000" || a.Key == "app0001" {
			t.Fatalf("%s was not folded", a.Key)
		}
		if a.Key == OtherKey {
			other = &tot.Apps[i]
		}
	}
	if other == nil || other.Name != OtherName || other.Requests != 2 || other.First != base || other.Last != base+1 {
		t.Fatalf("other %+v", other)
	}
	if req != tot.Requests || tot.Requests != maxApps+1 {
		t.Fatalf("requests %d of %d", req, tot.Requests)
	}
}

func TestStoreConcurrentUse(t *testing.T) {
	clk := newClock(base)
	s := openStore(t, storeDir(t), Options{Now: clk.Now})
	rec := NewRecorder(s, RecorderOptions{Now: clk.Now, Epoch: "e"})
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				app := fmt.Sprintf("g%d", g)
				if err := s.Append(goodReq(uint64(g*1000+i+1), base+int64(i), app)); err != nil {
					t.Error(err)
					return
				}
				s.AddOpen(app, 1, 1)
				if _, err := s.History(app, "", 10); err != nil {
					t.Error(err)
					return
				}
				s.Totals()
				s.Size()
				if i%10 == 0 {
					s.Flush()
				}
			}
		}(g)
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			rec.Tick([]Flow{flow(1, "r", "93.184.216.34:443", uint64(i))}, true)
			clk.Add(2 * time.Second)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			rec.Live(0)
		}
	}()
	wg.Wait()
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	if tot := s.Totals(); tot.Requests != 201 {
		t.Fatalf("requests %d", tot.Requests)
	}
}

func TestHistoryStopsAtReadBudget(t *testing.T) {
	s := openStore(t, storeDir(t), Options{Now: newClock(base + day).Now})
	mustAppend(t, s, goodReq(1, base, "a"))
	seq := uint64(1)
	for d := int64(0); d < 2; d++ {
		for i := int64(1); i <= 10; i++ {
			seq++
			mustAppend(t, s, goodReq(seq, base+d*day+i, "b"))
		}
	}
	line := int64(len(lineOf(t, goodReq(99, base, "b"))) + 1)
	s.readBudget = 3 * line
	var got []uint64
	cur := Cursor("")
	pages, empty := 0, 0
	for {
		pages++
		if pages > 50 {
			t.Fatal("paging does not end")
		}
		p, err := s.History("a", cur, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Requests) == 0 && p.Next != "" {
			empty++
		}
		got = append(got, seqs(p.Requests)...)
		if p.Next == "" {
			break
		}
		cur = p.Next
	}
	if !reflect.DeepEqual(got, []uint64{1}) {
		t.Fatalf("got %v", got)
	}
	if empty < 5 {
		t.Fatalf("only %d empty pages in %d: the budget did not stop the reads", empty, pages)
	}
	// With the full budget one page finds it.
	s.readBudget = HistoryReadBudget
	if p, err := s.History("a", "", 10); err != nil || len(p.Requests) != 1 || p.Next != "" {
		t.Fatalf("%v %+v", err, p)
	}
}

func TestTotalsNotRebuiltOnReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
	dir := storeDir(t)
	s, err := Open(dir, Options{Now: newClock(base).Now})
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, goodReq(1, base, "a"))
	s.AddOpen("a", 1000, 0) // in the totals only, so a rebuild would lower them
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	path := filepath.Join(dir, totalsName)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if s2, err := Open(dir, Options{Now: newClock(base).Now}); err == nil {
		s2.Close()
		t.Fatal("Open took totals it could not read")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := openStore(t, dir, Options{Now: newClock(base).Now})
	if tot := s3.Totals(); tot.BytesIn != 1100 || tot.Requests != 1 {
		t.Fatalf("the totals were lowered: %+v", tot)
	}
}

func TestAppendCountsInTheTotalsWhenTheWriteFails(t *testing.T) {
	dir := storeDir(t)
	s := openStore(t, dir, Options{Now: newClock(base + day).Now})
	r := goodReq(1, base, "a")
	// A folder with the name of the day file makes the write fail.
	if err := os.Mkdir(filepath.Join(dir, dayName(r.At)), 0o700); err != nil {
		t.Fatal(err)
	}
	s.AddOpen("a", 60, 6)
	if err := s.Append(r); err == nil {
		t.Fatal("the write should fail")
	}
	tt := s.Totals()
	if tt.Requests != 1 || tt.BytesIn != 100 || tt.BytesOut != 10 {
		t.Fatalf("totals %+v", tt)
	}
	if len(tt.Apps) != 1 || tt.Apps[0].Requests != 1 || tt.Apps[0].BytesIn != 100 {
		t.Fatalf("apps %+v", tt.Apps)
	}
	bad := goodReq(2, base, "a")
	bad.Port = 0
	if err := s.Append(bad); err == nil {
		t.Fatal("an invalid request should be refused")
	}
	if s.Totals().Requests != 1 {
		t.Fatal("an invalid request was counted")
	}
}
