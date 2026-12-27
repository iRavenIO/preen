package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// namesPart is one part of the names of a list, as the helper sends it.
func namesPart(list string, version, count, part int, last bool, domains ...string) json.RawMessage {
	d, _ := json.Marshal(domains)
	return json.RawMessage(fmt.Sprintf(`{"type":"fw_list_names","list":%q,"name":"N","source":"","licence":"",`+
		`"version":%d,"count":%d,"part":%d,"last":%v,"domains":%s}`, list, version, count, part, last, d))
}

func searchReq(id, list, query string) string {
	return fmt.Sprintf(`{"type":"fw_list_search","request_id":%q,"id":%q,"query":%q}`, id, list, query)
}

// foundOf waits for the answer of id: fw_list_found or an error.
func foundOf(t *testing.T, c *client, id string) event {
	t.Helper()
	for {
		e := c.next()
		if e.str("request_id") == id && (e.str("type") == fwListFoundType || e.str("type") == "error") {
			return e
		}
		if e.str("type") == "root_call" {
			t.Fatalf("unexpected call %v", e)
		}
	}
}

func foundNames(t *testing.T, e event) []string {
	t.Helper()
	if e.str("type") != fwListFoundType {
		t.Fatalf("answer = %v", e)
	}
	raw, ok := e["names"].([]any)
	if !ok {
		t.Fatalf("names is not a list: %v", e)
	}
	out := make([]string, len(raw))
	for i, n := range raw {
		out[i] = n.(string)
	}
	return out
}

// answerParts answers the calls of one full read of list, one part each.
func answerParts(t *testing.T, c *client, list string, version int, parts ...[]string) {
	t.Helper()
	count := 0
	for _, p := range parts {
		count += len(p)
	}
	for i, p := range parts {
		call := nextCall(t, c, "fw_list_names")
		if call["list"] != list || call["part"] != float64(i) {
			t.Fatalf("call %d = %v", i, call)
		}
		fwAnswer(c, call, namesPart(list, version, count, i, i == len(parts)-1, p...))
	}
}

func TestFwListSearchFindsNames(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("s1", "malware", "bad"))
	answerParts(t, c, "malware", 1, []string{"a.example", "bad.example"}, []string{"c.example", "very-bad.example"})
	e := foundOf(t, c, "s1")
	got := foundNames(t, e)
	if fmt.Sprint(got) != "[bad.example very-bad.example]" || e["count"] != float64(4) || e["matched"] != float64(2) || e.str("list") != "malware" {
		t.Fatalf("answer = %v", e)
	}
	// No match gives an empty list, not null. The names come from the cache.
	c.send(searchReq("s2", "malware", "none"))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 4, 0, false, "a.example", "bad.example"))
	if got := foundNames(t, foundOf(t, c, "s2")); len(got) != 0 {
		t.Fatalf("names = %v", got)
	}
	c.finish()
}

func TestFwListSearchEmptyQueryGivesFirst200(t *testing.T) {
	names := make([]string, 250)
	for i := range names {
		names[i] = fmt.Sprintf("h%04d.example", i)
	}
	c, _ := fwServer(t)
	c.send(searchReq("s1", "u-0123456789ab", ""))
	answerParts(t, c, "u-0123456789ab", 1, names)
	e := foundOf(t, c, "s1")
	got := foundNames(t, e)
	if len(got) != maxSearchNames || got[0] != names[0] || got[199] != names[199] || e["matched"] != float64(250) || e["count"] != float64(250) {
		t.Fatalf("got %d names, answer %v %v", len(got), e["matched"], e["count"])
	}
	c.finish()
}

func TestFwListSearchFoldsCase(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("s1", "malware", "BaD.Ex"))
	answerParts(t, c, "malware", 1, []string{"a.example", "bad.example"})
	if got := foundNames(t, foundOf(t, c, "s1")); fmt.Sprint(got) != "[bad.example]" {
		t.Fatalf("names = %v", got)
	}
	c.finish()
}

func TestFwListSearchRefusesBadQuery(t *testing.T) {
	c, _ := fwServer(t)
	for i, tc := range []struct{ req, want string }{
		{`{"type":"fw_list_search","request_id":"r","id":"malware"}`, "query is missing"},
		{searchReq("r", "malware", strings.Repeat("a", 101)), "query is over 100 characters"},
		{searchReq("r", "malware", "a b"), "query holds letters, digits, dots, hyphens and underscores only"},
		{searchReq("r", "malware", "a*"), "query holds letters, digits, dots, hyphens and underscores only"},
		{searchReq("r", "malware", "é*"), "query holds letters, digits, dots, hyphens and underscores only"},
		{searchReq("r", "malware", "a/../b"), "query holds letters, digits, dots, hyphens and underscores only"},
		{searchReq("r", "not-a-list", "a"), "id is not a list"},
		{searchReq("r", "", "a"), "id is not a list"},
	} {
		id := fmt.Sprintf("b%d", i)
		c.send(strings.Replace(tc.req, `"request_id":"r"`, `"request_id":"`+id+`"`, 1))
		if e := c.expectError(id, codeBadRequest); e.str("message") != tc.want {
			t.Errorf("%d: message %q, want %q", i, e.str("message"), tc.want)
		}
	}
	// A query of exactly 100 bytes is taken.
	c.send(searchReq("ok", "malware", strings.Repeat("a", 100)))
	answerParts(t, c, "malware", 1, []string{"a.example"})
	foundNames(t, foundOf(t, c, "ok"))
	c.finish()
}

func TestFwListSearchRefusesGeography(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("g1", "geo-kp", "a"))
	if e := c.expectError("g1", codeBadRequest); e.str("message") != fwGeoSearchText {
		t.Fatalf("message %q", e.str("message"))
	}
	c.finish()
}

func TestFwListSearchUsesCacheWhileVersionSame(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("s1", "malware", "b"))
	answerParts(t, c, "malware", 3, []string{"a.example"}, []string{"b.example"})
	if got := foundNames(t, foundOf(t, c, "s1")); fmt.Sprint(got) != "[b.example]" {
		t.Fatalf("names = %v", got)
	}
	// The second search asks for part 0 only.
	c.send(searchReq("s2", "malware", "a.ex"))
	call := nextCall(t, c, "fw_list_names")
	if call["part"] != float64(0) {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, namesPart("malware", 3, 2, 0, false, "a.example"))
	if got := foundNames(t, foundOf(t, c, "s2")); fmt.Sprint(got) != "[a.example]" {
		t.Fatalf("names = %v", got)
	}
	c.finish()
}

func TestFwListSearchReadsAgainOnNewVersion(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("s1", "malware", ""))
	answerParts(t, c, "malware", 1, []string{"a.example"}, []string{"b.example"})
	foundNames(t, foundOf(t, c, "s1"))
	// A new version reads every part again and answers from the new names.
	c.send(searchReq("s2", "malware", ""))
	answerParts(t, c, "malware", 2, []string{"c.example"}, []string{"d.example"})
	if got := foundNames(t, foundOf(t, c, "s2")); fmt.Sprint(got) != "[c.example d.example]" {
		t.Fatalf("names = %v", got)
	}
	// Another list also reads every part again.
	c.send(searchReq("s3", "u-0123456789ab", ""))
	answerParts(t, c, "u-0123456789ab", 2, []string{"e.example"}, []string{"f.example"})
	if got := foundNames(t, foundOf(t, c, "s3")); fmt.Sprint(got) != "[e.example f.example]" {
		t.Fatalf("names = %v", got)
	}
	c.finish()
}

func TestFwListSearchRefusesWrongReply(t *testing.T) {
	c, _ := fwServer(t)
	// The reply names another list.
	c.send(searchReq("w1", "malware", ""))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("trackers", 1, 1, 0, true, "a.example"))
	c.expectError("w1", codeFwFailed)
	// The reply is another part.
	c.send(searchReq("w2", "malware", ""))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 1, 1, true, "a.example"))
	c.expectError("w2", codeFwFailed)
	// The names of part 1 do not follow those of part 0.
	c.send(searchReq("w3", "malware", ""))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 2, 0, false, "b.example"))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 2, 1, true, "a.example"))
	c.expectError("w3", codeFwFailed)
	// The version changes between parts.
	c.send(searchReq("w4", "malware", ""))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 2, 0, false, "a.example"))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 2, 2, 1, true, "b.example"))
	if e := c.expectError("w4", codeFwFailed); e.str("message") != fwListGoneText {
		t.Fatalf("message %q", e.str("message"))
	}
	// A failed read leaves nothing in the cache: the next search reads again.
	c.send(searchReq("w5", "malware", ""))
	answerParts(t, c, "malware", 1, []string{"a.example"}, []string{"b.example"})
	foundNames(t, foundOf(t, c, "w5"))
	c.finish()
}

func TestFwListSearchRefusesUnknownField(t *testing.T) {
	c, _ := fwServer(t)
	for i, extra := range []string{`"path":"/tmp/x"`, `"name":"x"`, `"on":true`, `"list":"malware"`} {
		id := fmt.Sprintf("u%d", i)
		c.send(`{"type":"fw_list_search","request_id":"` + id + `","id":"malware","query":"a",` + extra + `}`)
		if e := c.expectError(id, codeBadRequest); e.str("message") != fwNotHereText {
			t.Errorf("%s: message %q", extra, e.str("message"))
		}
	}
	c.finish()
}

// searchAt searches list for query from offset, written as raw JSON.
func searchAt(id, list, query, offset string) string {
	return fmt.Sprintf(`{"type":"fw_list_search","request_id":%q,"id":%q,"query":%q,"offset":%s}`, id, list, query, offset)
}

// names450 gives 10 names that do not hold "h" and 450 that do, in order.
func names450() []string {
	names := make([]string, 0, 460)
	for i := 0; i < 10; i++ {
		names = append(names, fmt.Sprintf("a%04d.test", i))
	}
	for i := 0; i < 450; i++ {
		names = append(names, fmt.Sprintf("h%04d.example", i))
	}
	return names
}

// pageOf searches from offset and gives the answer, reading the list once.
func pageOf(t *testing.T, offset string) event {
	t.Helper()
	c, _ := fwServer(t)
	c.send(searchAt("p", "u-0123456789ab", "h", offset))
	answerParts(t, c, "u-0123456789ab", 1, names450())
	e := foundOf(t, c, "p")
	c.finish()
	return e
}

func TestFwSearchOffsetSecondPage(t *testing.T) {
	e := pageOf(t, "200")
	got := foundNames(t, e)
	if len(got) != 200 || got[0] != "h0200.example" || got[199] != "h0399.example" {
		t.Fatalf("got %d names: %v", len(got), got)
	}
	if e["matched"] != float64(450) || e["offset"] != float64(200) || e["count"] != float64(460) {
		t.Fatalf("answer = %v %v %v", e["matched"], e["offset"], e["count"])
	}
}

func TestFwSearchOffsetLastPage(t *testing.T) {
	e := pageOf(t, "400")
	got := foundNames(t, e)
	if len(got) != 50 || got[0] != "h0400.example" || got[49] != "h0449.example" || e["offset"] != float64(400) {
		t.Fatalf("got %d names, offset %v", len(got), e["offset"])
	}
}

func TestFwSearchOffsetPastEnd(t *testing.T) {
	for _, off := range []string{"450", "9999"} {
		e := pageOf(t, off)
		if got := foundNames(t, e); len(got) != 0 || e["matched"] != float64(450) {
			t.Fatalf("offset %s: got %d names, matched %v", off, len(got), e["matched"])
		}
	}
}

func TestFwSearchOffsetBad(t *testing.T) {
	c, _ := fwServer(t)
	for i, off := range []string{"-1", "1.5", `"5"`, "10000001", "null", "1e3"} {
		id := fmt.Sprintf("o%d", i)
		c.send(searchAt(id, "malware", "a", off))
		if e := c.expectError(id, codeBadRequest); e.str("message") != searchOffsetText {
			t.Errorf("%s: message %q", off, e.str("message"))
		}
	}
	// The largest offset is taken.
	c.send(searchAt("ok", "malware", "a", "10000000"))
	answerParts(t, c, "malware", 1, []string{"a.example"})
	if e := foundOf(t, c, "ok"); len(foundNames(t, e)) != 0 || e["matched"] != float64(1) {
		t.Fatalf("answer = %v", e)
	}
	c.finish()
}

func TestFwSearchOffsetMissingIsZero(t *testing.T) {
	c, _ := fwServer(t)
	c.send(searchReq("m", "u-0123456789ab", "h"))
	answerParts(t, c, "u-0123456789ab", 1, names450())
	e := foundOf(t, c, "m")
	got := foundNames(t, e)
	if len(got) != 200 || got[0] != "h0000.example" || e["offset"] != float64(0) || e["matched"] != float64(450) {
		t.Fatalf("got %d names, answer %v", len(got), e)
	}
	c.finish()
}

// idleClock is a clock and an idle timer the test drives.
type idleClock struct {
	mu    sync.Mutex
	now   time.Time
	fires []func()
	delay []time.Duration
}

func (k *idleClock) Now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now
}

func (k *idleClock) advance(d time.Duration) {
	k.mu.Lock()
	k.now = k.now.Add(d)
	k.mu.Unlock()
}

func (k *idleClock) after(d time.Duration, f func()) *time.Timer {
	k.mu.Lock()
	k.fires = append(k.fires, f)
	k.delay = append(k.delay, d)
	k.mu.Unlock()
	return time.AfterFunc(time.Hour, func() {})
}

// last gives the newest idle timer's function and delay.
func (k *idleClock) last() (func(), time.Duration, int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.fires) == 0 {
		return nil, 0, 0
	}
	n := len(k.fires)
	return k.fires[n-1], k.delay[n-1], n
}

// namesServer starts a server with a ready helper and the driven clock.
func namesServer(t *testing.T) (*client, *server, *idleClock) {
	t.Helper()
	k := &idleClock{now: relayT0}
	s := testServer(&fakeEngine{store: openStore(t)})
	s.now = k.Now
	s.fwNamesCache.after = k.after
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("helper_state answer = %v", e)
	}
	return c, s, k
}

func cachedCount(s *server) int {
	s.fwNamesCache.mu.Lock()
	defer s.fwNamesCache.mu.Unlock()
	return len(s.fwNamesCache.names)
}

func TestFwNamesCacheIsDroppedAfterIdle(t *testing.T) {
	c, s, k := namesServer(t)
	c.send(searchReq("s1", "malware", ""))
	answerParts(t, c, "malware", 1, []string{"a.example"}, []string{"b.example"})
	foundNames(t, foundOf(t, c, "s1"))
	fire, d, n := k.last()
	if fire == nil || d != fwNamesIdle || cachedCount(s) != 2 {
		t.Fatalf("timer %v after %v, %d names cached", fire != nil, d, cachedCount(s))
	}
	// A search at 4 minutes uses the names; the timer then waits for the rest.
	k.advance(4 * time.Minute)
	c.send(searchReq("s2", "malware", "a"))
	fwAnswer(c, nextCall(t, c, "fw_list_names"), namesPart("malware", 1, 2, 0, false, "a.example"))
	foundNames(t, foundOf(t, c, "s2"))
	k.advance(time.Minute)
	fire()
	if cachedCount(s) != 2 {
		t.Fatalf("names dropped after 1 minute without use")
	}
	fire, d, m := k.last()
	if m != n+1 || d != 4*time.Minute {
		t.Fatalf("timer count %d (was %d), delay %v", m, n, d)
	}
	// Nobody uses them for 5 minutes: they are dropped.
	k.advance(4 * time.Minute)
	fire()
	if cachedCount(s) != 0 {
		t.Fatalf("%d names are still cached", cachedCount(s))
	}
	// The next search reads the whole list again.
	c.send(searchReq("s3", "malware", ""))
	answerParts(t, c, "malware", 1, []string{"a.example"}, []string{"b.example"})
	foundNames(t, foundOf(t, c, "s3"))
	c.finish()
}

func TestFwSearchTwoAtOnceReadTheListOnce(t *testing.T) {
	c, _, _ := namesServer(t)
	c.send(searchReq("s1", "malware", "a.ex"))
	c.send(searchReq("s2", "malware", "b.ex"))
	first := nextCall(t, c, "fw_list_names")
	second := nextCall(t, c, "fw_list_names")
	// The first read goes on to part 1; only then the second one is answered.
	fwAnswer(c, first, namesPart("malware", 1, 2, 0, false, "a.example"))
	rest := nextCall(t, c, "fw_list_names")
	if rest["part"] != float64(1) {
		t.Fatalf("call = %v", rest)
	}
	fwAnswer(c, second, namesPart("malware", 1, 2, 0, false, "a.example"))
	fwAnswer(c, rest, namesPart("malware", 1, 2, 1, true, "b.example"))
	got := map[string][]string{}
	for len(got) < 2 {
		e := c.next()
		if e.str("type") == "root_call" {
			t.Fatalf("a third read: %v", e)
		}
		if e.str("type") == fwListFoundType {
			got[e.str("request_id")] = foundNames(t, e)
		}
	}
	if fmt.Sprint(got["s1"]) != "[a.example]" || fmt.Sprint(got["s2"]) != "[b.example]" {
		t.Fatalf("answers = %v", got)
	}
	c.noMore()
	c.finish()
}

func TestFwSearchFailedReadIsNotCached(t *testing.T) {
	c, s, _ := namesServer(t)
	joined := make(chan struct{}, 1)
	s.fwNamesCache.mu.Lock()
	s.fwNamesCache.joined = func() { joined <- struct{}{} }
	s.fwNamesCache.mu.Unlock()
	c.send(searchReq("s1", "malware", ""))
	c.send(searchReq("s2", "malware", ""))
	first := nextCall(t, c, "fw_list_names")
	second := nextCall(t, c, "fw_list_names")
	fwAnswer(c, first, namesPart("malware", 1, 2, 0, false, "a.example"))
	rest := nextCall(t, c, "fw_list_names")
	fwAnswer(c, second, namesPart("malware", 1, 2, 0, false, "a.example"))
	// Part 1 fails only once the second search waits for the first read.
	select {
	case <-joined:
	case <-time.After(10 * time.Second):
		t.Fatal("the second search did not wait for the first read")
	}
	// Part 1 names an older version: the read fails for both searches.
	fwAnswer(c, rest, namesPart("malware", 2, 2, 1, true, "b.example"))
	msgs := map[string]string{}
	for len(msgs) < 2 {
		e := c.next()
		if e.str("type") == "root_call" {
			t.Fatalf("a second read: %v", e)
		}
		if e.str("type") == "error" && (e.str("request_id") == "s1" || e.str("request_id") == "s2") {
			msgs[e.str("request_id")] = e.str("code") + "|" + e.str("message")
		}
	}
	if msgs["s1"] != msgs["s2"] || !strings.Contains(msgs["s1"], fwListGoneText) {
		t.Fatalf("errors = %v", msgs)
	}
	if cachedCount(s) != 0 {
		t.Fatalf("a failed read left %d names", cachedCount(s))
	}
	// The next search reads the list again from the start.
	c.send(searchReq("s3", "malware", ""))
	answerParts(t, c, "malware", 3, []string{"a.example"}, []string{"b.example"})
	if got := foundNames(t, foundOf(t, c, "s3")); fmt.Sprint(got) != "[a.example b.example]" {
		t.Fatalf("names = %v", got)
	}
	c.finish()
}
