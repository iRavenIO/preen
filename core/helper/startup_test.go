//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The ops startup and startup_change (part 8, step B4, design 5.7).

func exampleRow() root.StartupRow {
	return root.StartupRow{ID: "d1", Kind: "daemon", Scope: "system", Label: "com.example.app.helper",
		Plist: "/Library/LaunchDaemons/com.example.app.helper.plist", State: "ok", App: "com.example.app", AppName: "Example", Match: "id",
		Program: "/Library/PrivilegedHelperTools/com.example.app.helper", ProgramState: "present", Enabled: "on", Loaded: "yes", Running: "yes",
		PID: 914, Signature: "developer-id", SignedBy: "Example Ltd", Change: "administrator", Actions: []string{"disable"}}
}

// A fake engine whose snapshots belong to the person that took them, as the
// real keeper's do.
type snapFake struct {
	mu    sync.Mutex
	owner map[string]uint32
	n     int
}

func (s *snapFake) install(f *fakeEngine) {
	s.owner = map[string]uint32{}
	f.snapshot = func(ctx context.Context, p root.Person) (root.StartupView, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.n++
		id := fmt.Sprintf("RS%d", s.n)
		s.owner[id] = p.UID()
		return root.StartupView{ID: id, Rows: []root.StartupRow{exampleRow()}}, nil
	}
	f.change = func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if o, ok := s.owner[req.Snapshot]; !ok || o != p.UID() {
			return root.StartupResult{}, root.ErrNoSnapshot
		}
		return root.StartupResult{State: "done", After: root.StartupAfter{Enabled: "off", Loaded: "no", Running: "no"}}, nil
	}
}

func jsonOf(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The reply of startup has the shape of the example of design 5.7.
func TestStartupRowsHaveTheShapeOfTheDesign(t *testing.T) {
	e := newEnv(t)
	e.fe.snapshot = func(ctx context.Context, p root.Person) (root.StartupView, error) {
		return root.StartupView{ID: "RS1", Rows: []root.StartupRow{exampleRow()}}, nil
	}
	e.start()
	m := e.call(e.dial(502), `{"id":"c1","op":"startup"}`)
	want := jsonOf(t, `{"id":"c1","type":"startup_rows","snapshot":"RS1","rows":[{"actions":["disable"],"app":"com.example.app","app_name":"Example","broken":false,"change":"administrator","enabled":"on","id":"d1","kind":"daemon","label":"com.example.app.helper","loaded":"yes","match":"id","pid":914,"plist":"/Library/LaunchDaemons/com.example.app.helper.plist","program":"/Library/PrivilegedHelperTools/com.example.app.helper","program_state":"present","running":"yes","scope":"system","signature":"developer-id","signed_by":"Example Ltd","state":"ok"}],"notes":[]}`)
	if !reflect.DeepEqual(map[string]any(m), want) {
		got, _ := json.Marshal(m)
		t.Errorf("startup_rows\n got %s", got)
	}
	// The engine acted for the peer's person, and the request carried nothing.
	if e.fe.count("startup") != 1 || e.fe.people[0] != 502 {
		t.Errorf("calls %v people %v", e.fe.calls, e.fe.people)
	}
}

// A row whose switch on would be refused carries one_way, and only such a row.
func TestAOneWayRowCarriesOneWay(t *testing.T) {
	e := newEnv(t)
	one := exampleRow()
	one.OneWay = true
	e.fe.snapshot = func(ctx context.Context, p root.Person) (root.StartupView, error) {
		return root.StartupView{ID: "RS1", Rows: []root.StartupRow{one, exampleRow()}}, nil
	}
	e.start()
	m := e.call(e.dial(502), `{"id":"c1","op":"startup"}`)
	rows, _ := m["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows %v", m)
	}
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	if first["one_way"] != true {
		t.Errorf("first %v", first)
	}
	if _, has := second["one_way"]; has {
		t.Errorf("second %v", second)
	}
}

// The reply of startup_change has the shape of the example of design 5.7; for a
// removal it also has the records and the restore facts, and for a switch it has
// neither.
func TestStartupDoneHasTheShapeOfTheDesign(t *testing.T) {
	e := newEnv(t)
	e.fe.change = func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
		r := root.StartupResult{Action: req.Action, Row: req.Row, State: "done", After: root.StartupAfter{Enabled: "off", Loaded: "no", Running: "no"},
			// A switch has no records; the handler leaves them out even if given.
			Records: []string{"m-7"}, Restore: &root.StartupRestore{Available: true, Bytes: 1004, Entries: 1}}
		if req.Action == "remove" {
			r.Moved = []string{"/Library/LaunchDaemons/x.plist"}
		}
		if req.DryRun {
			r.State, r.Steps, r.Records, r.Restore, r.Moved = "would", []string{"stop it"}, nil, &root.StartupRestore{Available: true}, nil
		}
		return r, nil
	}
	e.start()
	c := e.dial(502)

	m := e.call(c, `{"id":"c2","op":"startup_change","snapshot":"RS1","row":"d1","action":"disable","dry_run":false,"confirm":"RS1/d1"}`)
	want := jsonOf(t, `{"id":"c2","type":"startup_done","action":"disable","snapshot":"RS1","row_id":"d1","dry_run":false,"state":"done","reason":"","detail":"","row":{"enabled":"off","loaded":"no","running":"no"}}`)
	if !reflect.DeepEqual(map[string]any(m), want) {
		got, _ := json.Marshal(m)
		t.Errorf("a switch\n got %s", got)
	}

	m = e.call(c, `{"id":"c3","op":"startup_change","snapshot":"RS1","row":"d1","action":"remove","dry_run":false,"confirm":"RS1/d1"}`)
	want = jsonOf(t, `{"id":"c3","type":"startup_done","action":"remove","snapshot":"RS1","row_id":"d1","dry_run":false,"state":"done","reason":"","detail":"","row":{"enabled":"off","loaded":"no","running":"no"},"records":["m-7"],"restore":{"available":true,"bytes":1004,"entries":1},"moved":["/Library/LaunchDaemons/x.plist"]}`)
	if !reflect.DeepEqual(map[string]any(m), want) {
		got, _ := json.Marshal(m)
		t.Errorf("a removal\n got %s", got)
	}

	// A dry run says what would be done and has no records.
	m = e.call(c, `{"id":"c4","op":"startup_change","snapshot":"RS1","row":"d1","action":"remove","dry_run":true}`)
	if m["state"] != "would" || m["dry_run"] != true || m["steps"] == nil || m["records"] != nil {
		t.Errorf("a dry run %v", m)
	}
}

// What the engine is asked: exactly the four fields of the request, for the
// peer's person.
func TestStartupChangePassesOnlyWhatTheRequestNames(t *testing.T) {
	e := newEnv(t)
	var got root.StartupChangeRequest
	e.fe.change = func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
		got = req
		return root.StartupResult{State: "done"}, nil
	}
	e.start()
	wantType(t, e.call(e.dial(503), `{"op":"startup_change","snapshot":"RS9","row":"a2","action":"enable","dry_run":false,"confirm":"RS9/a2"}`), "startup_done")
	want := root.StartupChangeRequest{Snapshot: "RS9", Row: "a2", Action: "enable", Confirm: "RS9/a2"}
	if got != want || e.fe.people[0] != 503 {
		t.Errorf("request %+v people %v", got, e.fe.people)
	}
}

// Another person's snapshot is refused, with the code of an unknown one.
func TestAnotherPersonsSnapshotIsRefused(t *testing.T) {
	e := newEnv(t)
	(&snapFake{}).install(e.fe)
	e.start()
	a, b := e.dial(502), e.dial(503)
	rows := e.call(a, `{"op":"startup"}`)
	wantType(t, rows, "startup_rows")
	snap := rows["snapshot"].(string)
	req := `{"op":"startup_change","snapshot":"` + snap + `","row":"d1","action":"disable","dry_run":true}`
	wantErr(t, e.call(b, req), CodeUnknownSnapshot)
	wantType(t, e.call(a, req), "startup_done")
	// An unknown snapshot is the same code, so one person cannot tell the two apart.
	wantErr(t, e.call(a, `{"op":"startup_change","snapshot":"nope","row":"d1","action":"disable","dry_run":true}`), CodeUnknownSnapshot)
}

func TestStartupErrorsGetTheirCodes(t *testing.T) {
	e := newEnv(t)
	var err error
	e.fe.snapshot = func(context.Context, root.Person) (root.StartupView, error) { return root.StartupView{}, err }
	e.fe.change = func(context.Context, root.Person, root.StartupChangeRequest) (root.StartupResult, error) {
		return root.StartupResult{}, err
	}
	e.start()
	c := e.dial(502)
	const change = `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`
	for _, tc := range []struct {
		err  error
		code string
	}{
		{root.ErrNoSnapshot, CodeUnknownSnapshot}, {root.ErrUnknownRow, CodeUnknownRow}, {root.ErrBadAction, CodeBadRequest},
		{root.ErrStartupConfirm, CodeConfirmMismatch}, {root.ErrBusy, CodeBusy}, {engine.ErrBusy, CodeBusy},
		{root.ErrNotAdmin, CodeNotAdmin}, {root.ErrNoPerson, CodeNoPerson}, {errors.New("boom"), CodeFailed},
		{fmt.Errorf("wrapped: %w", root.ErrNoSnapshot), CodeUnknownSnapshot},
	} {
		err = tc.err
		wantErr(t, e.call(c, change), tc.code)
		if tc.code != CodeUnknownRow && tc.code != CodeBadRequest && tc.code != CodeConfirmMismatch {
			wantErr(t, e.call(c, `{"op":"startup"}`), tc.code)
		}
	}
}

// A result with a state is the answer even when the engine also returns an error
// (a line of the log that could not be written).
func TestAChangeThatEndedIsAnsweredEvenWithAnError(t *testing.T) {
	e := newEnv(t)
	e.fe.change = func(context.Context, root.Person, root.StartupChangeRequest) (root.StartupResult, error) {
		return root.StartupResult{State: "failed", Reason: "log-failed", Detail: "the log could not be written"}, root.ErrLog
	}
	e.start()
	m := e.call(e.dial(502), `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":"s/r"}`)
	if m["type"] != "startup_done" || m["state"] != "failed" || m["reason"] != "log-failed" {
		t.Errorf("reply %v", m)
	}
}

// Bounds of the reply: 1,000 rows, strings of at most 1,024 bytes, at most 50
// notes, no control character.
func TestStartupRowsAreBounded(t *testing.T) {
	rows := func(n int) []root.StartupRow {
		out := make([]root.StartupRow, n)
		for i := range out {
			out[i] = exampleRow()
			out[i].ID = fmt.Sprintf("d%d", i+1)
		}
		return out
	}
	e := newEnv(t)
	n := 1000
	e.fe.snapshot = func(context.Context, root.Person) (root.StartupView, error) {
		long := strings.Repeat("é", 2000)
		v := root.StartupView{ID: "RS1", Rows: rows(n), IndexIncomplete: []string{"why"}}
		for i := 0; i < 80; i++ {
			v.Notes = append(v.Notes, long)
		}
		v.Rows[0].Detail, v.Rows[0].Plist, v.Rows[0].SignedBy = long, "/a\x00b\n"+long, "x\x01"
		return v, nil
	}
	e.start()
	c := e.dial(502)
	m := e.call(c, `{"op":"startup"}`)
	wantType(t, m, "startup_rows")
	if len(m["rows"].([]any)) != 1000 {
		t.Errorf("%d rows", len(m["rows"].([]any)))
	}
	if notes := m["notes"].([]any); len(notes) != MaxStartupNotes {
		t.Errorf("%d notes", len(notes))
	} else {
		for _, x := range notes {
			if len(x.(string)) > MaxFieldBytes {
				t.Errorf("a note of %d bytes", len(x.(string)))
			}
		}
	}
	first := m["rows"].([]any)[0].(map[string]any)
	for _, k := range []string{"detail", "plist", "signed_by"} {
		s := first[k].(string)
		if len(s) > MaxFieldBytes || strings.ContainsAny(s, "\x00\x01\n") {
			t.Errorf("%s: %d bytes %q", k, len(s), s[:20])
		}
	}
	// One row more is too large, and nothing is sent.
	n = 1001
	wantErr(t, e.call(c, `{"op":"startup"}`), CodeTooLarge)
}

// No team id, no environment, no argument list: the row has the fields of the
// person's own list and nothing else.
func TestAStartupRowHasNothingToLeak(t *testing.T) {
	typ := reflect.TypeOf(startupRowBody{})
	allowed := map[string]bool{}
	for _, f := range strings.Fields(`id kind scope label plist state detail app app_name match gone_app program program_hidden program_state
		enabled loaded loaded_from running pid broken broken_why signature signed_by change why_not locks actions no_action one_way`) {
		allowed[f] = true
	}
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if !allowed[name] {
			t.Errorf("the row has the field %q", name)
		}
		if l := strings.ToLower(name); strings.Contains(l, "team") || strings.Contains(l, "env") || strings.Contains(l, "arg") || strings.Contains(l, "secret") {
			t.Errorf("the row has the field %q", name)
		}
	}
	if len(allowed) != typ.NumField() {
		t.Errorf("%d fields, %d allowed", typ.NumField(), len(allowed))
	}
}

// ---- who may, and one at a time ----

func TestStartupOpsAreRefusedLikeTheOthers(t *testing.T) {
	const change = `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`
	e := newEnv(t)
	e.start()
	wantErr(t, e.call(e.dial(700), `{"op":"startup"}`), CodeNotAdmin)
	wantErr(t, e.call(e.dial(700), change), CodeNotAdmin)
	wantErr(t, e.call(e.dial(500), `{"op":"startup"}`), CodeNoPerson)
	wantErr(t, e.call(e.dial(0), change), CodeNoPerson)
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
	t.Run("below the floor", func(t *testing.T) {
		f := newEnv(t)
		f.start(func(c *Config) { c.Floor = FloorState{Floor: 300, Older: true} })
		wantErr(t, f.call(f.dial(502), `{"op":"startup"}`), CodeOlderThanBefore)
		wantErr(t, f.call(f.dial(502), change), CodeOlderThanBefore)
		if f.fe.total() != 0 {
			t.Errorf("the engine was called below the floor: %v", f.fe.calls)
		}
	})
	// The request has no field for a person: a peer cannot ask for another's rows.
	t.Run("no field for a person", func(t *testing.T) {
		g := newEnv(t)
		g.start()
		wantErr(t, g.call(g.dial(502), `{"op":"startup","uid":503}`), CodeBadRequest)
	})
}

// A change and a scan or a run exclude each other, both ways; a read of the
// rows does not wait, and exit is busy during a change.
func TestAStartupChangeAndAJobExcludeEachOther(t *testing.T) {
	const change = `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`
	e := newEnv(t)
	releaseScan, releaseChange := make(chan struct{}), make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-releaseScan:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.fe.change = func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
		<-releaseChange
		return root.StartupResult{State: "would"}, nil
	}
	e.start()
	a, b := e.dial(502), e.dial(502)

	scan := a.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan", func() bool { return e.fe.count("scan") == 1 })
	wantErr(t, e.call(b, change), CodeBusy)
	if e.fe.count("startup_change") != 0 {
		t.Error("a busy change reached the engine")
	}
	wantType(t, e.call(b, `{"op":"startup"}`), "startup_rows") // a read does not wait
	close(releaseScan)
	scan.Wait()

	chg := a.Go([]byte(change))
	waitFor(t, "the change", func() bool { return e.fe.count("startup_change") == 1 })
	wantErr(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"execute","plan":"p","dry_run":true}`), CodeUnknownPlan) // unknown first, as for a scan
	wantErr(t, e.call(b, `{"op":"free"}`), CodeBusy)
	wantErr(t, e.call(b, change), CodeBusy)
	wantErr(t, e.call(b, `{"op":"exit"}`), CodeBusy)
	wantType(t, e.call(b, `{"op":"hello"}`), "hello")
	select {
	case <-e.h.ExitRequested():
		t.Fatal("exit was honoured during a change")
	default:
	}
	close(releaseChange)
	r, _, err := chg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	wantType(t, parse(t, r), "startup_done")
	wantType(t, e.call(b, `{"op":"exit"}`), "ok")
}

// The change can be cancelled by its request id, and a closing helper takes none.
func TestAStartupChangeIsCancelledAndNotTakenWhileClosing(t *testing.T) {
	e := newEnv(t)
	e.fe.change = func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
		<-ctx.Done()
		return root.StartupResult{}, ctx.Err()
	}
	e.start()
	c := e.dial(502)
	chg := c.Go([]byte(`{"id":"ch1","op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`))
	waitFor(t, "the change", func() bool { return e.fe.count("startup_change") == 1 })
	wantType(t, e.call(c, `{"op":"cancel","request":"ch1"}`), "ok")
	r, _, err := chg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, parse(t, r), CodeCancelled)
	if !e.h.TryClose() {
		t.Skip("something holds the helper")
	}
	wantErr(t, e.call(e.dial(502), `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`), CodeBusy)
}

// ---- over the real root engine ----

// The keeper of the real engine is the one the handler talks to: an unknown
// snapshot is the code of an unknown snapshot, and a person that is not an
// administrator gets nothing.
func TestStartupChangeOverTheRealRootEngine(t *testing.T) {
	r := newRealEnv(t)
	c := r.dial(uint32(os.Getuid()))
	wantErr(t, r.call(c, `{"op":"startup_change","snapshot":"RS0000000000000000","row":"d1","action":"disable","dry_run":true}`), CodeUnknownSnapshot)
	wantErr(t, r.call(c, `{"op":"startup_change","snapshot":"RS0000000000000000","row":"d1","action":"disable","dry_run":false,"confirm":"RS0000000000000000/d1"}`), CodeUnknownSnapshot)
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	wantErr(t, r.call(c, `{"op":"startup_change","snapshot":"RS0","row":"d1","action":"disable","dry_run":true}`), CodeNotAdmin)
	wantErr(t, r.call(c, `{"op":"startup"}`), CodeNotAdmin)
}

// S5. The reply has a total limit of bytes next to its 1,000 rows. Mutation
// caught: 1,000 rows of long strings are sent whole.
func TestStartupRowsHaveATotalByteLimit(t *testing.T) {
	if MaxStartupReplyBytes != 4<<20 {
		t.Errorf("the limit is %d", MaxStartupReplyBytes)
	}
	long := strings.Repeat("a", MaxFieldBytes)
	n, fat := 1000, false
	e := newEnv(t)
	e.fe.snapshot = func(context.Context, root.Person) (root.StartupView, error) {
		v := root.StartupView{ID: "RS1"}
		for i := 0; i < n; i++ {
			r := exampleRow()
			r.ID = fmt.Sprintf("d%d", i+1)
			if fat {
				r.Detail, r.Plist, r.Program, r.AppName, r.BrokenWhy, r.SignedBy, r.App, r.Label = long, long, long, long, long, long, long, long
				r.LoadedFrom, r.GoneApp, r.Match, r.WhyNot = long, long, long, long
			}
			v.Rows = append(v.Rows, r)
		}
		return v, nil
	}
	e.start()
	c := e.dial(502)
	if raw, _, err := c.Call([]byte(`{"op":"startup"}`)); err != nil || len(raw) > MaxStartupReplyBytes || parse(t, raw)["type"] != "startup_rows" {
		t.Fatalf("a normal snapshot: %v, %d bytes", err, len(raw))
	}
	fat = true
	wantErr(t, e.call(c, `{"op":"startup"}`), CodeTooLarge)
	n = 100 // fewer rows of the same size fit
	if raw, _, err := c.Call([]byte(`{"op":"startup"}`)); err != nil || parse(t, raw)["type"] != "startup_rows" {
		t.Errorf("100 fat rows: %v", err)
	}
}
