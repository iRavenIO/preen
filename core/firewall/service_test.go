package firewall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// svcRunner is a fake pfctl that is safe for many goroutines. It records each
// argument list, can fail a call, and fails the test if two calls overlap or a
// call gets a context that was cancelled.
type svcRunner struct {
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
	r.calls = append(r.calls, append([]string(nil), args...))
	a, failed := r.fail[callKey(args)]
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
	bad := []byte(`{"version":1,"enabled":true,"rules":[],"lists":{},"extra":1}`)
	if err := os.WriteFile(s.Path, bad, 0o600); err != nil {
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
