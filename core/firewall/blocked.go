package firewall

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
)

// DefaultState is the rule file a helper writes when it finds none: the
// firewall on, no rules, and no choice of lists, so every list takes its
// catalogue default.
func DefaultState() State {
	return State{Version: 1, Enabled: true, Rules: []Rule{}, Lists: map[string]bool{}}
}

// BlockedBy says what blocked an address: Text for the person (a rule's name,
// a list's domain with the list, or a rule's value), and the id of the list
// or of the rule that made it, never both.
type BlockedBy struct {
	Text, List, Rule string
}

// EnsureDefault writes DefaultState when the rule file does not exist. Only a
// missing file is written: a file, a link, a folder or any other error changes
// nothing, and gives that error (nil for a regular file). created says it wrote
// the file. The helper calls it once, before Start.
func (s *Service) EnsureDefault() (created bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, ErrClosed
	}
	if err := existing(s.Path); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	defer func() { s.ensureFailed = err != nil }()
	if err := ensureFolder(s.Path, 0o755); err != nil {
		return false, fmt.Errorf("%w: %v", ErrSave, err)
	}
	unlock, err := lockFile(s.Path)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrSave, err)
	}
	defer unlock()
	// Under the file lock again: the command line may have saved it since.
	if err := existing(s.Path); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	// The last good copy stands for a missing file; the default is never
	// written over a copy, only beside one that does not load.
	st, ok := goodCopy(s.Path)
	if !ok {
		st = DefaultState()
		if err := keepUnread(s.Path); err != nil {
			return false, err
		}
	}
	if err := Save(s.Path, st); err != nil {
		return false, fmt.Errorf("%w: %v", ErrSave, err)
	}
	return true, nil
}

// existing says what is at path without following a link: nil for a regular
// file, an error that wraps os.ErrNotExist when nothing is there, any other
// error otherwise.
func existing(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		return fmt.Errorf("firewall: cannot read the rule file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return refuse("the rule file is not a regular file")
	}
	return nil
}

// blockIndex is the set this process last applied to pf, as pf matches it:
// per table, the entries by masked prefix (true when negated), the prefix
// lengths it holds, and the labels of the blocked prefixes.
type blockIndex struct {
	tables map[string]*tableIndex
	labels map[string]map[netip.Prefix]BlockedBy
	ports  []PortLine
}

type tableIndex struct {
	entries map[netip.Prefix]bool
	bits4   []int // the prefix lengths of IPv4 entries, longest first
	bits6   []int
	sorted  []netip.Prefix // the entries by address, made when a range is first asked for
}

// newTableIndex parses the entries of one table as Output gives them to pf.
// An entry that does not parse is left out; it can only make the index answer
// false.
func newTableIndex(entries []string) *tableIndex {
	t := &tableIndex{entries: make(map[netip.Prefix]bool, len(entries))}
	var has4, has6 [129]bool
	for _, e := range entries {
		neg := strings.HasPrefix(e, "!")
		e = strings.TrimPrefix(e, "!")
		var p netip.Prefix
		if strings.Contains(e, "/") {
			q, err := netip.ParsePrefix(e)
			if err != nil {
				continue
			}
			p = q.Masked()
		} else {
			a, err := netip.ParseAddr(e)
			if err != nil {
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if neg {
			t.entries[p] = true
		} else if _, ok := t.entries[p]; !ok {
			t.entries[p] = false
		}
		if p.Addr().Is4() {
			has4[p.Bits()] = true
		} else {
			has6[p.Bits()] = true
		}
	}
	for b := 128; b >= 0; b-- {
		if has4[b] {
			t.bits4 = append(t.bits4, b)
		}
		if has6[b] {
			t.bits6 = append(t.bits6, b)
		}
	}
	return t
}

// covers says whether pf drops some address of the range p, and whether it
// lets some address of it through. p is masked.
func (t *tableIndex) covers(p netip.Prefix) (dropped, passed bool) {
	if t.sorted == nil {
		t.sorted = make([]netip.Prefix, 0, len(t.entries))
		for e := range t.entries {
			t.sorted = append(t.sorted, e)
		}
		slices.SortFunc(t.sorted, comparePrefix)
	}
	// The longest entry that holds the whole range.
	base := false
	bits := t.bits6
	if p.Addr().Is4() {
		bits = t.bits4
	}
	for _, b := range bits {
		if b > p.Bits() {
			continue
		}
		if q, err := p.Addr().Prefix(b); err == nil {
			if neg, ok := t.entries[q]; ok {
				base = !neg
				break
			}
		}
	}
	from, _ := slices.BinarySearchFunc(t.sorted, p, comparePrefix)
	to := from
	other := false
	for ; to < len(t.sorted) && p.Contains(t.sorted[to].Addr()); to++ {
		if e := t.sorted[to]; e.Bits() > p.Bits() && !t.entries[e] != base {
			other = true
		}
	}
	if !other {
		// Nothing inside says otherwise, so the whole range is as base.
		return base, !base
	}
	low := netip.PrefixFrom(p.Addr(), p.Bits()+1)
	for _, half := range [2]netip.Prefix{low, upperHalf(p)} {
		d, o := t.covers(half)
		dropped, passed = dropped || d, passed || o
		if dropped && passed {
			break
		}
	}
	return dropped, passed
}

// comparePrefix orders by address, the shorter prefix first.
func comparePrefix(a, b netip.Prefix) int {
	if c := a.Addr().Compare(b.Addr()); c != 0 {
		return c
	}
	return a.Bits() - b.Bits()
}

// upperHalf is the second of the two ranges p splits into.
func upperHalf(p netip.Prefix) netip.Prefix {
	b := p.Addr().AsSlice()
	b[p.Bits()/8] |= 0x80 >> (p.Bits() % 8)
	a, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(a, p.Bits()+1)
}

// match gives the longest entry that holds a, as pf's table lookup does, and
// whether it blocks: a negated longest match does not.
func (t *tableIndex) match(a netip.Addr) (netip.Prefix, bool) {
	bits := t.bits6
	if a.Is4() {
		bits = t.bits4
	}
	for _, b := range bits {
		p, err := a.Prefix(b)
		if err != nil {
			continue
		}
		if neg, ok := t.entries[p]; ok {
			return p, !neg
		}
	}
	return netip.Prefix{}, false
}

func newBlockIndex(out *Output) *blockIndex {
	x := &blockIndex{tables: map[string]*tableIndex{}, labels: out.Labels, ports: out.Ports}
	for name, es := range out.Tables {
		x.tables[name] = newTableIndex(es)
	}
	return x
}

// setIndex records the set applied to pf, or nil when pf holds none of ours
// or its state is not known.
func (s *Service) setIndex(out *Output) {
	if out == nil {
		s.index.Store(nil)
		return
	}
	s.index.Store(newBlockIndex(out))
}

// relabel keeps the applied tables and takes the labels of a set that loads
// the same tables.
func (s *Service) relabel(out Output) {
	s.applied.Labels = out.Labels
	s.applied.Ports = out.Ports
	if x := s.index.Load(); x != nil {
		s.index.Store(&blockIndex{tables: x.tables, labels: out.Labels, ports: out.Ports})
	}
}

// ownAddrsTTL is how long the Mac's own addresses are kept before they are
// read again; Blocked is asked once per connection and tick.
const ownAddrsTTL = 5 * time.Second

// ownAddrs is the seam to the interfaces of the Mac: every address of every
// interface, loopback included. A Service whose Own is nil uses it.
var ownAddrs = func() []netip.Addr {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range as {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if x, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, x)
		}
	}
	return out
}

// ownSet gives the Mac's own addresses (those of its interfaces) from Own, read
// at most once per ownAddrsTTL. It never waits for the service lock.
func (s *Service) ownSet() map[netip.Addr]struct{} {
	s.ownMu.Lock()
	defer s.ownMu.Unlock()
	if s.ownSeen == nil || time.Since(s.ownAt) > ownAddrsTTL {
		set := map[netip.Addr]struct{}{}
		own := s.Own
		if own == nil {
			own = ownAddrs
		}
		for _, a := range own() {
			if a.IsValid() {
				set[a.Unmap().WithZone("")] = struct{}{}
			}
		}
		s.ownSeen, s.ownAt = set, time.Now()
	}
	return s.ownSeen
}

// portDrops says whether a port line of x drops a packet of this direction,
// protocol and port. The lines are block lines only: a port allow rule has
// already taken out the line it cancels.
func (x *blockIndex) portDrops(d Direction, port uint16, proto string) (BlockedBy, bool) {
	for _, l := range x.ports {
		if l.Dir == d && l.Proto == proto && int(port) >= l.Low && int(port) <= l.High {
			return l.By, true
		}
	}
	return BlockedBy{}, false
}

// Blocked says whether the set this process last applied to pf drops traffic
// with the remote address addr in this direction ("out" or "in"), and by what:
// a rule's domain or host name, else a list's domain with the list, else a
// rule's value, with the id of that list or rule. It is
// false when nothing was applied, the firewall is off or the last Apply or
// Clear failed. It reads memory only and never waits for the service lock.
//
// pf drops a packet when an address table or a port line blocks it; both are
// "block drop quick" lines, and an allow is already part of them (a negated
// table entry, a port line that is not written), so one answer covers the
// order pf uses. A port line is asked when proto ("tcp" or "udp") and port are
// given; a caller with no port (0) or no protocol keeps the answer of the
// address tables alone. For "out" the port is the remote port; for "in" it is
// the port of this Mac, the destination of the incoming packet.
//
// For "in" the answer is about a new connection: pf keeps no state, and lets
// the TCP answers to what the Mac opened itself through.
//
// The Mac's own addresses and loopback are never blocked: pf does not filter
// on lo0, and traffic to an own address stays there.
func (s *Service) Blocked(addr netip.Addr, port uint16, proto string, direction string) (by BlockedBy, ok bool) {
	x := s.index.Load()
	if x == nil || !addr.IsValid() {
		return BlockedBy{}, false
	}
	a := addr.Unmap().WithZone("")
	if a.IsLoopback() {
		return BlockedBy{}, false
	}
	if _, own := s.ownSet()[a]; own {
		return BlockedBy{}, false
	}
	var name string
	d := Direction(direction)
	switch d {
	case Out:
		name = TableOut
	case In:
		name = TableIn
	default:
		return BlockedBy{}, false
	}
	if t := x.tables[name]; t != nil {
		if p, blocked := t.match(a); blocked {
			by = x.labels[name][p]
			if by.Text == "" {
				by.Text = p.String()
				if p.Bits() == p.Addr().BitLen() {
					by.Text = p.Addr().String()
				}
			}
			return by, true
		}
	}
	if port != 0 {
		if pr := strings.ToLower(proto); pr == "tcp" || pr == "udp" {
			return x.portDrops(d, port, pr)
		}
	}
	return BlockedBy{}, false
}
