package netmon

import (
	"fmt"
	"math/rand"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

func addrN(i int) netip.Addr {
	return netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})
}

func TestNameMapLookupAndReplace(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	m.Add("old.example", a, t0)
	m.Add("new.example", a, t0.Add(time.Minute))
	got := m.Lookup([]netip.Addr{a, netip.MustParseAddr("192.0.2.2")}, t0.Add(2*time.Minute))
	if len(got) != 1 || got[a] != "new.example" {
		t.Fatalf("%v", got)
	}
	// an IPv4-mapped IPv6 address finds the IPv4 entry
	mapped := netip.MustParseAddr("::ffff:192.0.2.1")
	if got := m.Lookup([]netip.Addr{mapped}, t0); got[mapped] != "new.example" {
		t.Fatalf("%v", got)
	}
	m.Add("", a, t0)
	m.Add("x", netip.Addr{}, t0)
	if m.Len() != 1 {
		t.Fatal(m.Len())
	}
}

func TestNameMapCap(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	for i := 0; i < nameMapMax+500; i++ {
		m.Add(fmt.Sprintf("h%d.example", i), addrN(i), t0.Add(time.Duration(i)*time.Millisecond))
	}
	if m.Len() != nameMapMax {
		t.Fatalf("holds %d, want %d", m.Len(), nameMapMax)
	}
	now := t0.Add(time.Minute)
	got := m.Lookup([]netip.Addr{addrN(0), addrN(499), addrN(500), addrN(nameMapMax + 499)}, now)
	if len(got) != 2 || got[addrN(500)] == "" || got[addrN(nameMapMax+499)] == "" {
		t.Fatalf("the oldest were not the ones dropped: %v", got)
	}
}

func TestNameMapRefreshKeepsEntryAlive(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	hot := addrN(1)
	m.Add("hot.example", hot, t0)
	for i := 2; i < nameMapMax+2; i++ { // fills the map exactly, hot is oldest
		m.Add("x.example", addrN(i), t0.Add(time.Second))
	}
	m.Add("hot.example", hot, t0.Add(2*time.Second)) // refreshed: now the newest
	m.Add("y.example", addrN(nameMapMax+10), t0.Add(3*time.Second))
	if got := m.Lookup([]netip.Addr{hot}, t0.Add(4*time.Second)); got[hot] != "hot.example" {
		t.Fatalf("refreshed entry dropped: %v", got)
	}
	if m.Len() != nameMapMax {
		t.Fatal(m.Len())
	}
}

func TestNameMapExpiry(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	m.Add("a.example", a, t0)
	if got := m.Lookup([]netip.Addr{a}, t0.Add(59*time.Minute)); got[a] == "" {
		t.Fatal("dropped before an hour")
	}
	if got := m.Lookup([]netip.Addr{a}, t0.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("kept after an hour: %v", got)
	}
	// Add also sweeps the expired
	m.Add("b.example", netip.MustParseAddr("192.0.2.2"), t0.Add(2*time.Hour))
	if m.Len() != 1 {
		t.Fatalf("expired entry not swept: %d", m.Len())
	}
}

func TestNameMapQueueDoesNotGrowOnRepeats(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	for i := 0; i < 100000; i++ {
		m.Add("a.example", a, t0.Add(time.Duration(i)*time.Millisecond))
	}
	if len(m.queue) > 4096 {
		t.Fatalf("queue holds %d items for one entry", len(m.queue))
	}
}

func TestNameMapConcurrent(t *testing.T) {
	var m NameMap
	var wg sync.WaitGroup
	now := time.Unix(1000, 0)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				m.Add("h.example", addrN(g*10000+i), now)
				m.Lookup([]netip.Addr{addrN(i)}, now)
			}
		}(g)
	}
	wg.Wait()
	if m.Len() > nameMapMax {
		t.Fatal(m.Len())
	}
}

// One address added once, then another added again and again: the stale items
// of the second must not pile up behind the first.
func TestNameMapQueueBoundedBehindOldEntry(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	x := netip.MustParseAddr("192.0.2.1")
	y := netip.MustParseAddr("192.0.2.2")
	m.Add("x.example", x, t0)
	for i := 0; i < 100000; i++ {
		m.Add("y.example", y, t0.Add(time.Duration(i)*time.Millisecond))
		if len(m.queue) > 2*nameMapMax {
			t.Fatalf("queue holds %d items after %d adds", len(m.queue), i)
		}
	}
	if len(m.queue) > 2*nameMapMax || m.Len() != 2 {
		t.Fatalf("queue %d, entries %d", len(m.queue), m.Len())
	}
	got := m.Lookup([]netip.Addr{x, y}, t0.Add(time.Minute))
	if got[x] != "x.example" || got[y] != "y.example" {
		t.Fatalf("%v", got)
	}
}

// Random adds, repeats, lookups and jumps in time keep the map and the queue
// inside their bounds and keep the newest name of each address.
func TestNameMapProperty(t *testing.T) {
	var m NameMap
	rng := rand.New(rand.NewSource(7))
	now := time.Unix(1000, 0)
	want := map[netip.Addr]string{}
	for i := 0; i < 60000; i++ {
		now = now.Add(time.Duration(rng.Intn(3)) * time.Millisecond)
		a := addrN(rng.Intn(20000))
		name := fmt.Sprintf("h%d.example", i)
		m.Add(name, a, now)
		want[a] = name
		if m.Len() > nameMapMax || len(m.queue) > 2*nameMapMax {
			t.Fatalf("step %d: %d entries, queue %d", i, m.Len(), len(m.queue))
		}
	}
	// whatever is held is the newest name for its address
	for a, name := range want {
		if got, ok := m.Lookup([]netip.Addr{a}, now)[a]; ok && got != name {
			t.Fatalf("%v holds %q, newest is %q", a, got, name)
		}
	}
}

// Expired names leave memory even when only Lookup is called.
func TestNameMapLookupSweeps(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	for i := 0; i < 50; i++ {
		m.Add("a.example", addrN(i), t0.Add(time.Duration(i)*time.Second))
	}
	m.Lookup([]netip.Addr{addrN(0)}, t0.Add(30*time.Minute))
	if m.Len() != 50 {
		t.Fatalf("%d held at 30 minutes", m.Len())
	}
	m.Lookup(nil, t0.Add(time.Hour+25*time.Second))
	if m.Len() != 24 { // those added in the last 35 seconds of the hour
		t.Fatalf("%d held after the hour passed, want 24", m.Len())
	}
	m.Lookup(nil, t0.Add(5*time.Hour))
	if m.Len() != 0 {
		t.Fatalf("%d held at +5 h after lookups only", m.Len())
	}
}

func TestNameMapClear(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	m.Add("a.example", addrN(1), t0)
	m.Clear()
	if m.Len() != 0 || len(m.queue) != 0 || len(m.Lookup([]netip.Addr{addrN(1)}, t0)) != 0 {
		t.Fatal("Clear left something")
	}
	m.Add("b.example", addrN(2), t0) // usable after Clear
	if m.Len() != 1 {
		t.Fatal(m.Len())
	}
}

func TestNameMapRefusesInvalidNames(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	for _, n := range []string{"", "a b.example", "a..example", ".example", "ex\x1b.example", "evil\n.example",
		strings.Repeat("a", 64) + ".example", strings.Repeat("a.", 130) + "x", "ünï.example"} {
		m.Add(n, addrN(1), t0)
	}
	if m.Len() != 0 {
		t.Fatalf("%d invalid names held", m.Len())
	}
	m.Add("ok-name_1.example", addrN(1), t0)
	if m.Len() != 1 {
		t.Fatal("a valid name refused")
	}
}

func TestNameMapSnapshotSortedAndLive(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	m.Add("b.example", netip.MustParseAddr("192.0.2.2"), t0)
	m.Add("a.example", netip.MustParseAddr("2001:db8::1"), t0)
	m.Add("a.example", netip.MustParseAddr("192.0.2.9"), t0)
	m.Add("a.example", netip.MustParseAddr("::ffff:192.0.2.3"), t0)
	m.Add("old.example", netip.MustParseAddr("192.0.2.4"), t0.Add(-nameMapTTL))
	got := fmt.Sprint(m.Snapshot(t0.Add(time.Minute)))
	want := "[{a.example 192.0.2.3 0} {a.example 192.0.2.9 0} {a.example 2001:db8::1 0} {b.example 192.0.2.2 0}]"
	if got != want {
		t.Fatalf("got %s", got)
	}
	// Past the hour nothing is live, and nothing is given.
	if got := m.Snapshot(t0.Add(nameMapTTL)); len(got) != 0 {
		t.Fatalf("expired: %v", got)
	}
	// Many entries come out in order.
	var big NameMap
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 1000; i++ {
		big.Add(fmt.Sprintf("h%d.example", rng.Intn(50)), addrN(rng.Intn(5000)), t0)
	}
	all := big.Snapshot(t0)
	if len(all) != big.Len() {
		t.Fatalf("%d of %d", len(all), big.Len())
	}
	for i := 1; i < len(all); i++ {
		if !nameAddrLess(all[i-1], all[i]) {
			t.Fatalf("out of order at %d: %v %v", i, all[i-1], all[i])
		}
	}
}

func TestNameMapOnAddCalledForNewAndKnown(t *testing.T) {
	var m NameMap
	var got []netip.Addr
	m.SetOnAdd(func(a netip.Addr) { got = append(got, a) })
	t0 := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	m.Add("a.example", a, t0)
	m.Add("a.example", a, t0)
	m.Add("", a, t0) // invalid: no call
	if len(got) != 2 || got[0] != a || got[1] != a {
		t.Fatalf("%v", got)
	}
}

func TestNameMapOnAddNotUnderLock(t *testing.T) {
	var m NameMap
	t0 := time.Unix(1000, 0)
	a := netip.MustParseAddr("192.0.2.1")
	done := make(chan string, 1)
	m.SetOnAdd(func(x netip.Addr) { done <- m.Lookup([]netip.Addr{x}, t0)[x] })
	go m.Add("a.example", a, t0)
	select {
	case n := <-done:
		if n != "a.example" {
			t.Fatal(n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock: the hook ran under the lock")
	}
}
