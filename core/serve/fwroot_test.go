package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const fwRuleA = `{"id":"0123456789abcdef","action":"block","kind":"domain","value":"example.org","direction":"out","note":"ads","enforced":true}`

const (
	fwListMalware  = `{"id":"malware","on":false,"available":false,"name":"","source":"","licence":"","domains":0,"version":0}`
	fwListTrackers = `{"id":"trackers","on":true,"available":true,"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":12345,"version":202612051200}`
)

func fwReply(rules ...string) json.RawMessage {
	return json.RawMessage(`{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[` + strings.Join(rules, ",") +
		`],"lists":[` + fwListMalware + `,` + fwListTrackers + `],"cut":false,"truncated":false}`)
}

// fwServer is a server with the helper ready.
func fwServer(t *testing.T) (*client, *server) {
	t.Helper()
	return readyRelay(t, &fakeEngine{store: openStore(t)})
}

// fwStateOf waits for the fw_state answer of id.
func fwStateOf(t *testing.T, c *client, id string) event {
	t.Helper()
	for {
		e := c.next()
		if e.str("type") == "fw_state" && e.str("request_id") == id {
			return e
		}
		if e.str("type") == "error" && e.str("request_id") != id {
			continue
		}
		t.Fatalf("got %v while waiting for the fw_state of %s", e, id)
	}
}

func fwAnswer(c *client, call event, reply json.RawMessage) {
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "reply": reply})
}

func TestFwListRelaysAndAnswers(t *testing.T) {
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	call := nextCall(t, c, "fw_list")
	if got := keysOf(call); fmt.Sprint(got) != "[call op request_id type]" {
		t.Errorf("the call carries more than the op: %v", call)
	}
	fwAnswer(c, call, fwReply(fwRuleA))
	e := fwStateOf(t, c, "f1")
	rules := e["rules"].([]any)
	lists := e["lists"].([]any)
	if e["enabled"] != true || e["engine"] != "pf" || e["active"] != true || len(rules) != 1 || len(lists) != 2 {
		t.Fatalf("fw_state = %v", e)
	}
	r := rules[0].(map[string]any)
	if r["id"] != "0123456789abcdef" || r["value"] != "example.org" || r["enforced"] != true || r["note"] != "ads" {
		t.Errorf("rule = %v", r)
	}
	tr := lists[1].(map[string]any)
	if tr["id"] != "trackers" || tr["available"] != true || tr["name"] != "Trackers and ads" || tr["source"] != "Example hosts" ||
		tr["licence"] != "MIT" || tr["domains"] != float64(12345) || tr["version"] != float64(202612051200) {
		t.Errorf("list = %v", tr)
	}
	if m := lists[0].(map[string]any); m["available"] != false || m["name"] != "" || m["domains"] != float64(0) {
		t.Errorf("list = %v", m)
	}
	c.finish()
}

func TestFwListGivesEmptyListsNotNull(t *testing.T) {
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	call := nextCall(t, c, "fw_list")
	fwAnswer(c, call, json.RawMessage(`{"type":"fw_state","enabled":false,"engine":"pf","active":false,"rules":[],"lists":[],"cut":false,"truncated":false}`))
	e := fwStateOf(t, c, "f1")
	if fmt.Sprint(e["rules"]) != "[]" || fmt.Sprint(e["lists"]) != "[]" {
		t.Errorf("fw_state = %v", e)
	}
	c.finish()
}

func TestFwChangeSendsTheNormalizedRule(t *testing.T) {
	c, _ := fwServer(t)
	c.send(`{"type":"fw_change","request_id":"f1","change":"add","rule":{"action":"block","kind":"domain","value":"Example.ORG","direction":"out"}}`)
	call := nextCall(t, c, "fw_change")
	rule, _ := call["rule"].(map[string]any)
	if call["change"] != "add" || rule["value"] != "example.org" || rule["id"] != "" || call["rule_id"] != nil {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwReply(fwRuleA))
	fwStateOf(t, c, "f1")

	c.send(`{"type":"fw_change","request_id":"f2","change":"remove","rule_id":"0123456789abcdef"}`)
	call = nextCall(t, c, "fw_change")
	if call["change"] != "remove" || call["rule_id"] != "0123456789abcdef" || call["rule"] != nil {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwReply())
	fwStateOf(t, c, "f2")
	c.finish()
}

func TestFwChangeRefusesBadRequests(t *testing.T) {
	rule := `"rule":{"action":"block","kind":"domain","value":"example.org","direction":"out"}`
	cases := []struct{ line, want string }{
		{`"type":"fw_change","change":"rename"`, "change is add, replace or remove"},
		{`"type":"fw_change","change":"add"`, "a rule is missing"},
		{`"type":"fw_change","change":"replace"`, "a rule is missing"},
		{`"type":"fw_change","change":"add","rule":{"id":"0123456789abcdef","action":"block","kind":"domain","value":"example.org","direction":"out"}`, "a new rule has no id"},
		{`"type":"fw_change","change":"remove"`, "a rule id is missing"},
		{`"type":"fw_change","change":"add","rule":{"action":"block","kind":"domain","value":"not a name","direction":"out"}`, ""},
		{`"type":"fw_change","change":"add","rule":{"action":"drop","kind":"domain","value":"example.org","direction":"out"}`, "the action is not block or allow"},
		{`"type":"fw_change","change":"add","rule_id":"0123456789abcdef",` + rule, fwNotHereText},
		{`"type":"fw_change","change":"remove","rule_id":"0123456789abcdef",` + rule, fwNotHereText},
		{`"type":"fw_change","change":"add","on":true,` + rule, fwNotHereText},
		{`"type":"fw_enable"`, "on is missing"},
		{`"type":"fw_enable","on":true,` + rule, fwNotHereText},
		{`"type":"fw_lists","on":true`, "a list and on are needed"},
		{`"type":"fw_lists","list":"trackers"`, "a list and on are needed"},
		{`"type":"fw_lists","list":"trackers","on":true,"change":"add"`, fwNotHereText},
		{`"type":"fw_list","on":true`, fwNotHereText},
	}
	c, _ := fwServer(t)
	for i, tc := range cases {
		id := fmt.Sprintf("b%d", i)
		c.send(`{"request_id":"` + id + `",` + tc.line + `}`)
		e := c.expectError(id, codeBadRequest)
		if tc.want != "" && e.str("message") != tc.want {
			t.Errorf("%s: message %q, want %q", tc.line, e.str("message"), tc.want)
		}
		if strings.HasPrefix(e.str("message"), "firewall: ") {
			t.Errorf("%s: message keeps the prefix: %q", tc.line, e.str("message"))
		}
	}
	// Nothing was relayed.
	c.noMore()
	c.finish()
}

func TestFwEnableAndListsSendOn(t *testing.T) {
	c, _ := fwServer(t)
	c.send(`{"type":"fw_enable","request_id":"f1","on":false}`)
	call := nextCall(t, c, "fw_enable")
	if call["on"] != false || fmt.Sprint(keysOf(call)) != "[call on op request_id type]" {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwReply())
	fwStateOf(t, c, "f1")
	c.send(`{"type":"fw_lists","request_id":"f2","list":"trackers","on":true}`)
	call = nextCall(t, c, "fw_lists")
	if call["on"] != true || call["list"] != "trackers" {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwReply())
	fwStateOf(t, c, "f2")
	c.finish()
}

func TestFwNoHelperSaysSo(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.hello()
	for _, line := range []string{`"type":"fw_list"`, `"type":"fw_enable","on":true`} {
		c.send(`{"request_id":"n",` + line + `}`)
		e := c.expectError("n", codeFwNoHelper)
		if e.str("message") != fwNoHelperText {
			t.Errorf("message = %q", e.str("message"))
		}
	}
	c.noMore()
	c.finish()
}

func TestFwBusyAndFailedCodes(t *testing.T) {
	cases := []struct{ code, msg, want, words string }{
		{"busy", "", codeBusy, fwBusyText},
		{"no-helper", "", codeFwNoHelper, fwNoHelperText},
		{"unsupported", "the firewall is not available", codeFwNoHelper, fwNoHelperText},
		{"bad-request", "the same rule already exists", codeBadRequest, "the same rule already exists"},
		{"failed", "the firewall rules could not be saved", codeFwFailed, fwFailedText + "the helper said: the firewall rules could not be saved"},
	}
	c, _ := fwServer(t)
	for i, tc := range cases {
		id := fmt.Sprintf("f%d", i)
		c.send(`{"type":"fw_enable","request_id":"` + id + `","on":true}`)
		call := nextCall(t, c, "fw_enable")
		c.sendJSON(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "error": tc.code, "message": tc.msg})
		e := c.expectError(id, tc.want)
		if e.str("message") != tc.words {
			t.Errorf("%s: message %q, want %q", tc.code, e.str("message"), tc.words)
		}
	}
	// A reply that fails its check.
	c.send(`{"type":"fw_list","request_id":"g"}`)
	call := nextCall(t, c, "fw_list")
	fwAnswer(c, call, json.RawMessage(`{"type":"fw_state","enabled":true,"engine":"ne","active":true,"rules":[],"lists":[],"cut":false,"truncated":false}`))
	c.expectError("rr", codeBadReply)
	e := c.expectError("g", codeFwFailed)
	if e.str("message") != fwFailedText+reasonText(rcBadReply, "") {
		t.Errorf("message = %q", e.str("message"))
	}
	c.finish()
}

func TestFwStateCheckRefuses(t *testing.T) {
	head := `{"type":"fw_state","enabled":true,"active":true,"cut":false,"truncated":false,`
	lists := `"lists":[{"id":"trackers","on":true}]`
	many := make([]string, 2001)
	for i := range many {
		many[i] = fmt.Sprintf(`{"id":"%016x","action":"block","kind":"ip","value":"203.0.113.7","direction":"out","enforced":true}`, i)
	}
	cases := map[string]string{
		"wrong engine":   head + `"engine":"ne","rules":[],` + lists + `}`,
		"null rules":     head + `"engine":"pf","rules":null,` + lists + `}`,
		"null lists":     head + `"engine":"pf","rules":[],"lists":null}`,
		"unknown kind":   head + `"engine":"pf","rules":[{"id":"0123456789abcdef","action":"block","kind":"asn","value":"1","direction":"out","enforced":false}],` + lists + `}`,
		"not normalized": head + `"engine":"pf","rules":[{"id":"0123456789abcdef","action":"block","kind":"domain","value":"Example.ORG","direction":"out","enforced":false}],` + lists + `}`,
		"twice one id":   head + `"engine":"pf","rules":[` + fwRuleA + `,` + strings.Replace(fwRuleA, "example.org", "example.net", 1) + `],` + lists + `}`,
		"unknown list":   head + `"engine":"pf","rules":[],"lists":[{"id":"ads","on":true}]}`,
		"list twice":     head + `"engine":"pf","rules":[],"lists":[{"id":"trackers","on":true},{"id":"trackers","on":false}]}`,
		"control note":   head + `"engine":"pf","rules":[` + strings.Replace(fwRuleA, `"ads"`, `"a\u0007d"`, 1) + `],` + lists + `}`,
		"over 2000":      head + `"engine":"pf","rules":[` + strings.Join(many, ",") + `],` + lists + `}`,
		"error control":  head + `"engine":"pf","rules":[],` + lists + `,"error":"a\nb"}`,
	}
	for name, raw := range cases {
		if _, err := decodeHelper([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	good := head + `"engine":"pf","rules":[` + fwRuleA + `],` + lists + `}`
	if _, err := decodeHelper([]byte(good)); err != nil {
		t.Errorf("a good reply was refused: %v", err)
	}
}

func TestFwChangeIsNotCancelledAtTheHelper(t *testing.T) {
	c, s := fwServer(t)
	s.relay.shortWait = 50 * time.Millisecond
	c.send(`{"type":"fw_enable","request_id":"f1","on":true}`)
	call := nextCall(t, c, "fw_enable")
	c.send(`{"type":"cancel","request_id":"k","target":"f1"}`)
	// No cancel goes to the helper, and the short limit does not end the call.
	time.Sleep(150 * time.Millisecond)
	c.noMore()
	fwAnswer(c, call, fwReply())
	fwStateOf(t, c, "f1")

	// fw_list follows a cancel: the cancel is relayed.
	s.relay.shortWait = time.Second
	c.send(`{"type":"fw_list","request_id":"f2"}`)
	call = nextCall(t, c, "fw_list")
	c.send(`{"type":"cancel","request_id":"k2","target":"f2"}`)
	cancel := nextCall(t, c, "cancel")
	if cancel["request"] != call.str("call") {
		t.Errorf("the cancel names %v", cancel["request"])
	}
	c.sendJSON(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "error": "cancelled"})
	c.expectError("f2", codeCancelled)
	c.finish()
}

func TestHelloNamesFirewall(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	found := false
	for _, v := range caps {
		if v == "firewall" {
			found = true
		}
	}
	if !found {
		t.Errorf("capabilities = %v, want firewall", caps)
	}
	c.finish()
}

func TestFwStateListCheck(t *testing.T) {
	head := `{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"cut":false,"truncated":false,"lists":[`
	entry := func(fields string) string {
		return head + `{"id":"trackers","on":true,` + fields + `}]}`
	}
	data := `"available":true,"name":"Trackers","source":"Example hosts","licence":"MIT",`
	long := strings.Repeat("é", 201)
	cases := map[string]string{
		"domains below 0":         entry(data + `"domains":-1,"version":1`),
		"domains over 300000":     entry(data + `"domains":300001,"version":1`),
		"version below 0":         entry(data + `"domains":1,"version":-1`),
		"name over 200":           entry(`"available":true,"name":"` + long + `","source":"s","licence":"l","domains":1,"version":1`),
		"source over 200":         entry(`"available":true,"name":"n","source":"` + long + `","licence":"l","domains":1,"version":1`),
		"licence over 200":        entry(`"available":true,"name":"n","source":"s","licence":"` + long + `","domains":1,"version":1`),
		"name control":            entry(`"available":true,"name":"a\u0007b","source":"s","licence":"l","domains":1,"version":1`),
		"source control":          entry(`"available":true,"name":"n","source":"a\nb","licence":"l","domains":1,"version":1`),
		"licence control":         entry(`"available":true,"name":"n","source":"s","licence":"a\tb","domains":1,"version":1`),
		"unavailable with name":   entry(`"available":false,"name":"n","source":"","licence":"","domains":0,"version":0`),
		"unavailable with source": entry(`"available":false,"name":"","source":"s","licence":"","domains":0,"version":0`),
		"unavailable licence":     entry(`"available":false,"name":"","source":"","licence":"l","domains":0,"version":0`),
		"unavailable domains":     entry(`"available":false,"name":"","source":"","licence":"","domains":3,"version":0`),
		"unavailable version":     entry(`"available":false,"name":"","source":"","licence":"","domains":0,"version":4`),
	}
	for name, raw := range cases {
		if _, err := decodeHelper([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	at200 := strings.Repeat("é", 200)
	goods := map[string]string{
		"with data":    entry(data + `"domains":300000,"version":202612051200`),
		"200 chars":    entry(`"available":true,"name":"` + at200 + `","source":"` + at200 + `","licence":"` + at200 + `","domains":0,"version":0`),
		"without data": entry(`"available":false,"name":"","source":"","licence":"","domains":0,"version":0`),
	}
	for name, raw := range goods {
		if _, err := decodeHelper([]byte(raw)); err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
	}
}

func TestEmptyHelperAnswerWithListsOnIsNotReady(t *testing.T) {
	head := `{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"cut":false,"truncated":false,"lists":[`
	for name, l := range map[string]string{
		"builtin":  `{"id":"trackers","on":true,"available":true,"name":"","source":"","licence":"","domains":0,"version":0}`,
		"own list": `{"id":"u-0123456789ab","on":true,"available":true,"name":"","source":"","licence":"","domains":0,"version":0,"category":"custom","action":"block","builtin":false,"default":true}`,
	} {
		if _, err := decodeHelper([]byte(head + l + `]}`)); err == nil || !strings.Contains(err.Error(), "not ready") {
			t.Errorf("%s: an empty answer with the list on was accepted: %v", name, err)
		}
	}
}

func TestEmptyAnswerWithNoListsOnIsFine(t *testing.T) {
	head := `{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"cut":false,"truncated":false,"lists":[`
	for name, l := range map[string]string{
		"off":     `{"id":"trackers","on":false,"available":true,"name":"","source":"","licence":"","domains":0,"version":0}`,
		"no data": `{"id":"trackers","on":true,"available":false,"name":"","source":"","licence":"","domains":0,"version":0}`,
	} {
		if _, err := decodeHelper([]byte(head + l + `]}`)); err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
	}
	if _, err := decodeHelper([]byte(head + `]}`)); err != nil {
		t.Errorf("no lists: refused: %v", err)
	}
}

func TestNetTextRefusesBidiAndSeparators(t *testing.T) {
	for _, r := range []rune{0x202E, 0x2066, 0x2028, 0x2029, 0x200B, 0xFEFF, 0x061C, 0xE000} {
		if err := netText("name", "a"+string(r)+"b", 100); err == nil {
			t.Errorf("U+%04X accepted", r)
		}
	}
	if err := netText("name", "b\u00fccher", 100); err != nil {
		t.Errorf("plain text refused: %v", err)
	}
}

// The filter object goes on to the window; a state the engine does not know is
// refused, and an older helper sends none.
func TestFwFilterIsCheckedAndHandedOn(t *testing.T) {
	const head = `{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"lists":[],"cut":false,"truncated":false`
	for extra, good := range map[string]bool{
		``: true,
		`,"filter":{"connected":true,"state":"on","rules":true}`:       true,
		`,"filter":{"connected":true,"state":"maybe","rules":true}`:    false,
		`,"filter":{"connected":true,"state":"on","rules":true,"x":1}`: false,
	} {
		m, err := decodeHelper([]byte(head + extra + `}`))
		if (err == nil) != good {
			t.Errorf("%s: %v", extra, err)
			continue
		}
		if !good {
			continue
		}
		b, err := json.Marshal((&server{}).fwStateEvent("1", m.v.(*hwFwState)))
		if err != nil || strings.Contains(string(b), `"filter":{"connected":true,"state":"on","rules":true}`) != (extra != "") {
			t.Errorf("%s: %s %v", extra, b, err)
		}
	}
}
