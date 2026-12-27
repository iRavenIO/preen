package helper

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/firewall"
)

const hex32 = "0123456789abcdef0123456789abcdef"

func j(format string, a ...any) []byte { return []byte(fmt.Sprintf(format, a...)) }

func TestDecodeGoodRequests(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want Request
	}{
		{"hello", `{"op":"hello"}`, Request{Op: "hello"}},
		{"hello with an id", `{"id":"r1","op":"hello"}`, Request{ID: "r1", Op: "hello"}},
		{"scan", `{"op":"scan","modules":["cleanup","applications"]}`, Request{Op: "scan", Modules: []string{"cleanup", "applications"}}},
		{"cancel session", `{"op":"cancel","session":"` + hex32 + `"}`, Request{Op: "cancel", Session: hex32}},
		{"cancel run", `{"op":"cancel","run":"` + hex32 + `"}`, Request{Op: "cancel", Run: hex32}},
		{"cancel request", `{"op":"cancel","request":"r7"}`, Request{Op: "cancel", Target: "r7"}},
		{"plan", `{"op":"plan","session":"s","items":["a","b"],"confirmed":{"a":true}}`,
			Request{Op: "plan", Session: "s", Items: []string{"a", "b"}, Confirmed: map[string]bool{"a": true}}},
		{"plan without confirmed", `{"op":"plan","session":"s","items":[]}`, Request{Op: "plan", Session: "s"}},
		{"execute dry", `{"op":"execute","plan":"p","dry_run":true}`, Request{Op: "execute", Plan: "p", DryRun: true}},
		{"execute real", `{"op":"execute","plan":"p","dry_run":false,"confirm":"abc"}`, Request{Op: "execute", Plan: "p", Confirm: "abc"}},
		{"startup", `{"op":"startup"}`, Request{Op: "startup"}},
		{"startup change", `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true}`,
			Request{Op: "startup_change", Snapshot: "s", Row: "r", Action: "disable", DryRun: true}},
		{"startup change real", `{"op":"startup_change","snapshot":"RS1","row":"d1","action":"remove","dry_run":false,"confirm":"RS1/d1"}`,
			Request{Op: "startup_change", Snapshot: "RS1", Row: "d1", Action: "remove", Confirm: "RS1/d1"}},
		{"startup change enable with an id", `{"id":"x1","op":"startup_change","snapshot":"s","row":"r","action":"enable","dry_run":true}`,
			Request{ID: "x1", Op: "startup_change", Snapshot: "s", Row: "r", Action: "enable", DryRun: true}},
		{"restore", `{"op":"restore","record":"` + hex32 + `","dry_run":false,"confirm":"` + hex32 + `"}`,
			Request{Op: "restore", Record: hex32, Confirm: hex32}},
		{"finish", `{"op":"finish","record":"` + hex32 + `","dry_run":true}`, Request{Op: "finish", Record: hex32, DryRun: true}},
		{"moves", `{"op":"moves"}`, Request{Op: "moves"}},
		{"free", `{"op":"free"}`, Request{Op: "free"}},
		{"read", `{"op":"read","read":"privacy-system","apps":["com.example.app"]}`, Request{Op: "read", Read: "privacy-system", Apps: []string{"com.example.app"}}},
		{"exit", `{"op":"exit"}`, Request{Op: "exit"}},
	}
	for _, c := range cases {
		got, err := Decode([]byte(c.raw))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}

func TestDecodeRefusals(t *testing.T) {
	tooMany := make([]string, MaxIDs+1)
	for i := range tooMany {
		tooMany[i] = "a"
	}
	manyJSON, _ := json.Marshal(tooMany)
	exactly := make([]string, MaxIDs)
	for i := range exactly {
		exactly[i] = "a"
	}
	exactlyJSON, _ := json.Marshal(exactly)
	cases := map[string]string{
		"empty":                         ``,
		"not json":                      `hello`,
		"an array":                      `[]`,
		"a number":                      `1`,
		"no op":                         `{}`,
		"null op":                       `{"op":null}`,
		"op of the wrong type":          `{"op":1}`,
		"unknown op":                    `{"op":"shell"}`,
		"op in capitals":                `{"op":"HELLO"}`,
		"unknown field":                 `{"op":"hello","extra":1}`,
		"a field of another op":         `{"op":"hello","session":"s"}`,
		"a field of another op (2)":     `{"op":"scan","modules":["cleanup"],"plan":"p"}`,
		"duplicate key":                 `{"op":"hello","op":"exit"}`,
		"trailing data":                 `{"op":"hello"} {"op":"exit"}`,
		"trailing garbage":              `{"op":"hello"}x`,
		"missing modules":               `{"op":"scan"}`,
		"null modules":                  `{"op":"scan","modules":null}`,
		"empty modules":                 `{"op":"scan","modules":[]}`,
		"module with capitals":          `{"op":"scan","modules":["Cleanup"]}`,
		"module with a slash":           `{"op":"scan","modules":["a/b"]}`,
		"too many modules":              `{"op":"scan","modules":["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q"]}`,
		"modules of the wrong type":     `{"op":"scan","modules":"cleanup"}`,
		"missing items":                 `{"op":"plan","session":"s"}`,
		"too many items":                `{"op":"plan","session":"s","items":` + string(manyJSON) + `}`,
		"item with a space":             `{"op":"plan","session":"s","items":["a b"]}`,
		"item with a quote":             `{"op":"plan","session":"s","items":["a\"b"]}`,
		"empty item":                    `{"op":"plan","session":"s","items":[""]}`,
		"long item":                     `{"op":"plan","session":"s","items":["` + strings.Repeat("a", MaxIDLen+1) + `"]}`,
		"item with a NUL":               `{"op":"plan","session":"s","items":["a\u0000"]}`,
		"confirmed of the wrong type":   `{"op":"plan","session":"s","items":[],"confirmed":{"a":"yes"}}`,
		"confirmed too long a key":      `{"op":"plan","session":"s","items":[],"confirmed":{"` + strings.Repeat("a", MaxIDLen+1) + `":true}}`,
		"dry_run missing":               `{"op":"execute","plan":"p"}`,
		"dry_run null":                  `{"op":"execute","plan":"p","dry_run":null}`,
		"dry_run a string":              `{"op":"execute","plan":"p","dry_run":"true"}`,
		"long id":                       `{"id":"` + strings.Repeat("a", MaxIDLen+1) + `","op":"hello"}`,
		"id with a control character":   `{"id":"a\nb","op":"hello"}`,
		"cancel with nothing":           `{"op":"cancel"}`,
		"cancel with two":               `{"op":"cancel","session":"a","run":"b"}`,
		"empty session":                 `{"op":"cancel","session":""}`,
		"action unknown":                `{"op":"startup_change","snapshot":"s","row":"r","action":"load","dry_run":true}`,
		"read unknown":                  `{"op":"read","read":"files"}`,
		"action upper case":             `{"op":"startup_change","snapshot":"s","row":"r","action":"Disable","dry_run":true}`,
		"action empty":                  `{"op":"startup_change","snapshot":"s","row":"r","action":"","dry_run":true}`,
		"action restart":                `{"op":"startup_change","snapshot":"s","row":"r","action":"restart","dry_run":true}`,
		"action null":                   `{"op":"startup_change","snapshot":"s","row":"r","action":null,"dry_run":true}`,
		"startup change no snapshot":    `{"op":"startup_change","row":"r","action":"disable","dry_run":true}`,
		"startup change no row":         `{"op":"startup_change","snapshot":"s","action":"disable","dry_run":true}`,
		"startup change no action":      `{"op":"startup_change","snapshot":"s","row":"r","dry_run":true}`,
		"startup change no dry_run":     `{"op":"startup_change","snapshot":"s","row":"r","action":"disable"}`,
		"startup change dry_run null":   `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":null}`,
		"startup change a label":        `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true,"label":"com.a.b"}`,
		"startup change a path":         `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true,"plist":"/Library/x"}`,
		"startup change a domain":       `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true,"domain":"system"}`,
		"startup change a uid":          `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true,"uid":501}`,
		"startup change a record":       `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":true,"record":"r"}`,
		"startup change long snapshot":  `{"op":"startup_change","snapshot":"` + strings.Repeat("a", MaxIDLen+1) + `","row":"r","action":"disable","dry_run":true}`,
		"startup change long row":       `{"op":"startup_change","snapshot":"s","row":"` + strings.Repeat("a", MaxIDLen+1) + `","action":"disable","dry_run":true}`,
		"startup change snapshot NUL":   `{"op":"startup_change","snapshot":"s\u0000","row":"r","action":"disable","dry_run":true}`,
		"startup change row space":      `{"op":"startup_change","snapshot":"s","row":"r 1","action":"disable","dry_run":true}`,
		"startup change empty snapshot": `{"op":"startup_change","snapshot":"","row":"r","action":"disable","dry_run":true}`,
		"confirm too long":              `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":"` + strings.Repeat("a", 2*MaxIDLen+2) + `"}`,
		"confirm with a space":          `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":"s/r "}`,
		"confirm with a quote":          `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":"s\"/r"}`,
		"confirm NUL":                   `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":"s\u0000/r"}`,
		"confirm a number":              `{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":5}`,
		"startup with a snapshot":       `{"op":"startup","snapshot":"s"}`,
		"startup with a dry_run":        `{"op":"startup","dry_run":true}`,
		"startup with a modules list":   `{"op":"startup","modules":["cleanup"]}`,
		"startup with a path":           `{"op":"startup","path":"/Library/LaunchDaemons"}`,
		"startup with a domain":         `{"op":"startup","domain":"gui/501"}`,
		"startup with a confirm":        `{"op":"startup","confirm":"a"}`,
		"read missing":                  `{"op":"read"}`,
		"apps bad id":                   `{"op":"read","read":"privacy-system","apps":["a b"]}`,
		"apps too long":                 `{"op":"read","read":"privacy-system","apps":["` + strings.Repeat("a", MaxBundleID+1) + `"]}`,
		"a NUL byte":                    "{\"op\":\"hello\"}\x00",
		"invalid UTF-8":                 "{\"op\":\"hello\",\"id\":\"\xff\"}",
		"an unterminated object":        `{"op":"hello"`,
		"null for the whole message":    `null`,
	}
	for name, raw := range cases {
		_, err := Decode([]byte(raw))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if err.Code != CodeBadRequest {
			t.Errorf("%s: code %s", name, err.Code)
		}
	}
	// The boundary itself is allowed.
	if _, err := Decode([]byte(`{"op":"plan","session":"s","items":` + string(exactlyJSON) + `}`)); err != nil {
		t.Errorf("exactly %d ids: %v", MaxIDs, err)
	}
	// A message over 64 KiB is refused without being read.
	big := `{"op":"hello","id":"` + strings.Repeat("a", MaxMessage) + `"}`
	if _, err := Decode([]byte(big)); err == nil || err.Code != CodeBadRequest {
		t.Errorf("an oversize message: %v", err)
	}
	// Item ids may not push a message over the limit either: 2,000 ids of 64
	// bytes is over 128 KiB.
	ids := make([]string, MaxIDs)
	for i := range ids {
		ids[i] = strings.Repeat("b", MaxIDLen)
	}
	b, _ := json.Marshal(ids)
	if _, err := Decode([]byte(`{"op":"plan","session":"s","items":` + string(b) + `}`)); err == nil {
		t.Error("a message of 2,000 long ids is over the limit")
	}
}

// No request has a place for a path, a command, an argument list, a user id, a
// pid, a home, a log place or an environment: there is no such
// field in the decoder, and each such name is refused on every op.
func TestNoFieldCarriesAPathOrCommand(t *testing.T) {
	rt := reflect.TypeOf(wire{})
	banned := []string{"path", "paths", "command", "cmd", "args", "argv", "arguments", "uid", "user", "pid", "home", "log", "env", "environment", "exec", "shell", "file", "folder", "dir"}
	for i := 0; i < rt.NumField(); i++ {
		tag := strings.Split(rt.Field(i).Tag.Get("json"), ",")[0]
		for _, b := range banned {
			if tag == b || strings.Contains(tag, "path") || strings.Contains(tag, "command") {
				t.Errorf("the request has a field %q", tag)
			}
		}
	}
	for _, inner := range []reflect.Type{reflect.TypeOf(CutProc{}), reflect.TypeOf(CutLabel{})} {
		for i := range inner.NumField() {
			tag := strings.Split(inner.Field(i).Tag.Get("json"), ",")[0]
			if slices.Contains(banned, tag) && !(tag == "pid" && inner == reflect.TypeOf(CutProc{})) {
				t.Errorf("%s has a field %q", inner.Name(), tag)
			}
		}
	}
	for _, op := range Ops() {
		for _, name := range banned {
			raw := fmt.Sprintf(`{"op":%q,%q:"/etc/passwd"}`, op, name)
			if _, err := Decode([]byte(raw)); err == nil {
				t.Errorf("%s accepted a field %q", op, name)
			}
		}
	}
}

func TestOpsAreTheKnownOnes(t *testing.T) {
	want := []string{"agent_events", "agent_follow", "btm_reset", "cancel", "data_abort", "data_begin", "data_end", "data_part", "execute", "exit", "finish", "free", "fw_answer", "fw_asks", "fw_category", "fw_change", "fw_enable", "fw_list", "fw_list_add", "fw_list_names", "fw_list_remove", "fw_lists", "fw_log", "fw_rule_set", "fw_strict", "hello", "maintenance_run", "monitor_forget", "monitor_found", "monitor_keep", "monitor_session", "monitor_status", "monitor_unkeep", "moves", "net_cut", "net_cuts", "net_history", "net_history_clear", "net_history_record", "net_live", "net_snapshot", "net_uncut", "plan", "protect_execute", "protect_plan", "protect_quarantine", "protect_restore", "protect_scan", "read", "restore", "scan", "snapshots_delete", "startup", "startup_change", "wifi_forget"}
	if got := Ops(); !reflect.DeepEqual(got, want) {
		t.Errorf("ops %v", got)
	}
}

// FuzzDecode: whatever the bytes, Decode does not panic, and what it accepts
// holds every bound and is stable.
func FuzzDecode(f *testing.F) {
	seeds := []string{
		`{"op":"hello"}`, `{"op":"scan","modules":["cleanup"]}`, `{"op":"plan","session":"s","items":["a"],"confirmed":{"a":true}}`,
		`{"op":"execute","plan":"p","dry_run":false,"confirm":"c"}`, `{"op":"cancel","request":"r"}`, `{"op":"hello","op":"exit"}`,
		`{"op":"read","read":"privacy-system","apps":["a.b"]}`, `{"op":"hello"}{"op":"exit"}`, `[]`, `null`, ``, `{"op":"\u0000"}`,
		`{"op":"startup_change","snapshot":"s","row":"r","action":"enable","dry_run":true}`, `{"op":"restore","record":"r","dry_run":true}`,
		`{"op":"net_cut","procs":[{"pid":2,"start":1}],"label":{"agent":"a","session":"b"}}`, `{"op":"net_cuts"}`,
		`{"op":"startup"}`, `{"id":"s1","op":"startup"}`, `{"op":"startup","snapshot":"s"}`,
		`{"op":"startup_change","snapshot":"RS0123456789abcdef","row":"d1","action":"remove","dry_run":false,"confirm":"RS0123456789abcdef/d1"}`,
		`{"op":"startup_change","snapshot":"s","row":"r","action":"disable","dry_run":false,"confirm":""}`,
		`{"op":"startup_change","snapshot":"s","row":"a1","action":"Disable","dry_run":true}`,
		`{"op":"startup_change","snapshot":"s","row":"r","action":"remove","dry_run":true,"label":"x","plist":"/p","uid":0}`,
		`{"op":"startup_change","snapshot":"s","row":"r","action":"remove","dry_run":false,"confirm":"s\u0000/r"}`,
		`{"op":"startup_change","snapshot":"s","snapshot":"t","row":"r","action":"remove","dry_run":true}`,
		"{\"op\":\"hello\",\"id\":\"\xff\"}", `{"id":"a\u0000","op":"hello"}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := Decode(raw)
		if err != nil {
			if err.Code != CodeBadRequest || err.Message == "" {
				t.Fatalf("an error with code %q and message %q", err.Code, err.Message)
			}
			return
		}
		if len(raw) == 0 || len(raw) > MaxMessage {
			t.Fatalf("accepted %d bytes", len(raw))
		}
		if _, ok := specs[r.Op]; !ok {
			t.Fatalf("accepted op %q", r.Op)
		}
		if len(r.Items) > MaxIDs || len(r.Confirmed) > MaxIDs || len(r.Modules) > MaxModules || len(r.Apps) > MaxApps {
			t.Fatalf("a list is over its bound: %+v", r)
		}
		strs := []string{r.ID, r.Op, r.Session, r.Plan, r.Run, r.Target, r.Confirm, r.Record, r.Snapshot, r.Row, r.Action, r.Read}
		strs = append(strs, r.Items...)
		strs = append(strs, r.Modules...)
		strs = append(strs, r.Apps...)
		for k := range r.Confirmed {
			strs = append(strs, k)
		}
		for _, s := range strs {
			if len(s) > MaxString || strings.IndexByte(s, 0) >= 0 || !utf8.ValidString(s) {
				t.Fatalf("a bad string %q in %+v", s, r)
			}
		}
		again, err2 := Decode(raw)
		if err2 != nil || !reflect.DeepEqual(r, again) {
			t.Fatalf("not stable: %+v then %+v %v", r, again, err2)
		}
	})
}

func TestDecodeNamesOnlyOnNetSnapshot(t *testing.T) {
	r, e := Decode([]byte(`{"op":"net_snapshot","names":true}`))
	if e != nil || !r.Names {
		t.Fatalf("%+v %v", r, e)
	}
	if r, e := Decode([]byte(`{"op":"net_snapshot"}`)); e != nil || r.Names {
		t.Fatalf("%+v %v", r, e)
	}
	for _, op := range Ops() {
		if op == OpNetSnapshot {
			continue
		}
		if _, e := Decode([]byte(`{"op":"` + op + `","names":true}`)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s with names: %v", op, e)
		}
	}
	for _, raw := range []string{`{"op":"net_snapshot","names":"true"}`, `{"op":"net_snapshot","names":[]}`} {
		if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s: %v", raw, e)
		}
	}
}

func TestDecodeFirewallOps(t *testing.T) {
	const rid = "0123456789abcdef"
	cases := []struct {
		raw  string
		want Request
	}{
		{`{"op":"fw_list"}`, Request{Op: "fw_list"}},
		{`{"id":"f1","op":"fw_change","change":"add","rule":{"action":"block","kind":"domain","value":"example.com","direction":"out","app":{"bundle_id":"com.example.app","team_id":"ABCDE12345","name":"Example"},"note":"n"}}`,
			Request{ID: "f1", Op: "fw_change", Change: "add", Rule: &firewall.Rule{Action: "block", Kind: "domain", Value: "example.com", Direction: "out",
				App: &firewall.App{BundleID: "com.example.app", TeamID: "ABCDE12345", Name: "Example"}, Note: "n"}}},
		{`{"op":"fw_change","change":"replace","rule":{"id":"` + rid + `","action":"allow","kind":"ip","value":"203.0.113.7","direction":"in"}}`,
			Request{Op: "fw_change", Change: "replace", Rule: &firewall.Rule{ID: rid, Action: "allow", Kind: "ip", Value: "203.0.113.7", Direction: "in"}}},
		{`{"op":"fw_change","change":"remove","rule_id":"` + rid + `"}`, Request{Op: "fw_change", Change: "remove", RuleID: rid}},
		{`{"op":"fw_enable","on":true}`, Request{Op: "fw_enable", On: true}},
		{`{"op":"fw_enable","on":false}`, Request{Op: "fw_enable"}},
		{`{"op":"fw_lists","list":"trackers","on":true}`, Request{Op: "fw_lists", List: "trackers", On: true}},
	}
	for _, c := range cases {
		got, err := Decode([]byte(c.raw))
		if err != nil {
			t.Errorf("%s: %v", c.raw, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v want %+v", c.raw, got, c.want)
		}
	}
}

func TestDecodeFirewallRefusals(t *testing.T) {
	const rule = `{"action":"block","kind":"ip","value":"203.0.113.7","direction":"out"}`
	cases := []struct{ name, raw, msg string }{
		{"fw_change without change", `{"op":"fw_change","rule":` + rule + `}`, `the field "change" is missing`},
		{"an unknown change", `{"op":"fw_change","change":"move","rule":` + rule + `}`, "change is add, replace or remove"},
		{"add without rule", `{"op":"fw_change","change":"add"}`, `the field "rule" is missing`},
		{"add with a null rule", `{"op":"fw_change","change":"add","rule":null}`, `the field "rule" is missing`},
		{"add with rule_id", `{"op":"fw_change","change":"add","rule":` + rule + `,"rule_id":"0123456789abcdef"}`, `the field "rule_id" does not belong to add`},
		{"replace with rule_id", `{"op":"fw_change","change":"replace","rule":` + rule + `,"rule_id":"0123456789abcdef"}`, `the field "rule_id" does not belong to replace`},
		{"add with rule.id", `{"op":"fw_change","change":"add","rule":{"id":"0123456789abcdef","action":"block","kind":"ip","value":"203.0.113.7","direction":"out"}}`, "a new rule has no id"},
		{"remove with rule", `{"op":"fw_change","change":"remove","rule_id":"0123456789abcdef","rule":` + rule + `}`, `the field "rule" does not belong to remove`},
		{"remove without rule_id", `{"op":"fw_change","change":"remove"}`, `the field "rule_id" is missing`},
		{"rule with an unknown field", `{"op":"fw_change","change":"add","rule":{"action":"block","kind":"ip","value":"203.0.113.7","direction":"out","pf":"pass all"}}`, "rule is not a rule"},
		{"rule app with an unknown field", `{"op":"fw_change","change":"add","rule":{"action":"block","kind":"app","value":"","direction":"out","app":{"bundle_id":"a.b","name":"A","path":"/x"}}}`, "rule is not a rule"},
		{"rule that is a string", `{"op":"fw_change","change":"add","rule":"block all"}`, "rule is not a rule"},
		{"rule_id with a space", `{"op":"fw_change","change":"remove","rule_id":"a b"}`, "rule_id has a character"},
		{"fw_enable with on as a string", `{"op":"fw_enable","on":"true"}`, ""},
		{"fw_enable without on", `{"op":"fw_enable"}`, `the field "on" is missing`},
		{"fw_lists with list Trackers", `{"op":"fw_lists","list":"Trackers","on":true}`, "list is 1 to 32 lower-case letters"},
		{"fw_lists with a long list", `{"op":"fw_lists","list":"` + strings.Repeat("a", 33) + `","on":true}`, "list is 1 to 32 lower-case letters"},
		{"fw_lists without on", `{"op":"fw_lists","list":"trackers"}`, `the field "on" is missing`},
		{"on given to net_snapshot", `{"op":"net_snapshot","on":true}`, `the field "on" does not belong to net_snapshot`},
		{"rule given to fw_list", `{"op":"fw_list","rule":` + rule + `}`, `the field "rule" does not belong to fw_list`},
		{"list given to fw_enable", `{"op":"fw_enable","on":true,"list":"trackers"}`, `the field "list" does not belong to fw_enable`},
		{"change given to fw_lists", `{"op":"fw_lists","list":"trackers","on":true,"change":"add"}`, `the field "change" does not belong to fw_lists`},
	}
	for _, c := range cases {
		_, err := Decode([]byte(c.raw))
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if err.Code != CodeBadRequest || !strings.Contains(err.Message, c.msg) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
