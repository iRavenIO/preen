package firewall

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
)

// listsOf gives a Lists func that serves data and counts its calls.
type listSource struct {
	data  map[string]ListData
	calls int
}

func (l *listSource) get() map[string]ListData {
	l.calls++
	return l.data
}

func trackersOn() State {
	return State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true}}
}

func TestListBlocksLearnedAddresses(t *testing.T) {
	s, _, live := namesService(t)
	src := &listSource{data: map[string]ListData{"trackers": {Name: "Test trackers", Source: "Example", Licence: "MIT",
		Domains: []string{"ads.example", "tracker.example"}, Version: 3}}}
	s.Lists = src.get
	saveState(t, s, trackersOn())
	live.set("x.tracker.example", "93.184.216.34", "other.example", "93.184.216.99", "ads.example", "2606:2800:220:1::1")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	tab := tableOut(t, s)
	if !strings.Contains(tab, "93.184.216.34") || !strings.Contains(tab, "2606:2800:220:1::1") || strings.Contains(tab, "93.184.216.99") {
		t.Fatalf("table %q", tab)
	}
	v, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	want := ListInfo{Available: true, Name: "Test trackers", Source: "Example", Licence: "MIT", Domains: 2, Version: 3}
	if v.Lists["trackers"] != want || v.Lists["malware"] != (ListInfo{}) {
		t.Fatalf("lists %+v", v.Lists)
	}
	s.Close()

	// A new helper with no names seen still blocks what the list learned.
	s2 := &Service{Path: s.Path, PF: s.PF, Learned: &Learned{Path: s.Learned.Path}, Live: func() []Seen { return nil },
		Lists: src.get}
	if err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tableOut(t, s2), "93.184.216.34") {
		t.Fatalf("the learned address of the list was lost: %q", tableOut(t, s2))
	}
}

func TestListWithoutDataBlocksNothing(t *testing.T) {
	for name, lists := range map[string]func() map[string]ListData{
		"no func": nil,
		"no data": func() map[string]ListData { return nil },
		"other id": func() map[string]ListData {
			return map[string]ListData{"malware": {Name: "m", Source: "s", Licence: "l", Domains: []string{"x.example"}, Version: 1}}
		},
	} {
		s, _, live := namesService(t)
		s.Lists = lists
		st := trackersOn()
		st.Rules = []Rule{domainRule(KindDomain, "rule.example")}
		saveState(t, s, st)
		live.set("tracker.example", "93.184.216.34", "rule.example", "93.184.216.40")
		if err := s.Start(context.Background()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tab := tableOut(t, s)
		if strings.Contains(tab, "93.184.216.34") || !strings.Contains(tab, "93.184.216.40") {
			t.Fatalf("%s: table %q", name, tab)
		}
		v, err := s.View()
		if err != nil || v.Lists["trackers"] != (ListInfo{}) {
			t.Fatalf("%s: %+v %v", name, v.Lists, err)
		}
	}
}

// guardedAddrs are answers a blocked name may give that a list must never
// block: loopback, the local network, a DNS server and the gateway.
var guardedAddrs = []string{"127.0.0.1", "::1", "0.0.0.0", "192.168.1.1", "10.0.0.5", "172.16.0.9", "100.64.0.1",
	"169.254.1.1", "fe80::1", "fd00::1", "224.0.0.251", "::ffff:192.168.1.1", "1.1.1.1", "2606:4700:4700::1111"}

func TestListNeverBlocksGuardedAddresses(t *testing.T) {
	st := trackersOn()
	all := append(slices.Clone(guardedAddrs), "93.184.216.34")
	resolvedAll := func(string, bool) []netip.Addr { return addrs(all...) }
	domains := []string{"tracker.example"}
	for name, in := range map[string]Inputs{
		"every domain": {Resolved: resolvedAll, Lists: map[string][]string{"trackers": domains}},
		"names": {Resolved: resolvedAll, Lists: map[string][]string{"trackers": domains},
			ListSets: map[string]map[string]struct{}{"trackers": ListSet(domains)}, Names: func() []string { return domains }},
	} {
		in.Keep = addrs("1.1.1.1", "2606:4700:4700::1111")
		o := Generate(st, in)
		if !slices.Equal(o.Tables[TableOut], []string{"93.184.216.34"}) || len(o.Tables[TableIn]) != 0 {
			t.Errorf("%s: tables %v", name, o.Tables)
		}
		if !strings.Contains(o.Anchor, "block drop out quick on ! lo0 from any to <"+TableOut+">") || strings.Contains(o.Anchor, "pass") {
			t.Errorf("%s: anchor %q", name, o.Anchor)
		}
	}

	// Through the service, with the kept addresses of the helper.
	s, _, live := namesService(t)
	s.Lists = (&listSource{data: map[string]ListData{"trackers": {Name: "n", Source: "s", Licence: "l", Domains: domains, Version: 1}}}).get
	s.Keep = func() []netip.Addr { return addrs("1.1.1.1", "2606:4700:4700::1111") }
	saveState(t, s, st)
	var pairs []string
	for _, a := range all {
		pairs = append(pairs, "tracker.example", a)
	}
	live.set(pairs...)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tab := tableOut(t, s); strings.TrimSpace(tab) != "93.184.216.34" {
		t.Fatalf("table %q", tab)
	}
}

func TestAllowRuleWinsOverList(t *testing.T) {
	domains := []string{"cdn.example", "tracker.example"}
	resolve := func(name string, sub bool) []netip.Addr {
		switch name {
		case "tracker.example":
			return addrs("93.184.216.34", "93.184.216.35")
		case "cdn.example":
			return addrs("198.18.0.1", "8.8.8.8")
		}
		return nil
	}
	st := trackersOn()
	st.Rules = []Rule{
		rule(Allow, KindIP, "93.184.216.34", Out).withID(idN(0)),
		rule(Allow, KindDomain, "cdn.example", Out).withID(idN(1)),
	}
	for name, in := range map[string]Inputs{
		"every domain": {Resolved: resolve, Lists: map[string][]string{"trackers": domains}},
		"names": {Resolved: resolve, Lists: map[string][]string{"trackers": domains},
			ListSets: map[string]map[string]struct{}{"trackers": ListSet(domains)}, Names: func() []string { return domains }},
	} {
		o := Generate(st, in)
		want := []string{"!8.8.8.8", "!93.184.216.34", "93.184.216.35", "!198.18.0.1"}
		if !slices.Equal(o.Tables[TableOut], want) {
			t.Errorf("%s: out %v, want %v", name, o.Tables[TableOut], want)
		}
	}
	// Through the service.
	s, _, live := namesService(t)
	s.Lists = (&listSource{data: map[string]ListData{"trackers": {Name: "n", Source: "s", Licence: "l", Domains: domains, Version: 1}}}).get
	saveState(t, s, st)
	live.set("tracker.example", "93.184.216.34", "tracker.example", "93.184.216.35")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(tableOut(t, s))
	if !slices.Contains(lines, "!93.184.216.34") || slices.Contains(lines, "93.184.216.34") || !slices.Contains(lines, "93.184.216.35") {
		t.Fatalf("table %q", lines)
	}
}

// largeList gives n sorted domains, and the names a reader saw: subdomains of
// some list domains, some list domains themselves, and names of no list.
func largeList(n int) (domains []string, seen []Seen) {
	domains = make([]string, n)
	for i := range domains {
		domains[i] = fmt.Sprintf("d%06d.example", i)
	}
	for i := 0; i < 2000; i++ {
		a := netip.AddrFrom4([4]byte{93, byte(i >> 8), byte(i), 1})
		switch i % 4 {
		case 0:
			seen = append(seen, Seen{Name: fmt.Sprintf("www.d%06d.example", i*97%n), Addr: a})
		case 1:
			seen = append(seen, Seen{Name: fmt.Sprintf("d%06d.example", i*89%n), Addr: a})
		case 2:
			seen = append(seen, Seen{Name: fmt.Sprintf("other%d.example", i), Addr: a})
		default:
			seen = append(seen, Seen{Name: fmt.Sprintf("a.b.d%06d.example", i*7%n), Addr: a})
		}
	}
	return domains, seen
}

func TestLargeListSameTables(t *testing.T) {
	domains, seen := largeList(datafile.MaxBlocklistDomains)
	st := trackersOn()
	st.Lists["malware"] = true
	st.Rules = []Rule{rule(Allow, KindHost, "www.d000097.example", Out).withID(idN(0))}
	live := indexLive(seen)
	slow := Inputs{Resolved: live.find, Lists: map[string][]string{"trackers": domains, "malware": domains[:1000]},
		Keep: addrs("93.0.0.1")}
	fast := slow
	fast.ListSets = map[string]map[string]struct{}{"trackers": ListSet(domains), "malware": ListSet(domains[:1000])}
	fast.Names = live.names
	a, b := Generate(st, slow), Generate(st, fast)
	if len(a.Tables[TableOut]) < 1000 {
		t.Fatalf("the list blocked too little: %d", len(a.Tables[TableOut]))
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("the two ways differ: %d and %d entries", len(a.Tables[TableOut]), len(b.Tables[TableOut]))
	}

	// Through the service with learned addresses: the same tables and the same
	// learned file, at the start and after a refresh with other names.
	now := time.Unix(1_800_000_000, 0)
	mk := func(withSets bool) (*Service, *liveSet) {
		s, _, ls := namesService(t)
		s.Learned.Now = func() time.Time { return now }
		if withSets {
			s.Lists = func() map[string]ListData {
				return map[string]ListData{"trackers": {Name: "n", Source: "s", Licence: "l", Domains: domains, Version: 1}}
			}
		} else {
			s.Inputs = func() Inputs { return Inputs{Lists: map[string][]string{"trackers": domains}} }
		}
		saveState(t, s, trackersOn())
		ls.mu.Lock()
		ls.seen = seen
		ls.mu.Unlock()
		return s, ls
	}
	s1, l1 := mk(false)
	s2, l2 := mk(true)
	for _, s := range []*Service{s1, s2} {
		if err := s.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	same := func(step string) {
		t.Helper()
		for _, f := range []string{TableOut + ".table", TableIn + ".table", "learned.json"} {
			x, err1 := os.ReadFile(filepath.Join(s1.PF.Dir, f))
			y, err2 := os.ReadFile(filepath.Join(s2.PF.Dir, f))
			if err1 != nil || err2 != nil || string(x) != string(y) {
				t.Fatalf("%s: %s differs (%v %v)", step, f, err1, err2)
			}
		}
	}
	same("start")
	now = now.Add(2 * time.Hour)
	l1.set("www.d000001.example", "93.200.0.1")
	l2.set("www.d000001.example", "93.200.0.1")
	for _, s := range []*Service{s1, s2} {
		if _, err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	same("refresh")
	if !strings.Contains(tableOut(t, s2), "93.200.0.1") || !strings.Contains(tableOut(t, s2), "93.0.0.1") {
		t.Fatal("the refresh lost a learned or a new address")
	}
}

func TestListsLoadedOncePerVersion(t *testing.T) {
	s, _, live := namesService(t)
	src := &listSource{data: map[string]ListData{"trackers": {Name: "n", Source: "s", Licence: "l",
		Domains: []string{"tracker.example"}, Version: 1}, "ads": {Name: "x", Domains: []string{"x.example"}, Version: 1}}}
	s.Lists = src.get
	saveState(t, s, trackersOn())
	live.set("tracker.example", "93.184.216.34", "new.example", "93.184.216.50")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if src.calls != 1 || s.listBuilds != 1 {
		t.Fatalf("start: %d calls, %d sets", src.calls, s.listBuilds)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if src.calls != 4 || s.listBuilds != 1 {
		t.Fatalf("refresh: %d calls, %d sets", src.calls, s.listBuilds)
	}
	// The same version with other domains is kept as it was.
	src.data = map[string]ListData{"trackers": {Name: "n2", Source: "s", Licence: "l", Domains: []string{"new.example"}, Version: 1}}
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.listBuilds != 1 || strings.Contains(tableOut(t, s), "93.184.216.50") {
		t.Fatalf("the same version was made again: %d sets, table %q", s.listBuilds, tableOut(t, s))
	}
	// A new version is taken at the next refresh.
	src.data = map[string]ListData{"trackers": {Name: "n2", Source: "s", Licence: "l", Domains: []string{"new.example"}, Version: 2}}
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if src.calls != 6 || s.listBuilds != 2 || !strings.Contains(tableOut(t, s), "93.184.216.50") {
		t.Fatalf("new version: %d calls, %d sets, table %q", src.calls, s.listBuilds, tableOut(t, s))
	}
	v, err := s.View()
	if err != nil || v.Lists["trackers"].Version != 2 || v.Lists["trackers"].Name != "n2" || src.calls != 7 {
		t.Fatalf("view %+v %v, %d calls", v.Lists, err, src.calls)
	}
	// A list that goes away has no data and blocks nothing.
	src.data = nil
	if _, err := s.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tab := tableOut(t, s); strings.Contains(tab, "93.184.216.") {
		t.Fatalf("a list without data still blocks: %q", tab)
	}
	// An off firewall does not ask for the lists at a refresh.
	st := trackersOn()
	st.Enabled = false
	saveState(t, s, st)
	calls := src.calls
	for i := 0; i < 2; i++ {
		if _, err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if src.calls != calls {
		t.Fatalf("an off firewall asked for the lists %d times", src.calls-calls)
	}
}

// The service and datafile agree on what a canonical domain is.
func TestCanonicalDomainMatchesDatafile(t *testing.T) {
	for _, s := range []string{"a.example", "A.Example.", "example", "203.0.113.7", "::1", "a..b", "a_b.example", "a-b.example",
		"xn--bcher-kva.example", "bücher.example", strings.Repeat("a", 63) + ".x", strings.Repeat("a", 64) + ".x", "",
		".", "a.", ".a", strings.Repeat("ab.", 84) + "c", strings.Repeat("ab.", 85) + "c", "a b.example", "a\x00.example"} {
		x, xok := canonicalHost(s)
		y, yok := datafile.CanonicalDomain(s)
		if x != y || xok != yok {
			t.Errorf("%q: firewall %q %v, datafile %q %v", s, x, xok, y, yok)
		}
	}
}

func BenchmarkGenerateWithLargeList(b *testing.B) {
	domains, seen := largeList(datafile.MaxBlocklistDomains)
	st := trackersOn()
	live := indexLive(seen)
	in := Inputs{Resolved: live.find, Lists: map[string][]string{"trackers": domains},
		ListSets: map[string]map[string]struct{}{"trackers": ListSet(domains)}, Names: live.names}
	b.Run("names", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			Generate(st, in)
		}
	})
	slow := in
	slow.ListSets, slow.Names = nil, nil
	b.Run("every-domain", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			Generate(st, slow)
		}
	})
}
