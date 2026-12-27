package records

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startupRec(state StartupState) StartupRecord {
	return StartupRecord{
		Time:   time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC),
		Action: "disable", State: state, Label: "com.example.backup", ItemKind: "agent", Scope: "user",
		Plist: "/Users/x/Library/LaunchAgents/com.example.backup.plist", App: "com.example.app",
		Runs:   []StartupRun{{Form: "disable gui/501/com.example.backup", Exit: 0}, {Form: "bootout gui/501/com.example.backup", Exit: 5}},
		Reason: "why", Detail: "detail",
	}
}

func TestStartupLine(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	for _, st := range []StartupState{StartupAsked, StartupDone, StartupFailed, StartupRefused} {
		if err := s.AppendStartup(startupRec(st)); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	z := startupRec(StartupDone)
	z.Time = time.Time{}
	z.TrashedTo = "/Users/x/.Trash/a.plist"
	if err := s.AppendStartup(z); err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 || entries[0].Startup != nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[2].Startup
	if got == nil || got.Kind != "startup" || got.Action != "disable" || got.Label != "com.example.backup" || got.State != StartupDone ||
		len(got.Runs) != 2 || got.Runs[1].Exit != 5 || got.App != "com.example.app" || !got.Time.Equal(time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("startup = %+v", got)
	}
	if t5 := entries[5].Startup; t5 == nil || t5.Time.IsZero() || time.Since(t5.Time) > time.Minute || t5.TrashedTo == "" {
		t.Errorf("time not set: %+v", t5)
	}
	data, err := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-15T09:30:00Z","kind":"startup","action":"disable","state":"done","label":"com.example.backup","item_kind":"agent","scope":"user","plist":"/Users/x/Library/LaunchAgents/com.example.backup.plist","app":"com.example.app","runs":[{"form":"disable gui/501/com.example.backup","exit":0},{"form":"bootout gui/501/com.example.backup","exit":5}],"reason":"why","detail":"detail"}`
	if lines[2] != want {
		t.Errorf("line = %s\nwant   %s", lines[2], want)
	}
	if b, err := json.Marshal(entries[2]); err != nil || string(b) != want {
		t.Errorf("entry JSON = %s, %v", b, err)
	}
	// ReadLog passes over startup lines.
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

func TestAppendStartupRefusesBadInput(t *testing.T) {
	s, dir := open(t)
	for name, mod := range map[string]func(*StartupRecord){
		"unknown state": func(r *StartupRecord) { r.State = "exploded" },
		"empty state":   func(r *StartupRecord) { r.State = "" },
		"quit state":    func(r *StartupRecord) { r.State = "quit" },
		"no action":     func(r *StartupRecord) { r.Action = "" },
		"no label":      func(r *StartupRecord) { r.Label = "" },
	} {
		r := startupRec(StartupDone)
		mod(&r)
		if err := s.AppendStartup(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused line created the log: %v", err)
	}
}

func TestStartupLineDamagedOnDisk(t *testing.T) {
	for name, line := range map[string]string{
		"unknown state": `{"time":"2026-11-15T09:30:00Z","kind":"startup","action":"disable","label":"l","state":"exploded"}`,
		"no action":     `{"time":"2026-11-15T09:30:00Z","kind":"startup","action":"","label":"l","state":"done"}`,
		"no label":      `{"time":"2026-11-15T09:30:00Z","kind":"startup","action":"disable","label":"","state":"done"}`,
		"bad type":      `{"time":"2026-11-15T09:30:00Z","kind":"startup","action":"disable","label":"l","state":"done","runs":"x"}`,
	} {
		s, dir := open(t)
		os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line+"\n"), 0o600)
		if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: err = %v, want ErrDamaged", name, err)
		}
	}
}

// A log written before the startup kind existed still reads, in order, with
// startup lines among its lines.
func TestOldLogsStillReadWithStartupLines(t *testing.T) {
	s, dir := open(t)
	old := `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"N","bundle_id":"b","pid":1,"force":false,"state":"quit","reason":"","detail":""}` + "\n" +
		`{"time":"2026-11-14T09:31:00Z","kind":"root","action":"stop-daemon","state":"done","person":501,"reason":"","detail":""}` + "\n" +
		`{"time":"2026-11-14T09:32:00Z","kind":"free","state":"done","reason":"","detail":"","exit":0}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendStartup(startupRec(StartupAsked)); err != nil {
		t.Fatal(err)
	}
	s.Append(rec(Failed, "/b"))
	var kinds []string
	err := s.ReadEntries(func(e Entry) error {
		switch {
		case e.Quit != nil:
			kinds = append(kinds, "quit")
		case e.Root != nil:
			kinds = append(kinds, "root")
		case e.Free != nil:
			kinds = append(kinds, "free")
		case e.Startup != nil:
			kinds = append(kinds, "startup")
		default:
			kinds = append(kinds, e.Record.Path)
		}
		return nil
	})
	if err != nil || strings.Join(kinds, ",") != "quit,root,free,startup,/b" {
		t.Errorf("order = %v, %v", kinds, err)
	}
}
