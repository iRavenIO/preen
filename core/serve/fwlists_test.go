package serve

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

const (
	fwListMalwareNew = `{"id":"malware","on":true,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,` +
		`"category":"security","action":"block","builtin":true,"default":true}`
	fwListOwn = `{"id":"u-0123456789ab","on":true,"available":true,"name":"Work","source":"","licence":"","domains":3,"version":1,` +
		`"category":"custom","action":"allow","builtin":false,"default":true}`
)

func fwStateLists(lists ...string) json.RawMessage {
	return json.RawMessage(`{"type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[],"lists":[` +
		strings.Join(lists, ",") + `],"cut":false,"truncated":false}`)
}

// fwEndOf waits for the error of id, skipping other events.
func fwEndOf(t *testing.T, c *client, id string) event {
	t.Helper()
	for {
		e := c.next()
		if e.str("request_id") == id && (e.str("type") == "error" || e.str("type") == "fw_state" || e.str("type") == "fw_log" || e.str("type") == fwExportedType) {
			return e
		}
		if e.str("type") == "root_call" {
			t.Fatalf("unexpected call %v", e)
		}
	}
}

func importReq(id, path string) string {
	return fmt.Sprintf(`{"type":"fw_list_import","request_id":%q,"path":%q,"name":"Work","action":"block"}`, id, path)
}

func TestFwListImportReadsAsPerson(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(real, []byte("0.0.0.0 a.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(big, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, firewall.MaxListFile+1); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("not a name!\n")
	for i := 0; i < 2001; i++ {
		fmt.Fprintf(&b, "0.0.0.0 h%04d.example\n", i)
	}
	many := filepath.Join(dir, "many.txt")
	if err := os.WriteFile(many, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	c, _ := fwServer(t)
	// A link is refused, never followed; nothing reaches the helper.
	c.send(importReq("i1", link))
	if e := c.expectError("i1", codeBadRequest); e.str("message") != fwFileKindText {
		t.Errorf("link: %v", e)
	}
	c.send(importReq("i2", big))
	c.expectError("i2", codeBadRequest)
	c.send(importReq("i3", dir+"/../x.txt"))
	c.expectError("i3", codeBadRequest)
	c.send(`{"type":"fw_list_import","request_id":"i4","path":"` + many + `","name":"Work","action":"block","category":"ads"}`)
	c.expectError("i4", codeBadRequest)

	c.send(importReq("i5", many))
	call := nextCall(t, c, "fw_list_add")
	if call["path"] != nil || call["part"] != float64(0) || call["last"] != false || call["name"] != "Work" || call["action"] != "block" {
		t.Fatalf("part 0 = %v", keysOf(call))
	}
	if d := call["domains"].([]any); len(d) != 2000 {
		t.Fatalf("part 0 holds %d names", len(d))
	}
	fwAnswer(c, call, json.RawMessage(`{"type":"fw_list_part","part":0}`))
	call = nextCall(t, c, "fw_list_add")
	if call["part"] != float64(1) || call["last"] != true || len(call["domains"].([]any)) != 1 {
		t.Fatalf("part 1 = %v", call)
	}
	fwAnswer(c, call, fwStateLists(fwListMalwareNew, fwListOwn))
	e := fwStateOf(t, c, "i5")
	if e["kept"] != float64(2001) || e["skipped"] != float64(1) {
		t.Fatalf("kept %v skipped %v", e["kept"], e["skipped"])
	}
	// A part answer for the wrong part fails the import.
	c.send(importReq("i6", many))
	call = nextCall(t, c, "fw_list_add")
	fwAnswer(c, call, json.RawMessage(`{"type":"fw_list_part","part":1}`))
	c.expectError("i6", codeFwFailed)
	c.finish()
}

func namesReply(count int, last bool, domains ...string) json.RawMessage {
	d, _ := json.Marshal(domains)
	return json.RawMessage(fmt.Sprintf(`{"type":"fw_list_names","list":"malware","name":"Malware","source":"Example","licence":"MIT",`+
		`"version":1,"count":%d,"part":0,"last":%v,"domains":%s}`, count, last, d))
}

func TestFwListExportWritesHosts(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list_export","request_id":"e1","id":"malware","path":"` + out + `"}`)
	call := nextCall(t, c, "fw_list_names")
	if call["path"] != nil || call["list"] != "malware" || call["part"] != float64(0) {
		t.Fatalf("call = %v", call)
	}
	fwAnswer(c, call, namesReply(2, true, "a.example", "b.example"))
	if e := fwEndOf(t, c, "e1"); e.str("type") != fwExportedType || e["count"] != float64(2) {
		t.Fatalf("export = %v", e)
	}
	if b, err := os.ReadFile(out); err != nil || !strings.Contains(string(b), "a.example") || !strings.Contains(string(b), "b.example") {
		t.Fatalf("file %q %v", b, err)
	}

	// A link at the target is refused and the file it points to is kept.
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	c.send(`{"type":"fw_list_export","request_id":"e2","id":"malware","path":"` + link + `"}`)
	call = nextCall(t, c, "fw_list_names")
	fwAnswer(c, call, namesReply(1, true, "a.example"))
	if e := fwEndOf(t, c, "e2"); e.str("type") != "error" || e.str("message") != fwExportText {
		t.Fatalf("link export = %v", e)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim changed: %q", b)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced")
	}
	// A count that does not match the names is refused.
	c.send(`{"type":"fw_list_export","request_id":"e3","id":"malware","path":"` + out + `"}`)
	call = nextCall(t, c, "fw_list_names")
	fwAnswer(c, call, namesReply(3, true, "a.example"))
	c.expectError("e3", codeFwFailed)
	// Unsorted names are refused at the relay.
	c.send(`{"type":"fw_list_export","request_id":"e4","id":"malware","path":"` + out + `"}`)
	call = nextCall(t, c, "fw_list_names")
	fwAnswer(c, call, namesReply(2, true, "b.example", "a.example"))
	if e := c.next(); e.str("type") != "error" || !strings.Contains(e.str("message"), "not sorted") {
		t.Fatalf("unsorted = %v", e)
	}
	c.finish()
}

func TestFwStateRelayCheckLists(t *testing.T) {
	set := func(l, k, v string) string { return strings.Replace(l, k, v, 1) }
	many := make([]string, 0, maxFwLists+1)
	for i := 0; i <= maxFwLists; i++ {
		many = append(many, set(fwListOwn, "u-0123456789ab", fmt.Sprintf("u-%012x", i)))
	}
	for _, tc := range []struct {
		name  string
		lists []string
		good  bool
	}{
		{"good", []string{fwListMalwareNew, fwListOwn}, true},
		{"builtin wrong category", []string{set(fwListMalwareNew, `"security"`, `"ads"`)}, false},
		{"builtin wrong default", []string{set(fwListMalwareNew, `"default":true`, `"default":false`)}, false},
		{"builtin allow", []string{set(fwListMalwareNew, `"block"`, `"allow"`)}, false},
		{"unknown action", []string{set(fwListOwn, `"allow"`, `"drop"`)}, false},
		{"unknown category", []string{set(fwListOwn, `"custom"`, `"games"`)}, false},
		{"own id not u-", []string{set(fwListOwn, "u-0123456789ab", "x-0123456789ab")}, false},
		{"own claims builtin id", []string{set(fwListOwn, "u-0123456789ab", "trackers")}, false},
		{"own with source", []string{set(fwListOwn, `"source":""`, `"source":"x"`)}, false},
		{"own not custom", []string{set(fwListOwn, `"custom"`, `"security"`)}, false},
		{"own name too long", []string{set(fwListOwn, `"Work"`, `"`+strings.Repeat("w", 61)+`"`)}, false},
		{"twice", []string{fwListOwn, fwListOwn}, false},
		{"one list over maxFwLists", many, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := fwServer(t)
			c.send(`{"type":"fw_list","request_id":"f1"}`)
			fwAnswer(c, nextCall(t, c, "fw_list"), fwStateLists(tc.lists...))
			e := fwEndOf(t, c, "f1")
			if got := e.str("type") == "fw_state"; got != tc.good {
				t.Fatalf("answer = %v", e)
			}
			c.finish()
		})
	}
}

func logReply(reqs ...string) json.RawMessage {
	return json.RawMessage(`{"type":"fw_log","requests":[` + strings.Join(reqs, ",") + `],"next":""}`)
}

func TestFwLogRelayCheck(t *testing.T) {
	withList := strings.Replace(histBlk, `"blocked":true`, `"blocked":true,"blocked_list":"malware"`, 1)
	withAds := strings.Replace(histBlk, `"blocked":true`, `"blocked":true,"blocked_list":"ads"`, 1)
	notBlocked := strings.Replace(histBlk, `"blocked":true,"blocked_by":"malware",`, ``, 1)
	both := strings.Replace(withList, `"blocked":true`, `"blocked":true,"blocked_rule":"0123456789abcdef"`, 1)
	c, _ := fwServer(t)
	// Bad requests never reach the helper.
	for i, bad := range []string{
		`"before":"","limit":0,"filter":""`,
		`"before":"","limit":201,"filter":""`,
		`"before":"","limit":10,"filter":"list:../x"`,
		`"before":"","limit":10,"filter":"cat:games"`,
		`"before":"` + strings.Repeat("a", 65) + `","limit":10,"filter":""`,
		`"limit":10,"filter":""`,
		`"before":"","limit":10,"filter":"","path":"/tmp/x"`,
	} {
		id := fmt.Sprintf("b%d", i)
		c.send(`{"type":"fw_log","request_id":"` + id + `",` + bad + `}`)
		c.expectError(id, codeBadRequest)
	}
	// Before any fw_state, a well-formed blocked_list passes.
	c.send(`{"type":"fw_log","request_id":"l0","before":"","limit":10,"filter":""}`)
	fwAnswer(c, nextCall(t, c, "fw_log"), logReply(withList))
	if e := fwEndOf(t, c, "l0"); e.str("type") != "fw_log" {
		t.Fatalf("before fw_state: answer = %v", e)
	}
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateLists(fwListMalwareNew, fwListOwn))
	fwStateOf(t, c, "f1")
	for _, tc := range []struct {
		name, limit string
		reqs        []string
		good        bool
	}{
		{"good", "10", []string{withList, histBlk}, true},
		{"malformed list id", "10", []string{withAds}, false},
		{"not blocked", "10", []string{notBlocked}, false},
		{"list and rule", "10", []string{both}, false},
		{"over limit", "1", []string{histBlk, histBlk}, false},
	} {
		id := "l-" + strings.ReplaceAll(tc.name, " ", "-")
		c.send(`{"type":"fw_log","request_id":"` + id + `","before":"","limit":` + tc.limit + `,"filter":"list:malware"}`)
		call := nextCall(t, c, "fw_log")
		if call["filter"] != "list:malware" {
			t.Fatalf("call = %v", call)
		}
		fwAnswer(c, call, logReply(tc.reqs...))
		e := fwEndOf(t, c, id)
		if got := e.str("type") == "fw_log"; got != tc.good {
			t.Errorf("%s: answer = %v", tc.name, e)
		}
		if tc.good && len(e["requests"].([]any)) != 2 {
			t.Errorf("%s: requests = %v", tc.name, e["requests"])
		}
	}
	c.finish()
}

func TestHelloListsFirewallLists(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	at := map[any]int{}
	for i, v := range caps {
		at[v] = i
	}
	i, ok := at["firewall-lists"]
	if !ok || at["firewall"] != i-1 {
		t.Errorf("capabilities = %v, want firewall-lists after firewall", caps)
	}
	c.finish()
}

// A request blocked by an own list that was removed since stays in the log:
// its id is well formed, though no list of the last fw_state has it.
func TestFwLogKeepsRequestsOfARemovedList(t *testing.T) {
	gone := strings.Replace(histBlk, `"blocked":true`, `"blocked":true,"blocked_list":"u-0123456789ff"`, 1)
	c, _ := fwServer(t)
	c.send(`{"type":"fw_list","request_id":"f1"}`)
	fwAnswer(c, nextCall(t, c, "fw_list"), fwStateLists(fwListMalwareNew, fwListOwn))
	fwStateOf(t, c, "f1")
	c.send(`{"type":"fw_log","request_id":"g1","before":"","limit":10,"filter":""}`)
	fwAnswer(c, nextCall(t, c, "fw_log"), logReply(gone, histBlk))
	e := fwEndOf(t, c, "g1")
	if e.str("type") != "fw_log" || len(e["requests"].([]any)) != 2 {
		t.Fatalf("answer = %v", e)
	}
	c.finish()
}

func TestImportAnswerNamesSkippedExamples(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "intl.txt")
	body := "0.0.0.0 ok.example\n0.0.0.0 b\u00fccher.example\n9.9.9.9 evil.example\n||a\u202eb\u00e4.example^\n"
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _ := fwServer(t)
	c.send(importReq("n1", f))
	call := nextCall(t, c, "fw_list_add")
	if d := call["domains"].([]any); len(d) != 2 || d[0] != "ok.example" || d[1] != "xn--bcher-kva.example" {
		t.Fatalf("names sent to the helper: %v", d)
	}
	fwAnswer(c, call, fwStateLists(fwListMalwareNew, fwListOwn))
	e := fwStateOf(t, c, "n1")
	if e["kept"] != float64(2) || e["skipped"] != float64(2) || e["skipped_names"] != float64(1) {
		t.Fatalf("kept %v skipped %v skipped_names %v", e["kept"], e["skipped"], e["skipped_names"])
	}
	ex, _ := e["skipped_examples"].([]any)
	if len(ex) != 1 || ex[0] != "ab\u00e4.example" {
		t.Fatalf("examples %v", ex)
	}
	// A file with nothing to skip has neither field.
	g := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(g, []byte("0.0.0.0 a.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.send(importReq("n2", g))
	call = nextCall(t, c, "fw_list_add")
	fwAnswer(c, call, fwStateLists(fwListMalwareNew, fwListOwn))
	e = fwStateOf(t, c, "n2")
	_, names := e["skipped_names"]
	if _, examples := e["skipped_examples"]; names || examples {
		t.Errorf("skipped names or examples given for a clean file: %v", e)
	}
	c.finish()
}

func TestFwListRefusedReplyEndsTheHelperRequestAtOnce(t *testing.T) {
	c, s := fwServer(t)
	s.relay.shortWait = time.Hour
	s.relay.changeWait = time.Hour
	start := time.Now()
	c.send(searchReq("s1", "malware", "bad"))
	call := nextCall(t, c, "fw_list_names")
	fwAnswer(c, call, namesPart("malware", 1, 2, 0, true, "b.example", "a.example"))
	// The helper stays silent after this. Two errors come: one for the reply
	// and one for the search.
	gotReply, gotSearch := 0, 0
	for gotReply+gotSearch < 2 {
		e := c.next()
		if e.str("type") != "error" {
			t.Fatalf("got %v", e)
		}
		switch e.str("request_id") {
		case "rr":
			gotReply++
		case "s1":
			gotSearch++
			if e.str("code") != codeFwFailed {
				t.Errorf("search error = %v", e)
			}
		default:
			t.Fatalf("error for %q", e.str("request_id"))
		}
	}
	if gotReply != 1 || gotSearch != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("errors: reply %d, search %d, after %v", gotReply, gotSearch, time.Since(start))
	}
	s.relay.mu.Lock()
	open := len(s.relay.calls)
	s.relay.mu.Unlock()
	if open != 0 {
		t.Fatalf("%d helper requests still open", open)
	}
	c.noMore()
	c.finish()
}
