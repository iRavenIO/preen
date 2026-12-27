//go:build preentest

package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/maintain"
	"github.com/iRavenIO/preen/core/maintain/maintaintest"
	"github.com/iRavenIO/preen/core/records"
)

const (
	snapA = "2026-01-01-000001"
	snapB = "2026-01-02-000002"
)

func maintServer(t *testing.T, dates ...string) (*client, *server, *maintaintest.Fake) {
	t.Helper()
	f := maintaintest.New(t, dates...)
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	return c, s, f
}

func maintState(t *testing.T, c *client) (event, []string) {
	t.Helper()
	c.send(`{"type":"maintenance_state","request_id":"m"}`)
	e := c.next()
	if e.str("type") != "maintenance_state" {
		t.Fatalf("maintenance_state answer = %v", e)
	}
	var ids []string
	for _, n := range e["snapshots"].([]any) {
		ids = append(ids, n.(map[string]any)["id"].(string))
	}
	return e, ids
}

func runTask(c *client, id, task string) {
	b, _ := json.Marshal(map[string]any{"type": "maintenance_run", "request_id": id, "task": task})
	c.send(string(b))
}

func maintLines(t *testing.T, st *records.Store) []string {
	t.Helper()
	var out []string
	if err := st.ReadEntries(func(e records.Entry) error {
		if e.Maintenance != nil {
			out = append(out, e.Maintenance.Task+" "+e.Maintenance.State)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMaintenanceState(t *testing.T) {
	c, _, f := maintServer(t, snapA, snapB)
	e, ids := maintState(t, c)
	if e.str("spotlight") != "on" || e.str("note") != "" || len(ids) != 2 || e["snapshots"].([]any)[1].(map[string]any)["date"] != snapB {
		t.Fatalf("%v", e)
	}
	f.Set("spotlight", "what\n")
	f.Set("tmutil", "echo what\n")
	e, ids = maintState(t, c)
	if e.str("spotlight") != "unknown" || e.str("note") != maintenanceUnreadable || len(ids) != 0 {
		t.Fatalf("%v", e)
	}
}

func TestMaintenanceRunsLaunchServicesAndLogsIt(t *testing.T) {
	c, s, f := maintServer(t)
	for _, want := range []string{maintain.StateDone, maintain.StateFailed} {
		runTask(c, "r", maintain.TaskLaunchServices)
		e := c.next()
		if e.str("type") != "maintenance_done" || e.str("task") != "launch-services" || e.str("state") != want || e.str("message") != launchMessage(want) {
			t.Fatalf("%v", e)
		}
		f.Set("lsregister", "exit 1\n")
	}
	if got, want := maintLines(t, s.eng.Records()), []string{"launch-services asked", "launch-services done", "launch-services asked", "launch-services failed"}; !slices.Equal(got, want) {
		t.Fatalf("log %q", got)
	}
}

// Every refusal runs nothing and writes no line.
func TestMaintenanceRefusals(t *testing.T) {
	c, s, f := maintServer(t, snapA)
	for line, code := range map[string]string{
		`{"type":"snapshots_delete","request_id":"r","items":["s0-0"]}`:                         codeUnknownLocalSnapshot,
		`{"type":"snapshots_delete","request_id":"r","items":["s0-0"],"dates":["x"]}`:           codeBadRequest,
		`{"type":"maintenance_run","request_id":"r","task":"snapshots"}`:                        codeBadRequest,
		`{"type":"maintenance_run","request_id":"r"}`:                                           codeBadRequest,
		`{"type":"maintenance_run","request_id":"r","task":7}`:                                  codeBadRequest,
		`{"type":"maintenance_run","request_id":"r","task":"launch-services","path":"/bin/sh"}`: codeBadRequest,
		`{"type":"maintenance_run","request_id":"r","task":"launch-services","items":[]}`:       codeBadRequest,
		`{"type":"maintenance_state","request_id":"r","task":"launch-services"}`:                codeBadRequest,
	} {
		c.send(line)
		if e := c.next(); e.str("type") != "error" || e.str("code") != code {
			t.Errorf("%s: %v", line, e)
		}
	}
	if len(f.Calls()) != 0 || len(maintLines(t, s.eng.Records())) != 0 {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestMaintenanceIsRefusedAsRoot(t *testing.T) {
	f := maintaintest.New(t)
	s := testServer(&fakeEngine{store: openStore(t)})
	s.uid = func() uint32 { return 0 }
	c := start(t, s)
	c.hello()
	for _, line := range []string{`{"type":"maintenance_state","request_id":"a"}`,
		`{"type":"maintenance_run","request_id":"b","task":"launch-services"}`} {
		c.send(line)
		if e := c.next(); e.str("code") != codeMaintenanceAsRoot {
			t.Fatalf("%v", e)
		}
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestOneMaintenanceTaskAtATimeAndCancel(t *testing.T) {
	c, s, f := maintServer(t)
	f.Set("lsregister", "exec /bin/sleep 30\n")
	runTask(c, "one", maintain.TaskLaunchServices)
	runTask(c, "two", maintain.TaskLaunchServices)
	if e := c.next(); e.str("request_id") != "two" || e.str("code") != codeBusy {
		t.Fatalf("%v", e)
	}
	runTask(c, "one", maintain.TaskLaunchServices)
	if e := c.next(); e.str("code") != codeBusy {
		t.Fatalf("%v", e)
	}
	// The state is a reading, not a task.
	maintState(t, c)
	c.send(`{"type":"cancel","request_id":"x","target":"one"}`)
	if e := c.next(); e.str("type") != "maintenance_done" || e.str("state") != maintain.StateUnknown {
		t.Fatalf("%v", e)
	}
	if got := maintLines(t, s.eng.Records()); !slices.Equal(got, []string{"launch-services asked", "launch-services unknown"}) {
		t.Fatalf("log %q", got)
	}
	f.Set("lsregister", "exit 0\n")
	runTask(c, "one", maintain.TaskLaunchServices)
	if e := c.next(); e.str("state") != maintain.StateDone {
		t.Fatalf("%v", e)
	}
}

func TestMaintenanceEndsWithTheClient(t *testing.T) {
	c, s, f := maintServer(t)
	f.Set("lsregister", "exec /bin/sleep 30\n")
	runTask(c, "one", maintain.TaskLaunchServices)
	// Answered after the run started, so the run is under way or about to be.
	maintState(t, c)
	began := time.Now()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if time.Since(began) > 20*time.Second {
		t.Fatal("the run went on without a client")
	}
	if got := maintLines(t, s.eng.Records()); len(got) != 2 || got[1] == "launch-services done" {
		t.Fatalf("log %q", got)
	}
}

func TestSnapshotIds(t *testing.T) {
	c, s, _ := maintServer(t, snapA, snapB)
	_, old := maintState(t, c)
	_, ids := maintState(t, c)
	refused := func(name, code string, pick ...string) {
		if dates, got, _ := s.takeSnapshots(pick); got != code || dates != nil {
			t.Errorf("%s: %s %v", name, got, dates)
		}
	}
	refused("ids of the list before", codeUnknownLocalSnapshot, old[0])
	refused("an id that is none", codeUnknownLocalSnapshot, "s0-0")
	refused("twice in one request", codeBadRequest, ids[0], ids[0])
	refused("none", codeBadRequest)
	if dates, code, _ := s.takeSnapshots([]string{ids[1]}); code != "" || !slices.Equal(dates, []string{snapB}) {
		t.Fatal(code, dates)
	}
	refused("used up", codeUnknownLocalSnapshot, ids[0])
	_, ids = maintState(t, c)
	now := s.now()
	s.now = func() time.Time { return now.Add(snapshotLife) }
	refused("too old", codeUnknownLocalSnapshot, ids[0])
}

// A tool whose "asked" line cannot be written is not run.
func TestMaintenanceNotRunWhenTheLogCannotBeWritten(t *testing.T) {
	c, s, f := maintServer(t)
	if err := os.MkdirAll(filepath.Join(s.eng.Records().Dir(), "operations.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	runTask(c, "r", maintain.TaskLaunchServices)
	e := c.next()
	if e.str("state") != maintain.StateRefused || e.str("message") != maintenanceUnlogged {
		t.Fatalf("%v", e)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("a tool ran: %q", calls)
	}
}
