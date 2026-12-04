package netmon

import (
	"net/netip"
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
