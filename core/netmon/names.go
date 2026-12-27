package netmon

import (
	"net/netip"
	"sync"
	"time"
)

const (
	nameMapMax = 8192
	nameMapTTL = time.Hour
)

type nameEntry struct {
	name string
	at   time.Time
	seq  uint64
}

type nameRef struct {
	addr netip.Addr
	seq  uint64
}

// NameMap holds which name an address was last given for. It keeps at most
// 8192 entries, each for one hour, in memory only. It is safe for concurrent
// use.
type NameMap struct {
	mu    sync.Mutex
	m     map[netip.Addr]nameEntry
	queue []nameRef // oldest first; an item whose seq is not the entry's is stale
	head  int
	seq   uint64
	onAdd func(addr netip.Addr)
}

// SetOnAdd sets a hook that Add calls, after it released its lock, for every
// valid call, also when the entry was known. Set it once, before use. The hook
// may call the map.
func (n *NameMap) SetOnAdd(f func(addr netip.Addr)) {
	n.mu.Lock()
	n.onAdd = f
	n.mu.Unlock()
}

// Add records that addr was given for name at now. A newer name for the same
// address replaces the older. An empty or over-long name, or an invalid
// address, or a name that is not a valid host name, is ignored.
func (n *NameMap) Add(name string, addr netip.Addr, now time.Time) {
	if !addr.IsValid() || !validHost(name) {
		return
	}
	addr = addr.Unmap()
	n.mu.Lock()
	if n.m == nil {
		n.m = map[netip.Addr]nameEntry{}
	}
	n.seq++
	n.m[addr] = nameEntry{name: name, at: now, seq: n.seq}
	n.queue = append(n.queue, nameRef{addr, n.seq})
	n.trim(now)
	f := n.onAdd
	n.mu.Unlock()
	if f != nil {
		f(addr)
	}
}

// trim drops expired entries and then the oldest while there are too many.
func (n *NameMap) trim(now time.Time) {
	for n.head < len(n.queue) {
		r := n.queue[n.head]
		e, ok := n.m[r.addr]
		if !ok || e.seq != r.seq {
			n.head++ // stale
			continue
		}
		if len(n.m) > nameMapMax || now.Sub(e.at) >= nameMapTTL {
			delete(n.m, r.addr)
			n.head++
			continue
		}
		break
	}
	// Compact by sequence: only the newest item of an address is live, so
	// when the queue is longer than twice the entries (and never more than
	// twice the cap) the stale items go and the order of the live ones stays.
	limit := 2*len(n.m) + 64
	if limit > 2*nameMapMax {
		limit = 2 * nameMapMax
	}
	if len(n.queue) > limit {
		live := n.queue[:0]
		for _, r := range n.queue[n.head:] {
			if e, ok := n.m[r.addr]; ok && e.seq == r.seq {
				live = append(live, r)
			}
		}
		for i := len(live); i < len(n.queue); i++ {
			n.queue[i] = nameRef{}
		}
		n.queue = live
		n.head = 0
	}
}

// Clear drops every entry. The helper calls it when it stops reading names.
func (n *NameMap) Clear() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.m = nil
	n.queue = nil
	n.head = 0
}

// Lookup returns the name held for each of addrs that has a live one. The
// keys are the addresses as given.
func (n *NameMap) Lookup(addrs []netip.Addr, now time.Time) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.trim(now) // what has expired is gone, not only hidden
	for _, a := range addrs {
		e, ok := n.m[a.Unmap()]
		if !ok || now.Sub(e.at) >= nameMapTTL {
			continue
		}
		out[a] = e.name
	}
	return out
}

// Snapshot gives every live entry (the age rule of Lookup), sorted by name,
// then by address. TTL is left zero: the map keeps its own hour.
func (n *NameMap) Snapshot(now time.Time) []NameAddr {
	n.mu.Lock()
	n.trim(now)
	out := make([]NameAddr, 0, len(n.m))
	for a, e := range n.m {
		if now.Sub(e.at) >= nameMapTTL {
			continue
		}
		out = append(out, NameAddr{Name: e.name, Addr: a})
	}
	n.mu.Unlock()
	return sortNameAddrs(out)
}

// nameAddrLess orders by name, then by address.
func nameAddrLess(a, b NameAddr) bool {
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	return a.Addr.Less(b.Addr)
}

// sortNameAddrs is a merge sort, so that the package needs no import beyond
// the short list of its release guard.
func sortNameAddrs(s []NameAddr) []NameAddr {
	if len(s) < 2 {
		return s
	}
	buf := make([]NameAddr, len(s))
	for width := 1; width < len(s); width *= 2 {
		for lo := 0; lo < len(s); lo += 2 * width {
			mid, hi := min(lo+width, len(s)), min(lo+2*width, len(s))
			i, j, k := lo, mid, lo
			for i < mid && j < hi {
				if nameAddrLess(s[j], s[i]) {
					buf[k] = s[j]
					j++
				} else {
					buf[k] = s[i]
					i++
				}
				k++
			}
			k += copy(buf[k:], s[i:mid])
			copy(buf[k:], s[j:hi])
		}
		s, buf = buf, s
	}
	return s
}

// Len is the number of entries held, expired ones not yet swept included.
func (n *NameMap) Len() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.m)
}
