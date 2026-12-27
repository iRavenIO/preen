//go:build preentest

package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

const (
	plugBoth   = "/Library/Audio/Plug-Ins/HAL/Both.driver"
	plugPerson = "/Library/QuickLook/Person.qlgenerator"
	plugRoot   = "/Library/QuickLook/Root.qlgenerator"
	plugOpen   = "/Library/Internet Plug-Ins/Open.plugin"
	plugApple  = "/Library/Spotlight/Apple.mdimporter"
)

// plugServer is a server with the real engine of the person over a made home and
// a made system: one plug-in of the person, and two of /Library.
func plugServer(t *testing.T) *client {
	t.Helper()
	dir := func() string {
		d, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	home, sys := dir(), dir()
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, p := range []string{filepath.Join(home, "Library/QuickLook/Home.qlgenerator"),
		filepath.Join(sys, plugBoth), filepath.Join(sys, plugPerson), filepath.Join(sys, plugOpen),
		filepath.Join(sys, plugApple)} {
		if err := os.MkdirAll(filepath.Join(p, "Contents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "Contents/binary"), []byte(strings.Repeat("x", 9000)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sys, plugApple, "Contents/Info.plist"), []byte(`<?xml version="1.0"?><plist version="1.0">`+
		`<dict><key>CFBundleIdentifier</key><string>com.apple.pretender</string></dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(sys, "Library/Internet Plug-Ins"), 0o777); err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	c := start(t, newServer(eng, "test", nil, nil))
	c.hello()
	return c
}

func plugRow(item, path, kind string, size int) string {
	b, _ := json.Marshal(map[string]any{"type": "item", "session": "R1", "item": item, "path": path,
		"rule": "extensions.plugins", "module": "extensions", "group": "plug-ins", "title": "Plug-ins", "risk": "review",
		"size": size, "nominal_size": size, "preselected": false, "label": "L " + item, "kind": kind, "version": "7",
		"identifier": "com.x." + item, "developer": "Dev (T)"})
	return string(b)
}

// plugScan reads a whole scan: its rows by path, and the group of the plug-ins.
func plugScan(t *testing.T, evs []event, rows map[string][]event) (event, map[string]any) {
	t.Helper()
	var done event
	for _, e := range evs {
		switch e.str("type") {
		case "item":
			it := e["item"].(map[string]any)
			rows[it["path"].(string)] = append(rows[it["path"].(string)], event(it))
		case "scan_done":
			done = e
		}
	}
	for _, g := range done["groups"].([]any) {
		if m := g.(map[string]any); m["id"] == "plug-ins" {
			return done, m
		}
	}
	t.Fatal("no group of plug-ins", done)
	return nil, nil
}

func TestPluginsOfTheSystemAreShownAndCountedOnce(t *testing.T) {
	c := plugServer(t)
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"scan","request_id":"s","modules":["extensions"]}`)
	rows := map[string][]event{}
	var call event
	var before []event
	for call == nil {
		e := c.next()
		if e.str("type") == "root_call" {
			call = e
		} else {
			before = append(before, e)
		}
	}
	for i, line := range []string{plugRow("h1", plugBoth, "audio-driver", 1000), plugRow("h2", plugRoot, "quick-look", 2000),
		strings.Replace(plugRow("h3", plugApple, "spotlight-importer", 500), `"preselected":false`,
			`"preselected":false,"blocked":"not-allowed","blocked_by":"From the helper."`, 1)} {
		c.sendRelay(map[string]any{"type": "root_event", "request_id": "e" + string(rune('0'+i)), "call": call.str("call"), "event": json.RawMessage(line)})
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call.str("call"),
		"reply": json.RawMessage(`{"type":"scan_done","session":"R1","items":2,"bytes":3000,"notes":[]}`)})
	done, group := plugScan(t, append(before, c.until("scan_done")...), rows)

	var homeSize, personSize float64
	for path, got := range rows {
		if len(got) != 1 {
			t.Errorf("%s shown %d times", path, len(got))
		}
		switch {
		case strings.HasSuffix(path, "Home.qlgenerator"):
			homeSize = got[0]["size_on_disk"].(float64)
		case path == plugPerson:
			personSize = got[0]["size_on_disk"].(float64)
			if got[0]["needs_helper"] != true {
				t.Error("the person's row does not say that it needs the helper", got[0])
			}
		}
	}
	if len(rows[plugOpen]) != 1 || rows[plugOpen][0]["blocked_by"] != "A folder above it can be written by everybody." ||
		rows[plugOpen][0]["needs_helper"] == true {
		t.Errorf("open folder: %v", rows[plugOpen])
	}
	if len(rows[plugApple]) != 1 || rows[plugApple][0]["blocked_by"] != "From the helper." {
		t.Errorf("Apple's name: %v", rows[plugApple])
	}
	if len(rows) != 6 || homeSize == 0 || personSize == 0 {
		t.Fatalf("rows %v", rows)
	}
	if group["items"] != 4.0 || group["size"] != homeSize+personSize+3000 {
		t.Errorf("group %v, want 4 items of %v", group, homeSize+personSize+3000)
	}
	both := rows[plugBoth][0]
	for k, want := range map[string]any{"label": "L h1", "kind": "audio-driver", "version": "7", "identifier": "com.x.h1", "developer": "Dev (T)"} {
		if both[k] != want {
			t.Errorf("%s = %v", k, both[k])
		}
	}

	// The note of an audio driver comes with the plan.
	id := both["id"].(string)
	c.sendJSON(map[string]any{"type": "plan", "request_id": "p", "session": done.str("session"),
		"items": []string{id}, "confirmed": map[string]bool{id: true}})
	call = nextCall(t, c, "plan")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call.str("call"), "reply": json.RawMessage(
		`{"type":"plan_ready","plan":"Q1","items":1,"bytes":1000,"digest":"` + strings.Repeat("ab", 32) +
			`","expires":"2099-01-01T00:00:00Z","accepted":[{"item":"h1","path":"` + plugBoth + `","title":"Plug-ins","size":1000}],"refused":[],"dry":[{"item":"h1","path":"` +
			plugBoth + `","state":"trashed","bytes":1000,"dry_run":true}]}`)})
	ready := c.until("plan_ready")
	accepted := ready[len(ready)-1]["accepted"].([]any)
	if len(accepted) != 1 {
		t.Fatal(ready)
	}
	var notes []string
	for _, n := range accepted[0].(map[string]any)["notes"].([]any) {
		notes = append(notes, n.(string))
	}
	if !slices.Contains(notes, plan.NotePluginSound) {
		t.Error("notes", notes)
	}
}

func TestPluginsOfTheSystemWithoutAHelperSayThatItIsNeeded(t *testing.T) {
	c := plugServer(t)
	c.send(`{"type":"scan","request_id":"s","modules":["extensions"]}`)
	rows := map[string][]event{}
	_, group := plugScan(t, c.until("scan_done"), rows)
	if rows[plugApple][0]["blocked_by"] != scanner.BlockedWordsAppleName || rows[plugOpen][0]["blocked_by"] == "" {
		t.Errorf("reasons %v %v", rows[plugApple], rows[plugOpen])
	}
	// The two that can never be removed are not counted.
	if len(rows) != 5 || group["items"] != 3.0 {
		t.Fatalf("rows %v, group %v", rows, group)
	}
	for _, p := range []string{plugBoth, plugPerson} {
		if len(rows[p]) != 1 || rows[p][0]["needs_helper"] != true {
			t.Errorf("%s: %v", p, rows[p])
		}
	}
}

func TestPluginsOfAnotherUserAreNotedOnce(t *testing.T) {
	notes := func() *scanDoneEvent {
		return &scanDoneEvent{Notes: []noteBody{{Rule: "extensions.plugins", Reason: scanner.ReasonOtherUser}, {Reason: scanner.ReasonOtherUser}}}
	}
	d := notes()
	dropDoubleOthers(d, &rootScan{mods: []string{scanner.ExtensionsModule}}, true)
	if len(d.Notes) != 1 || d.Notes[0].Rule != "" {
		t.Error(d.Notes)
	}
	for _, ok := range []bool{false, true} {
		d = notes()
		dropDoubleOthers(d, nil, ok)
		if len(d.Notes) != 2 {
			t.Error(d.Notes)
		}
	}
}
