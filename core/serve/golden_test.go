//go:build preentest

package serve

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/paths"
)

var update = flag.Bool("update", false, "rewrite the expected event streams in testdata")

// The golden tests run recorded request streams against the real engine on a
// fake home. A stream is testdata/<name>.in.jsonl, one request per line. Lines
// starting with # and blank lines are skipped. These placeholders are
// replaced before a request is sent:
//
//	$HOME       the fake home folder
//	$SESSION    the session of the latest scan_done
//	$PLAN       the plan of the latest plan_ready
//	$ITEM[n]    the nth item of the latest scan, in path order
//	$SNAP       the snapshot of the latest memory, startup or permissions event
//	$APP[n]     the app key the events read so far called $APP[n]
//
// Events are read after each request until its last event arrives. The same
// placeholders replace ids and paths in the events before they are compared
// with testdata/<name>.out.jsonl, and sizes and dates become $SIZE and $DATE.
// Progress events are left out: how many there are depends on timing.
// Two keys are for the harness and are never sent. "$until" on a request names
// the event type to read up to, instead of the request's own last event, so that
// a run that waits for the person (quit_pending) can be answered by the next
// line. A line with only "$wait" sends nothing and reads up to the named event,
// for the rest of such a run.
// Run with -update to write the expected files.

func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// lastEvent says which event ends the answer to a request of the given type.
// An error event ends any answer.
var lastEvent = map[string]string{
	"hello": "hello", "scan": "scan_done", "plan": "plan_ready",
	"execute": "run_done", "ignore": "ignore", "roots": "roots", "status": "status",
	"memory": "memory", "quit": "quit_done", "free": "free_done",
	"startup": "startup", "startup_change": "startup_done",
	"quit_decision": "quit_decision", "permissions": "permissions", "permissions_reset": "permissions_reset_done",
}

type golden struct {
	t      *testing.T
	c      *client
	home   string
	sess   string
	plan   string
	snap   string
	items  []string // ids in path order
	groups []string // ids of duplicate groups, by the path of their first item
	// looseSizes hides the nominal size of an item, for streams whose items are
	// files that hold the path of the fake home.
	looseSizes bool
	// rev maps ids back to placeholders.
	rev map[string]string
	// appKeys numbers the app keys in the order the normaliser meets them.
	appKeys map[string]string
}

func (g *golden) subst(line string) string {
	r := strings.NewReplacer("$HOME", g.home, "$SESSION", g.sess, "$PLAN", g.plan, "$SNAP", g.snap)
	line = r.Replace(line)
	// $APP[n] is the app key that the normaliser has called so, in the events
	// read so far.
	line = regexp.MustCompile(`\$APP\[(\d+)\]`).ReplaceAllStringFunc(line, func(m string) string {
		for raw, name := range g.appKeys {
			if name == m {
				return raw
			}
		}
		g.t.Fatalf("%s: no app key has been seen under that name", m)
		return m
	})
	line = regexp.MustCompile(`\$GROUP\[(\d+)\]`).ReplaceAllStringFunc(line, func(m string) string {
		var n int
		fmt.Sscanf(m, "$GROUP[%d]", &n)
		if n >= len(g.groups) {
			g.t.Fatalf("%s: the scan has only %d duplicate groups", m, len(g.groups))
		}
		return g.groups[n]
	})
	return regexp.MustCompile(`\$ITEM\[(\d+)\]`).ReplaceAllStringFunc(line, func(m string) string {
		var n int
		fmt.Sscanf(m, "$ITEM[%d]", &n)
		if n >= len(g.items) {
			g.t.Fatalf("%s: the scan has only %d items", m, len(g.items))
		}
		return g.items[n]
	})
}

func (g *golden) norm(v any) any {
	switch x := v.(type) {
	case string:
		if p, ok := g.rev[x]; ok {
			return p
		}
		x = g.path(x)
		// An app key inside a sentence is written as the name the events gave it.
		for raw, name := range g.appKeys {
			if len(raw) >= 8 {
				x = strings.ReplaceAll(x, raw, name)
			}
		}
		return x
	case []any:
		for i := range x {
			x[i] = g.norm(x[i])
		}
		return x
	case map[string]any:
		for k, e := range x {
			switch k {
			case "item_id":
				// The id of a node follows the path and the inode.
				if id, ok := e.(string); ok && strings.HasPrefix(id, scanner.SizeIDPrefix) {
					x[k] = "$NODE"
					continue
				}
			case "nominal_size":
				// The size of a launch agent plist follows the length of the path of
				// the fake home, which varies from run to run.
				if g.looseSizes {
					if f, ok := e.(float64); ok && f > 0 {
						x[k] = "$SIZE"
						continue
					}
				}
			case "size_on_disk", "bytes", "freed_bytes", "trashed_bytes", "size", "selected_size", "unused_size", "unknown_size", "other_size", "step_bytes", "frees", "on_disk":
				if f, ok := e.(float64); ok && f > 0 {
					x[k] = "$SIZE"
					continue
				}
			case "expires_in_seconds":
				if f, ok := e.(float64); ok && f > 0 {
					x[k] = "$SECONDS"
					continue
				}
			case "last_used", "taken", "started", "ended", "at", "last_opened", "added", "modified":
				if e != nil {
					x[k] = "$DATE"
					continue
				}
			// The numbers of a picture's file and the id of a shot are new in every
			// run.
			case "file_id":
				x[k] = "$FILE_ID"
				continue
			case "shot":
				x[k] = "$SHOT"
				continue
			case "app_key":
				if key, ok := e.(string); ok {
					x[k] = g.appKey(key)
					continue
				}
			case "app_keys":
				if keys, ok := e.([]any); ok {
					for i, key := range keys {
						if ks, ok := key.(string); ok {
							keys[i] = g.appKey(ks)
						}
					}
					continue
				}
			}
			x[k] = g.norm(e)
		}
		return x
	}
	return v
}

// path writes the fake home as $HOME, the fake system root as $SYS and the
// user id in a launchd domain as $UID.
func (g *golden) path(s string) string {
	s = strings.ReplaceAll(s, g.home, "$HOME")
	if goldenSystemRoot != "" {
		s = strings.ReplaceAll(s, goldenSystemRoot, "$SYS")
	}
	if goldenUID != "" {
		s = strings.ReplaceAll(s, "gui/"+goldenUID, "gui/$UID")
	}
	return s
}

// appKey gives an app key a stable name: $APP[n], numbered by first meeting.
func (g *golden) appKey(key string) string {
	if g.appKeys == nil {
		g.appKeys = map[string]string{}
	}
	if n, ok := g.appKeys[key]; ok {
		return n
	}
	n := fmt.Sprintf("$APP[%d]", len(g.appKeys))
	g.appKeys[key] = n
	return n
}

// learn records the ids of a finished scan or plan so later requests and the
// normaliser can use them.
func (g *golden) learn(evs []event) {
	type it struct{ path, id string }
	var items []it
	dupOf := map[string]string{}
	for _, e := range evs {
		switch e.str("type") {
		case "item":
			b := e["item"].(map[string]any)
			if gid, ok := b["dup_group"].(string); ok {
				dupOf[b["id"].(string)] = gid
			}
			items = append(items, it{b["path"].(string), b["id"].(string)})
		case "scan_done":
			g.sess = e.str("session")
			g.rev[g.sess] = "$SESSION"
			// An Overview also took a startup list and a memory reading.
			if ov, ok := e["overview"].(map[string]any); ok {
				if st, ok := ov["startup"].(map[string]any); ok {
					if id, ok := st["snapshot"].(string); ok && id != "" {
						g.snap = id
						g.rev[id] = "$SNAP"
					}
				}
				if sum, ok := ov["summary"].(map[string]any); ok {
					if m, ok := sum["memory"].(map[string]any); ok {
						if id, ok := m["snapshot"].(string); ok && id != "" {
							g.rev[id] = "$MEMSNAP"
						}
					}
				}
			}
		case "plan_ready":
			g.plan = e.str("plan")
			g.rev[g.plan] = "$PLAN"
		case "memory", "startup", "permissions":
			g.snap = e.str("snapshot")
			g.rev[g.snap] = "$SNAP"
		}
	}
	if len(items) == 0 {
		return
	}
	sort.Slice(items, func(i, j int) bool { return g.path(items[i].path) < g.path(items[j].path) })
	// The ids of duplicate groups change with every scan: $GROUP[n] numbers them
	// by the path of their first item.
	g.groups = nil
	for _, x := range items {
		if gid := dupOf[x.id]; gid != "" && g.rev[gid] == "" {
			g.rev[gid] = fmt.Sprintf("$GROUP[%d]", len(g.groups))
			g.groups = append(g.groups, gid)
		}
	}
	g.items = nil
	for i, x := range items {
		g.items = append(g.items, x.id)
		g.rev[x.id] = fmt.Sprintf("$ITEM[%d]", i)
	}
}

// runGolden plays testdata/<name>.in.jsonl and compares the events.
func runGolden(t *testing.T, name string, setup func(home string)) string {
	t.Helper()
	home := fakeHome(t)
	if setup != nil {
		setup(home)
	}
	// The engine measures a real run: 1000 bytes before, 2000 after.
	var reads int
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) {
		reads++
		return int64(reads) * 1000, nil
	}))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(eng, "test", nil, nil)
	s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
	s.volume = func(string) (int64, int64, int64, error) { return 9000, 1000, 2000, nil }
	c := start(t, s)
	g := &golden{t: t, c: c, home: home, rev: map[string]string{}, looseSizes: strings.HasPrefix(name, "uninstall/job")}

	f, err := os.Open(filepath.Join("testdata", name+".in.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = g.subst(line)
		var req struct {
			Type  string `json:"type"`
			Until string `json:"$until"`
			Wait  string `json:"$wait"`
		}
		json.Unmarshal([]byte(line), &req) // a line that does not parse is answered with an error
		stop := lastEvent[req.Type]
		switch {
		case req.Wait != "":
			stop = req.Wait
		default:
			if req.Until != "" {
				stop = req.Until
				var raw map[string]json.RawMessage
				if json.Unmarshal([]byte(line), &raw) == nil && raw != nil {
					delete(raw, "$until")
					if b, err := json.Marshal(raw); err == nil {
						line = string(b)
					}
				}
			}
			c.send(line)
		}
		var evs []event
		for {
			e := c.next()
			evs = append(evs, e)
			if e.str("type") == "error" && req.Wait == "" || (stop != "" && e.str("type") == stop) {
				break
			}
		}
		g.learn(evs)
		// Items come in the order the walk found them; sort them by path.
		var slots []int
		var its []event
		for i, e := range evs {
			if e.str("type") == "item" {
				slots = append(slots, i)
				its = append(its, e)
			}
		}
		sort.SliceStable(its, func(i, j int) bool {
			return g.path(its[i]["item"].(map[string]any)["path"].(string)) < g.path(its[j]["item"].(map[string]any)["path"].(string))
		})
		for k, i := range slots {
			evs[i] = its[k]
		}
		for _, e := range evs {
			if e.str("type") == "progress" {
				continue
			}
			b, err := json.Marshal(g.norm(map[string]any(e)))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, string(b))
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	// Nothing may be left over, apart from progress events of a scan.
	for _, e := range c.rest() {
		if e.str("type") != "progress" {
			t.Errorf("event nobody asked for: %v", e)
		}
	}

	outPath := filepath.Join("testdata", name+".out.jsonl")
	text := strings.Join(got, "\n") + "\n"
	if *update {
		if err := os.WriteFile(outPath, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return home
	}
	want, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if text != string(want) {
		wl, gl := strings.Split(string(want), "\n"), strings.Split(text, "\n")
		for i := 0; i < len(wl) || i < len(gl); i++ {
			var w, g string
			if i < len(wl) {
				w = wl[i]
			}
			if i < len(gl) {
				g = gl[i]
			}
			if w != g {
				t.Errorf("line %d differs\n got: %s\nwant: %s", i+1, g, w)
			}
		}
	}
	return home
}

func logsTree(home string) {
	for _, n := range []string{"a.log", "b.log"} {
		p := filepath.Join(home, "Library/Logs", n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("log "+n), 0o644)
	}
	p := filepath.Join(home, "Documents/keep.txt")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("keep"), 0o644)
}

func TestGoldenDryRunRemovesNothing(t *testing.T) {
	home := runGolden(t, "dryrun", logsTree)
	for _, rel := range []string{"Library/Logs/a.log", "Library/Logs/b.log", "Documents/keep.txt"} {
		if !exists(filepath.Join(home, rel)) {
			t.Errorf("%s is gone after a dry run", rel)
		}
	}
}

func TestGoldenRealRun(t *testing.T) {
	home := runGolden(t, "run", logsTree)
	for _, rel := range []string{"Library/Logs/a.log", "Library/Logs/b.log"} {
		if exists(filepath.Join(home, rel)) {
			t.Errorf("%s remains after a real run", rel)
		}
	}
	if !exists(filepath.Join(home, "Documents/keep.txt")) {
		t.Error("an unplanned file was removed")
	}
}

func TestGoldenPlanUsedOnce(t *testing.T) {
	home := runGolden(t, "once", logsTree)
	if exists(filepath.Join(home, "Library/Logs/a.log")) {
		t.Error("the run did not remove a.log")
	}
}

func TestGoldenIgnore(t *testing.T) {
	home := runGolden(t, "ignore", logsTree)
	if !exists(filepath.Join(home, "Library/Logs/a.log")) {
		t.Error("an ignored item was removed")
	}
	if exists(filepath.Join(home, "Library/Logs/b.log")) {
		t.Error("b.log was not removed")
	}
}

func backupTree(home string) {
	p := filepath.Join(home, "Library/Application Support/MobileSync/Backup/device1/Manifest.db")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("backup"), 0o644)
}

func TestGoldenNeverAutoNeedsConfirmation(t *testing.T) {
	home := runGolden(t, "neverauto", backupTree)
	if exists(filepath.Join(home, "Library/Application Support/MobileSync/Backup/device1")) {
		t.Error("the confirmed backup was not moved")
	}
	if !exists(filepath.Join(home, ".Trash/device1/Manifest.db")) {
		t.Error("the backup is not in the Trash")
	}
}

func busyTree(home string) {
	for _, rel := range []string{"Library/Caches/com.example.tool/f", "Library/Logs/a.log"} {
		p := filepath.Join(home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("data"), 0o644)
	}
}

// An item whose app runs is listed, marked blocked, left out of the
// preselected ones and refused by the plan.
func TestGoldenBlockedItem(t *testing.T) {
	defer engine.SetRunningForTest(map[string]string{"com.example.tool": "Example Tool"})()
	home := runGolden(t, "blocked", busyTree)
	if !exists(filepath.Join(home, "Library/Caches/com.example.tool/f")) {
		t.Error("the item of a running app was removed")
	}
	if exists(filepath.Join(home, "Library/Logs/a.log")) {
		t.Error("a.log was not removed")
	}
}

func TestGoldenVersionMismatch(t *testing.T) { runGolden(t, "mismatch", logsTree) }

func TestGoldenErrors(t *testing.T) { runGolden(t, "errors", logsTree) }

// statusTree gives the fake home a readable TCC database and a Trash with one
// file. The mail and backup folders are left out.
func statusTree(home string) {
	for _, rel := range []string{"Library/Application Support/com.apple.TCC/TCC.db", ".Trash/old.txt"} {
		p := filepath.Join(home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
}

func TestGoldenStatus(t *testing.T) { runGolden(t, "status", statusTree) }
