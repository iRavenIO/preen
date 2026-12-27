package records

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rootRec(state RootState) RootRecord {
	return RootRecord{
		Time:   time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC),
		Action: "remove-system-file", State: state, Person: 501,
		BundleID: "com.example.gone", Path: "/Library/LaunchDaemons/com.example.gone.plist",
		Reason: "why", Detail: "detail",
	}
}

func TestRootLine(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	for _, st := range []RootState{RootAsked, RootDone, RootRefused, RootFailed} {
		if err := s.AppendRoot(rootRec(st)); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	z := rootRec(RootDone)
	z.Time = time.Time{}
	if err := s.AppendRoot(z); err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 || entries[0].Root != nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[2].Root
	if got == nil || got.Kind != "root" || got.State != RootDone || got.Person != 501 ||
		got.Action != "remove-system-file" || got.BundleID != "com.example.gone" ||
		entries[2].Free != nil || entries[2].Quit != nil || entries[2].Run != nil {
		t.Errorf("root = %+v", got)
	}
	if r := entries[5].Root; r == nil || r.Time.IsZero() || time.Since(r.Time) > time.Minute {
		t.Errorf("time not set: %+v", r)
	}
	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-14T09:30:00Z","kind":"root","action":"remove-system-file","state":"done","person":501,` +
		`"bundle_id":"com.example.gone","path":"/Library/LaunchDaemons/com.example.gone.plist","reason":"why","detail":"detail"}`
	if lines[2] != want {
		t.Errorf("line = %s\nwant   %s", lines[2], want)
	}
	if b, err := json.Marshal(entries[2]); err != nil || string(b) != want {
		t.Errorf("entry JSON = %s, %v", b, err)
	}
	// Item records do not see root lines.
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

// The moved line of a move into the Trash is written and read back with where
// the item went and its id, so that a run that dies before its outcome line
// still says where the item is.
func TestRootMovedLine(t *testing.T) {
	s, _ := open(t)
	id := strings.Repeat("b", 32)
	r := RootRecord{Action: "move", State: RootMoved, Person: 501, Path: "/Library/Caches/x",
		TrashedTo: "/Users/p/.Trash/x", ID: id, Entries: 3, Restorable: true}
	if err := s.AppendRoot(r); err != nil {
		t.Fatal(err)
	}
	lines, err := s.RootLines(id)
	if err != nil || len(lines) != 1 || lines[0].State != RootMoved || lines[0].TrashedTo != "/Users/p/.Trash/x" {
		t.Fatalf("lines %+v, %v", lines, err)
	}
}

func TestAppendRootRefusesBadInput(t *testing.T) {
	s, dir := open(t)
	for name, mod := range map[string]func(*RootRecord){
		"unknown state": func(r *RootRecord) { r.State = "exploded" },
		"empty state":   func(r *RootRecord) { r.State = "" },
		"free state":    func(r *RootRecord) { r.State = "quit" },
		"no action":     func(r *RootRecord) { r.Action = "" },
	} {
		r := rootRec(RootDone)
		mod(&r)
		if err := s.AppendRoot(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !os.IsNotExist(err) {
		t.Errorf("a refused line created the log: %v", err)
	}
}

func TestRootLineDamagedOnDisk(t *testing.T) {
	for name, line := range map[string]string{
		"unknown state": `{"time":"2026-11-14T09:30:00Z","kind":"root","action":"free","state":"exploded"}`,
		"no action":     `{"time":"2026-11-14T09:30:00Z","kind":"root","state":"done"}`,
		"not json":      `{"kind":"root",`,
	} {
		s, dir := open(t)
		if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.ReadEntries(func(Entry) error { return nil }); err == nil {
			t.Errorf("%s: read without error", name)
		}
	}
}
