package serve

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

const (
	fwListGeoKP = `{"id":"geo-kp","on":true,"available":true,"name":"North Korea","source":"","licence":"","domains":0,"version":0,` +
		`"category":"geography","action":"block","builtin":true,"default":true,"country":"KP"}`
	fwListGeoIR = `{"id":"geo-ir","on":true,"available":true,"name":"Iran","source":"","licence":"","domains":0,"version":0,` +
		`"category":"geography","action":"block","builtin":true,"default":true,"country":"IR"}`
	fwRuleOffCity = `{"id":"00000000000000aa","action":"block","kind":"city","value":"SE/Stockholm","direction":"both","off":true,"enforced":false}`
	geoCountryKP  = `{"kind":"country","code":"KP","name":"North Korea"}`
	geoCitySthlm  = `{"kind":"city","value":"SE/Stockholm","name":"Stockholm","country":"SE","lon":18.07,"lat":59.33}`
)

// fwStateGeo is an fw_state with the rules, the lists and geo_blocked given.
func fwStateGeo(rules, lists, places []string) json.RawMessage {
	return json.RawMessage(`{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[` + strings.Join(rules, ",") +
		`],"lists":[` + strings.Join(lists, ",") + `],"cut":false,"truncated":false,"geo_blocked":[` + strings.Join(places, ",") + `]}`)
}

func TestFwRuleSetRequest(t *testing.T) {
	c, _ := fwServer(t)
	// Bad requests never reach the helper.
	for i, bad := range []string{
		`"id":"0123456789abcdef"`,
		`"on":true`,
		`"id":"0123456789ABCDEF","on":true`,
		`"id":"0123456789abcde","on":true`,
		`"id":"../x","on":true`,
		`"id":"0123456789abcdef","on":true,"rule_id":"0123456789abcdef"`,
		`"id":"0123456789abcdef","on":true,"list":"malware"`,
		`"id":"0123456789abcdef","on":true,"path":"/tmp/x"`,
	} {
		id := fmt.Sprintf("b%d", i)
		c.send(`{"type":"fw_rule_set","request_id":"` + id + `",` + bad + `}`)
		c.expectError(id, codeBadRequest)
	}
	c.send(`{"type":"fw_rule_set","request_id":"r1","id":"00000000000000aa","on":false}`)
	call := nextCall(t, c, "fw_rule_set")
	if got := keysOf(call); fmt.Sprint(got) != "[call on op request_id rule_id type]" || call["rule_id"] != "00000000000000aa" || call["on"] != false {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwStateGeo([]string{fwRuleOffCity}, []string{fwListMalwareNew, fwListGeoKP}, []string{geoCountryKP}))
	e := fwStateOf(t, c, "r1")
	r := e["rules"].([]any)[0].(map[string]any)
	if r["off"] != true || r["kind"] != "city" || r["value"] != "SE/Stockholm" {
		t.Fatalf("rule = %v", r)
	}
	// The helper's refusal reaches the window as a bad request.
	c.send(`{"type":"fw_rule_set","request_id":"r2","id":"0123456789abcdef","on":true}`)
	call = nextCall(t, c, "fw_rule_set")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"),
		"reply": json.RawMessage(`{"type":"error","code":"bad-request","message":"no such rule"}`)})
	if e := c.expectError("r2", codeBadRequest); e.str("message") != "no such rule" {
		t.Fatalf("unknown id = %v", e)
	}
	c.finish()
}

func TestFwStateRelayCheckGeography(t *testing.T) {
	set := func(l, k, v string) string {
		if !strings.Contains(l, k) {
			t.Fatalf("%q not in %s", k, l)
		}
		return strings.Replace(l, k, v, 1)
	}
	many := make([]string, 401)
	for i := range many {
		many[i] = geoCountryKP
	}
	good := []string{geoCountryKP, geoCitySthlm}
	ok := []string{fwListMalwareNew, fwListGeoKP}
	for _, tc := range []struct {
		name          string
		rules, lists  []string
		places        []string
		good          bool
		wantPlaces    int
		wantGeoInList bool
	}{
		{"good", []string{fwRuleOffCity}, ok, good, true, 2, true},
		{"no point", nil, ok, []string{set(geoCitySthlm, `,"lon":18.07,"lat":59.33`, ``)}, true, 1, true},
		{"unavailable geography", nil, []string{set(set(fwListGeoKP, `"available":true`, `"available":false`), `"North Korea"`, `""`)}, nil, true, 0, true},
		{"400 places", nil, ok, many[:400], true, 400, true},
		{"country on a security list", nil, []string{set(fwListMalwareNew, `"default":true`, `"default":true,"country":"KP"`)}, nil, false, 0, false},
		{"country on an own list", nil, []string{set(fwListOwn, `"default":true`, `"default":true,"country":"KP"`)}, nil, false, 0, false},
		{"geography without country", nil, []string{set(fwListGeoKP, `,"country":"KP"`, ``)}, nil, false, 0, false},
		{"wrong id for the code", nil, []string{set(fwListGeoKP, `"KP"`, `"KR"`)}, nil, false, 0, false},
		{"action allow", nil, []string{set(fwListGeoKP, `"block"`, `"allow"`)}, nil, false, 0, false},
		{"not builtin", nil, []string{set(fwListGeoKP, `"builtin":true`, `"builtin":false`)}, nil, false, 0, false},
		{"lower-case code", nil, []string{set(fwListGeoKP, `"KP"`, `"kp"`)}, nil, false, 0, false},
		{"geography with domains", nil, []string{set(fwListGeoKP, `"domains":0`, `"domains":5`)}, nil, false, 0, false},
		{"geography wrong default", nil, []string{set(fwListGeoKP, `"default":true`, `"default":false`)}, nil, false, 0, false},
		{"iran", nil, []string{fwListMalwareNew, fwListGeoKP, fwListGeoIR}, nil, true, 0, true},
		{"iran wrong default", nil, []string{set(fwListGeoIR, `"default":true`, `"default":false`)}, nil, false, 0, false},
		{"iran wrong code", nil, []string{set(fwListGeoIR, `"IR"`, `"IQ"`)}, nil, false, 0, false},
		{"unknown kind", nil, ok, []string{set(geoCountryKP, `"country"`, `"region"`)}, false, 0, false},
		{"401 places", nil, ok, many, false, 0, false},
		{"bad city value", nil, ok, []string{set(set(geoCitySthlm, `"SE/Stockholm"`, `"se/Stockholm"`), `"country":"SE"`, `"country":"se"`)}, false, 0, false},
		{"city without name part", nil, ok, []string{set(geoCitySthlm, `"SE/Stockholm"`, `"SE/"`)}, false, 0, false},
		{"city name not its value's", nil, ok, []string{set(geoCitySthlm, `"name":"Stockholm"`, `"name":"Oslo"`)}, false, 0, false},
		{"city country not its value's", nil, ok, []string{set(geoCitySthlm, `"country":"SE"`, `"country":"NO"`)}, false, 0, false},
		{"lon out of range", nil, ok, []string{set(geoCitySthlm, `18.07`, `180.5`)}, false, 0, false},
		{"lat out of range", nil, ok, []string{set(geoCitySthlm, `59.33`, `-90.1`)}, false, 0, false},
		{"lon without lat", nil, ok, []string{set(geoCitySthlm, `,"lat":59.33`, ``)}, false, 0, false},
		{"lower-case country code", nil, ok, []string{set(geoCountryKP, `"KP"`, `"kp"`)}, false, 0, false},
		{"three-letter country code", nil, ok, []string{set(geoCountryKP, `"KP"`, `"PRK"`)}, false, 0, false},
		{"country with a point", nil, ok, []string{set(geoCountryKP, `"name"`, `"lon":1,"lat":2,"name"`)}, false, 0, false},
		{"country with control name", nil, ok, []string{set(geoCountryKP, `North Korea`, `North\u0007Korea`)}, false, 0, false},
		{"city rule with bad value", []string{set(fwRuleOffCity, `"SE/Stockholm"`, `"SE/"`)}, ok, nil, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fwServer(t)
			c.send(`{"type":"fw_list","request_id":"f1"}`)
			fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(tc.rules, tc.lists, tc.places))
			e := fwEndOf(t, c, "f1")
			if got := e.str("type") == "fw_state"; got != tc.good {
				t.Fatalf("answer = %v", e)
			}
			if tc.good {
				places, _ := e["geo_blocked"].([]any)
				if len(places) != tc.wantPlaces {
					t.Fatalf("geo_blocked = %v", e["geo_blocked"])
				}
				b, _ := json.Marshal(e["lists"])
				if strings.Contains(string(b), `"country":"KP"`) != tc.wantGeoInList {
					t.Fatalf("lists = %s", b)
				}
			}
			c.finish()
		})
	}
	// The window gets the places as the helper named them, without empty
	// fields.
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"f2"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, ok, []string{geoCountryKP, geoCitySthlm, set(geoCitySthlm, `,"lon":18.07,"lat":59.33`, ``)}))
	e := fwStateOf(t, c, "f2")
	b, _ := json.Marshal(e["geo_blocked"])
	if want := `[{"code":"KP","kind":"country","name":"North Korea"},{"country":"SE","kind":"city","lat":59.33,"lon":18.07,"name":"Stockholm","value":"SE/Stockholm"},{"country":"SE","kind":"city","name":"Stockholm","value":"SE/Stockholm"}]`; string(b) != want {
		t.Fatalf("geo_blocked = %s", b)
	}
	// With the firewall off the helper names none, and the window gets none.
	c.send(`{"type":"fw_list","request_id":"f3"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateLists(fwListMalwareNew, fwListGeoKP))
	if e := fwStateOf(t, c, "f3"); e["geo_blocked"] != nil {
		t.Fatalf("geo_blocked = %v", e["geo_blocked"])
	}
	c.finish()
}

// TestCatalogueFitsMaxFwLists: an fw_state with every built-in list and every
// own list a person can have passes the check, and one more is refused.
func TestCatalogueFitsMaxFwLists(t *testing.T) {
	if want := len(firewall.Catalogue()) + firewall.MaxUserLists; maxFwLists != want {
		t.Fatalf("maxFwLists %d, the catalogue and the own lists need %d", maxFwLists, want)
	}
	var lists []string
	for _, l := range firewall.Catalogue() {
		if l.Category == firewall.CategoryGeography {
			lists = append(lists, fmt.Sprintf(`{"id":%q,"on":true,"available":true,"name":%q,"source":"","licence":"","domains":0,"version":0,`+
				`"category":"geography","action":"block","builtin":true,"default":%v,"country":%q}`, l.ID, l.Name, l.Default, l.Country))
			continue
		}
		lists = append(lists, fmt.Sprintf(`{"id":%q,"on":true,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,`+
			`"category":%q,"action":"block","builtin":true,"default":%v}`, l.ID, l.Category, l.Default))
	}
	for i := 0; i < firewall.MaxUserLists; i++ {
		lists = append(lists, strings.Replace(fwListOwn, "u-0123456789ab", fmt.Sprintf("u-%012x", i), 1))
	}
	for _, tc := range []struct {
		name  string
		lists []string
		good  bool
	}{
		{"full", lists, true},
		{"one over", append(append([]string(nil), lists...), strings.Replace(fwListOwn, "u-0123456789ab", "u-ffffffffffff", 1)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fwServer(t)
			c.send(`{"type":"fw_list","request_id":"f1"}`)
			fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, tc.lists, nil))
			e := fwEndOf(t, c, "f1")
			if got := e.str("type") == "fw_state"; got != tc.good {
				t.Fatalf("answer = %v", e)
			}
			c.finish()
		})
	}
}

func TestGeographyExportRefused(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.txt")
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list_export","request_id":"e1","id":"geo-kp","path":"` + out + `"}`)
	if e := c.expectError("e1", codeBadRequest); e.str("message") != "A geography list has no names to save." {
		t.Fatalf("export = %v", e)
	}
	// The category and the log filter of geography reach the helper.
	c.send(`{"type":"fw_category","request_id":"g1","category":"geography","on":true}`)
	call := nextCall(t, c, "fw_category")
	if call["category"] != "geography" || call["on"] != true {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, fwStateLists(fwListMalwareNew, fwListGeoKP))
	fwStateOf(t, c, "g1")
	withGeo := strings.Replace(histBlk, `"blocked":true`, `"blocked":true,"blocked_list":"geo-kp"`, 1)
	for i, f := range []string{"cat:geography", "list:geo-kp"} {
		id := fmt.Sprintf("l%d", i)
		c.send(`{"type":"fw_log","request_id":"` + id + `","before":"","limit":10,"filter":"` + f + `"}`)
		call := nextCall(t, c, "fw_log")
		if call["filter"] != f {
			t.Fatalf("call = %v", call)
		}
		fwAnswer(c, call, logReply(withGeo))
		if e := fwEndOf(t, c, id); e.str("type") != "fw_log" || len(e["requests"].([]any)) != 1 {
			t.Fatalf("%s: answer = %v", f, e)
		}
	}
	for i, f := range []string{"cat:geo", "list:geo-KP"} {
		id := fmt.Sprintf("x%d", i)
		c.send(`{"type":"fw_log","request_id":"` + id + `","before":"","limit":10,"filter":"` + f + `"}`)
		c.expectError(id, codeBadRequest)
	}
	c.finish()
}

// A cut geo_blocked passes with its flag and count; flags that do not fit the
// list are refused.
func TestGeoBlockedCutFlagsReachTheWindowOnlyWhenTheyFit(t *testing.T) {
	places := make([]string, maxGeoBlocked)
	for i := range places {
		places[i] = fmt.Sprintf(`{"kind":"city","value":"SE/c%03d","name":"c%03d","country":"SE"}`, i, i)
	}
	state := func(n int, tail string) json.RawMessage {
		return json.RawMessage(`{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"lists":[],"cut":false,` +
			`"truncated":false,"geo_blocked":[` + strings.Join(places[:n], ",") + `]` + tail + `}`)
	}
	for _, tc := range []struct {
		name string
		st   json.RawMessage
		good bool
	}{
		{"cut", state(maxGeoBlocked, `,"geo_blocked_more":true,"geo_blocked_total":401`), true},
		{"not cut", state(3, ``), true},
		{"more without a total", state(maxGeoBlocked, `,"geo_blocked_more":true`), false},
		{"total without more", state(maxGeoBlocked, `,"geo_blocked_total":401`), false},
		{"total not above the list", state(maxGeoBlocked, `,"geo_blocked_more":true,"geo_blocked_total":400`), false},
		{"cut but short", state(3, `,"geo_blocked_more":true,"geo_blocked_total":401`), false},
		{"absurd total", state(maxGeoBlocked, `,"geo_blocked_more":true,"geo_blocked_total":2000000000`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fwServer(t)
			c.send(`{"type":"fw_list","request_id":"f1"}`)
			fwAnswer(c, nextCall(t, c, "fw_list"), tc.st)
			e := fwEndOf(t, c, "f1")
			if got := e.str("type") == "fw_state"; got != tc.good {
				t.Fatalf("answer = %v", e)
			}
			if tc.good && tc.name == "cut" && (e["geo_blocked_more"] != true || e["geo_blocked_total"] != float64(401)) {
				t.Fatalf("the flags did not reach the window: %v", e)
			}
			c.finish()
		})
	}
}

// A geography list the engine does not know never reaches the helper, whether
// a request names it or the helper's state does.
func TestRelayRefusesUnknownGeoList(t *testing.T) {
	c, _ := fwServer(t)
	out := filepath.Join(t.TempDir(), "out.txt")
	for i, bad := range []string{
		`{"type":"fw_list_export","request_id":"u0","id":"geo-xx","path":"` + out + `"}`,
		`{"type":"fw_list_search","request_id":"u1","id":"geo-xx","query":"a","offset":0}`,
		`{"type":"fw_log","request_id":"u2","before":"","limit":10,"filter":"list:geo-xx"}`,
		`{"type":"fw_log","request_id":"u3","before":"","limit":10,"filter":"list:geo-KP"}`,
		`{"type":"fw_list_remove","request_id":"u4","id":"geo-kp"}`,
	} {
		c.send(bad)
		c.expectError(fmt.Sprintf("u%d", i), codeBadRequest)
	}
	// Nothing above was relayed: the first call the helper sees is this one.
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	call := nextCall(t, c, "fw_list")
	// A state that names a geography list in another name is refused.
	wrong := strings.Replace(fwListGeoKP, `"North Korea"`, `"Atlantis"`, 1)
	fwAnswer(c, call, fwStateGeo(nil, []string{fwListMalwareNew, wrong}, nil))
	if e := fwEndOf(t, c, "f1"); e.str("type") == "fw_state" {
		t.Fatalf("a geography list in an unknown name was passed on: %v", e)
	}
	// So is a country place in an unknown name.
	c.send(`{"type":"fw_list","request_id":"f2"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, []string{fwListMalwareNew, fwListGeoKP},
		[]string{strings.Replace(geoCountryKP, `"North Korea"`, `"Atlantis"`, 1)}))
	if e := fwEndOf(t, c, "f2"); e.str("type") == "fw_state" {
		t.Fatalf("a country place in an unknown name was passed on: %v", e)
	}
	// The catalogue's names pass.
	c.send(`{"type":"fw_list","request_id":"f3"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, []string{fwListMalwareNew, fwListGeoKP, fwListGeoIR}, []string{geoCountryKP}))
	fwStateOf(t, c, "f3")
	c.finish()
}

// While the firewall is off no place is blocked: a helper that names places
// then is made to name none, and the relay says so once.
func TestRelayEmptiesGeoBlockedWhileOff(t *testing.T) {
	c, _ := fwServer(t)
	off := func(state string) json.RawMessage {
		return json.RawMessage(strings.Replace(state, `"enabled":true`, `"enabled":false`, 1))
	}
	c.send(`{"type":"fw_list","request_id":"o1"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), off(string(fwStateGeo(nil, []string{fwListMalwareNew, fwListGeoKP}, []string{geoCountryKP, geoCitySthlm}))))
	e := fwStateOf(t, c, "o1")
	if e["geo_blocked"] != nil || e["enabled"] != false {
		t.Fatalf("geo_blocked = %v, enabled %v", e["geo_blocked"], e["enabled"])
	}
	if got := strings.Count(c.errw.String(), "fw_state: the helper named 2 blocked places while the firewall is off"); got != 1 {
		t.Errorf("diag has the line %d times: %q", got, c.errw.String())
	}
	// A cut list that comes while off is emptied with its flags.
	many := make([]string, 400)
	for i := range many {
		many[i] = geoCountryKP
	}
	cutOff := strings.Replace(string(fwStateGeo(nil, []string{fwListMalwareNew, fwListGeoKP}, many)), `"truncated":false`,
		`"truncated":false,"geo_blocked_more":true,"geo_blocked_total":500`, 1)
	c.send(`{"type":"fw_list","request_id":"o2"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), off(cutOff))
	e = fwStateOf(t, c, "o2")
	if e["geo_blocked"] != nil || e["geo_blocked_more"] != nil || e["geo_blocked_total"] != nil {
		t.Fatalf("flags = %v", e)
	}
	// On, the places stay.
	c.send(`{"type":"fw_list","request_id":"o3"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, []string{fwListMalwareNew, fwListGeoKP}, []string{geoCountryKP}))
	if e := fwStateOf(t, c, "o3"); len(e["geo_blocked"].([]any)) != 1 {
		t.Fatalf("geo_blocked = %v", e["geo_blocked"])
	}
	c.finish()
}

// cut_sources reach the window as the helper named them, and bad ones are
// refused.
func TestFwStateRelayCutSources(t *testing.T) {
	with := func(cut string) json.RawMessage {
		return json.RawMessage(strings.Replace(string(fwStateGeo(nil, []string{fwListMalwareNew}, nil)), `"cut":false`, `"cut":true,"cut_sources":`+cut, 1))
	}
	for _, tc := range []struct {
		name, cut string
		good      bool
	}{
		{"one", `[{"id":"trackers","name":"trackers","kept":40000,"dropped":20000}]`, true},
		{"too large", `[{"id":"geo-kp","name":"North Korea","kept":0,"dropped":300000,"reason":"too-large"}]`, true},
		{"no id", `[{"id":"","name":"x","kept":1,"dropped":1}]`, false},
		{"nothing dropped", `[{"id":"a","name":"x","kept":1,"dropped":0}]`, false},
		{"negative", `[{"id":"a","name":"x","kept":-1,"dropped":1}]`, false},
		{"unknown reason", `[{"id":"a","name":"x","kept":1,"dropped":1,"reason":"because"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fwServer(t)
			c.send(`{"type":"fw_list","request_id":"c1"}`)
			fwAnswer(c, nextCall(t, c, "fw_list"), with(tc.cut))
			e := fwEndOf(t, c, "c1")
			if got := e.str("type") == "fw_state"; got != tc.good {
				t.Fatalf("answer = %v", e)
			}
			if tc.good {
				if b, _ := json.Marshal(e["cut_sources"]); !strings.Contains(string(b), `"dropped"`) {
					t.Fatalf("cut_sources = %s", b)
				}
			}
			c.finish()
		})
	}
	// Nothing cut: no field.
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"c2"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateGeo(nil, []string{fwListMalwareNew}, nil))
	if e := fwStateOf(t, c, "c2"); e["cut_sources"] != nil {
		t.Fatalf("cut_sources = %v", e["cut_sources"])
	}
	c.finish()
}

// The two guarded fields of the helper's fw_state reach the window, and a
// helper that sends numbers that do not agree is refused.
func TestFwStateRelaysGuarded(t *testing.T) {
	good := &hwFwState{hwHead: hwHead{Type: "fw_state"}, Engine: fwEngine, Rules: []hwFwRule{}, Lists: []hwFwList{}, Guarded: true, GuardedNames: 2}
	if ev := fwStateEventOf("r1", good); !ev.Guarded || ev.GuardedNames != 2 {
		t.Fatalf("event %+v", ev)
	}
	for name, m := range map[string]*hwFwState{
		"guarded without a count": {Guarded: true},
		"a count without guarded": {GuardedNames: 1},
		"a negative count":        {Guarded: true, GuardedNames: -1},
		"more than the list":      {Guarded: true, GuardedNames: 99},
	} {
		m.hwHead, m.Engine, m.Rules, m.Lists = hwHead{Type: "fw_state"}, fwEngine, []hwFwRule{}, []hwFwList{}
		if err := m.check(); err == nil {
			t.Errorf("%s: not refused", name)
		}
	}
}
