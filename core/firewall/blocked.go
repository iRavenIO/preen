package firewall

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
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
	if err := Save(s.Path, DefaultState()); err != nil {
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
}

type tableIndex struct {
	entries map[netip.Prefix]bool
	bits4   []int // the prefix lengths of IPv4 entries, longest first
	bits6   []int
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
	x := &blockIndex{tables: map[string]*tableIndex{}, labels: out.Labels}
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
	if x := s.index.Load(); x != nil {
		s.index.Store(&blockIndex{tables: x.tables, labels: out.Labels})
	}
}

// Blocked says whether the set this process last applied to pf drops traffic
// with the remote address addr in this direction ("out" or "in"), and by what:
// a rule's domain or host name, else a list's domain with the list, else a
// rule's value, with the id of that list or rule. It is
// false when nothing was applied, the firewall is off or the last Apply or
// Clear failed. It reads memory only and never waits for the service lock.
//
// Only the address tables are answered: a port rule is not, so a connection
// that only a port rule drops is false. port and proto are taken for that
// later answer.
func (s *Service) Blocked(addr netip.Addr, port uint16, proto string, direction string) (by BlockedBy, ok bool) {
	_, _ = port, proto
	x := s.index.Load()
	if x == nil || !addr.IsValid() {
		return BlockedBy{}, false
	}
	a := addr.Unmap().WithZone("")
	// The anchor never filters on lo0.
	if a.IsLoopback() {
		return BlockedBy{}, false
	}
	var name string
	switch Direction(direction) {
	case Out:
		name = TableOut
	case In:
		name = TableIn
	default:
		return BlockedBy{}, false
	}
	t := x.tables[name]
	if t == nil {
		return BlockedBy{}, false
	}
	p, blocked := t.match(a)
	if !blocked {
		return BlockedBy{}, false
	}
	by = x.labels[name][p]
	if by.Text == "" {
		by.Text = p.String()
		if p.Bits() == p.Addr().BitLen() {
			by.Text = p.Addr().String()
		}
	}
	return by, true
}
