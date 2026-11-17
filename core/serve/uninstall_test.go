//go:build preentest

package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/engine"
)

// A real engine offers the two new capabilities, and a stand-in that cannot
// quit apps or read permissions offers neither.
func TestHelloOffersTheUninstallCapabilitiesOfTheEngine(t *testing.T) {
	var sim *engine.UninstallSim
	runGolden(t, "uninstall/hello", uninstallMac(t, macOptions{}, &sim))

	s := testServer(&fakeEngine{store: openStore(t)})
	c := start(t, s)
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	for _, x := range caps {
		if x == "quit-to-uninstall" || x == "permissions" {
			t.Errorf("a stand-in engine offers %v", x)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// Every request the new protocol adds needs hello first, like all others.
func TestUninstallRequestsNeedHello(t *testing.T) {
	for _, line := range []string{
		`{"type":"quit_decision","request_id":"1","plan":"p","app_key":"k","decision":"skip"}`,
		`{"type":"permissions","request_id":"1"}`,
		`{"type":"permissions_reset","request_id":"1","snapshot":"s","app":"a","services":["x"],"dry_run":true}`,
	} {
		c := start(t, testServer(&fakeEngine{store: openStore(t)}))
		c.send(line)
		if e := c.next(); e.str("code") != codeHelloRequired {
			t.Errorf("%s: %v", line, e)
		}
		c.finish()
	}
}

// A stand-in that cannot read permissions refuses their requests in words.
func TestPermissionsRequestsOfAnEngineThatCannotRead(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	c.next()
	for _, line := range []string{
		`{"type":"permissions","request_id":"2"}`,
		`{"type":"permissions_reset","request_id":"3","snapshot":"s","app":"a","services":["x"],"dry_run":true}`,
		`{"type":"quit_decision","request_id":"4","plan":"p","app_key":"k","decision":"skip"}`,
	} {
		c.send(line)
		if e := c.next(); e.str("code") != codeBadRequest {
			t.Errorf("%s: %v", line, e)
		}
	}
	c.finish()
}

// No body of the uninstall flow has a field for the arguments or the
// environment of a job, a process id, or what a privacy database holds beyond
// a service name, a bundle id and a state.
func TestNoSecretFieldInTheUninstallBodies(t *testing.T) {
	banned := map[string]bool{"arg": true, "args": true, "argv": true, "arguments": true, "env": true, "environment": true, "pid": true,
		"pids": true, "csreq": true, "indirect": true, "token": true, "secret": true, "password": true, "plist": true, "command": true}
	bodies := []any{quitBody{}, jobBody{}, refusedBody{}, settingsBody{}, resetBody{}, leftBody{}, quitRunEvent{}, jobReportBody{},
		quitPendingEvent{}, settingsDoneEvent{}, resetReportBody{}, quitDecisionEvent{}, permissionsEvent{}, sourceBody{},
		permAppBody{}, permRowBody{}, serviceGroupBody{}, permissionsResetDoneEvent{}, resetItemBody{}}
	for _, b := range bodies {
		typ := reflect.TypeOf(b)
		for i := 0; i < typ.NumField(); i++ {
			name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			for _, part := range strings.Split(name, "_") {
				if banned[part] {
					t.Errorf("%s has the field %q", typ.Name(), name)
				}
			}
		}
	}
}

// The rows of the permissions events hold only the fields listed, and a path
// client is cut to its file name.
func TestPermissionRowsHoldOnlyTheListedFields(t *testing.T) {
	allowed := map[string]bool{"id": true, "source": true, "service": true, "plain": true, "group": true, "role": true, "target": true,
		"state": true, "client": true, "client_kind": true, "section": true, "app_key": true, "app": true, "app_id": true,
		"match": true, "why": true, "changed": true, "remove": true, "pane": true, "detail": true,
		"service_key": true, "tool": true, "db": true, "read_by": true, "remove_why": true}
	for _, name := range []string{"permissions", "permissions-unreadable", "permissions-reset", "permissions-errors"} {
		b, err := os.ReadFile(filepath.Join("testdata", "uninstall", name+".out.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var ev struct {
				Type string           `json:"type"`
				Rows []map[string]any `json:"rows"`
			}
			if json.Unmarshal([]byte(line), &ev) != nil || ev.Type != "permissions" {
				continue
			}
			for _, row := range ev.Rows {
				for k := range row {
					if !allowed[k] {
						t.Errorf("%s: a row has the field %q", name, k)
					}
				}
				if row["client_kind"] == "path" && strings.Contains(row["client"].(string), "/") {
					t.Errorf("%s: a path client is shown whole: %v", name, row["client"])
				}
			}
		}
	}
}

// Nothing of the streams or of the log carries what a job runs with. The fake
// Mac's jobs have the token of the startup simulation in their environment and
// arguments (they never reach the engine's bodies, which have no field for it).
func TestStreamsCarryNoJobArgumentsOrEnvironment(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("testdata", "uninstall"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join("testdata", "uninstall", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{engine.SimSecret, "ProgramArguments", "EnvironmentVariables", "\"arguments\"", "\"environment\""} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s holds %q", e.Name(), bad)
			}
		}
	}
}
