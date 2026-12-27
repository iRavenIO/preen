package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const askOne = `{"id":5,"name":"App","bundle_id":"com.example.app","team":"ABCDE12345","host":"example.com","address":"192.0.2.1","port":443,"direction":"in","country":"DE","country_name":"Germany","can_always":true,"seconds_left":42}`

func asksReply(strict bool, asks ...string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"type":"fw_asks","strict":%v,"asks":[%s]}`, strict, strings.Join(asks, ",")))
}

// askCall sends one request and gives the call it becomes.
func askCall(t *testing.T, c *client, line, op string) event {
	t.Helper()
	c.send(line)
	return nextCall(t, c, op)
}

const asksLine = `{"type":"fw_asks","request_id":"q"}`

func TestFwAsksRelaysAndChecks(t *testing.T) {
	c, _ := fwServer(t)
	call := askCall(t, c, asksLine, "fw_asks")
	if got := keysOf(call); fmt.Sprint(got) != "[call op request_id type]" {
		t.Errorf("call %v", call)
	}
	fwAnswer(c, call, asksReply(true, askOne))
	e := c.next()
	asks, _ := e["asks"].([]any)
	if e.str("type") != "fw_asks" || e["strict"] != true || len(asks) != 1 {
		t.Fatalf("%v", e)
	}
	if a := asks[0].(map[string]any); a["id"] != float64(5) || a["direction"] != "in" || a["country_name"] != "Germany" || a["seconds_left"] != float64(42) || a["can_always"] != true {
		t.Errorf("%v", a)
	}
	c.finish()
}

func TestFwAsksRefusesAHostileReply(t *testing.T) {
	change := func(old, new string) string { return strings.Replace(askOne, old, new, 1) }
	bad := map[string]json.RawMessage{
		"direction":          asksReply(true, change(`"direction":"in"`, `"direction":"both"`)),
		"direction mark":     asksReply(true, change(`"name":"App"`, `"name":"A\u202ep"`)),
		"control in host":    asksReply(true, change(`example.com"`, `a\nb"`)),
		"long name":          asksReply(true, change(`"name":"App"`, `"name":"`+strings.Repeat("a", 256)+`"`)),
		"no name":            asksReply(true, change(`"name":"App"`, `"name":""`)),
		"bundle":             asksReply(true, change(`com.example.app`, `com example`)),
		"team":               asksReply(true, change(`ABCDE12345`, `abc`)),
		"address":            asksReply(true, change(`192.0.2.1`, `not-one`)),
		"zone":               asksReply(true, change(`192.0.2.1`, `fe80::1%en0`)),
		"port":               asksReply(true, change(`443`, `70000`)),
		"country":            asksReply(true, change(`"DE"`, `"Deu"`)),
		"always without one": asksReply(true, change(`"team":"ABCDE12345",`, ``)),
		"seconds":            asksReply(true, change(`42`, `61`)),
		"id 0":               asksReply(true, change(`"id":5`, `"id":0`)),
		"id twice":           asksReply(true, askOne, askOne),
		"newest first":       asksReply(true, askOne, change(`"id":5`, `"id":4`)),
		"strict off":         asksReply(false, askOne),
		"extra field":        asksReply(true, change(`"id":5`, `"id":5,"path":"/x"`)),
		"no asks":            json.RawMessage(`{"type":"fw_asks","strict":true}`),
		"no strict":          json.RawMessage(`{"type":"fw_asks","asks":[]}`),
	}
	many := make([]string, 257)
	for i := range many {
		many[i] = change(`"id":5`, fmt.Sprintf(`"id":%d`, i+1))
	}
	bad["257"] = asksReply(true, many...)
	for name, reply := range bad {
		t.Run(name, func(t *testing.T) {
			c, _ := fwServer(t)
			call := askCall(t, c, asksLine, "fw_asks")
			fwAnswer(c, call, reply)
			for {
				e := c.next()
				if e.str("request_id") != "q" {
					continue
				}
				if e.str("type") != "error" || e.str("code") != codeFwFailed {
					t.Errorf("%v", e)
				}
				break
			}
			c.finish()
		})
	}
}

// The window asks twice a second: no helper and an older one are no error.
func TestFwAsksWithoutAHelperThatKnowsIt(t *testing.T) {
	wantNone := func(t *testing.T, e event) {
		t.Helper()
		if asks, ok := e["asks"].([]any); e.str("type") != "fw_asks" || e["strict"] != false || !ok || len(asks) != 0 {
			t.Errorf("%v", e)
		}
	}
	t.Run("none", func(t *testing.T) {
		s := testServer(&fakeEngine{store: openStore(t)})
		c := start(t, s)
		c.hello()
		c.send(asksLine)
		wantNone(t, c.next())
		c.send(`{"type":"fw_answer","request_id":"a","question":5,"answer":"allow"}`)
		if e := c.next(); e.str("code") != codeFwNoHelper {
			t.Errorf("%v", e)
		}
		c.send(`{"type":"fw_strict","request_id":"s","on":true}`)
		if e := c.next(); e.str("code") != codeFwNoHelper {
			t.Errorf("%v", e)
		}
		c.finish()
	})
	for name, m := range map[string]map[string]any{
		"old":         {"error": "bad-request", "message": helperUnknownOp},
		"no filter":   {"error": "unsupported", "message": "x"},
		"helper gone": {"error": "no-helper", "message": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := fwServer(t)
			answer := func(line, op string) event {
				call := askCall(t, c, line, op)
				r := map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call")}
				for k, v := range m {
					r[k] = v
				}
				c.sendRelay(r)
				return c.next()
			}
			wantNone(t, answer(asksLine, "fw_asks"))
			if e := answer(`{"type":"fw_answer","request_id":"a","question":5,"answer":"allow"}`, "fw_answer"); e.str("code") != codeFwNoHelper {
				t.Errorf("%v", e)
			}
			if e := answer(`{"type":"fw_strict","request_id":"s","on":false}`, "fw_strict"); e.str("code") != codeFwNoHelper {
				t.Errorf("%v", e)
			}
			c.finish()
		})
	}
}

func TestFwAnswerAndStrictRelay(t *testing.T) {
	c, _ := fwServer(t)
	line := `{"type":"fw_answer","request_id":"a","question":5,"answer":"block"}`
	call := askCall(t, c, line, "fw_answer")
	if got := keysOf(call); fmt.Sprint(got) != "[answer call op question request_id type]" || call["question"] != float64(5) || call["answer"] != "block" {
		t.Errorf("call %v", call)
	}
	fwAnswer(c, call, json.RawMessage(`{"type":"ok"}`))
	if e := c.next(); e.str("type") != "fw_answered" || e["question"] != float64(5) {
		t.Errorf("%v", e)
	}
	for _, code := range []string{"gone", "not-at-screen"} {
		call = askCall(t, c, line, "fw_answer")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "error": code, "message": "x"})
		if e := c.next(); e.str("code") != code || e.str("message") == "x" {
			t.Errorf("%v", e)
		}
	}
	call = askCall(t, c, `{"type":"fw_strict","request_id":"s","on":true}`, "fw_strict")
	if call["on"] != true {
		t.Errorf("call %v", call)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "error": "filter-off", "message": "x"})
	if e := c.next(); e.str("code") != "filter-off" || e.str("message") != fwFilterOffText {
		t.Errorf("%v", e)
	}
	// strict is passed on, and left out for a helper that does not say it.
	for _, want := range []any{true, false, nil} {
		reply := fwReply()
		if want != nil {
			reply = json.RawMessage(strings.Replace(string(reply), `"enabled":true,`, fmt.Sprintf(`"enabled":true,"strict":%v,`, want), 1))
		}
		call = askCall(t, c, `{"type":"fw_strict","request_id":"s","on":false}`, "fw_strict")
		fwAnswer(c, call, reply)
		e := fwStateOf(t, c, "s")
		if got, ok := e["strict"]; got != want || ok != (want != nil) {
			t.Errorf("strict %v, want %v", got, want)
		}
	}
	c.finish()
}

func TestFwQuestionsRefuseBadRequests(t *testing.T) {
	c, _ := fwServer(t)
	for _, line := range []string{`"type":"fw_asks","question":1`, `"type":"fw_asks","on":true`,
		`"type":"fw_answer","answer":"allow"`, `"type":"fw_answer","question":0,"answer":"allow"`,
		`"type":"fw_answer","question":1,"answer":"always"`, `"type":"fw_answer","question":1,"answer":"allow","rule_id":"x"`,
		`"type":"fw_strict"`, `"type":"fw_strict","on":true,"question":1`, `"type":"fw_list","answer":"allow"`} {
		c.send(`{` + line + `,"request_id":"b"}`)
		if e := c.next(); e.str("type") != "error" || e.str("code") != codeBadRequest {
			t.Errorf("%s: %v", line, e)
		}
	}
	c.finish()
}
