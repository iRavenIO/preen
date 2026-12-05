package serve

import (
	"fmt"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/firewall"
)

func TestFwChangeUntilShapeCheckedBeforeRelay(t *testing.T) {
	const until = 1900000600
	cases := []struct{ rule, want string }{
		{`{"action":"allow","kind":"domain","value":"example.org","direction":"both","until":-1}`, "The end time is not valid."},
		{`{"action":"block","kind":"domain","value":"example.org","direction":"out","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"block","kind":"ip","value":"93.184.216.34","direction":"out","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"host","value":"a.example.org","direction":"out","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"range","value":"93.184.216.0/24","direction":"out","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"country","value":"SE","direction":"both","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"city","value":"SE/Stockholm","direction":"both","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"port","value":"tcp 443","direction":"out","until":1900000600}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"domain","value":"example.org","direction":"out","until":1900000600,"app":{"bundle_id":"com.example.a","name":"A"}}`, firewall.TextUntilShape},
		{`{"action":"allow","kind":"domain","value":"example.org","direction":"out","until":"soon"}`, ""},
		{`{"action":"allow","kind":"domain","value":"example.org","direction":"out","until":1.5}`, ""},
	}
	c, _ := fwServer(t)
	for i, tc := range cases {
		id := fmt.Sprintf("b%d", i)
		c.send(`{"type":"fw_change","request_id":"` + id + `","change":"add","rule":` + tc.rule + `}`)
		e := c.expectError(id, codeBadRequest)
		if tc.want != "" && e.str("message") != tc.want {
			t.Errorf("%s: message %q, want %q", tc.rule, e.str("message"), tc.want)
		}
	}
	// Nothing was relayed.
	c.noMore()
	// A good one carries its end time to the helper, which checks the clock.
	c.send(fmt.Sprintf(`{"type":"fw_change","request_id":"g1","change":"add","rule":{"action":"allow","kind":"ip","value":"93.184.216.34","direction":"both","until":%d}}`, until))
	call := nextCall(t, c, "fw_change")
	rule, _ := call["rule"].(map[string]any)
	if rule["until"] != float64(until) || rule["kind"] != "ip" || rule["action"] != "allow" {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwReply())
	fwStateOf(t, c, "g1")
	c.finish()
}

func TestFwStateCarriesUntil(t *testing.T) {
	timed := `{"id":"00000000000000bb","action":"allow","kind":"domain","value":"example.org","direction":"both","until":1900000600,"enforced":true,"reason":"Allows the addresses seen so far."}`
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwReply(timed, fwRuleA))
	e := fwStateOf(t, c, "f1")
	rules := e["rules"].([]any)
	if r := rules[0].(map[string]any); r["until"] != float64(1900000600) {
		t.Fatalf("rule = %v", r)
	}
	// A rule with no end time has no until.
	if r := rules[1].(map[string]any); r["until"] != nil {
		t.Fatalf("rule = %v", r)
	}
	// A helper reply with an end time the firewall never keeps is refused.
	for i, bad := range []string{
		strings.Replace(timed, `"allow"`, `"block"`, 1),
		strings.Replace(timed, `1900000600`, `-3`, 1),
		strings.Replace(timed, `"domain"`, `"country"`, 1),
	} {
		id := fmt.Sprintf("x%d", i)
		c.send(`{"type":"fw_list","request_id":"` + id + `"}`)
		fwAnswer(c, nextCall(t, c, "fw_list"), fwReply(bad))
		if e := fwEndOf(t, c, id); e.str("type") != "error" {
			t.Fatalf("%s: %v", bad, e)
		}
	}
	c.finish()
}
