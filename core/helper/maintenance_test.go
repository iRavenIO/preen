//go:build preentest

package helper

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/maintain/maintaintest"
	"github.com/iRavenIO/preen/core/records"
)

const (
	dayA = "2026-01-01-000001"
	dayB = "2026-01-02-000002"
)

func deleteRequest(dates ...string) string {
	q := make([]string, len(dates))
	for i, d := range dates {
		q[i] = `"` + d + `"`
	}
	return `{"id":"s","op":"snapshots_delete","dates":[` + strings.Join(q, ",") + `]}`
}

const (
	flushRequest   = `{"id":"m","op":"maintenance_run","task":"dns"}`
	reindexRequest = `{"id":"m","op":"maintenance_run","task":"spotlight"}`
)

// No request takes a command, a path or an option, and a bad one reaches no
// engine.
func TestMaintenanceRefusesBadRequests(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(501)
	many := make([]string, 51)
	for i := range many {
		many[i] = time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format("2006-01-02-150405")
	}
	for _, raw := range []string{
		`{"op":"maintenance_run","task":"launch-services"}`,
		`{"op":"maintenance_run","task":"snapshots"}`,
		`{"op":"maintenance_run","task":"/bin/sh"}`,
		`{"op":"maintenance_run","task":""}`,
		`{"op":"maintenance_run","task":null}`,
		`{"op":"maintenance_run","task":["dns"]}`,
		`{"op":"maintenance_run"}`,
		`{"op":"maintenance_run","task":"dns","path":"/bin/sh"}`,
		`{"op":"maintenance_run","task":"dns","args":["-a"]}`,
		`{"op":"maintenance_run","task":"dns","dates":["` + dayA + `"]}`,
		`{"op":"snapshots_delete"}`,
		`{"op":"snapshots_delete","dates":null}`,
		deleteRequest(),
		deleteRequest(many...),
		deleteRequest(dayA, dayA),
		deleteRequest("2026-01-01"),
		deleteRequest("-a"),
		deleteRequest("/"),
		deleteRequest(dayA + " "),
		deleteRequest("2026-02-30-000000"),
		`{"op":"snapshots_delete","dates":["` + dayA + `"],"volume":"/"}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	user := e.dial(700)
	wantErr(t, e.call(user, flushRequest), CodeNotAdmin)
	wantErr(t, e.call(user, deleteRequest(dayA)), CodeNotAdmin)
	if n := e.fe.count("maintenance_run") + e.fe.count("snapshots_delete"); n != 0 {
		t.Fatalf("the engine was asked %d times", n)
	}
}

func maintEnv(t *testing.T, dates ...string) (*realEnv, *maintaintest.Fake) {
	t.Helper()
	r := newRealEnv(t)
	return r, maintaintest.New(t, dates...)
}

func TestMaintenanceOverTheRealRootEngine(t *testing.T) {
	r, f := maintEnv(t, dayA, dayB)
	c := r.dial(uint32(os.Getuid()))

	m := r.call(c, flushRequest)
	wantType(t, m, "maintenance_done")
	sameKeys(t, "maintenance_done", m, "id", "type", "state")
	wantType(t, r.call(c, reindexRequest), "maintenance_done")
	// A date that left the list since the engine read it is not given to the tool.
	m = r.call(c, deleteRequest("2025-05-05-050505", dayB))
	wantType(t, m, "snapshots_delete_done")
	sameKeys(t, "snapshots_delete_done", m, "id", "type", "states")
	if s := m["states"].([]any); s[0] != "not_listed" || s[1] != "gone" {
		t.Fatalf("%v", m)
	}
	want := []string{
		"dscacheutil|-flushcache|", "killall|-u|_mdnsresponder|-HUP|mDNSResponder|",
		"mdutil|-s|/|", "mdutil|-E|/|",
		"tmutil|listlocalsnapshotdates|/|", "tmutil|deletelocalsnapshots|" + dayB + "|", "tmutil|listlocalsnapshotdates|/|",
	}
	if !slices.Equal(f.Calls(), want) {
		t.Fatalf("calls %q", f.Calls())
	}

	f.Set("spotlight", "/:\n\tIndexing disabled. \n")
	if m = r.call(c, reindexRequest); m["state"] != "refused" || m["reason"] != "spotlight-off" {
		t.Fatalf("off: %v", m)
	}
	f.Set("spotlight", "what\n")
	if m = r.call(c, reindexRequest); m["state"] != "refused" || m["reason"] != nil {
		t.Fatalf("unknown: %v", m)
	}

	var actions []string
	if err := r.re.Records().ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			actions = append(actions, e.Root.Action+" "+string(e.Root.State))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(actions) != 10 || actions[0] != "maintenance-run asked" || actions[1] != "maintenance-run done" || actions[4] != "snapshots-delete asked" {
		t.Fatalf("log %q", actions)
	}
}

// The client goes while a tool runs: the tool ends, and nothing follows it. A
// second task meanwhile is busy.
func TestMaintenanceWhenTheClientGoes(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, request  string
		started, total int
	}{
		"dns":       {"dscacheutil", flushRequest, 1, 1},
		"snapshots": {"tmutil", deleteRequest(dayA, dayB), 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			r, f := maintEnv(t, dayA, dayB)
			slow := heldStep(f.Dir) + `; : > "$D/ended"`
			if tc.tool == "tmutil" {
				slow = `case "$1" in listlocalsnapshotdates) /bin/cat "$D/dates" ;; *) ` + slow + ` ;; esac`
			}
			f.Set(tc.tool, slow+"\n")
			uid := uint32(os.Getuid())
			c, other := r.dial(uid), r.dial(uid)
			go func() { _, _, _ = c.Call([]byte(tc.request)) }()
			waitFor(t, "the tool to start", func() bool { return len(f.Calls()) == tc.started })
			wantErr(t, r.call(other, flushRequest), CodeBusy)
			wantErr(t, r.call(other, deleteRequest(dayA)), CodeBusy)
			// Close waits for the request, so the tool is let go once the job
			// saw its client go.
			closed := make(chan struct{})
			go func() { c.Close(); close(closed) }()
			waitFor(t, "the client to be gone", func() bool {
				r.h.mu.Lock()
				defer r.h.mu.Unlock()
				return r.h.job != nil && r.h.job.ctx.Err() != nil
			})
			if err := os.WriteFile(filepath.Join(f.Dir, "go"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			<-closed
			waitFor(t, "the tool to end", func() bool {
				_, err := os.Stat(filepath.Join(f.Dir, "ended"))
				return err == nil && len(f.Calls()) == tc.total
			})
			// The slot is free again, and nothing more ran in between.
			calls := len(f.Calls())
			waitFor(t, "the slot", func() bool {
				return r.call(other, `{"id":"r","op":"maintenance_run","task":"spotlight"}`)["type"] == "maintenance_done"
			})
			if got := f.Calls(); len(got) != calls+2 {
				t.Fatalf("calls %q", got)
			}
		})
	}
}
