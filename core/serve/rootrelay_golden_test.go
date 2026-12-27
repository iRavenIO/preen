package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

var updateRelay = flag.Bool("update-relay", false, "rewrite the expected streams of the root relay in testdata/rootrelay")

// The goldens of the relay play a script of requests against serve with a fake
// person's engine, and the script is the app: it answers each root_call by
// hand with root_event and root_reply lines. testdata/rootrelay/<name>.in.jsonl
// holds one request per line; blank lines and lines starting with # are
// skipped. The events read after each line are written to <name>.out.jsonl.
// Keys that are for the harness and never sent:
//
//	"$until"  read events up to one of this type ("quiet": read nothing and
//	          check that nothing comes; an error event also ends a read)
//	"$gate"   let the person's fake scan go on
//
// $SESSION and $PLAN stand for the session of the last scan_done and the plan
// of the last plan_ready. Progress events are left out. The ids serve makes for
// a session or a plan without the person's engine are written $RSESSION and
// $RPLAN in the expected files.

var (
	relayT0       = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	reRSession    = regexp.MustCompile(`rs[0-9a-f]{16}`)
	reRPlan       = regexp.MustCompile(`rp[0-9a-f]{16}`)
	reWifiList    = regexp.MustCompile(`w[0-9a-f]{16}`)
	reSnapList    = regexp.MustCompile(`s[0-9a-f]{16}-`)
	relayDefaults = map[string]string{
		"hello": "hello", "scan": "scan_done", "plan": "plan_ready", "execute": "run_done",
		"free": "free_done", "ignore": "ignore", "startup": "startup", "startup_change": "startup_done", "helper_state": "helper_state", "wifi_list": "wifi_list", "maintenance_state": "maintenance_state", "maintenance_run": "maintenance_done", "snapshots_delete": "snapshots_delete_done", "root_moves": "root_moves", "root_restore": "root_restore_done",
	}
)

// relayFake is a person's engine whose scan waits for the gate, then lists one
// item; whose plan accepts what it is asked for; and whose run trashes the one
// item i1.
func relayFake(t *testing.T, gate chan struct{}) *fakeEngine {
	f := &fakeEngine{store: openStore(t), cat: relayCatalogue(t)}
	f.scan = func(ctx context.Context, _ []string, emit func(scanner.Item)) (*scanner.Session, error) {
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		emit(item(1))
		return nil, nil
	}
	f.plan = func(req plan.Request) (*plan.Plan, error) {
		p := &plan.Plan{ID: "P1", Session: req.Session, Created: relayT0}
		for _, id := range req.Items {
			p.Accepted = append(p.Accepted, plan.Accepted{Item: scanner.Item{ID: id, SizeOnDisk: 4096}, Action: plan.ActionDelete})
		}
		return p, nil
	}
	used := map[string]bool{}
	f.execute = func(_ context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		if used[id] {
			return executor.Summary{}, plan.ErrPlanUsed
		}
		used[id] = true
		emit(executor.Result{ItemID: "i1", Path: "/fake/home/Library/Logs/f1", State: executor.Trashed, Bytes: 4096, DryRun: dry})
		return executor.Summary{Trashed: 1, TrashedBytes: 4096, DryRun: dry}, nil
	}
	return f
}

// relayYAML is the small catalogue of these tests: one person's entry and the
// system entries of the built-in catalogue's groups. It does not follow the
// built-in catalogue, so a change of its rules changes no golden here.
const relayYAML = `- id: cleanup.user-logs
  module: cleanup
  group: user-logs
  title: User logs
  paths: ["~/Library/Logs/*"]
  risk: safe
  remove: delete
- id: cleanup.system-caches
  module: cleanup
  group: system-caches
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [any]
- id: cleanup.system-logs.library
  module: cleanup
  group: system-logs
  title: System logs
  scope: root
  paths: ["/Library/Logs/*"]
  risk: review
  remove: trash
  expected_owners: [any]
- id: cleanup.system-crash-reports
  module: cleanup
  group: system-crash-reports
  title: System crash reports
  scope: root
  paths: ["/Library/Logs/DiagnosticReports/*"]
  risk: review
  remove: trash
  expected_owners: [any]
`

func relayCatalogue(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	cat, err := catalogue.Load(cattest.FS(relayYAML), catalogue.Options{
		Expand:      func(s string) (string, error) { return "/fake/home" + strings.TrimPrefix(s, "~"), nil },
		CheckItem:   func(string) error { return nil },
		CheckParent: func(string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

type relayRun struct {
	t       *testing.T
	c       *client
	s       *server
	gate    chan struct{}
	session string
	plan    string
	// wifi is the random part of the ids of the last wifi_list.
	wifi string
	// snaps is the same for the ids of the last maintenance_state.
	snaps string
}

// newRelayRun starts serve over the fake with a fixed clock and the helper in
// the state the script will set.
func newRelayRun(t *testing.T, f *fakeEngine, gate chan struct{}) *relayRun {
	return newRelayRunOn(t, testServer(f), gate)
}

// newRelayRunOn is newRelayRun for a server that is already made.
func newRelayRunOn(t *testing.T, s *server, gate chan struct{}) *relayRun {
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	return &relayRun{t: t, c: c, s: s, gate: gate}
}

func (r *relayRun) subst(line string) string {
	return strings.NewReplacer("$SESSION", r.session, "$PLAN", r.plan, "$WIFI", r.wifi, "$SNAPS-", r.snaps).Replace(line)
}

func (r *relayRun) norm(b []byte) string {
	s := reRSession.ReplaceAllString(string(b), "$$RSESSION")
	s = reWifiList.ReplaceAllString(s, "$$WIFI")
	s = reSnapList.ReplaceAllString(s, "$$SNAPS-")
	return reRPlan.ReplaceAllString(s, "$$RPLAN")
}

// play runs one script and returns the events read, one JSON object per line.
func (r *relayRun) play(name string) []string {
	r.t.Helper()
	f, err := os.Open(filepath.Join("testdata", "rootrelay", name+".in.jsonl"))
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	var got []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = r.subst(line)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			r.t.Fatalf("%s: %q is not JSON: %v", name, line, err)
		}
		var typ, until string
		json.Unmarshal(raw["type"], &typ)
		json.Unmarshal(raw["$until"], &until)
		_, gated := raw["$gate"]
		delete(raw, "$until")
		delete(raw, "$gate")
		if gated {
			close(r.gate)
		} else {
			out, _ := json.Marshal(raw)
			r.c.send(string(out))
		}
		if until == "" {
			until = relayDefaults[typ]
		}
		if until == "quiet" {
			r.quiet()
			continue
		}
		for {
			e := r.c.next()
			if e.str("type") == "progress" {
				continue
			}
			if e.str("type") != "hello" {
				b, _ := json.Marshal(e)
				got = append(got, r.norm(b))
			}
			switch e.str("type") {
			case "scan_done":
				r.session = e.str("session")
			case "wifi_list":
				r.wifi = reWifiList.FindString(fmt.Sprint(e["networks"]))
			case "maintenance_state":
				r.snaps = reSnapList.FindString(fmt.Sprint(e["snapshots"]))
			case "plan_ready":
				r.plan = e.str("plan")
			}
			if e.str("type") == until || e.str("type") == "error" {
				break
			}
		}
	}
	if err := sc.Err(); err != nil {
		r.t.Fatal(err)
	}
	return got
}

// checkRelay plays a script and compares the events with the expected file.
func checkRelay(t *testing.T, name string, f *fakeEngine, gate chan struct{}) *relayRun {
	t.Helper()
	return checkRelayRun(t, name, newRelayRun(t, f, gate))
}

// checkRelayRun plays the script of name on a run and compares the events.
func checkRelayRun(t *testing.T, name string, r *relayRun) *relayRun {
	t.Helper()
	got := r.play(name)
	checkCallFields(t, got)
	want := filepath.Join("testdata", "rootrelay", name+".out.jsonl")
	text := strings.Join(got, "\n") + "\n"
	if *updateRelay {
		if err := os.WriteFile(want, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		b, err := os.ReadFile(want)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != text {
			t.Errorf("%s: the events are not the expected ones.\n got:\n%s\nwant:\n%s", name, text, b)
		}
	}
	return r
}

// finishRelay closes the input and checks that serve ends.
func (r *relayRun) finishRelay() {
	r.t.Helper()
	if err := r.c.finish(); err != nil {
		r.t.Fatal(err)
	}
}

// checkCallFields checks the one rule about what goes to the helper: every
// root_call holds only the fields the helper's decoder knows, and none of them
// can hold a path, a command, a user id or a home.
func checkCallFields(t *testing.T, lines []string) {
	t.Helper()
	allowed := map[string]bool{"type": true, "request_id": true, "call": true, "op": true, "modules": true, "session": true,
		"items": true, "confirmed": true, "plan": true, "dry_run": true, "confirm": true, "record": true, "request": true, "snapshot": true, "row": true, "action": true,
		"finding": true, "device": true, "networks": true,
		"task": true, "dates": true}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil || m["type"] != "root_call" {
			continue
		}
		for k := range m {
			if !allowed[k] {
				t.Errorf("a root_call holds the field %q: %s", k, l)
			}
		}
	}
}

// quiet checks that nothing but a progress event comes within a short time.
func (r *relayRun) quiet() {
	r.t.Helper()
	deadline := time.After(80 * time.Millisecond)
	for {
		select {
		case l := <-r.c.sink.lines:
			var e event
			_ = json.Unmarshal(l, &e)
			if e.str("type") != "progress" {
				r.t.Fatalf("unexpected extra line %s", l)
			}
		case <-deadline:
			return
		}
	}
}
