//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

// fakeFirewall records each call and answers with view and err.
type fakeFirewall struct {
	mu    sync.Mutex
	calls []string
	view  firewall.View
	err   error
	// ctxErr is the Err of the context of the last changing call.
	ctxErr error
	// parts is the next part AddListPart waits for, owners the owner of
	// each part, and names what ListNames gives.
	parts  int
	owners []string
	names  []string
}

func (f *fakeFirewall) note(ctx context.Context, s string) (firewall.View, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	if ctx != nil {
		f.ctxErr = ctx.Err()
	}
	return f.view, f.err
}

func (f *fakeFirewall) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeFirewall) View() (firewall.View, error) { return f.note(nil, "view") }
func (f *fakeFirewall) Add(ctx context.Context, r firewall.Rule) (firewall.View, error) {
	return f.note(ctx, "add "+r.Value)
}
func (f *fakeFirewall) Replace(ctx context.Context, r firewall.Rule) (firewall.View, error) {
	return f.note(ctx, "replace "+r.ID)
}
func (f *fakeFirewall) Remove(ctx context.Context, id string) (firewall.View, error) {
	return f.note(ctx, "remove "+id)
}
func (f *fakeFirewall) Enable(ctx context.Context, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("enable %v", on))
}
func (f *fakeFirewall) SetList(ctx context.Context, id string, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("list %s %v", id, on))
}
func (f *fakeFirewall) AddListPart(ctx context.Context, owner string, part int, last bool, name, action string, domains []string) (firewall.View, string, bool, error) {
	v, err := f.note(ctx, fmt.Sprintf("part %d %v %s %s %d", part, last, name, action, len(domains)))
	f.mu.Lock()
	gap := f.parts != part
	f.parts = part + 1
	if gap || !last && err != nil {
		f.parts = 0
	}
	f.owners = append(f.owners, owner)
	f.mu.Unlock()
	if gap {
		return firewall.View{}, "", false, errors.New("firewall: a part of the list is missing; send the list again from the start")
	}
	if err != nil || !last {
		return firewall.View{}, "", false, err
	}
	return v, "u-0123456789ab", true, nil
}
func (f *fakeFirewall) SetRule(ctx context.Context, id string, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("rule %s %v", id, on))
}
func (f *fakeFirewall) RemoveList(ctx context.Context, id string) (firewall.View, error) {
	return f.note(ctx, "remove list "+id)
}
func (f *fakeFirewall) ListNames(id string) ([]string, firewall.ListInfo, error) {
	_, err := f.note(nil, "names "+id)
	return f.names, firewall.ListInfo{Available: true, Name: "N", Version: 7}, err
}
func (f *fakeFirewall) SetCategory(ctx context.Context, category string, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("category %s %v", category, on))
}

const fwRuleID = "0123456789abcdef"

// fwOps is one request of each firewall op.
var fwOps = []string{
	`{"op":"fw_list"}`,
	`{"op":"fw_change","change":"add","rule":{"action":"block","kind":"ip","value":"203.0.113.7","direction":"out"}}`,
	`{"op":"fw_change","change":"replace","rule":{"id":"` + fwRuleID + `","action":"block","kind":"ip","value":"203.0.113.8","direction":"out"}}`,
	`{"op":"fw_change","change":"remove","rule_id":"` + fwRuleID + `"}`,
	`{"op":"fw_enable","on":true}`,
	`{"op":"fw_lists","list":"trackers","on":true}`,
}

func fwEnv(t *testing.T) (*env, *fakeFirewall) {
	t.Helper()
	e := newEnv(t)
	f := &fakeFirewall{}
	e.cfg.Firewall = f
	return e, f
}

func TestFwListAnswersWhileAJobRuns(t *testing.T) {
	e, f := fwEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	first := a.Go([]byte(`{"id":"one","op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan to start", func() bool { return e.fe.count("scan") == 1 })
	wantType(t, e.call(b, `{"op":"fw_list"}`), "fw_state")
	close(release)
	if _, _, err := first.Wait(); err != nil {
		t.Fatal(err)
	}
	if f.count() != 1 {
		t.Errorf("calls %v", f.calls)
	}
}

func TestFwChangeIsBusyWhileAJobRuns(t *testing.T) {
	e, f := fwEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	first := a.Go([]byte(`{"id":"one","op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan to start", func() bool { return e.fe.count("scan") == 1 })
	for _, raw := range fwOps[1:] {
		wantErr(t, e.call(b, raw), CodeBusy)
	}
	close(release)
	if _, _, err := first.Wait(); err != nil {
		t.Fatal(err)
	}
	if f.count() != 0 {
		t.Errorf("the firewall was called: %v", f.calls)
	}
	// Once the scan ended, the slot is free again, and the change does not
	// follow the cancel of its job.
	wantType(t, e.call(b, fwOps[4]), "fw_state")
	if f.ctxErr != nil {
		t.Errorf("the change got a context that ends: %v", f.ctxErr)
	}
}

func TestFwOpsNeedAnAdministrator(t *testing.T) {
	e, f := fwEnv(t)
	e.start()
	c := e.dial(700)
	for _, raw := range fwOps {
		wantErr(t, e.call(c, raw), CodeNotAdmin)
	}
	if f.count() != 0 {
		t.Errorf("the firewall was called: %v", f.calls)
	}
	// An administrator gets each of them.
	a := e.dial(502)
	for _, raw := range fwOps {
		wantType(t, e.call(a, raw), "fw_state")
	}
	want := []string{"view", "add 203.0.113.7", "replace " + fwRuleID, "remove " + fwRuleID, "enable true", "list trackers true"}
	if fmt.Sprint(f.calls) != fmt.Sprint(want) {
		t.Errorf("calls %v", f.calls)
	}
}

func TestFwOpsRefusedUnderAnOlderFloor(t *testing.T) {
	e, f := fwEnv(t)
	e.start(func(c *Config) { c.Floor = FloorState{Floor: 300, Older: true} })
	c := e.dial(502)
	for _, raw := range fwOps {
		wantErr(t, e.call(c, raw), CodeOlderThanBefore)
	}
	if f.count() != 0 {
		t.Errorf("the firewall was called: %v", f.calls)
	}
}

func TestFwWithoutFirewallIsUnsupported(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range fwOps {
		m := e.call(c, raw)
		wantErr(t, m, CodeUnsupported)
		if m["message"] != "the firewall is not available" {
			t.Errorf("message %v", m["message"])
		}
	}
}

func TestFwStateReply(t *testing.T) {
	v := firewall.View{
		State: firewall.State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true}, Rules: []firewall.Rule{
			{ID: "aaaaaaaaaaaaaaaa", Action: "block", Kind: "domain", Value: "example.com", Direction: "out",
				App: &firewall.App{BundleID: "com.example.app", TeamID: "ABCDE12345", Name: "Example"}, Note: "work"},
			{ID: "bbbbbbbbbbbbbbbb", Action: "allow", Kind: "ip", Value: "203.0.113.7", Direction: "both"},
			{ID: "cccccccccccccccc", Action: "block", Kind: "port", Value: "tcp 25", Direction: "in"},
		}},
		Status: []firewall.RuleStatus{
			{ID: "bbbbbbbbbbbbbbbb", Enforced: true},
			{ID: "aaaaaaaaaaaaaaaa", Enforced: false, Reason: "waits for the network filter"},
		},
		Cut: true, Active: true, ApplyError: "pf could not be turned on\nnow",
	}
	got := string(fwStateReply("r1", v))
	want := `{"id":"r1","type":"fw_state","enabled":true,"engine":"pf","active":true,"rules":[` +
		`{"id":"aaaaaaaaaaaaaaaa","action":"block","kind":"domain","value":"example.com","direction":"out",` +
		`"app":{"bundle_id":"com.example.app","team_id":"ABCDE12345","name":"Example"},"note":"work","enforced":false,"reason":"waits for the network filter"},` +
		`{"id":"bbbbbbbbbbbbbbbb","action":"allow","kind":"ip","value":"203.0.113.7","direction":"both","enforced":true},` +
		`{"id":"cccccccccccccccc","action":"block","kind":"port","value":"tcp 25","direction":"in","enforced":false}],` +
		`"lists":` + emptyLists("trackers") + `,"cut":true,"truncated":false,"error":"pf could not be turned on now"}`
	if got != want {
		t.Errorf("reply\n got %s\nwant %s", got, want)
	}
	// An empty view: never null lists, no error field.
	got = string(fwStateReply("", firewall.View{}))
	want = `{"type":"fw_state","enabled":false,"engine":"pf","active":false,"rules":[],"lists":` + emptyLists() + `,"cut":false,"truncated":false}`
	if got != want {
		t.Errorf("empty reply\n got %s\nwant %s", got, want)
	}
}

// emptyLists is the lists of fw_state without list data: the catalogue in
// its order, the security lists on by default, and also the lists named on.
func emptyLists(on ...string) string {
	var parts []string
	for _, l := range firewall.Catalogue() {
		o := l.Default
		for _, x := range on {
			o = o || x == l.ID
		}
		country := ""
		if l.Country != "" {
			country = fmt.Sprintf(`,"country":%q`, l.Country)
		}
		parts = append(parts, fmt.Sprintf(`{"id":%q,"on":%v,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,"category":%q,"action":"block","builtin":true,"default":%v%s}`, l.ID, o, l.Category, l.Default, country))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestFwStateTruncates(t *testing.T) {
	var v firewall.View
	for i := 0; i < firewall.MaxRules; i++ {
		v.State.Rules = append(v.State.Rules, firewall.Rule{ID: fmt.Sprintf("%016x", i), Action: "block", Kind: "domain",
			Value: strings.Repeat("a", 60) + fmt.Sprintf("%d.example.com", i), Direction: "out", Note: strings.Repeat("n", 200),
			App: &firewall.App{BundleID: strings.Repeat("b", 100), Name: strings.Repeat("c", 100)}})
	}
	b := fwStateReply("r", v)
	var m fwStateMsg
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxNetReplyBytes || !m.Truncated || len(m.Rules) == 0 || len(m.Rules) >= firewall.MaxRules {
		t.Fatalf("%d bytes, %d rules, truncated %v", len(b), len(m.Rules), m.Truncated)
	}
	if m.Rules[0].ID != fmt.Sprintf("%016x", 0) {
		t.Errorf("the first rule is %s", m.Rules[0].ID)
	}
}

func TestFwErrorsMapToCodes(t *testing.T) {
	e, f := fwEnv(t)
	var logged []string
	var mu sync.Mutex
	e.start(func(c *Config) {
		c.Log = func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() }
	})
	c := e.dial(502)
	cases := []struct {
		err       error
		code, msg string
	}{
		{errors.New("firewall: the same rule already exists"), CodeBadRequest, "the same rule already exists"},
		{firewall.ErrNoRule, CodeBadRequest, "no such rule"},
		{firewall.ErrClosed, CodeBusy, "the helper is leaving"},
		{fmt.Errorf("%w: %v", firewall.ErrLoad, errors.New("firewall: cannot open the rule file: open /Library/Application Support/Preen/firewall.json: denied")),
			CodeFailed, "the firewall rules could not be read"},
		{fmt.Errorf("%w: %v", firewall.ErrSave, errors.New("firewall: cannot write the rule file: open /Library/Application Support/Preen/.x.tmp: full")),
			CodeFailed, "the firewall rules could not be saved"},
		{errors.New("something at /private/var/x"), CodeFailed, "the firewall change failed"},
	}
	for _, k := range cases {
		f.mu.Lock()
		f.err = k.err
		f.mu.Unlock()
		for _, raw := range fwOps {
			m := e.call(c, raw)
			wantErr(t, m, k.code)
			if m["message"] != k.msg {
				t.Errorf("%v: message %v", k.err, m["message"])
			}
			if b, _ := json.Marshal(m); strings.Contains(string(b), "/Library") || strings.Contains(string(b), "/private") {
				t.Errorf("a path is in the reply: %s", b)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(logged, "\n")
	if !strings.Contains(joined, "/Library/Application Support/Preen/firewall.json") || !strings.Contains(joined, ".x.tmp") {
		t.Errorf("the real error is not in the log: %v", logged)
	}
}

func TestHelloNamesFirewallOnlyWhenPresent(t *testing.T) {
	e := newEnv(t)
	e.start()
	h := e.call(e.dial(502), `{"op":"hello"}`)
	if fmt.Sprint(h["capabilities"]) != "[protect]" {
		t.Errorf("without a firewall: %v", h["capabilities"])
	}
	e2, _ := fwEnv(t)
	e2.svc += ".fw"
	e2.start()
	h = e2.call(e2.dial(502), `{"op":"hello"}`)
	if fmt.Sprint(h["capabilities"]) != "[protect firewall]" {
		t.Errorf("with a firewall: %v", h["capabilities"])
	}
}
