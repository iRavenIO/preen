package records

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

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "preen")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func mustAdd(t *testing.T, s *Store, m, p string) bool {
	t.Helper()
	ok, err := s.AddIgnore(m, p)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestOpenRejectsRelative(t *testing.T) {
	if _, err := Open("relative/dir"); err == nil {
		t.Fatal("relative folder accepted")
	}
}

func TestIgnoreAddRemoveList(t *testing.T) {
	s, _ := open(t)
	if got, err := s.Ignored("cleanup"); err != nil || len(got) != 0 {
		t.Fatalf("empty store: %v %v", got, err)
	}
	if !mustAdd(t, s, "cleanup", "/b/two") || !mustAdd(t, s, "cleanup", "/a/one") {
		t.Fatal("add reported false")
	}
	if !mustAdd(t, s, "other", "/a/one") || !mustAdd(t, s, "other", "/c/three") {
		t.Fatal("add reported false")
	}
	got, _ := s.Ignored("cleanup")
	if want := []string{"/a/one", "/b/two"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Ignored = %v, want %v", got, want)
	}
	all, _ := s.AllIgnored()
	if want := []string{"/a/one", "/b/two", "/c/three"}; !reflect.DeepEqual(all, want) {
		t.Fatalf("AllIgnored = %v, want %v", all, want)
	}
	if ok, err := s.RemoveIgnore("cleanup", "/a/one"); !ok || err != nil {
		t.Fatalf("remove = %v %v", ok, err)
	}
	if ok, _ := s.RemoveIgnore("cleanup", "/a/one"); ok {
		t.Fatal("second remove reported true")
	}
	if ok, _ := s.RemoveIgnore("nomodule", "/x"); ok {
		t.Fatal("remove from unknown module reported true")
	}
	got, _ = s.Ignored("cleanup")
	if want := []string{"/b/two"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after remove = %v, want %v", got, want)
	}
	other, _ := s.Ignored("other")
	if len(other) != 2 {
		t.Fatalf("other module changed: %v", other)
	}
}

func TestIgnoreDuplicateDoesNotRewrite(t *testing.T) {
	s, dir := open(t)
	mustAdd(t, s, "cleanup", "/a")
	file := filepath.Join(dir, "ignore.json")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	if mustAdd(t, s, "cleanup", "/a/") {
		t.Fatal("duplicate reported added")
	}
	fi, _ := os.Stat(file)
	if !fi.ModTime().Equal(old.Truncate(time.Second)) && fi.ModTime().After(old.Add(time.Minute)) {
		t.Fatal("file was rewritten")
	}
}

func TestIgnoreCleansPaths(t *testing.T) {
	s, _ := open(t)
	mustAdd(t, s, "m", "/a/b/../c//d/")
	if mustAdd(t, s, "m", "/a/c/d") {
		t.Fatal("cleaned duplicate reported added")
	}
	got, _ := s.Ignored("m")
	if want := []string{"/a/c/d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if ok, _ := s.RemoveIgnore("m", "/a/c/./d/"); !ok {
		t.Fatal("remove by uncleaned path failed")
	}
}

func TestIgnoreRefusals(t *testing.T) {
	s, dir := open(t)
	if _, err := s.AddIgnore("m", "relative/path"); err == nil {
		t.Fatal("relative path accepted")
	}
	if _, err := s.AddIgnore("m", ""); err == nil {
		t.Fatal("empty path accepted")
	}
	if _, err := s.AddIgnore("", "/a"); err == nil {
		t.Fatal("empty module accepted")
	}
	if _, err := s.RemoveIgnore("m", "rel"); err == nil {
		t.Fatal("relative remove accepted")
	}
	if _, err := s.Ignored(""); err == nil {
		t.Fatal("empty module read accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "ignore.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused calls created the file")
	}
}

func TestIgnoreRoundTripSecondOpen(t *testing.T) {
	s, dir := open(t)
	mustAdd(t, s, "cleanup", "/x/y")
	mustAdd(t, s, "other", "/z")
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s2.Ignored("cleanup")
	if !reflect.DeepEqual(got, []string{"/x/y"}) {
		t.Fatalf("got %v", got)
	}
	all, _ := s2.AllIgnored()
	if !reflect.DeepEqual(all, []string{"/x/y", "/z"}) {
		t.Fatalf("all = %v", all)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "ignore.json"))
	if !strings.Contains(string(data), `"version": 1`) {
		t.Fatalf("no version in file: %s", data)
	}
}

func TestDamagedIgnore(t *testing.T) {
	cases := map[string]string{
		"not json":         "this is not json",
		"wrong shape":      `["/a"]`,
		"modules wrong":    `{"version":1,"modules":{"m":"/a"}}`,
		"unknown version":  `{"version":2,"modules":{}}`,
		"missing version":  `{"modules":{}}`,
		"relative path":    `{"version":1,"modules":{"m":["rel/path"]}}`,
		"empty module":     `{"version":1,"modules":{"":["/a"]}}`,
		"trailing data":    `{"version":1,"modules":{}} {}`,
		"empty file":       ``,
		"unknown property": `{"version":1,"modules":{},"extra":1}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			s, dir := open(t)
			file := filepath.Join(dir, "ignore.json")
			if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Ignored("m"); !errors.Is(err, ErrDamaged) {
				t.Fatalf("Ignored err = %v", err)
			} else if !strings.Contains(err.Error(), file) {
				t.Fatalf("error does not name the file: %v", err)
			}
			if _, err := s.AllIgnored(); !errors.Is(err, ErrDamaged) {
				t.Fatalf("AllIgnored err = %v", err)
			}
			if _, err := s.AddIgnore("m", "/a"); !errors.Is(err, ErrDamaged) {
				t.Fatalf("AddIgnore err = %v", err)
			}
			if _, err := s.RemoveIgnore("m", "/a"); !errors.Is(err, ErrDamaged) {
				t.Fatalf("RemoveIgnore err = %v", err)
			}
			after, _ := os.ReadFile(file)
			if string(after) != content {
				t.Fatalf("file changed: %q", after)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 1 {
				t.Fatalf("stray files left: %v", entries)
			}
		})
	}
}

func rec(state State, path string) Record {
	return Record{
		Time:    time.Date(2026, 11, 13, 10, 0, 0, 123, time.UTC),
		Session: "s1", Plan: "p1", Item: "i1", Rule: "r1", Path: path,
		State: state, Reason: "why", Bytes: 4096,
	}
}

func readAll(t *testing.T, s *Store) []Record {
	t.Helper()
	var out []Record
	if err := s.ReadLog(func(r Record) error { out = append(out, r); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLogAllStates(t *testing.T) {
	s, _ := open(t)
	var want []Record
	for i, st := range []State{Deleted, Trashed, Skipped, Failed} {
		r := rec(st, fmt.Sprintf("/p/%d", i))
		r.DryRun = i%2 == 0
		if st == Trashed {
			r.TrashedTo = "/Users/x/.Trash/p"
		}
		if err := s.Append(r); err != nil {
			t.Fatal(err)
		}
		want = append(want, r)
	}
	got := readAll(t, s)
	if len(got) != len(want) {
		t.Fatalf("got %d records", len(got))
	}
	for i := range want {
		if !got[i].Time.Equal(want[i].Time) {
			t.Fatalf("time %d: %v vs %v", i, got[i].Time, want[i].Time)
		}
		got[i].Time = want[i].Time
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("record %d: %+v vs %+v", i, got[i], want[i])
		}
	}
}

func TestLogRefusals(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec("gone", "/p")); err == nil {
		t.Fatal("unknown state accepted")
	}
	if err := s.Append(rec("", "/p")); err == nil {
		t.Fatal("empty state accepted")
	}
	if err := s.Append(rec(Deleted, "")); err == nil {
		t.Fatal("empty path accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused appends created the log")
	}
}

func TestLogFillsTime(t *testing.T) {
	s, _ := open(t)
	r := rec(Deleted, "/p")
	r.Time = time.Time{}
	before := time.Now().Add(-time.Second)
	if err := s.Append(r); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s)
	if len(got) != 1 || got[0].Time.Before(before) || got[0].Time.After(time.Now().Add(time.Second)) {
		t.Fatalf("time not filled: %+v", got)
	}
}

func TestLogMissingIsEmpty(t *testing.T) {
	s, _ := open(t)
	if got := readAll(t, s); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestLogOnlyGrows(t *testing.T) {
	s, dir := open(t)
	file := filepath.Join(dir, "operations.jsonl")
	var prev []byte
	for i := 0; i < 5; i++ {
		if err := s.Append(rec(Deleted, fmt.Sprintf("/p/%d", i))); err != nil {
			t.Fatal(err)
		}
		cur, _ := os.ReadFile(file)
		if len(cur) <= len(prev) || !bytes.HasPrefix(cur, prev) {
			t.Fatalf("append %d: log did not only grow", i)
		}
		prev = cur
	}
	// A second Open must not touch the log either.
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	cur, _ := os.ReadFile(file)
	if !bytes.Equal(cur, prev) {
		t.Fatal("Open changed the log")
	}
}

func TestLogCallbackError(t *testing.T) {
	s, _ := open(t)
	for i := 0; i < 3; i++ {
		s.Append(rec(Deleted, "/p"))
	}
	stop := errors.New("stop")
	n := 0
	err := s.ReadLog(func(Record) error { n++; return stop })
	if err != stop || n != 1 {
		t.Fatalf("err=%v n=%d", err, n)
	}
}

func TestLogDamagedLine(t *testing.T) {
	s, dir := open(t)
	file := filepath.Join(dir, "operations.jsonl")
	s.Append(rec(Deleted, "/one"))
	s.Append(rec(Trashed, "/two"))
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString("{this is broken\n")
	f.Close()
	s.Append(rec(Failed, "/four"))
	before, _ := os.ReadFile(file)

	n := 0
	err := s.ReadLog(func(Record) error { n++; return nil })
	if !errors.Is(err, ErrDamaged) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("no line number: %v", err)
	}
	if n != 2 {
		t.Fatalf("read %d records before the damage", n)
	}
	if err := s.Append(rec(Skipped, "/five")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.HasPrefix(after, before) || len(after) <= len(before) {
		t.Fatal("append did not only append")
	}
}

func TestLogUnknownStateOnDisk(t *testing.T) {
	s, dir := open(t)
	line := `{"time":"2026-11-13T10:00:00Z","path":"/p","state":"vanished"}` + "\n"
	os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line), 0o600)
	if err := s.ReadLog(func(Record) error { return nil }); !errors.Is(err, ErrDamaged) {
		t.Fatalf("err = %v", err)
	}
}

func TestPermissions(t *testing.T) {
	s, dir := open(t)
	mustAdd(t, s, "m", "/a")
	mustAdd(t, s, "m", "/b")
	s.Append(rec(Deleted, "/p"))
	check := func(path string, want os.FileMode) {
		t.Helper()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Fatalf("%s mode %o, want %o", path, got, want)
		}
	}
	check(dir, 0o700)
	check(filepath.Join(dir, "ignore.json"), 0o600)
	check(filepath.Join(dir, "operations.jsonl"), 0o600)
}

func TestConcurrentAppend(t *testing.T) {
	s, _ := open(t)
	const workers, each = 8, 50
	long := strings.Repeat("x", 3000)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				r := rec(Deleted, fmt.Sprintf("/w%d/%d", w, i))
				r.Reason = long
				if err := s.Append(r); err != nil {
					t.Error(err)
					return
				}
			}
		}(w)
	}
	// Ignore edits run alongside to exercise the lock.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			s.AddIgnore("m", fmt.Sprintf("/i/%d", i))
		}
	}()
	wg.Wait()

	seen := map[string]bool{}
	for _, r := range readAll(t, s) {
		if r.Reason != long {
			t.Fatal("torn record")
		}
		seen[r.Path] = true
	}
	if len(seen) != workers*each {
		t.Fatalf("got %d distinct records, want %d", len(seen), workers*each)
	}
	if got, _ := s.Ignored("m"); len(got) != 20 {
		t.Fatalf("ignored %d, want 20", len(got))
	}
}

func TestRunLine(t *testing.T) {
	s, dir := open(t)
	before, after := int64(25_600_000_000), int64(36_500_000_000)
	run := Run{
		Time: time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC), Session: "s1", Plan: "p1",
		Deleted: 173, Skipped: 1, FreedBytes: 10_900_000_000, FreeBefore: &before, FreeAfter: &after,
	}
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(run); err != nil {
		t.Fatal(err)
	}
	// A value that could not be measured is left out of the line.
	run.FreeBefore, run.FreeAfter = nil, nil
	if err := s.AppendRun(run); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{}); err == nil {
		t.Fatal("run without a plan accepted")
	}

	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].Run != nil || entries[1].Run == nil || entries[2].Run == nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[1].Run
	if got.Kind != "run" || got.Deleted != 173 || got.FreedBytes != 10_900_000_000 ||
		got.FreeBefore == nil || *got.FreeBefore != before || *got.FreeAfter != after {
		t.Errorf("run = %+v", got)
	}
	if entries[2].Run.FreeBefore != nil || entries[2].Run.FreeAfter != nil {
		t.Errorf("unmeasured values came back: %+v", entries[2].Run)
	}
	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if strings.Contains(lines[0], `"kind"`) {
		t.Errorf("item line changed: %s", lines[0])
	}
	if strings.Contains(lines[2], "free_space") {
		t.Errorf("unmeasured values written: %s", lines[2])
	}

	// ReadLog still sees item records only.
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

func TestLogOldLinesWithoutKindStillLoad(t *testing.T) {
	s, dir := open(t)
	old := `{"time":"2026-11-13T10:00:00Z","session":"s","plan":"p","item":"i","rule":"r","path":"/p","state":"deleted","reason":"","bytes":1,"dry_run":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{Plan: "p"}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.ReadEntries(func(Entry) error { n++; return nil }); err != nil || n != 2 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	line := `{"kind":"other","time":"2026-11-13T10:00:00Z"}` + "\n"
	f, _ := os.OpenFile(filepath.Join(dir, "operations.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(line)
	f.Close()
	if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
		t.Errorf("unknown kind: err = %v, want ErrDamaged", err)
	}
}

func TestLogPathIsAbsoluteAndInTheFolder(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "operations.jsonl"); st.LogPath() != want {
		t.Errorf("LogPath = %q, want %q", st.LogPath(), want)
	}
	if err := st.Append(Record{Path: "/x", State: Deleted}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(st.LogPath()); err != nil {
		t.Errorf("the log is not at LogPath: %v", err)
	}
}

func TestLogCommandFieldsRoundTripAndAreOmittedForOthers(t *testing.T) {
	s, dir := open(t)
	exit := 1
	cmd := rec(Failed, "/p/cmd")
	cmd.Reason = "command-failed"
	cmd.Binary, cmd.Args, cmd.Exit = "/opt/tool/bin/tool", []string{"rm", "x"}, &exit
	cmd.Stderr, cmd.Detail = "boom\n", "exit status 1"
	zero := 0
	ok := rec(Deleted, "/p/ok")
	ok.Binary, ok.Args, ok.Exit = "/opt/tool/bin/tool", []string{"rm", "y"}, &zero
	plain := rec(Deleted, "/p/plain")
	for _, r := range []Record{cmd, ok, plain} {
		if err := s.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	got := readAll(t, s)
	if len(got) != 3 {
		t.Fatalf("%d records", len(got))
	}
	if got[0].Binary != cmd.Binary || !reflect.DeepEqual(got[0].Args, cmd.Args) || got[0].Exit == nil || *got[0].Exit != 1 ||
		got[0].Stderr != "boom\n" || got[0].Detail != "exit status 1" {
		t.Errorf("%+v", got[0])
	}
	if got[1].Exit == nil || *got[1].Exit != 0 {
		t.Errorf("an exit status of 0 was lost: %+v", got[1])
	}
	if got[2].Binary != "" || got[2].Args != nil || got[2].Exit != nil || got[2].Stderr != "" || got[2].Detail != "" {
		t.Errorf("%+v", got[2])
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, k := range []string{`"binary"`, `"args"`, `"exit"`, `"stderr"`, `"detail"`} {
		if strings.Contains(lines[2], k) {
			t.Errorf("the line of a plain item holds %s: %s", k, lines[2])
		}
		if !strings.Contains(lines[0], k) {
			t.Errorf("the line of a command item lacks %s: %s", k, lines[0])
		}
	}
}

func TestLogLinesWrittenBeforeCommandFieldsStillRead(t *testing.T) {
	s, dir := open(t)
	old := `{"time":"2026-11-13T12:00:00Z","session":"s","plan":"p","item":"i","rule":"r","path":"/p/old","state":"deleted","reason":"","bytes":5,"dry_run":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(rec(Deleted, "/p/new")); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s)
	if len(got) != 2 || got[0].Path != "/p/old" || got[0].Bytes != 5 || got[0].Binary != "" || got[0].Exit != nil {
		t.Errorf("%+v", got)
	}
}

func quitRec(state QuitState) QuitRecord {
	return QuitRecord{
		Time: time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC),
		Name: "Notes", BundleID: "com.example.notes", PID: 412, Force: true,
		State: state, Reason: "why", Detail: "detail",
	}
}

func TestQuitLine(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	for _, st := range []QuitState{QuitAsked, QuitDone, QuitStillRunning, QuitGone, QuitRefused, QuitFailed} {
		if err := s.AppendQuit(quitRec(st)); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	if err := s.AppendRun(Run{Plan: "p"}); err != nil {
		t.Fatal(err)
	}
	// A zero time is set to now.
	q := quitRec(QuitDone)
	q.Time = time.Time{}
	if err := s.AppendQuit(q); err != nil {
		t.Fatal(err)
	}

	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 9 || entries[0].Quit != nil || entries[0].Run != nil || entries[7].Run == nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[2].Quit
	if got == nil || got.Kind != "quit" || got.Name != "Notes" || got.BundleID != "com.example.notes" ||
		got.PID != 412 || !got.Force || got.State != QuitDone || got.Reason != "why" || got.Detail != "detail" ||
		!got.Time.Equal(time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("quit = %+v", got)
	}
	if z := entries[8].Quit; z == nil || z.Time.IsZero() || time.Since(z.Time) > time.Minute {
		t.Errorf("time not set: %+v", z)
	}

	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"Notes","bundle_id":"com.example.notes","pid":412,"force":true,"state":"quit","reason":"why","detail":"detail"}`
	if lines[2] != want {
		t.Errorf("line = %s\nwant   %s", lines[2], want)
	}
	if strings.Contains(lines[0], `"kind"`) {
		t.Errorf("item line changed: %s", lines[0])
	}

	// An entry marshals the way it is stored.
	b, err := json.Marshal(entries[2])
	if err != nil || string(b) != want {
		t.Errorf("entry JSON = %s, %v", b, err)
	}

	// The line written before a request has its own state.
	if a := entries[1].Quit; a == nil || a.State != QuitAsked {
		t.Errorf("asked line = %+v", a)
	}

	// ReadLog passes over quit lines and run lines.
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

func TestAppendQuitRefusesBadInput(t *testing.T) {
	s, dir := open(t)
	for name, mod := range map[string]func(*QuitRecord){
		"unknown state": func(q *QuitRecord) { q.State = "exploded" },
		"empty state":   func(q *QuitRecord) { q.State = "" },
		"empty name":    func(q *QuitRecord) { q.Name = "" },
	} {
		q := quitRec(QuitDone)
		mod(&q)
		if err := s.AppendQuit(q); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused line created the log: %v", err)
	}
}

func TestQuitLineDamagedOnDisk(t *testing.T) {
	for name, line := range map[string]string{
		"unknown state": `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"N","state":"exploded"}`,
		"no name":       `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"","state":"quit"}`,
		"bad type":      `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"N","state":"quit","pid":"x"}`,
	} {
		s, dir := open(t)
		os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line+"\n"), 0o600)
		if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: err = %v, want ErrDamaged", name, err)
		}
	}
}

func TestQuitLinesAmongOthersKeepOrder(t *testing.T) {
	s, _ := open(t)
	s.Append(rec(Deleted, "/a"))
	s.AppendQuit(quitRec(QuitGone))
	s.Append(rec(Failed, "/b"))
	var kinds []string
	s.ReadEntries(func(e Entry) error {
		switch {
		case e.Quit != nil:
			kinds = append(kinds, "quit")
		case e.Run != nil:
			kinds = append(kinds, "run")
		default:
			kinds = append(kinds, e.Record.Path)
		}
		return nil
	})
	if strings.Join(kinds, ",") != "/a,quit,/b" {
		t.Errorf("order = %v", kinds)
	}
}

func freeRec(state FreeState) FreeRecord {
	return FreeRecord{
		Time:  time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC),
		State: state, Reason: "why", Detail: "detail", Exit: 2,
	}
}

func TestFreeLine(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	for _, st := range []FreeState{FreeAsked, FreeDone, FreeRefused, FreeFailed} {
		if err := s.AppendFree(freeRec(st)); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	f := freeRec(FreeDone)
	f.Time = time.Time{}
	if err := s.AppendFree(f); err != nil {
		t.Fatal(err)
	}

	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 || entries[0].Free != nil || entries[0].Quit != nil || entries[0].Run != nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[2].Free
	if got == nil || got.Kind != "free" || got.State != FreeDone || got.Reason != "why" ||
		got.Detail != "detail" || got.Exit != 2 || entries[2].Quit != nil ||
		!got.Time.Equal(time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("free = %+v", got)
	}
	if z := entries[5].Free; z == nil || z.Time.IsZero() || time.Since(z.Time) > time.Minute {
		t.Errorf("time not set: %+v", z)
	}

	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-14T09:30:00Z","kind":"free","state":"done","reason":"why","detail":"detail","exit":2}`
	if lines[2] != want {
		t.Errorf("line = %s\nwant   %s", lines[2], want)
	}
	if strings.Contains(lines[0], `"kind"`) {
		t.Errorf("item line changed: %s", lines[0])
	}
	b, err := json.Marshal(entries[2])
	if err != nil || string(b) != want {
		t.Errorf("entry JSON = %s, %v", b, err)
	}
	if a := entries[1].Free; a == nil || a.State != FreeAsked {
		t.Errorf("asked line = %+v", a)
	}
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

func TestAppendFreeRefusesBadInput(t *testing.T) {
	s, dir := open(t)
	for name, mod := range map[string]func(*FreeRecord){
		"unknown state": func(f *FreeRecord) { f.State = "exploded" },
		"empty state":   func(f *FreeRecord) { f.State = "" },
		"quit state":    func(f *FreeRecord) { f.State = "quit" },
	} {
		f := freeRec(FreeDone)
		mod(&f)
		if err := s.AppendFree(f); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused line created the log: %v", err)
	}
}

func TestFreeLineDamagedOnDisk(t *testing.T) {
	for name, line := range map[string]string{
		"unknown state": `{"time":"2026-11-14T09:30:00Z","kind":"free","state":"exploded"}`,
		"empty state":   `{"time":"2026-11-14T09:30:00Z","kind":"free","state":""}`,
		"bad type":      `{"time":"2026-11-14T09:30:00Z","kind":"free","state":"done","exit":"x"}`,
	} {
		s, dir := open(t)
		os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line+"\n"), 0o600)
		if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: err = %v, want ErrDamaged", name, err)
		}
	}
}

func TestFreeLinesAmongOthersKeepOrder(t *testing.T) {
	s, _ := open(t)
	s.Append(rec(Deleted, "/a"))
	s.AppendFree(freeRec(FreeRefused))
	s.AppendQuit(quitRec(QuitGone))
	s.Append(rec(Failed, "/b"))
	var kinds []string
	s.ReadEntries(func(e Entry) error {
		switch {
		case e.Free != nil:
			kinds = append(kinds, "free")
		case e.Quit != nil:
			kinds = append(kinds, "quit")
		default:
			kinds = append(kinds, e.Record.Path)
		}
		return nil
	})
	if strings.Join(kinds, ",") != "/a,free,quit,/b" {
		t.Errorf("order = %v", kinds)
	}
}

// The free line may carry the free memory and the cached files before and
// after. They are left out of the line when not read, and a line written
// without them is read as before.
func TestFreeLineFiguresAreAdditive(t *testing.T) {
	s, dir := open(t)
	n := func(v uint64) *uint64 { return &v }
	f := freeRec(FreeDone)
	f.FreeBefore, f.CachedBefore, f.FreeAfter, f.CachedAfter = n(100), n(900), n(450), n(300)
	if err := s.AppendFree(f); err != nil {
		t.Fatal(err)
	}
	g := freeRec(FreeAsked)
	g.FreeBefore = n(0) // zero is a figure, not a missing one
	if err := s.AppendFree(g); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendFree(freeRec(FreeRefused)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-14T09:30:00Z","kind":"free","state":"done","reason":"why","detail":"detail","exit":2,` +
		`"memory_free_before":100,"cached_before":900,"memory_free_after":450,"cached_after":300}`
	if lines[0] != want {
		t.Errorf("line = %s\nwant   %s", lines[0], want)
	}
	if !strings.Contains(lines[1], `"memory_free_before":0`) || strings.Contains(lines[1], "cached") {
		t.Errorf("asked line = %s", lines[1])
	}
	if strings.Contains(lines[2], "memory_free") || strings.Contains(lines[2], "cached") {
		t.Errorf("a line without figures grew some: %s", lines[2])
	}
	// An old line, written before the figures existed, is still read.
	old := `{"time":"2026-11-14T09:30:00Z","kind":"free","state":"done","reason":"","detail":"","exit":0}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), append([]byte(old), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 || entries[0].Free.FreeBefore != nil || entries[0].Free.State != FreeDone ||
		entries[1].Free.FreeBefore == nil || *entries[1].Free.CachedAfter != 300 || *entries[2].Free.FreeBefore != 0 {
		t.Errorf("entries = %+v", entries)
	}
}

func TestAskedLineRoundTripsWithAction(t *testing.T) {
	s, dir := open(t)
	asked := rec(Asked, "/p/asked")
	asked.Action = "delete"
	asked.Bytes = 4096
	if err := s.Append(asked); err != nil {
		t.Fatal(err)
	}
	done := rec(Deleted, "/p/asked")
	if err := s.Append(done); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s)
	if len(got) != 2 {
		t.Fatalf("got %d records", len(got))
	}
	if got[0].State != Asked || got[0].Action != "delete" || got[0].Bytes != 4096 || got[0].Path != "/p/asked" {
		t.Errorf("asked line = %+v", got[0])
	}
	if got[1].State != Deleted || got[1].Action != "" {
		t.Errorf("outcome line = %+v", got[1])
	}
	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if !strings.Contains(lines[0], `"action":"delete"`) || !strings.Contains(lines[0], `"state":"asked"`) {
		t.Errorf("asked line on disk: %s", lines[0])
	}
	if strings.Contains(lines[1], `"action"`) {
		t.Errorf("an empty action was written: %s", lines[1])
	}
}

func TestRunLineCarriesRemovalAndOldRunLinesStillRead(t *testing.T) {
	s, dir := open(t)
	if err := s.AppendRun(Run{Plan: "p1", Removal: "delete-permanently", Deleted: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{Plan: "p2"}); err != nil {
		t.Fatal(err)
	}
	old := `{"time":"2026-11-13T10:00:00Z","session":"s","plan":"p0","kind":"run","deleted":2,"trashed":0,"skipped":0,"failed":0,"freed_bytes":5,"trashed_bytes":0}` + "\n"
	f, err := os.OpenFile(filepath.Join(dir, "operations.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(old)
	f.Close()
	var runs []*Run
	if err := s.ReadEntries(func(e Entry) error { runs = append(runs, e.Run); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 3 || runs[0].Removal != "delete-permanently" || runs[1].Removal != "" || runs[2].Removal != "" || runs[2].Deleted != 2 {
		t.Fatalf("runs = %+v", runs)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if strings.Contains(lines[1], "removal") {
		t.Errorf("an empty removal was written: %s", lines[1])
	}
}

func TestLogLinesWithoutAskedOrActionStillRead(t *testing.T) {
	s, dir := open(t)
	old := `{"time":"2026-11-13T10:00:00Z","session":"s","plan":"p","item":"i","rule":"r","path":"/p","state":"trashed","reason":"","bytes":1,"dry_run":false,"trashed_to":"/t"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s)
	if len(got) != 1 || got[0].State != Trashed || got[0].Action != "" {
		t.Errorf("got %+v", got)
	}
}
