package firewall

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// svcRunner is a fake pfctl that is safe for many goroutines. It records each
// argument list, can fail a call, and fails the test if two calls overlap or a
// call gets a context that was cancelled.
type svcRunner struct {
	asked   int
	t       *testing.T
	mu      sync.Mutex
	calls   [][]string
	running int
	fail    map[string]answer
	// before is called at the start of each call, outside the lock.
	before func(args []string)
	// slow makes each call take a moment, so that overlaps would show.
	slow time.Duration
}

func (r *svcRunner) Run(ctx context.Context, args []string) (string, string, int, error) {
	r.mu.Lock()
	r.running++
	if r.running > 1 {
		r.t.Error("two pfctl runs at the same time")
	}
	_, read := goodRules(callKey(args))
	if callKey(args) == "-s" || read {
		r.asked++
	} else {
		r.calls = append(r.calls, append([]string(nil), args...))
	}
	a, failed := r.fail[callKey(args)]
	if !failed && callKey(args) == "-s" {
		a, failed = answer{stdout: "Status: Enabled for 0 days\n"}, true
	}
	if out, ok := goodRules(callKey(args)); !failed && ok {
		a, failed = answer{stdout: out}, true
	}
	before := r.before
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.running--
		r.mu.Unlock()
	}()
	if ctx.Err() != nil {
		r.t.Errorf("pfctl %v got a cancelled context", args)
	}
	if before != nil {
		before(args)
	}
	if r.slow > 0 {
		time.Sleep(r.slow)
	}
	if failed {
		return a.stdout, a.stderr, a.exit, a.err
	}
	if callKey(args) == "-E" {
		return "", "pf enabled\nToken : 12345678901234\n", 0, nil
	}
	return "", "", 0, nil
}

func (r *svcRunner) keys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		out = append(out, callKey(c))
	}
	return out
}

func newService(t *testing.T) (*Service, *svcRunner) {
	t.Helper()
	setBoot(t, "1000")
	old := isRoot
	isRoot = func() bool { return false }
	t.Cleanup(func() { isRoot = old })
	dir := t.TempDir()
	r := &svcRunner{t: t, fail: map[string]answer{}}
	return &Service{Path: filepath.Join(dir, "firewall.json"), PF: PF{Runner: r, Dir: filepath.Join(dir, "firewall")}}, r
}

func blockIP(v string) Rule {
	return Rule{Action: Block, Kind: KindIP, Value: v, Direction: Out}
}

func saveState(t *testing.T, s *Service, st State) {
	t.Helper()
	if err := Save(s.Path, st); err != nil {
		t.Fatal(err)
	}
}

func has(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}

func TestServiceAddSavesThenApplies(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	var first sync.Once
	sawRule := false
	r.before = func([]string) {
		first.Do(func() {
			b, err := os.ReadFile(s.Path)
			sawRule = err == nil && strings.Contains(string(b), "203.0.113.7")
		})
	}
	v, err := s.Add(context.Background(), blockIP("203.0.113.7"))
	if err != nil {
		t.Fatal(err)
	}
	if !sawRule {
		t.Error("pfctl ran before the rule was saved")
	}
	if v.ApplyError != "" || !v.Active || len(v.State.Rules) != 1 || len(v.Status) != 1 {
		t.Fatalf("view %+v", v)
	}
	if k := r.keys(); len(k) != 4 || k[3] != "-E" {
		t.Errorf("calls %v", k)
	}
}

func TestServiceAddSetsItsOwnID(t *testing.T) {
	s, _ := newService(t)
	v, err := s.Add(context.Background(), blockIP("203.0.113.7"))
	if err != nil {
		t.Fatal(err)
	}
	if !validID(v.State.Rules[0].ID) {
		t.Errorf("id %q", v.State.Rules[0].ID)
	}
	r := blockIP("203.0.113.8")
	r.ID = NewID()
	if _, err := s.Add(context.Background(), r); err == nil || !strings.HasPrefix(err.Error(), "firewall: ") {
		t.Errorf("a new rule with an id: %v", err)
	}
	st, _ := Load(s.Path)
	if len(st.Rules) != 1 {
		t.Errorf("rules %v", st.Rules)
	}
}

func TestServiceRefusedRuleSavesAndRunsNothing(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	before, _ := os.ReadFile(s.Path)
	for _, bad := range []Rule{blockIP("127.0.0.1"), {Action: "drop", Kind: KindIP, Value: "203.0.113.7", Direction: Out},
		{Action: Block, Kind: KindDomain, Value: "not a name", Direction: Out}} {
		_, err := s.Add(context.Background(), bad)
		if err == nil || !strings.HasPrefix(err.Error(), "firewall: ") || errors.Is(err, ErrLoad) || errors.Is(err, ErrSave) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if after, _ := os.ReadFile(s.Path); string(after) != string(before) {
		t.Error("the file changed")
	}
	if k := r.keys(); len(k) != 0 {
		t.Errorf("calls %v", k)
	}
}

func TestServiceRemoveUnknownID(t *testing.T) {
	s, r := newService(t)
	if _, err := s.Remove(context.Background(), NewID()); !errors.Is(err, ErrNoRule) {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) || len(r.keys()) != 0 {
		t.Errorf("saved or ran: %v %v", err, r.keys())
	}
}

func TestServiceReplaceUnknownID(t *testing.T) {
	s, r := newService(t)
	v, err := s.Add(context.Background(), blockIP("203.0.113.7"))
	if err != nil {
		t.Fatal(err)
	}
	n := len(r.keys())
	x := blockIP("203.0.113.9")
	x.ID = NewID()
	if _, err := s.Replace(context.Background(), x); !errors.Is(err, ErrNoRule) {
		t.Fatalf("%v", err)
	}
	if len(r.keys()) != n {
		t.Error("pfctl ran")
	}
	// A known id is replaced.
	x.ID = v.State.Rules[0].ID
	v, err = s.Replace(context.Background(), x)
	if err != nil || v.State.Rules[0].Value != "203.0.113.9" {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestServiceDisabledChangeClearsAndNeverEnables(t *testing.T) {
	s, r := newService(t)
	v, err := s.Add(context.Background(), blockIP("203.0.113.7"))
	if err != nil || v.Active || v.ApplyError != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if k := r.keys(); len(k) != 1 || k[0] != "-a -F" {
		t.Errorf("calls %v", k)
	}
	if has(r.keys(), "-E") {
		t.Error("pf was turned on")
	}
}

func TestServiceEnableOffClears(t *testing.T) {
	s, r := newService(t)
	if _, err := s.Add(context.Background(), blockIP("203.0.113.7")); err != nil {
		t.Fatal(err)
	}
	v, err := s.Enable(context.Background(), true)
	if err != nil || !v.Active || !v.State.Enabled {
		t.Fatalf("%+v %v", v, err)
	}
	n := len(r.keys())
	v, err = s.Enable(context.Background(), false)
	if err != nil || v.Active || v.State.Enabled || v.ApplyError != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if k := r.keys()[n:]; len(k) != 2 || k[0] != "-a -F" || k[1] != "-X" {
		t.Errorf("calls %v", k)
	}
	// The same value again still clears.
	n = len(r.keys())
	if _, err := s.Enable(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if k := r.keys()[n:]; len(k) != 1 || k[0] != "-a -F" {
		t.Errorf("calls %v", k)
	}
}

func TestServiceApplyFailureKeepsRulesAndReportsIt(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	r.fail["-a -f"] = answer{stderr: "pfctl: syntax error\n", exit: 1}
	v, err := s.Add(context.Background(), blockIP("203.0.113.7"))
	if err != nil {
		t.Fatalf("an apply failure is an error of the call: %v", err)
	}
	if v.ApplyError == "" || !strings.Contains(v.ApplyError, "earlier rules still apply") || v.Active {
		t.Errorf("view %+v", v)
	}
	st, err := Load(s.Path)
	if err != nil || len(st.Rules) != 1 {
		t.Errorf("the saved rules %+v %v", st, err)
	}
}

func TestServiceBadFileIsAnErrorNotAnEmptyList(t *testing.T) {
	s, r := newService(t)
	// A link: refused, not damaged, so nothing repairs it.
	bad := []byte(`{"version":1,"enabled":true,"rules":[],"lists":{}}`)
	other := filepath.Join(t.TempDir(), "other.json")
	if err := errors.Join(os.WriteFile(other, bad, 0o600), os.MkdirAll(filepath.Dir(s.Path), 0o755), os.Symlink(other, s.Path)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	x := blockIP("203.0.113.7")
	x.ID = NewID()
	calls := map[string]func() error{
		"View":    func() error { _, err := s.View(); return err },
		"Add":     func() error { _, err := s.Add(ctx, blockIP("203.0.113.7")); return err },
		"Replace": func() error { _, err := s.Replace(ctx, x); return err },
		"Remove":  func() error { _, err := s.Remove(ctx, x.ID); return err },
		"Enable":  func() error { _, err := s.Enable(ctx, false); return err },
		"SetList": func() error { _, err := s.SetList(ctx, "trackers", true); return err },
		"Start":   func() error { return s.Start(ctx) },
	}
	for name, f := range calls {
		if err := f(); !errors.Is(err, ErrLoad) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(s.Path); string(b) != string(bad) {
		t.Errorf("the file changed: %s", b)
	}
	if k := r.keys(); len(k) != 0 {
		t.Errorf("calls %v", k)
	}
}

func TestServiceUnknownListRefused(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	before, _ := os.ReadFile(s.Path)
	_, err := s.SetList(context.Background(), "ads", true)
	if err == nil || !strings.HasPrefix(err.Error(), "firewall: ") || errors.Is(err, ErrSave) {
		t.Fatalf("%v", err)
	}
	if after, _ := os.ReadFile(s.Path); string(after) != string(before) || len(r.keys()) != 0 {
		t.Error("saved or ran")
	}
	v, err := s.SetList(context.Background(), "trackers", true)
	if err != nil || !v.State.Lists["trackers"] {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestServiceStartAppliesWhenEnabled(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{{ID: NewID(), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Out}}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k := r.keys(); len(k) != 4 || k[2] != "-a -f" || k[3] != "-E" {
		t.Errorf("calls %v", k)
	}
	r.fail["-a -f"] = answer{stderr: "bad", exit: 1}
	if err := s.Start(context.Background()); err == nil {
		t.Error("a failed apply at start is not an error")
	}
}

func TestServiceStartRunsNothingWhenDisabled(t *testing.T) {
	s, r := newService(t)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	saveState(t, s, State{Version: 1, Rules: []Rule{{ID: NewID(), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Out}}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k := r.keys(); len(k) != 0 {
		t.Errorf("calls %v", k)
	}
}

func TestServiceOneAtATime(t *testing.T) {
	s, r := newService(t)
	r.slow = 2 * time.Millisecond
	if _, err := s.Enable(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if _, err := s.Add(context.Background(), blockIP(fmt.Sprintf("203.0.113.%d", 10*g+i+1))); err != nil {
					t.Error(err)
				}
				if _, err := s.Enable(context.Background(), i%2 == 0); err != nil {
					t.Error(err)
				}
			}
		}(g)
	}
	wg.Wait()
	st, err := Load(s.Path)
	if err != nil || len(st.Rules) != 10 {
		t.Errorf("%d rules, %v", len(st.Rules), err)
	}
}

func TestServiceClosedRefuses(t *testing.T) {
	s, r := newService(t)
	s.Close()
	ctx := context.Background()
	for name, f := range map[string]func() error{
		"View":    func() error { _, err := s.View(); return err },
		"Add":     func() error { _, err := s.Add(ctx, blockIP("203.0.113.7")); return err },
		"Remove":  func() error { _, err := s.Remove(ctx, NewID()); return err },
		"Enable":  func() error { _, err := s.Enable(ctx, true); return err },
		"SetList": func() error { _, err := s.SetList(ctx, "trackers", true); return err },
		"Start":   func() error { return s.Start(ctx) },
	} {
		if err := f(); !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) || len(r.keys()) != 0 {
		t.Error("saved or ran after close")
	}
}

func TestServiceIgnoresCancelOnceStarted(t *testing.T) {
	s, r := newService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// svcRunner fails the test when a call gets a cancelled context.
	v, err := s.Enable(ctx, true)
	if err != nil || !v.Active || v.ApplyError != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if k := r.keys(); len(k) != 4 {
		t.Errorf("calls %v", k)
	}
	if _, err := s.Enable(ctx, false); err != nil {
		t.Fatal(err)
	}
	saveState(t, s, State{Version: 1, Enabled: true})
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestServiceViewKeepsTheApplyErrorUntilAnApplyWorks(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	r.fail["-a -f"] = answer{stderr: "pfctl: syntax error\n", exit: 1}
	if _, err := s.Add(context.Background(), blockIP("203.0.113.7")); err != nil {
		t.Fatal(err)
	}
	v, err := s.View()
	if err != nil || v.ApplyError == "" {
		t.Fatalf("a later view hides the failed apply: %+v %v", v, err)
	}
	delete(r.fail, "-a -f")
	if _, err := s.Add(context.Background(), blockIP("203.0.113.8")); err != nil {
		t.Fatal(err)
	}
	if v, err = s.View(); err != nil || v.ApplyError != "" {
		t.Errorf("the error stays after an apply that worked: %+v %v", v, err)
	}
}

func TestServiceViewShowsAFailedStart(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{{ID: NewID(), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Out}}})
	r.fail["-a -f"] = answer{stderr: "pfctl: syntax error\n", exit: 1}
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("the start reports no error")
	}
	if v, err := s.View(); err != nil || v.ApplyError == "" {
		t.Errorf("the view hides the failed start: %+v %v", v, err)
	}
}

func TestServiceMakesTheFolderOfTheRuleFile(t *testing.T) {
	s, _ := newService(t)
	s.Path = filepath.Join(filepath.Dir(s.Path), "Preen", "firewall.json")
	s.PF.Dir = filepath.Join(filepath.Dir(s.Path), "firewall")
	if _, err := s.Add(context.Background(), blockIP("203.0.113.7")); err != nil {
		t.Fatalf("the first change on a Mac without the folder: %v", err)
	}
	if st, err := Load(s.Path); err != nil || len(st.Rules) != 1 {
		t.Errorf("the saved rules %+v %v", st, err)
	}
}

func TestServiceRefusesALinkAsTheFolderOfTheRuleFile(t *testing.T) {
	s, r := newService(t)
	base := filepath.Dir(s.Path)
	if err := os.Symlink(t.TempDir(), filepath.Join(base, "Preen")); err != nil {
		t.Fatal(err)
	}
	s.Path = filepath.Join(base, "Preen", "firewall.json")
	if _, err := s.Add(context.Background(), blockIP("203.0.113.7")); !errors.Is(err, ErrSave) {
		t.Fatalf("a link as the folder is not refused: %v", err)
	}
	if len(r.keys()) != 0 {
		t.Errorf("pfctl ran: %v", r.keys())
	}
}

// liveSet is the reader's names in a test; a test changes them.
type liveSet struct {
	mu   sync.Mutex
	seen []Seen
}

func (l *liveSet) set(pairs ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = nil
	for i := 0; i+1 < len(pairs); i += 2 {
		l.seen = append(l.seen, Seen{Name: pairs[i], Addr: netip.MustParseAddr(pairs[i+1])})
	}
}

func (l *liveSet) get() []Seen {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Seen(nil), l.seen...)
}

// namesService is a service with learned addresses in its firewall folder.
func namesService(t *testing.T) (*Service, *svcRunner, *liveSet) {
	t.Helper()
	s, r := newService(t)
	live := &liveSet{}
	s.Live = live.get
	s.Learned = &Learned{Path: filepath.Join(s.PF.Dir, "learned.json")}
	return s, r, live
}

func domainRule(kind Kind, v string) Rule {
	return Rule{ID: NewID(), Action: Block, Kind: kind, Value: v, Direction: Out}
}

func tableOut(t *testing.T, s *Service) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.PF.Dir, TableOut+".table"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestServiceBlocksLearnedAddressAfterRestartOfTheHelper(t *testing.T) {
	s, _, live := namesService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	live.set("www.example.com", "93.184.216.34")
	// View resolves names but writes nothing.
	if _, err := s.View(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(s.Learned.Path); !os.IsNotExist(err) {
		t.Fatalf("View wrote the learned addresses: %v", err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableOut(t, s), "93.184.216.34") {
		t.Fatalf("table %q", tableOut(t, s))
	}
	s.Close()

	// The helper left; a new one starts with the same folder and no names.
	r2 := &svcRunner{t: t, fail: map[string]answer{}}
	s2 := &Service{Path: s.Path, PF: PF{Runner: r2, Dir: s.PF.Dir}, Learned: &Learned{Path: s.Learned.Path},
		Live: func() []Seen { return nil }}
	if err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableOut(t, s2), "93.184.216.34") {
		t.Fatalf("the learned address was lost: %q", tableOut(t, s2))
	}
	v, err := s2.View()
	if err != nil || len(v.Status) != 1 || !v.Status[0].Enforced {
		t.Fatalf("view %+v %v", v, err)
	}
}

func TestServiceSubdomainIndex(t *testing.T) {
	x := indexLive([]Seen{
		{"a.b.example.com", netip.MustParseAddr("93.184.216.34")},
		{"example.com", netip.MustParseAddr("93.184.216.35")},
		{"notexample.com", netip.MustParseAddr("93.184.216.36")},
		{"B.Example.com.", netip.MustParseAddr("93.184.216.37")},
		{"bad name", netip.MustParseAddr("93.184.216.38")},
		{"x.example.com", netip.Addr{}},
	})
	cases := []struct {
		name string
		sub  bool
		want string
	}{
		{"example.com", true, "[93.184.216.34 93.184.216.35 93.184.216.37]"},
		{"example.com", false, "[93.184.216.35]"},
		{"b.example.com", true, "[93.184.216.34 93.184.216.37]"},
		{"b.example.com", false, "[93.184.216.37]"},
		{"a.b.example.com", true, "[93.184.216.34]"},
		{"notexample.com", false, "[93.184.216.36]"},
		{"ample.com", true, "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(x.find(c.name, c.sub)); got != c.want {
			t.Errorf("%s %v: got %s, want %s", c.name, c.sub, got, c.want)
		}
	}

	// Through the service: a domain rule takes its subdomains, a host rule
	// only the name.
	s, _, live := namesService(t)
	live.set("a.b.example.com", "93.184.216.34", "example.com", "93.184.216.35", "b.example.com", "93.184.216.37",
		"other.example.org", "93.184.216.39")
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "b.example.com"),
		domainRule(KindHost, "example.org")}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := tableOut(t, s); got != "93.184.216.34\n93.184.216.37\n" {
		t.Fatalf("table %q", got)
	}
}

func TestServiceKeptAddressNeverBlockedByAName(t *testing.T) {
	s, _, live := namesService(t)
	s.Keep = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("9.9.9.9")} }
	// Whoever runs the blocked name answers with the DNS server's address.
	live.set("example.com", "9.9.9.9", "example.com", "93.184.216.34")
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := tableOut(t, s)
	if strings.Contains(got, "9.9.9.9") || !strings.Contains(got, "93.184.216.34") {
		t.Fatalf("table %q", got)
	}
	// Nor by a refresh, which also reads the learned file that holds it.
	live.set("example.com", "9.9.9.9", "www.example.com", "93.184.216.40")
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := tableOut(t, s); strings.Contains(got, "9.9.9.9") || !strings.Contains(got, "93.184.216.40") {
		t.Fatalf("refresh table %q", got)
	}
}

func TestServiceRefreshAppliesOnlyOnChange(t *testing.T) {
	s, r, live := namesService(t)
	live.set("example.com", "93.184.216.34")
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := len(r.keys())
	applied, err := s.Refresh(context.Background())
	if applied || err != nil || len(r.keys()) != n {
		t.Fatalf("same set: applied %v, err %v, calls %v", applied, err, r.keys()[n:])
	}
	live.set("example.com", "93.184.216.34", "www.example.com", "93.184.216.35")
	applied, err = s.Refresh(context.Background())
	if !applied || err != nil || len(r.keys()) == n {
		t.Fatalf("new address: applied %v, err %v", applied, err)
	}
	if got := tableOut(t, s); got != "93.184.216.34\n93.184.216.35\n" {
		t.Fatalf("table %q", got)
	}
	n = len(r.keys())
	if applied, _ := s.Refresh(context.Background()); applied || len(r.keys()) != n {
		t.Fatal("applied again without a change")
	}
	// A failed apply is kept in the view and tried again at the next refresh.
	live.set("example.com", "93.184.216.36")
	r.mu.Lock()
	r.fail["-a -t"] = answer{exit: 1, stderr: "pfctl: table failed"}
	r.mu.Unlock()
	if applied, err := s.Refresh(context.Background()); !applied || err == nil {
		t.Fatalf("failing apply: %v %v", applied, err)
	}
	if v, _ := s.View(); v.ApplyError == "" {
		t.Fatal("the failed refresh is not in the view")
	}
	r.mu.Lock()
	delete(r.fail, "-a -t")
	r.mu.Unlock()
	if applied, err := s.Refresh(context.Background()); !applied || err != nil {
		t.Fatalf("retry: %v %v", applied, err)
	}
	if v, _ := s.View(); v.ApplyError != "" {
		t.Fatalf("view after retry %q", v.ApplyError)
	}
}

func TestServiceRefreshIdleWhenOffOrNoNameRule(t *testing.T) {
	cases := []struct {
		name string
		st   State
	}{
		{"off with a name rule", State{Version: 1, Enabled: false, Rules: []Rule{domainRule(KindDomain, "example.com")}}},
		{"on without a name rule", State{Version: 1, Enabled: true, Rules: []Rule{withID(blockIP("93.184.216.34"))}, Lists: listsOff()}},
		{"on, a list that is off", State{Version: 1, Enabled: true, Lists: listsOff()}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, r, live := namesService(t)
			live.set("example.com", "93.184.216.34")
			saveState(t, s, c.st)
			// The service knows this file (as after its Start), so the refresh
			// is not a change saved beside it.
			known, err := Load(s.Path)
			if err != nil {
				t.Fatal(err)
			}
			s.seen = known.sum()
			applied, err := s.Refresh(context.Background())
			if applied || err != nil || len(r.keys()) != 0 {
				t.Fatalf("applied %v, err %v, calls %v", applied, err, r.keys())
			}
			if _, err := os.Lstat(s.Learned.Path); !os.IsNotExist(err) {
				t.Fatalf("learned file written: %v", err)
			}
		})
	}
	t.Run("closed", func(t *testing.T) {
		s, r, live := namesService(t)
		live.set("example.com", "93.184.216.34")
		saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
		s.Close()
		if applied, err := s.Refresh(context.Background()); applied || err != nil || len(r.keys()) != 0 {
			t.Fatalf("applied %v, err %v", applied, err)
		}
	})
}

func TestServiceWantNamesFollowsRules(t *testing.T) {
	s, _, _ := namesService(t)
	var told []bool
	s.WantNames = func(need bool) { told = append(told, need) }
	saveState(t, s, State{Version: 1, Enabled: true, Lists: listsOff()})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	v, err := s.Add(ctx, Rule{Action: Block, Kind: KindDomain, Value: "example.com", Direction: Out})
	if err != nil {
		t.Fatal(err)
	}
	if !s.NeedsNames() {
		t.Error("a domain rule does not need names")
	}
	s.Enable(ctx, false)
	s.Enable(ctx, true)
	s.Remove(ctx, v.State.Rules[0].ID)
	s.SetList(ctx, "trackers", true)
	s.SetList(ctx, "trackers", false)
	s.Add(ctx, Rule{Action: Allow, Kind: KindHost, Value: "www.example.com", Direction: Out})
	if got := fmt.Sprint(told); got != "[false true false true false true false true]" {
		t.Fatalf("told %s", got)
	}
	// A refused change tells nothing.
	if _, err := s.SetList(ctx, "nope", true); err == nil {
		t.Fatal("unknown list taken")
	}
	if len(told) != 8 || !s.NeedsNames() {
		t.Fatalf("told %v", told)
	}
	// A start with the firewall off says no.
	s2, _, _ := namesService(t)
	s2.WantNames = func(need bool) { told = append(told, need) }
	saveState(t, s2, State{Version: 1, Enabled: false, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	if err := s2.Start(ctx); err != nil || s2.NeedsNames() || told[len(told)-1] {
		t.Fatalf("off start: %v %v", err, told)
	}
}

func withID(r Rule) Rule {
	r.ID = NewID()
	return r
}

func TestServiceOffKeepsTheLearnedAddresses(t *testing.T) {
	s, _, live := namesService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	live.set("www.example.com", "93.184.216.34")
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	// Off, the name map forgets, on again: the address is still blocked.
	if _, err := s.Enable(ctx, false); err != nil {
		t.Fatal(err)
	}
	live.set()
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableOut(t, s), "93.184.216.34") {
		t.Fatalf("turning the firewall off lost the learned address: %q", tableOut(t, s))
	}
}

func TestServiceRefreshAsksForNamesAgain(t *testing.T) {
	s, _, _ := namesService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")}})
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	var told []bool
	s.WantNames = func(need bool) { told = append(told, need) }
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(told) != "[true]" {
		t.Fatalf("told %v", told)
	}
	// Off: a refresh says nothing.
	s.Enable(ctx, false)
	told = nil
	if _, err := s.Refresh(ctx); err != nil || len(told) != 0 {
		t.Fatalf("told %v, err %v", told, err)
	}
}

// A damaged file and a newer file go through every call that changes
// something: each is refused, and both files stay as they are.
func TestEveryChangeLeavesABadOrNewerFileAsItIs(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"damaged": {`{"version":1,"enabled":true,"rules":[],"lists":{}`, ErrDamaged},
		"newer":   {`{"version":1,"enabled":true,"rules":[],"lists":{},"extra":1}`, ErrNewer},
	} {
		s, _ := newService(t)
		s.ListsDir = filepath.Join(filepath.Dir(s.Path), "own")
		ctx := context.Background()
		if _, err := s.EnsureDefault(); err != nil {
			t.Fatal(err)
		}
		list, err := AddListFile(s.Path, s.ListsDir, "mine", string(Block), []string{"ads.example"})
		if err != nil {
			t.Fatal(err)
		}
		good, _ := os.ReadFile(s.Path + copySuffix)
		if err := os.WriteFile(s.Path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		x := blockIP("203.0.113.7")
		x.ID = NewID()
		calls := map[string]func() error{
			"Add":      func() error { _, err := s.Add(ctx, blockIP("203.0.113.7")); return err },
			"Replace":  func() error { _, err := s.Replace(ctx, x); return err },
			"Remove":   func() error { _, err := s.Remove(ctx, x.ID); return err },
			"SetRule":  func() error { _, err := s.SetRule(ctx, x.ID, false); return err },
			"Strict":   func() error { _, err := s.SetStrict(ctx, true); return err },
			"SetList":  func() error { _, err := s.SetList(ctx, "trackers", true); return err },
			"own list": func() error { _, err := s.SetList(ctx, list, false); return err },
			"AddListFile": func() error {
				_, err := AddListFile(s.Path, s.ListsDir, "other", string(Block), []string{"b.example"})
				return err
			},
			"SetListFile": func() error { return SetListFile(s.Path, s.ListsDir, list, false) },
			"RemoveList":  func() error { _, err := s.RemoveList(ctx, list); return err },
			"SetCategory": func() error { _, err := s.SetCategory(ctx, Categories()[0], true); return err },
			"AddListPart": func() error {
				_, _, _, err := s.AddListPart(ctx, "o", 0, true, "new", string(Block), []string{"c.example"})
				return err
			},
		}
		if tc.want == ErrDamaged {
			calls["View"] = func() error { _, err := s.View(); return err }
			calls["Enable"] = func() error { _, err := s.Enable(ctx, false); return err }
			calls["RemoveListFile"] = func() error { return RemoveListFile(s.Path, s.ListsDir, list) }
		}
		for _, call := range slices.Sorted(maps.Keys(calls)) {
			err := calls[call]()
			// The command line's functions say that the file could not be read.
			ok := errors.Is(err, tc.want)
			switch call {
			case "AddListFile":
				ok = errors.Is(err, ErrLoad)
			case "own list", "RemoveListFile", "SetListFile", "RemoveList":
				ok = ok || tc.want == ErrDamaged && errors.Is(err, ErrLoad)
			}
			if !ok {
				t.Errorf("%s, %s: %v", name, call, err)
			}
			if _, err := os.Lstat(filepath.Join(s.ListsDir, list+".json")); err != nil {
				t.Errorf("%s, %s: the list file is gone: %v", name, call, err)
			}
			if b, _ := os.ReadFile(s.Path); string(b) != tc.body {
				t.Errorf("%s, %s: the file changed: %s", name, call, b)
			}
			if b, _ := os.ReadFile(s.Path + copySuffix); string(b) != string(good) {
				t.Errorf("%s, %s: the copy changed: %s", name, call, b)
			}
		}
	}
}

// Somebody else turns pf off while the helper runs: the page does not say on,
// and pf is not turned on again until the person turns the firewall on.
func TestPfTurnedOffOutsideStaysOff(t *testing.T) {
	s, r := newService(t)
	ctx := context.Background()
	if v, err := s.Enable(ctx, true); err != nil || !v.Active {
		t.Fatalf("%+v %v", v, err)
	}
	old := pfClock
	now := time.Now()
	pfClock = func() time.Time { return now }
	t.Cleanup(func() { pfClock = old })
	enables := func() (n int) {
		for _, c := range r.calls {
			if c[0] == "-E" {
				n++
			}
		}
		return n
	}
	r.fail["-s"] = answer{stdout: "Status: Disabled\n"}
	before := enables()
	// A view asks again only when the answer is a minute old.
	if v, err := s.View(); err != nil || !v.Active {
		t.Fatalf("asked at once: %+v %v", v, err)
	}
	now = now.Add(askAfter)
	if v, err := s.View(); err != nil || v.Active || v.ApplyError != TextPFOff {
		t.Fatalf("an old answer is not asked again: %+v %v", v, err)
	}
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for _, view := range []func() (View, error){
		s.View,
		func() (View, error) { return s.Add(ctx, blockIP("203.0.113.7")) },
	} {
		v, err := view()
		if err != nil || v.Active || v.ApplyError != TextPFOff {
			t.Fatalf("%+v %v", v, err)
		}
		if slices.ContainsFunc(v.Status, func(s RuleStatus) bool { return s.Enforced || s.Reason != TextPFOff }) {
			t.Fatalf("status %+v", v.Status)
		}
		if blocked(s, "203.0.113.7") {
			t.Fatal("Blocked answers while pf is off")
		}
	}
	if enables() != before {
		t.Fatalf("pf was turned on again: %v", r.calls)
	}
	// A helper that starts again in the same boot leaves it off too.
	s.PF.hold(func(h *pfHeld) { *h = pfHeld{} })
	if !s.PF.Outside() {
		t.Error("forgotten at a restart of the helper")
	}
	delete(r.fail, "-s")
	if v, err := s.Enable(ctx, true); err != nil || !v.Active || v.ApplyError != "" || enables() != before+1 {
		t.Errorf("Turn On: %+v %v, %d", v, err, enables())
	}
	if !blocked(s, "203.0.113.7") {
		t.Error("Blocked does not answer after Turn On")
	}
}
