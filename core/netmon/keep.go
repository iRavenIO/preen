package netmon

import (
	"net/netip"
	"sync"
	"time"
)

const (
	// resolvConfMax is the most bytes of /etc/resolv.conf that are read.
	resolvConfMax = 64 << 10
	// resolvConfAddrs is the most name servers taken from it.
	resolvConfAddrs = 16
)

// parseResolvConf gives the addresses of the nameserver lines of a
// resolv.conf: at most the first 64 KiB, at most 16 addresses. A zone
// ("%en0") is cut off and a line that does not parse is skipped. When the
// text is cut at 64 KiB, the last line, which may be cut too, is left out.
// It reads bytes only: the file is read by KeepAddrs.
func parseResolvConf(b []byte) []netip.Addr {
	if len(b) > resolvConfMax {
		b = b[:resolvConfMax]
		end := 0
		for i := len(b) - 1; i >= 0; i-- {
			if b[i] == '\n' {
				end = i
				break
			}
		}
		b = b[:end]
	}
	var out []netip.Addr
	for len(b) > 0 && len(out) < resolvConfAddrs {
		line := b
		next := []byte(nil)
		for i, c := range b {
			if c == '\n' {
				line, next = b[:i], b[i+1:]
				break
			}
		}
		b = next
		f := fields(line, 2)
		if len(f) < 2 || string(f[0]) != "nameserver" {
			continue
		}
		s := f[1]
		for i, c := range s {
			if c == '%' {
				s = s[:i]
				break
			}
		}
		a, err := netip.ParseAddr(string(s))
		if err != nil {
			continue
		}
		out = append(out, a.Unmap())
	}
	return out
}

// fields gives the first n words of line, split at spaces and tabs.
func fields(line []byte, n int) [][]byte {
	var out [][]byte
	start := -1
	for i := 0; i <= len(line) && len(out) < n; i++ {
		blank := i == len(line) || line[i] == ' ' || line[i] == '\t' || line[i] == '\r'
		switch {
		case blank && start >= 0:
			out = append(out, line[start:i])
			start = -1
		case !blank && start < 0:
			start = i
		}
	}
	return out
}

// parseScutilDNS gives the addresses of the "nameserver[n] : <address>" lines
// of the report of "scutil --dns". Every other line is skipped, and so is a
// line whose address does not parse. A zone ("%en0") is cut off.
func parseScutilDNS(b []byte) []netip.Addr {
	var out []netip.Addr
	for len(b) > 0 {
		line := b
		next := []byte(nil)
		for i, c := range b {
			if c == '\n' {
				line, next = b[:i], b[i+1:]
				break
			}
		}
		b = next
		if a, ok := scutilNameserver(line); ok {
			out = append(out, a)
		}
	}
	return out
}

// scutilNameserver reads one line of the form "nameserver[3] : 9.9.9.9".
func scutilNameserver(line []byte) (netip.Addr, bool) {
	s := string(line)
	s = trimBlank(s)
	const head = "nameserver["
	if len(s) < len(head) || s[:len(head)] != head {
		return netip.Addr{}, false
	}
	s = s[len(head):]
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n == 0 || n > 4 || n >= len(s) || s[n] != ']' {
		return netip.Addr{}, false
	}
	s = trimBlank(s[n+1:])
	if len(s) == 0 || s[0] != ':' {
		return netip.Addr{}, false
	}
	s = trimBlank(s[1:])
	for i := 0; i < len(s); i++ {
		if s[i] == '%' {
			s = s[:i]
			break
		}
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// trimBlank cuts spaces, tabs and carriage returns from both ends.
func trimBlank(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

const (
	// ScutilLimit is how long the report of "scutil --dns" may take.
	ScutilLimit = 2 * time.Second
	// keepMax is the most addresses KeepAddrs gives.
	keepMax = 64
)

// Keeper gives the addresses a block may never take. It reads the name
// servers of /etc/resolv.conf, of the report of "scutil --dns" and the gateways
// of the default routes, and remembers the last good read of the resolvers.
// This package runs no program: Scutil is the helper's runner.
type Keeper struct {
	// Scutil runs "/usr/sbin/scutil --dns", with no shell and no other
	// argument, for at most limit, and gives what it wrote. nil reads nothing.
	Scutil func(limit time.Duration) ([]byte, error)
	// Log gets one line when the resolvers could not be read, at most once a
	// minute; nil logs nothing.
	Log func(string)
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	mu        sync.Mutex
	resolvers []netip.Addr
	loggedAt  time.Time
}

// readResolvers gives the name servers of /etc/resolv.conf and of the report.
// ok is false when a source could not be read or nothing was found: the result
// is then not the whole list.
func (k *Keeper) readResolvers() (out []netip.Addr, ok bool) {
	out, ok = readResolvConf()
	if k.Scutil != nil {
		if b, err := k.Scutil(ScutilLimit); err != nil {
			ok = false
		} else {
			out = append(out, parseScutilDNS(b)...)
		}
	}
	out = uniqueAddrs(out)
	return out, ok && len(out) > 0
}

// uniqueAddrs drops invalid addresses and repeats, unmaps and cuts zones, and
// keeps the order.
func uniqueAddrs(in []netip.Addr) []netip.Addr {
	seen := map[netip.Addr]bool{}
	out := []netip.Addr{}
	for _, a := range in {
		if !a.IsValid() {
			continue
		}
		a = a.Unmap().WithZone("")
		if seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

// KeepAddrs gives the addresses a block made from a DNS answer may never
// take: the name servers of /etc/resolv.conf and of every resolver of the
// system (the per-interface and per-service ones, so a VPN's too), and the
// gateways of the default routes, without duplicates, sorted, at most 64.
// When the resolvers cannot be read (a source fails, or nothing is found)
// those of the last good read stay in force, and one line is logged, at most
// once a minute.
func (k *Keeper) KeepAddrs() []netip.Addr {
	res, ok := k.readResolvers()
	k.mu.Lock()
	if ok {
		k.resolvers = res
	} else {
		res = uniqueAddrs(append(append([]netip.Addr{}, k.resolvers...), res...))
		now := time.Now
		if k.Now != nil {
			now = k.Now
		}
		if t := now(); t.Sub(k.loggedAt) >= time.Minute {
			k.loggedAt = t
			if k.Log != nil {
				k.Log("the Mac's name servers could not be read; the kept addresses of the last read stay")
			}
		}
	}
	k.mu.Unlock()
	// The gateways come first: a cut at keepMax takes resolvers, never them.
	all := uniqueAddrs(append(gateways(), res...))
	if len(all) > keepMax {
		all = all[:keepMax]
	}
	sortAddrs(all)
	return all
}
