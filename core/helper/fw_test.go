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

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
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
	// dropped is the owners DropStage was called for.
	dropped []string
	names   []string
	timer   int64
	// enter, when set, gets a value as a changing call starts, and hold, when
	// set, keeps that call until it is closed.
	enter chan struct{}
	hold  chan struct{}
}

func (f *fakeFirewall) note(ctx context.Context, s string) (firewall.View, error) {
	if ctx != nil && f.enter != nil {
		f.enter <- struct{}{}
		<-f.hold
	}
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

func (f *fakeFirewall) TimerAt() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.timer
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
func (f *fakeFirewall) DropStage(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropped = append(f.dropped, owner)
	f.parts = 0
}
func (f *fakeFirewall) SetRule(ctx context.Context, id string, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("rule %s %v", id, on))
}
func (f *fakeFirewall) SetStrict(ctx context.Context, on bool) (firewall.View, error) {
	return f.note(ctx, fmt.Sprintf("strict %v", on))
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

// A firewall change is not refused because a scan goes on, and it does not
// follow the cancel of the scan.
func TestAFirewallChangeIsTakenWhileAScanRuns(t *testing.T) {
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
		wantType(t, e.call(b, raw), "fw_state")
	}
	if f.count() != len(fwOps)-1 {
		t.Errorf("calls %v", f.calls)
	}
	if f.ctxErr != nil {
		t.Errorf("the change got a context that ends: %v", f.ctxErr)
	}
	close(release)
	if _, _, err := first.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestAScanIsTakenWhileAFirewallChangeRuns(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a, b := e.dial(502), e.dial(502)
	change := a.Go([]byte(fwOps[4]))
	<-f.enter
	wantType(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	close(f.hold)
	if _, _, err := change.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestASecondFirewallChangeIsRefusedWhileTheFirstRuns(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a, b := e.dial(502), e.dial(502)
	change := a.Go([]byte(fwOps[4]))
	<-f.enter
	for _, raw := range fwOps[1:] {
		m := e.call(b, raw)
		wantErr(t, m, CodeBusy)
		if !strings.Contains(fmt.Sprint(m), "another firewall change is going on") {
			t.Errorf("text: %s", m)
		}
	}
	close(f.hold)
	if _, _, err := change.Wait(); err != nil {
		t.Fatal(err)
	}
	if f.count() != 1 {
		t.Errorf("a refused change reached the firewall: %v", f.calls)
	}
	// The slot is free again.
	f.enter = nil
	wantType(t, e.call(b, fwOps[4]), "fw_state")
}

func TestExitIsRefusedWhileAFirewallChangeRuns(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a, b := e.dial(502), e.dial(503)
	change := a.Go([]byte(fwOps[4]))
	<-f.enter
	m := e.call(b, `{"op":"exit"}`)
	wantErr(t, m, CodeBusy)
	if !strings.Contains(fmt.Sprint(m), "a scan or run is going on") {
		t.Errorf("text: %s", m)
	}
	select {
	case <-e.h.ExitRequested():
		t.Fatal("exit was honoured during a firewall change")
	default:
	}
	close(f.hold)
	change.Wait()
	wantType(t, e.call(b, `{"op":"exit"}`), "ok")
}

func TestTheHelperStaysWhileAFirewallChangeRuns(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a := e.dial(502)
	wantType(t, e.call(a, `{"op":"hello"}`), "hello")
	before := e.h.Idle().Holding()
	change := a.Go([]byte(fwOps[4]))
	<-f.enter
	if n := e.h.Idle().Holding(); n != before+1 {
		t.Errorf("holding %d, want %d", n, before+1)
	}
	if e.h.TryClose() {
		t.Error("TryClose during a firewall change")
	}
	close(f.hold)
	change.Wait()
	if n := e.h.Idle().Holding(); n != before {
		t.Errorf("holding %d after the change, want %d", n, before)
	}
	e.h.mu.Lock()
	left := e.h.fwJob
	e.h.mu.Unlock()
	if left != nil {
		t.Error("the slot was not given back")
	}
}

func (e *env) fwCtxErr() error {
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	if e.h.fwJob == nil {
		return errors.New("no firewall change")
	}
	return e.h.fwJob.ctx.Err()
}

func TestCancelEndsARunningFirewallChange(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a, b := e.dial(502), e.dial(502)
	change := a.Go([]byte(`{"id":"fw1","op":"fw_enable","on":true}`))
	<-f.enter
	if err := e.fwCtxErr(); err != nil {
		t.Fatalf("ended before the cancel: %v", err)
	}
	// Another connection cannot end it.
	wantType(t, e.call(b, `{"op":"cancel","request":"fw1"}`), "ok")
	if err := e.fwCtxErr(); err != nil {
		t.Errorf("another connection ended it: %v", err)
	}
	wantType(t, e.call(a, `{"op":"cancel","request":"other"}`), "ok")
	if err := e.fwCtxErr(); err != nil {
		t.Errorf("a wrong id ended it: %v", err)
	}
	wantType(t, e.call(a, `{"op":"cancel","request":"fw1"}`), "ok")
	if err := e.fwCtxErr(); err == nil {
		t.Error("the cancel did not reach the change")
	}
	close(f.hold)
	change.Wait()
	// Once started, the change is set to its end.
	if f.ctxErr != nil {
		t.Errorf("the change got a context that ends: %v", f.ctxErr)
	}
}

func TestAClosedConnectionEndsItsFirewallChange(t *testing.T) {
	e, f := fwEnv(t)
	f.enter, f.hold = make(chan struct{}), make(chan struct{})
	e.start()
	a := e.dial(502)
	change := a.Go([]byte(fwOps[4]))
	<-f.enter
	if err := e.fwCtxErr(); err != nil {
		t.Fatalf("ended before the close: %v", err)
	}
	go a.Close() // Close waits for the call, so it runs apart
	waitFor(t, "the context to end", func() bool { return e.fwCtxErr() != nil })
	close(f.hold)
	change.Wait()
}

func TestAFirewallChangeFromSomeoneNotAllowedIsStillRefused(t *testing.T) {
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
	a, user := e.dial(502), e.dial(700)
	first := a.Go([]byte(`{"id":"one","op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan to start", func() bool { return e.fe.count("scan") == 1 })
	for _, raw := range fwOps[1:] {
		wantErr(t, e.call(user, raw), CodeNotAdmin)
	}
	close(release)
	first.Wait()
	for _, raw := range fwOps[1:] {
		wantErr(t, e.call(user, raw), CodeNotAdmin)
	}
	if f.count() != 0 {
		t.Errorf("the firewall was called: %v", f.calls)
	}
	e.h.mu.Lock()
	taken := e.h.fwJob != nil
	e.h.mu.Unlock()
	if taken {
		t.Error("a refused change holds the slot")
	}
}

func TestTheJobSlotStillRefusesASecondScan(t *testing.T) {
	e, _ := fwEnv(t)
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
	m := e.call(b, `{"op":"scan","modules":["cleanup"]}`)
	wantErr(t, m, CodeBusy)
	if !strings.Contains(fmt.Sprint(m), "another scan or run is going on") {
		t.Errorf("text: %s", m)
	}
	wantErr(t, e.call(b, `{"op":"free"}`), CodeBusy)
	if e.fe.count("scan") != 1 {
		t.Error("a busy scan reached the engine")
	}
	close(release)
	first.Wait()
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
	want := `{"id":"r1","type":"fw_state","enabled":true,"strict":false,"engine":"pf","active":true,"rules":[` +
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
	want = `{"type":"fw_state","enabled":false,"strict":false,"engine":"pf","active":false,"rules":[],"lists":` + emptyLists() + `,"cut":false,"truncated":false}`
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
		if o {
			country += `,"reason":"Waiting for data. Sign in to get it."`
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

func TestFwStateReplyCarriesCutSources(t *testing.T) {
	v := firewall.View{Cut: true, CutSources: []firewall.CutSource{
		{ID: "trackers", Name: "trackers", Kept: 40000, Dropped: 20000},
		{ID: "0000000000000001", Name: "SE", Dropped: 300000, Reason: firewall.CutTooLarge},
	}}
	var m struct {
		Cut        bool       `json:"cut"`
		CutSources []fwCutMsg `json:"cut_sources"`
	}
	if err := json.Unmarshal(fwStateReply("r1", v), &m); err != nil {
		t.Fatal(err)
	}
	if !m.Cut || len(m.CutSources) != 2 || m.CutSources[0].Dropped != 20000 || m.CutSources[1].Reason != "too-large" {
		t.Errorf("reply %+v", m)
	}
	// Nothing cut: the field is not there.
	if got := string(fwStateReply("r1", firewall.View{})); strings.Contains(got, "cut_sources") {
		t.Errorf("empty view: %s", got)
	}
}

func TestStateSaysWhenAGuardHostWasKept(t *testing.T) {
	v := firewall.View{Guarded: []string{"mesu.apple.com", "swscan.apple.com"}}
	var m struct {
		Guarded      bool `json:"guarded"`
		GuardedNames int  `json:"guarded_names"`
	}
	if err := json.Unmarshal(fwStateReply("r1", v), &m); err != nil {
		t.Fatal(err)
	}
	if !m.Guarded || m.GuardedNames != 2 {
		t.Errorf("reply %+v", m)
	}
	// Nothing kept: the fields are not there.
	if got := string(fwStateReply("r1", firewall.View{})); strings.Contains(got, "guarded") {
		t.Errorf("empty view: %s", got)
	}
}
