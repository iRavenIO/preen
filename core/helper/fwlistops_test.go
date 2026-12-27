//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/nethist"
)

// pfOK answers every pfctl call as a pf that works.
type pfOK struct{}

func (pfOK) Run(ctx context.Context, args []string) (string, string, int, error) {
	if len(args) == 1 && args[0] == "-E" {
		return "", "pf enabled\nToken : 12345678901234\n", 0, nil
	}
	if len(args) == 2 && args[0] == "-s" && args[1] == "rules" {
		return "anchor \"com.apple/*\" all\n", "", 0, nil
	}
	if len(args) == 4 && args[2] == "-s" && args[3] == "rules" {
		return "block drop out quick on ! lo0 inet from any to <preen_block_out>\n", "", 0, nil
	}
	if len(args) == 2 && args[0] == "-s" && args[1] == "info" {
		return "Status: Enabled for 0 days\n", "", 0, nil
	}
	return "", "", 0, nil
}

// realFirewall is a firewall service on a temporary folder, with a pf that
// does nothing; its lists folder is returned too.
func realFirewall(t *testing.T) (*firewall.Service, string) {
	t.Helper()
	dir := t.TempDir()
	s := &firewall.Service{Path: filepath.Join(dir, "firewall.json"), PF: firewall.PF{Runner: pfOK{}, Dir: filepath.Join(dir, "firewall")},
		ListsDir: filepath.Join(dir, "lists")}
	t.Cleanup(s.Close)
	return s, s.ListsDir
}

func listEnv(t *testing.T) (*env, *firewall.Service, string) {
	t.Helper()
	e := newEnv(t)
	s, dir := realFirewall(t)
	e.start(func(c *Config) { c.Firewall = s })
	return e, s, dir
}

func partReq(part int, last bool, domains []string) string {
	b, _ := json.Marshal(map[string]any{"op": "fw_list_add", "name": "Work", "action": "block", "domains": domains, "part": part, "last": last})
	return string(b)
}

func listNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("h%06d.example", i)
	}
	return out
}

func stagingFiles(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, ".staging-*"))
	return m
}

func TestFwListAddParts(t *testing.T) {
	e, s, dir := listEnv(t)
	c := e.dial(502)
	all := listNames(4500)
	for i := 0; i < 2; i++ {
		m := e.call(c, partReq(i, false, all[i*2000:(i+1)*2000]))
		wantType(t, m, "fw_list_part")
		if m["part"] != float64(i) {
			t.Fatalf("part %v", m)
		}
		if len(stagingFiles(t, dir)) != 1 {
			t.Fatalf("staging %v", stagingFiles(t, dir))
		}
	}
	m := e.call(c, partReq(2, true, all[4000:]))
	wantType(t, m, "fw_state")
	if len(stagingFiles(t, dir)) != 0 {
		t.Fatal("the staging file stays")
	}
	v, err := s.View()
	if err != nil || len(v.UserLists) != 1 || v.UserLists[0].Domains != 4500 || v.UserLists[0].Name != "Work" {
		t.Fatalf("%v %+v", err, v.UserLists)
	}
	id := v.UserLists[0].ID
	if fi, err := os.Stat(filepath.Join(dir, id+".json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("list file %v %v", fi, err)
	}
	// The names come back in parts of 1,500, in order.
	var got []string
	for p := 0; ; p++ {
		m := e.call(c, fmt.Sprintf(`{"op":"fw_list_names","list":%q,"part":%d}`, id, p))
		wantType(t, m, "fw_list_names")
		for _, d := range m["domains"].([]any) {
			got = append(got, d.(string))
		}
		if m["count"] != 4500.0 || m["name"] != "Work" {
			t.Fatalf("%v %v", m["count"], m["name"])
		}
		if m["last"] == true {
			break
		}
	}
	if !slices.Equal(got, all) {
		t.Fatalf("names back %d", len(got))
	}
	wantErr(t, e.call(c, fmt.Sprintf(`{"op":"fw_list_names","list":%q,"part":3}`, id)), CodeBadRequest)
	wantErr(t, e.call(c, `{"op":"fw_list_names","list":"u-000000000000","part":0}`), CodeBadRequest)
	// A part holds at most 2,000 names, and only plain host names.
	wantErr(t, e.call(c, partReq(0, true, listNames(2001))), CodeBadRequest)
	for _, bad := range []string{"Example.com", "../x", "a b", "1.2.3.4", ""} {
		wantErr(t, e.call(c, partReq(0, true, []string{bad})), CodeBadRequest)
	}
}

func TestFwListAddGapDropsStaging(t *testing.T) {
	e, s, dir := listEnv(t)
	c, other := e.dial(502), e.dial(502)
	all := listNames(10)
	wantType(t, e.call(c, partReq(0, false, all[:3])), "fw_list_part")
	// A part that is not the next one drops the staging file.
	wantErr(t, e.call(c, partReq(2, true, all[3:])), CodeBadRequest)
	if len(stagingFiles(t, dir)) != 0 {
		t.Fatal("a gap left the staging file")
	}
	// After the gap the list must start again.
	wantErr(t, e.call(c, partReq(1, true, all[3:])), CodeBadRequest)
	// A part from another connection is a gap too.
	wantType(t, e.call(c, partReq(0, false, all[:3])), "fw_list_part")
	wantErr(t, e.call(other, partReq(1, true, all[3:])), CodeBadRequest)
	if len(stagingFiles(t, dir)) != 0 {
		t.Fatal("another connection's part left the staging file")
	}
	// Names out of order across parts drop it.
	wantType(t, e.call(c, partReq(0, false, all[3:])), "fw_list_part")
	wantErr(t, e.call(c, partReq(1, true, all[:3])), CodeBadRequest)
	if len(stagingFiles(t, dir)) != 0 {
		t.Fatal("names out of order left the staging file")
	}
	// Sixty seconds without a part drop it.
	old := firewall.StageTimeout
	firewall.StageTimeout = 50 * time.Millisecond
	t.Cleanup(func() { firewall.StageTimeout = old })
	wantType(t, e.call(c, partReq(0, false, all[:3])), "fw_list_part")
	waitFor(t, "the staging file to go", func() bool { return len(stagingFiles(t, dir)) == 0 })
	wantErr(t, e.call(c, partReq(1, true, all[3:])), CodeBadRequest)
	if v, _ := s.View(); len(v.UserLists) != 0 {
		t.Fatalf("a list was saved: %+v", v.UserLists)
	}
}

func TestFwListRemoveLeavesOtherFiles(t *testing.T) {
	e, s, dir := listEnv(t)
	c := e.dial(502)
	wantType(t, e.call(c, partReq(0, true, []string{"a.example"})), "fw_state")
	wantType(t, e.call(c, partReq(0, true, []string{"b.example"})), "fw_state")
	v, _ := s.View()
	if len(v.UserLists) != 2 {
		t.Fatalf("%+v", v.UserLists)
	}
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := v.UserLists[1].ID
	m := e.call(c, fmt.Sprintf(`{"op":"fw_list_remove","list":%q}`, v.UserLists[0].ID))
	wantType(t, m, "fw_state")
	ents, _ := os.ReadDir(dir)
	var left []string
	for _, x := range ents {
		left = append(left, x.Name())
	}
	if !slices.Equal(left, []string{"notes.txt", keep + ".json"}) {
		t.Fatalf("left %v", left)
	}
	// A built-in list, a missing list and a name that is not an id are refused.
	wantErr(t, e.call(c, `{"op":"fw_list_remove","list":"malware"}`), CodeBadRequest)
	wantErr(t, e.call(c, `{"op":"fw_list_remove","list":"u-000000000000"}`), CodeBadRequest)
	wantErr(t, e.call(c, `{"op":"fw_list_remove","list":"../notes.txt"}`), CodeBadRequest)
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
	// fw_category turns every list of a category in one change.
	m = e.call(c, `{"op":"fw_category","category":"custom","on":false}`)
	wantType(t, m, "fw_state")
	for _, l := range m["lists"].([]any) {
		if x := l.(map[string]any); x["category"] == "custom" && x["on"] != false {
			t.Fatalf("still on %v", x)
		}
	}
	wantErr(t, e.call(c, `{"op":"fw_category","category":"nope","on":false}`), CodeBadRequest)
}

// listOps is one request of each list op.
var listOps = []string{
	`{"op":"fw_list_add","name":"Work","action":"block","domains":["a.example"],"part":0,"last":true}`,
	`{"op":"fw_list_remove","list":"u-0123456789ab"}`,
	`{"op":"fw_list_names","list":"malware","part":0}`,
	`{"op":"fw_category","category":"content","on":true}`,
	`{"op":"fw_log","before":"","limit":10,"filter":""}`,
	`{"op":"fw_category","category":"geography","on":true}`,
	`{"op":"fw_log","before":"","limit":10,"filter":"cat:geography"}`,
	`{"op":"fw_log","before":"","limit":10,"filter":"list:geo-kp"}`,
}

func TestFwListOpsNeedAdministrator(t *testing.T) {
	e, f := fwEnv(t)
	e.start()
	c := e.dial(700)
	for _, raw := range listOps {
		wantErr(t, e.call(c, raw), CodeNotAdmin)
	}
	if f.count() != 0 {
		t.Errorf("the firewall was called: %v", f.calls)
	}
	a := e.dial(502)
	for i, raw := range listOps {
		want := []string{"fw_state", "fw_state", "fw_list_names", "fw_state", "fw_log", "fw_state", "fw_log", "fw_log"}[i]
		wantType(t, e.call(a, raw), want)
	}
	// No op of the list takes a path or a field of another op.
	for _, raw := range []string{
		`{"op":"fw_list_add","name":"W","action":"block","domains":[],"part":0,"last":true,"path":"/tmp/x"}`,
		`{"op":"fw_list_remove","list":"u-0123456789ab","rule_id":"0123456789abcdef"}`,
		`{"op":"fw_list_add","name":"W","action":"remove","domains":[],"part":0,"last":true}`,
		`{"op":"fw_list_add","name":"W\n","action":"block","domains":[],"part":0,"last":true}`,
		`{"op":"fw_list_add","name":"W","action":"block","domains":[],"part":-1,"last":true}`,
		`{"op":"fw_log","before":"","limit":0,"filter":""}`,
		`{"op":"fw_log","before":"","limit":201,"filter":""}`,
		`{"op":"fw_log","before":"","limit":10,"filter":"cat:nope"}`,
		`{"op":"fw_log","before":"","limit":10,"filter":"list:../x"}`,
		`{"op":"fw_log","before":"","limit":10,"filter":"all"}`,
		`{"op":"fw_log","before":"` + strings.Repeat("a", 65) + `","limit":10,"filter":""}`,
	} {
		wantErr(t, e.call(a, raw), CodeBadRequest)
	}
}

func TestFwLogFilters(t *testing.T) {
	r := newHistRig(t, nil)
	e := newEnv(t)
	e.start(func(c *Config) { c.History = r.h; c.Firewall = &fakeFirewall{} })
	put := func(seq uint64, list, rule string, blocked bool) {
		q := nethist.Request{Seq: seq, At: r.now().Unix() - 100 + int64(seq), AppKey: "com.apple.mail", App: "Mail", IP: "93.184.216.34",
			Port: 443, Proto: "TCP", Direction: "outgoing", Country: "US"}
		if blocked {
			q.Blocked, q.BlockedBy, q.BlockedList, q.BlockedRule = true, "x", list, rule
		}
		if err := r.h.store.Append(q); err != nil {
			t.Fatal(err)
		}
	}
	put(1, "malware", "", true)
	put(2, "trackers", "", true)
	put(3, "", "0123456789abcdef", true)
	put(4, "u-0123456789ab", "", true)
	put(5, "", "", false)
	put(6, "", "", true) // an old record: blocked, by nothing named
	put(7, "geo-kp", "", true)
	c := e.dial(502)
	seqsOf := func(filter string) string {
		m := e.call(c, fmt.Sprintf(`{"op":"fw_log","before":"","limit":200,"filter":%q}`, filter))
		wantType(t, m, "fw_log")
		if m["next"] != "" {
			t.Fatalf("next %v", m["next"])
		}
		var out []string
		for _, x := range m["requests"].([]any) {
			out = append(out, fmt.Sprint(x.(map[string]any)["blocked_list"], "/", x.(map[string]any)["blocked_rule"]))
		}
		return strings.Join(out, ",")
	}
	for filter, want := range map[string]string{
		"":                    "geo-kp/<nil>,<nil>/<nil>,u-0123456789ab/<nil>,<nil>/0123456789abcdef,trackers/<nil>,malware/<nil>",
		"rules":               "<nil>/0123456789abcdef",
		"cat:security":        "malware/<nil>",
		"cat:ads":             "trackers/<nil>",
		"cat:custom":          "u-0123456789ab/<nil>",
		"cat:content":         "",
		"cat:geography":       "geo-kp/<nil>",
		"list:geo-kp":         "geo-kp/<nil>",
		"list:trackers":       "trackers/<nil>",
		"list:u-0123456789ab": "u-0123456789ab/<nil>",
	} {
		if got := seqsOf(filter); got != want {
			t.Errorf("%q: %s, want %s", filter, got, want)
		}
	}
	// Paging: one at a time, with the cursor.
	m := e.call(c, `{"op":"fw_log","before":"","limit":1,"filter":""}`)
	next, _ := m["next"].(string)
	if next == "" {
		t.Fatal("no next")
	}
	wantType(t, e.call(c, fmt.Sprintf(`{"op":"fw_log","before":%q,"limit":1,"filter":""}`, next)), "fw_log")
	wantErr(t, e.call(c, `{"op":"fw_log","before":"nope","limit":1,"filter":""}`), CodeBadRequest)
}

func TestAClosedConnectionDropsItsStagedList(t *testing.T) {
	e, _, dir := listEnv(t)
	c := e.dial(502)
	wantType(t, e.call(c, partReq(0, false, listNames(100))), "fw_list_part")
	if len(stagingFiles(t, dir)) != 1 {
		t.Fatalf("staging %v", stagingFiles(t, dir))
	}
	c.Close()
	waitFor(t, "the staging file to go", func() bool { return len(stagingFiles(t, dir)) == 0 })
	// The next part of that list, from a new connection, is a gap.
	c2 := e.dial(502)
	wantErr(t, e.call(c2, partReq(1, true, listNames(100))), CodeBadRequest)
}

func TestAClosedConnectionLeavesAnotherConnectionsStage(t *testing.T) {
	e, s, dir := listEnv(t)
	a := e.dial(502)
	b := e.dial(502)
	wantType(t, e.call(a, partReq(0, false, listNames(100))), "fw_list_part")
	// Open and close a connection that owns no stage.
	wantType(t, e.call(b, `{"op":"fw_list"}`), "fw_state")
	b.Close()
	if len(stagingFiles(t, dir)) != 1 {
		t.Fatalf("the other connection's stage was touched: %v", stagingFiles(t, dir))
	}
	wantType(t, e.call(a, partReq(1, true, listNames(200)[100:])), "fw_state")
	if v, err := s.View(); err != nil || len(v.UserLists) != 1 || v.UserLists[0].Domains != 200 {
		t.Fatalf("%v %+v", err, v.UserLists)
	}
}

func TestAClosedConnectionCallsDropStageWithItsOwner(t *testing.T) {
	e, f := fwEnv(t)
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, partReq(0, false, []string{"a.example"})), "fw_list_part")
	c.Close()
	waitFor(t, "DropStage", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.dropped) == 1 })
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.owners) != 1 || f.dropped[0] != f.owners[0] {
		t.Errorf("owners %v dropped %v", f.owners, f.dropped)
	}
}
