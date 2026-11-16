//go:build preentest

package helper

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/root"
)

const realYAML = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [any]
`

// realEnv is the helper over the real root engine on a fake system root, as
// core/engine's tests build it: the engine is "root", the person is the user of
// the test and the machine is a folder.
type realEnv struct {
	*env
	sys string
	re  *engine.RootEngine
}

func newRealEnv(t *testing.T) *realEnv {
	t.Helper()
	if os.Getuid() < 501 {
		t.Skip("the person must have a user id of at least 501")
	}
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, d := range []string{"Library/Caches", "Library/Logs", "Applications", "Library/LaunchDaemons", "Library/LaunchAgents",
		"Library/PrivilegedHelperTools", "Library/Application Support", "Users/person/.Trash", "private/var/root"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(sys, "private/var/root"), 0o750)
	os.Chmod(filepath.Join(sys, "Users/person/.Trash"), 0o700)
	t.Cleanup(root.SetEffectiveUIDForTest(0))
	t.Cleanup(root.SetRealUIDForTest(uid))
	t.Cleanup(root.SetSudoUIDForTest(strconv.Itoa(int(uid)), true))
	t.Cleanup(root.SetPersonLookupForTest(func(u uint32) (root.UserEntry, error) {
		return root.UserEntry{UID: u, GID: gid, Name: "person", Home: "/Users/person"}, nil
	}))
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	t.Cleanup(root.SetRootHomeForTest("/var/root"))
	cat, err := catalogue.Load(cattest.FS(realYAML), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.SetRootCatalogueForTest(cat))
	person, err := root.FromSudo()
	if err != nil {
		t.Fatal(err)
	}
	re, err := engine.NewRoot()
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, svc: "svc." + t.Name(), admin: func(uint32) bool { return true }, clock: &fakeClock{}}
	e.cfg = Config{
		Engine: Adapt(re),
		// The person of the peer: the one the test machine has, for its own user id
		// only.
		PersonFor: func(u uint32) (root.Person, error) {
			if u != person.UID() {
				return root.Person{}, root.ErrNoPerson
			}
			return person, nil
		},
		Build: fakeBuild, Bundle: "/Applications/Preen.app", Floor: FloorState{Floor: 100}, Clock: e.clock.now,
		Access: func(root.Person) Access { return ProbeAccess(person) },
	}
	r := &realEnv{env: e, sys: sys, re: re}
	// The floor goes in root's log folder, as the program does it.
	if st, err := ApplyFloor(re.Records().Dir(), 100); err != nil || st.Older {
		t.Fatalf("floor %+v %v", st, err)
	}
	r.start()
	return r
}

func (r *realEnv) file(rel, content string) string {
	p := filepath.Join(r.sys, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	return p
}

// The whole way through the helper, on the real engine: hello with its probe,
// scan with events, plan with its dry run and digest, a refused run, a real
// run, the list of moves, a dry and a real restore.
func TestTheHelperOverTheRealRootEngine(t *testing.T) {
	r := newRealEnv(t)
	a := r.file("Library/Caches/com.example.a/data", "aaaa")
	r.file("Library/Caches/com.example.a/sub/more", "bb")
	b := r.file("Library/Caches/single", "cc")
	uid := uint32(os.Getuid())
	c := r.dial(uid)

	h := r.call(c, `{"op":"hello"}`)
	wantType(t, h, "hello")
	if a := h["access"].(map[string]any); a["trash"] != "yes" || a["tcc"] != "unknown" {
		t.Errorf("the probe on the fake machine: %v", a)
	}

	raw, events, err := c.Call([]byte(`{"id":"s1","op":"scan","modules":["cleanup"]}`))
	if err != nil {
		t.Fatal(err)
	}
	done := parse(t, raw)
	wantType(t, done, "scan_done")
	session := done["session"].(string)
	if len(session) != 32 || done["items"].(float64) != 2 {
		t.Fatalf("scan_done %v", done)
	}
	ids := map[string]string{}
	for _, ev := range events {
		m := parse(t, ev)
		if m["type"] == "item" {
			ids[m["path"].(string)] = m["item"].(string)
			if len(m["item"].(string)) > MaxIDLen || !idText(m["item"].(string)) || m["preselected"] != false {
				t.Errorf("item %v", m)
			}
		}
	}
	if len(ids) != 2 {
		t.Fatalf("items %v", ids)
	}
	// Another user id has no person here.
	other := r.dial(uid + 1)
	wantErr(t, r.call(other, `{"op":"plan","session":"`+session+`","items":["x"]}`), CodeNoPerson)

	items := fmt.Sprintf(`["%s","%s"]`, ids["/Library/Caches/com.example.a"], ids["/Library/Caches/single"])
	pr := r.call(c, `{"op":"plan","session":"`+session+`","items":`+items+`}`)
	wantType(t, pr, "plan_ready")
	if pr["items"].(float64) != 2 || len(pr["dry"].([]any)) != 2 || len(pr["digest"].(string)) != 64 || len(pr["refused"].([]any)) != 0 {
		t.Fatalf("plan_ready %v", pr)
	}
	for _, acc := range pr["accepted"].([]any) {
		if rs := acc.(map[string]any)["restore"].(map[string]any); rs["available"] != true {
			t.Errorf("restore facts %v", rs)
		}
	}
	planID, digest := pr["plan"].(string), pr["digest"].(string)
	if _, err := os.Stat(a); err != nil {
		t.Fatal("the plan moved something")
	}

	// A real run without the digest, or with another one: nothing moves, and
	// the handler does not spend the plan.
	wantErr(t, r.call(c, `{"op":"execute","plan":"`+planID+`","dry_run":false,"confirm":"`+strings.Repeat("0", 64)+`"}`), CodeConfirmMismatch)
	wantErr(t, r.call(c, `{"op":"execute","plan":"`+planID+`","dry_run":false}`), CodeConfirmMismatch)
	if _, err := os.Stat(a); err != nil {
		t.Fatal("a refused run moved something")
	}
	// A dry run takes the plan: the plan is used once.
	rawDry, dryEvents, err := c.Call([]byte(`{"op":"execute","plan":"` + planID + `","dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	wantType(t, parse(t, rawDry), "run_done")
	if len(dryEvents) != 2 {
		t.Fatalf("dry run events %d", len(dryEvents))
	}
	for _, ev := range dryEvents {
		if m := parse(t, ev); m["type"] != "result" || m["dry_run"] != true {
			t.Errorf("dry event %v", m)
		} else if _, has := m["record"]; has {
			t.Errorf("a dry run result carries a record: %v", m)
		}
	}
	wantErr(t, r.call(c, `{"op":"execute","plan":"`+planID+`","dry_run":false,"confirm":"`+digest+`"}`), CodeUnknownPlan)

	pr = r.call(c, `{"op":"plan","session":"`+session+`","items":`+items+`}`)
	planID, digest = pr["plan"].(string), pr["digest"].(string)
	raw, events, err = c.Call([]byte(`{"op":"execute","plan":"` + planID + `","dry_run":false,"confirm":"` + digest + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	run := parse(t, raw)
	wantType(t, run, "run_done")
	if run["trashed"].(float64) != 2 || run["failed"].(float64) != 0 || len(events) != 2 {
		t.Fatalf("run_done %v events %d", run, len(events))
	}
	for _, p := range []string{a, b} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s is still in its place", p)
		}
	}
	// Each moved item's result carries the id of its move in root's log; the
	// list of moves has the same ids.
	eventRecords := map[string]string{}
	for _, ev := range events {
		m := parse(t, ev)
		rec, _ := m["record"].(string)
		if m["state"] != "trashed" || len(rec) != 32 {
			t.Errorf("result event %v", m)
		}
		eventRecords[m["path"].(string)] = rec
	}
	if _, err := os.Lstat(filepath.Join(r.sys, "Users/person/.Trash/single")); err != nil {
		t.Errorf("not in the Trash: %v", err)
	}

	// The moves, and a restore of one of them.
	mv := r.call(c, `{"op":"moves"}`)
	wantType(t, mv, "moves")
	var rec string
	listed := map[string]string{}
	for _, row := range mv["moves"].([]any) {
		m := row.(map[string]any)
		listed[m["path"].(string)] = m["record"].(string)
		if m["path"] == "/Library/Caches/com.example.a" && m["can_restore"] == true {
			rec = m["record"].(string)
		}
	}
	if rec == "" {
		t.Fatalf("moves %v", mv)
	}
	for path, id := range eventRecords {
		if listed[path] != id {
			t.Errorf("%s: result record %q, moves lists %q", path, id, listed[path])
		}
	}
	if len(eventRecords) != 2 {
		t.Errorf("records %v", eventRecords)
	}
	wantErr(t, r.call(c, `{"op":"restore","record":"`+rec+`","dry_run":false}`), CodeConfirmMismatch)
	wantType(t, r.call(c, `{"op":"restore","record":"`+rec+`","dry_run":true}`), "restore_done")
	if _, err := os.Lstat(a); err == nil {
		t.Fatal("a dry restore put the file back")
	}
	rd := r.call(c, `{"op":"restore","record":"`+rec+`","dry_run":false,"confirm":"`+rec+`"}`)
	wantType(t, rd, "restore_done")
	if rd["state"] != "done" {
		t.Errorf("restore %v", rd)
	}
	if got, err := os.ReadFile(a); err != nil || string(got) != "aaaa" {
		t.Errorf("restored %q %v", got, err)
	}
}

// A person that is not an administrator reaches nothing of the real engine
// either; the engine's own check (a second guard) says the same.
func TestTheRealEngineRefusesAStandardUserToo(t *testing.T) {
	r := newRealEnv(t)
	r.file("Library/Caches/x/f", "x")
	c := r.dial(uint32(os.Getuid()))
	wantType(t, r.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	// Remove the helper's own check: the engine still says no.
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	wantErr(t, r.call(c, `{"op":"scan","modules":["cleanup"]}`), CodeNotAdmin)
	h := r.call(c, `{"op":"hello"}`)
	if h["person"].(map[string]any)["admin"] != false {
		t.Errorf("hello %v", h)
	}
}

func TestAnUnknownModuleIsAnErrorNotACrash(t *testing.T) {
	r := newRealEnv(t)
	c := r.dial(uint32(os.Getuid()))
	m := r.call(c, `{"op":"scan","modules":["nope"]}`)
	if m["type"] != "error" {
		t.Errorf("an unknown module: %v", m)
	}
	// And the helper is free again.
	wantType(t, r.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
}
