package firewall

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func damage(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(`{"version":1,"enab`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func blocked(s *Service, a string) bool {
	_, ok := s.Blocked(netip.MustParseAddr(a), 443, "tcp", "out")
	return ok
}

// A helper that starts with the file off takes down what an earlier run left.
func TestStartClearsWhatAnOffFileLeftInPf(t *testing.T) {
	s, r := startedOn(t)
	s.Close()
	if _, err := Edit(s.Path, func(st State) (State, error) { st.Enabled = false; return st, nil }); err != nil {
		t.Fatal(err)
	}
	next := &Service{Path: s.Path, PF: s.PF}
	before := len(r.keys())
	if err := next.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := r.keys()[before:]; !slices.Equal(got, []string{"-a -F", "-X"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestARuleFileThatGoesMissingKeepsItsRules(t *testing.T) {
	s, r := startedOn(t)
	ctx := context.Background()
	if err := os.Remove(s.Path); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if has(r.keys(), "-a -F") || !blocked(s, "203.0.113.7") {
		t.Fatalf("the rules were dropped: %v", r.keys())
	}
	for _, p := range []string{s.Path, s.Path + copySuffix} {
		if st, err := Load(p); err != nil || !st.Enabled || len(st.Rules) != 1 {
			t.Errorf("%s: %+v %v", filepath.Base(p), st, err)
		}
	}
}

// With the file and the copy gone, a change still starts from the rules the
// service holds.
func TestAChangeAfterFileAndCopyAreGoneKeepsTheRules(t *testing.T) {
	s, _ := startedOn(t)
	for _, p := range []string{s.Path, s.Path + copySuffix} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.Add(context.Background(), blockIP("203.0.113.8"))
	if err != nil || !v.State.Enabled || len(v.State.Rules) != 2 {
		t.Fatalf("%+v %v", v.State, err)
	}
}

func TestEditWithNoRuleFileStartsFromTheCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firewall.json")
	add := func(v string) {
		t.Helper()
		if _, err := Edit(path, func(st State) (State, error) {
			r := blockIP(v)
			r.ID = NewID()
			return st.Add(r)
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("203.0.113.1")
	add("203.0.113.2")
	if _, err := Edit(path, func(st State) (State, error) { st.Enabled = true; return st, nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	add("203.0.113.3")
	for _, p := range []string{path, path + copySuffix} {
		if st, err := Load(p); err != nil || !st.Enabled || len(st.Rules) != 3 {
			t.Errorf("%s: %+v %v", filepath.Base(p), st, err)
		}
	}
	// A copy that does not load is kept under another name.
	damage(t, path+copySuffix)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	add("203.0.113.4")
	if _, err := os.Lstat(path + unreadSuffix); err != nil {
		t.Error("the unread copy was written over")
	}
}

func TestADamagedFileWhileTheHelperRunsCanBeTurnedOff(t *testing.T) {
	s, r := startedOn(t)
	damage(t, s.Path)
	v, err := s.Enable(context.Background(), false)
	if err != nil || v.State.Enabled || !has(r.keys(), "-a -F") {
		t.Fatalf("%+v %v %v", v, err, r.keys())
	}
}

func TestADamagedFileWhileTheHelperRunsStillShowsAndEndsAnAllow(t *testing.T) {
	now := int64(1000)
	t.Cleanup(setClock(func() int64 { return now }, nil))
	s, _ := startedOn(t)
	ctx := context.Background()
	if _, err := s.Add(ctx, Rule{Action: Allow, Kind: KindIP, Value: "203.0.113.7", Direction: Both, Until: 1100}); err != nil {
		t.Fatal(err)
	}
	if blocked(s, "203.0.113.7") {
		t.Fatal("the allow does not open")
	}
	damage(t, s.Path)
	v, err := s.View()
	if err != nil || !v.State.Enabled || !strings.Contains(v.ApplyError, TextStoreUnreadable) {
		t.Fatalf("%+v %v", v, err)
	}
	now = 1200
	s.expire()
	if !blocked(s, "203.0.113.7") {
		t.Error("the allow stayed past its end")
	}
}

// pfReads is a started service, asked again at once.
func pfReads(t *testing.T, key, out string) (*Service, *svcRunner, View) {
	t.Helper()
	s, r := startedOn(t)
	r.fail[key] = answer{stdout: out}
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	return s, r, v
}

func TestMainRulesWithoutTheAnchorAreNotActive(t *testing.T) {
	s, r, v := pfReads(t, mainRulesKey, "scrub-anchor \"com.apple/*\" all\nblock drop all\n")
	if v.Active || v.ApplyError != "The firewall is not active: another program replaced the rules of pf." ||
		v.Status[0].Enforced || blocked(s, "203.0.113.7") {
		t.Fatalf("%+v", v)
	}
	delete(r.fail, mainRulesKey)
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(); err != nil || !v.Active || v.ApplyError != "" || !blocked(s, "203.0.113.7") {
		t.Fatalf("after the line is back: %+v %v", v, err)
	}
}

func TestAnEmptyAnchorIsLoadedAgain(t *testing.T) {
	_, r, _ := pfReads(t, anchorRulesKey, "")
	if n := len(slices.DeleteFunc(r.keys(), func(k string) bool { return k != "-a -f" })); n != 2 {
		t.Fatalf("loaded %d times: %v", n, r.keys())
	}
}

// A runner that refuses the reads says nothing about the rules.
func TestARefusedReadOfTheRulesChangesNothing(t *testing.T) {
	s, r := startedOn(t)
	r.fail[mainRulesKey] = answer{exit: 1}
	r.fail[anchorRulesKey] = answer{exit: 1}
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(); err != nil || !v.Active || !blocked(s, "203.0.113.7") {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestABlockAnAllowCancelsSaysSo(t *testing.T) {
	in := Inputs{
		Resolved:  func(string, bool) []netip.Addr { return []netip.Addr{netip.MustParseAddr("93.184.216.34")} },
		UserLists: []UserList{{ID: "u-000000000000", Name: "mine", Action: ListAllow, Domains: []string{"example.com"}}},
	}
	for name, tc := range map[string]struct {
		rules    []Rule
		lists    map[string]bool
		enforced bool
		reason   string
	}{
		"equal address":   {[]Rule{rule(Block, KindIP, "8.8.8.8", Out), rule(Allow, KindIP, "8.8.8.8", Out)}, nil, false, reasonCancelled},
		"part of a range": {[]Rule{rule(Block, KindRange, "8.8.8.0/24", Out), rule(Allow, KindIP, "8.8.8.8", Out)}, nil, true, reasonPartlyOpened},
		"one direction":   {[]Rule{rule(Block, KindIP, "8.8.8.8", Both), rule(Allow, KindIP, "8.8.8.8", Out)}, nil, true, reasonPartlyOpened},
		"allowed name":    {[]Rule{rule(Block, KindDomain, "ads.example", Out), rule(Allow, KindDomain, "cdn.example", Out)}, nil, false, reasonCancelled},
		"allow list":      {[]Rule{rule(Block, KindDomain, "ads.example", Out)}, map[string]bool{"u-000000000000": true}, false, reasonCancelled},
	} {
		lists := geoOff()
		for id, on := range tc.lists {
			lists[id] = on
		}
		for i := range tc.rules {
			tc.rules[i].ID = idN(i)
		}
		o := Generate(State{Version: 1, Enabled: true, Rules: tc.rules, Lists: lists}, in)
		if got := o.Status[0]; got.Enforced != tc.enforced || got.Reason != tc.reason {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// pf counts the entries of all its tables together.
func TestTheTableLimitCountsBothTables(t *testing.T) {
	many := func(string) []netip.Prefix {
		out := make([]netip.Prefix, 120_000)
		for i := range out {
			out[i] = netip.PrefixFrom(netip.AddrFrom4([4]byte{11, byte(i >> 16), byte(i >> 8), byte(i)}), 32)
		}
		return out
	}
	r := rule(Block, KindCountry, "SE", Both)
	r.ID = idN(0)
	o := Generate(State{Version: 1, Enabled: true, Rules: []Rule{r}, Lists: geoOff()}, Inputs{Country: many})
	n := len(o.Tables[TableOut]) + len(o.Tables[TableIn])
	if n != MaxTableEntries || !o.Cut || len(o.CutSources) != 1 || MaxTableEntries >= 200_000 {
		t.Fatalf("%d entries, cut %v %+v", n, o.Cut, o.CutSources)
	}
}

// A block of incoming traffic leaves the answers to the Mac's own connections.
func TestIncomingLinesDropOnlyNewTCPConnections(t *testing.T) {
	ip, port := rule(Block, KindIP, "8.8.8.8", In), rule(Block, KindPort, "tcp 49152-65535", In)
	ip.ID, port.ID = idN(0), idN(1)
	o := Generate(State{Version: 1, Enabled: true, Rules: []Rule{ip, port}, Lists: geoOff()}, Inputs{})
	for _, want := range []string{
		"block drop in quick on ! lo0 proto tcp from <preen_block_in> to any flags S/SA\n",
		"block drop in quick on ! lo0 proto { udp icmp icmp6 gre esp ah sctp ipv6 ipencap } from <preen_block_in> to any\n",
		"block drop in quick on ! lo0 proto tcp from any to any port 49152:65535 flags S/SA\n",
	} {
		if !strings.Contains(o.Anchor, want) {
			t.Errorf("no %q in\n%s", want, o.Anchor)
		}
	}
	if o.Status[0].Reason != "Answers from these addresses are dropped too." {
		t.Errorf("status %+v", o.Status[0])
	}
}

func TestRemoveListKeepsTheListWhenTheRuleFileCannotTakeIt(t *testing.T) {
	s, _ := newService(t)
	s.ListsDir = filepath.Join(filepath.Dir(s.Path), "lists")
	ctx := context.Background()
	_, id, err := s.AddList(ctx, "mine", string(Block), []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	damage(t, s.Path)
	fresh := &Service{Path: s.Path, PF: s.PF, ListsDir: s.ListsDir}
	if _, err := fresh.RemoveList(ctx, id); err == nil {
		t.Error("removed with a damaged rule file")
	}
	if _, err := os.Lstat(filepath.Join(s.ListsDir, id+".json")); err != nil {
		t.Errorf("the list file is gone: %v", err)
	}
}

// A Clear that failed and left no marker is still tried again.
func TestAFailedClearWithNoMarkerIsTriedAgain(t *testing.T) {
	s, r := startedOn(t)
	ctx := context.Background()
	r.fail["-a -F"] = answer{exit: 1}
	if err := os.Chmod(s.PF.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.PF.Dir, 0o700) })
	if _, err := s.Enable(ctx, false); err != nil {
		t.Fatal(err)
	}
	if s.PF.ClearPending() {
		t.Fatal("the marker was written")
	}
	delete(r.fail, "-a -F")
	if err := os.Chmod(s.PF.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	before := len(r.keys())
	if _, err := s.Refresh(ctx); err != nil || !has(r.keys()[before:], "-a -F") {
		t.Fatalf("%v %v", err, r.keys()[before:])
	}
}

func TestEveryPortRuleThePersonCanSaveLoads(t *testing.T) {
	var rules []Rule
	for i := 0; i < 1900; i++ {
		r := rule(Block, KindPort, "tcp "+strconv.Itoa(2*i+2), Both)
		r.ID = idN(i)
		rules = append(rules, r)
	}
	o := Generate(State{Version: 1, Enabled: true, Rules: rules, Lists: geoOff()}, Inputs{})
	if strings.Count(o.Anchor, "\n") <= 3800 {
		t.Fatal("not enough lines")
	}
	if err := checkAnchor(o.Anchor + strings.Repeat("block drop out all\n", 4200)); err != nil {
		t.Error(err)
	}
}

func TestANAT64AddressOfAPublicHostIsBlocked(t *testing.T) {
	pub, local := netip.MustParseAddr("64:ff9b::5db8:d822"), netip.MustParseAddr("64:ff9b::c0a8:101")
	kept := netip.MustParseAddr("64:ff9b::808:808")
	in := Inputs{
		Resolved: func(string, bool) []netip.Addr { return []netip.Addr{pub, local, kept} },
		Keep:     []netip.Addr{netip.MustParseAddr("8.8.8.8")},
	}
	got := resolved(in, "a.example", false, true)
	if len(got) != 1 || got[0].Addr() != pub {
		t.Fatalf("%v", got)
	}
}

func TestATimedAllowStandsBesideAPermanentOne(t *testing.T) {
	perm := rule(Allow, KindDomain, "example.com", Both)
	perm.ID = idN(0)
	timed := timedAllow(KindDomain, "example.com", nowUnix()+100).withID(idN(1))
	st, err := State{Version: 1}.Add(timed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Add(perm); err != nil {
		t.Error(err)
	}
}

func TestCustomOffLeavesTimedAllows(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if _, err := s.Add(ctx, Rule{Action: Allow, Kind: KindIP, Value: "203.0.113.7", Direction: Both, Until: nowUnix() + 100}); err != nil {
		t.Fatal(err)
	}
	v, err := s.SetCategory(ctx, CategoryCustom, false)
	if err != nil || v.State.Rules[0].Off {
		t.Fatalf("%+v %v", v.State.Rules, err)
	}
}

func TestAWriteThatFailsNamesTheFileAndTheCause(t *testing.T) {
	err := writeAtomic(filepath.Join(t.TempDir(), "none", "firewall.json.good"), []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "firewall.json.good could not be written") || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("%v", err)
	}
}
