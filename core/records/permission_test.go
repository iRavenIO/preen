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

func exitOf(n int) *int { return &n }

func permRec(state PermissionState) PermissionRecord {
	return PermissionRecord{
		Time: time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC), Action: "reset", State: state,
		Plan: "plan1", App: "Example", AppKey: "a1", BundleID: "org.example.app", Service: "Camera", Via: ViaPerson,
		Args: []string{"reset", "Camera", "org.example.app"}, Exit: exitOf(0), Verified: VerifiedGone,
		Reason: "why", Detail: "detail",
	}
}

func TestPermissionLine(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/p/0")); err != nil {
		t.Fatal(err)
	}
	for _, st := range []PermissionState{PermissionAsked, PermissionDone, PermissionFailed, PermissionRefused, PermissionSkipped} {
		if err := s.AppendPermission(permRec(st)); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	z := permRec(PermissionDone)
	z.Time = time.Time{}
	if err := s.AppendPermission(z); err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	if err := s.ReadEntries(func(e Entry) error { entries = append(entries, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 7 || entries[0].Permission != nil {
		t.Fatalf("entries = %+v", entries)
	}
	got := entries[2].Permission
	if got == nil || got.Kind != "permission" || got.Action != "reset" || got.State != PermissionDone || got.Plan != "plan1" ||
		got.AppKey != "a1" || got.Exit == nil || *got.Exit != 0 || got.Verified != VerifiedGone || len(got.Args) != 3 {
		t.Errorf("permission = %+v", got)
	}
	if t6 := entries[6].Permission; t6 == nil || t6.Time.IsZero() || time.Since(t6.Time) > time.Minute {
		t.Errorf("time not set: %+v", t6)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := `{"time":"2026-11-15T09:30:00Z","kind":"permission","action":"reset","state":"done","plan":"plan1","app":"Example","app_key":"a1","bundle_id":"org.example.app","service":"Camera","via":"person","args":["reset","Camera","org.example.app"],"exit":0,"verified":"gone","reason":"why","detail":"detail"}`
	if lines[2] != want {
		t.Errorf("line = %s\nwant   %s", lines[2], want)
	}
	if b, err := json.Marshal(entries[2]); err != nil || string(b) != want {
		t.Errorf("entry JSON = %s, %v", b, err)
	}
	if recs := readAll(t, s); len(recs) != 1 || recs[0].Path != "/p/0" {
		t.Errorf("ReadLog = %+v", recs)
	}
}

// A line with nothing run leaves out the argument list and the exit status; an
// exit status of 0 is kept.
func TestPermissionLineWithNothingRun(t *testing.T) {
	s, dir := open(t)
	r := permRec(PermissionRefused)
	r.Args, r.Exit, r.Verified, r.Via, r.Plan, r.AppKey = nil, nil, "", "", "", ""
	r.Snapshot = "snap9"
	if err := s.AppendPermission(r); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	line := string(data)
	for _, banned := range []string{`"args"`, `"exit"`, `"verified"`, `"via"`, `"plan"`, `"app_key"`} {
		if strings.Contains(line, banned) {
			t.Errorf("%s in %s", banned, line)
		}
	}
	if !strings.Contains(line, `"snapshot":"snap9"`) {
		t.Errorf("no snapshot: %s", line)
	}
}

func TestAppendPermissionRefusesBadInput(t *testing.T) {
	s, dir := open(t)
	for name, mod := range map[string]func(*PermissionRecord){
		"unknown state": func(r *PermissionRecord) { r.State = "exploded" },
		"empty state":   func(r *PermissionRecord) { r.State = "" },
		"quit state":    func(r *PermissionRecord) { r.State = "quit" },
		"no action":     func(r *PermissionRecord) { r.Action = "" },
		"no app":        func(r *PermissionRecord) { r.App = "" },
		"no bundle id":  func(r *PermissionRecord) { r.BundleID = "" },
		"no service":    func(r *PermissionRecord) { r.Service = "" },
		"bad verified":  func(r *PermissionRecord) { r.Verified = "maybe" },
		"bad via":       func(r *PermissionRecord) { r.Via = "helper" },
	} {
		r := permRec(PermissionDone)
		mod(&r)
		if err := s.AppendPermission(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "operations.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused line created the log: %v", err)
	}
}

func TestPermissionLineDamagedOnDisk(t *testing.T) {
	base := `"time":"2026-11-15T09:30:00Z","kind":"permission"`
	for name, line := range map[string]string{
		"unknown state": `{` + base + `,"action":"reset","app":"A","bundle_id":"b.c.d","service":"Camera","state":"exploded"}`,
		"no action":     `{` + base + `,"action":"","app":"A","bundle_id":"b.c.d","service":"Camera","state":"done"}`,
		"no service":    `{` + base + `,"action":"reset","app":"A","bundle_id":"b.c.d","service":"","state":"done"}`,
		"bad verified":  `{` + base + `,"action":"reset","app":"A","bundle_id":"b.c.d","service":"Camera","state":"done","verified":"x"}`,
		"bad type":      `{` + base + `,"action":"reset","app":"A","bundle_id":"b.c.d","service":"Camera","state":"done","args":"x"}`,
	} {
		s, dir := open(t)
		os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(line+"\n"), 0o600)
		if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: err = %v, want ErrDamaged", name, err)
		}
	}
}

// The new fields of the quit, startup and run lines: written when set, left out
// when empty, and old lines without them read as before.
func TestNewFieldsOfOldKinds(t *testing.T) {
	s, dir := open(t)
	q := QuitRecord{Time: time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC), Name: "N", BundleID: "b.c.d", PID: 7, State: QuitAsked}
	if err := s.AppendQuit(q); err != nil {
		t.Fatal(err)
	}
	q.Plan, q.AppKey, q.Via = "plan1", "a1", ViaUninstall
	if err := s.AppendQuit(q); err != nil {
		t.Fatal(err)
	}
	st := startupRec(StartupDone)
	if err := s.AppendStartup(st); err != nil {
		t.Fatal(err)
	}
	st.Plan = "plan1"
	if err := s.AppendStartup(st); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{Plan: "p", Time: q.Time}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRun(Run{Plan: "p", Time: q.Time, Quits: 2, Settings: 3}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "operations.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i, c := range []struct {
		line    string
		has, no []string
	}{
		{lines[0], nil, []string{`"plan"`, `"app_key"`, `"via"`}},
		{lines[1], []string{`"plan":"plan1"`, `"app_key":"a1"`, `"via":"uninstall"`}, nil},
		{lines[2], nil, []string{`"plan"`}},
		{lines[3], []string{`"plan":"plan1"`}, nil},
		{lines[4], nil, []string{`"quits"`, `"settings"`}},
		{lines[5], []string{`"quits":2`, `"settings":3`}, nil},
	} {
		for _, h := range c.has {
			if !strings.Contains(c.line, h) {
				t.Errorf("line %d lacks %s: %s", i, h, c.line)
			}
		}
		for _, n := range c.no {
			if strings.Contains(c.line, n) {
				t.Errorf("line %d has %s: %s", i, n, c.line)
			}
		}
	}
	var got []Entry
	if err := s.ReadEntries(func(e Entry) error { got = append(got, e); return nil }); err != nil || len(got) != 6 {
		t.Fatalf("%v %d", err, len(got))
	}
	if got[1].Quit.Via != ViaUninstall || got[3].Startup.Plan != "plan1" || got[5].Run.Quits != 2 || got[5].Run.Settings != 3 || got[0].Quit.Via != "" {
		t.Errorf("read back: %+v %+v %+v", got[1].Quit, got[3].Startup, got[5].Run)
	}
}

// A log from before the permission kind still reads, in order, with permission
// lines among its lines.
func TestOldLogsStillReadWithPermissionLines(t *testing.T) {
	s, dir := open(t)
	old := `{"time":"2026-11-14T09:30:00Z","kind":"quit","name":"N","bundle_id":"b","pid":1,"force":false,"state":"quit","reason":"","detail":""}` + "\n" +
		`{"time":"2026-11-14T09:31:00Z","kind":"startup","action":"off","state":"done","label":"a.b.c","reason":"","detail":""}` + "\n" +
		`{"time":"2026-11-14T09:32:00Z","kind":"run","session":"s","plan":"p","deleted":1,"trashed":0,"skipped":0,"failed":0,"freed_bytes":5,"trashed_bytes":0}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "operations.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendPermission(permRec(PermissionAsked)); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	err := s.ReadEntries(func(e Entry) error {
		switch {
		case e.Quit != nil:
			kinds = append(kinds, "quit")
		case e.Startup != nil:
			kinds = append(kinds, "startup")
		case e.Run != nil:
			kinds = append(kinds, "run")
		case e.Permission != nil:
			kinds = append(kinds, "permission")
		}
		return nil
	})
	if err != nil || strings.Join(kinds, ",") != "quit,startup,run,permission" {
		t.Errorf("order = %v, %v", kinds, err)
	}
}
