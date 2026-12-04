package netmon

import (
	"io"
	"net/netip"
	"os"
	"sort"
	"syscall"
)

// This file is the one place of the package that reads the system for the
// kept addresses: /etc/resolv.conf, opened read-only, and the routing table
// through a read-only dump. It writes nothing and runs no program.

// resolvConf is the file the name servers are read from. Tests change it.
var resolvConf = "/etc/resolv.conf"

// gateways gives the gateways of the default routes. Tests change it.
var gateways = defaultGateways

// KeepAddrs gives the addresses a block made from a DNS answer may never
// take: the name servers of /etc/resolv.conf and the gateways of the default
// routes, without duplicates, sorted. A source that cannot be read gives none.
func KeepAddrs() []netip.Addr {
	var all []netip.Addr
	if f, err := os.Open(resolvConf); err == nil {
		b, _ := io.ReadAll(io.LimitReader(f, resolvConfMax+1))
		f.Close()
		all = append(all, parseResolvConf(b)...)
	}
	all = append(all, gateways()...)
	seen := map[netip.Addr]bool{}
	out := []netip.Addr{}
	for _, a := range all {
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
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	return out
}

// defaultGateways reads the routing table and gives the gateway of every
// default route, IPv4 and IPv6. An error gives none.
func defaultGateways() []netip.Addr {
	rib, err := syscall.RouteRIB(syscall.NET_RT_DUMP, 0)
	if err != nil {
		return nil
	}
	return gatewaysOf(parseRIB(rib))
}

// parseRIB splits a routing table dump into its messages and parses each from
// a copy of its own. The standard library reads a message through a pointer
// that must be aligned, and a message inside the dump may not be; a fresh copy
// is. A length that does not fit ends the walk.
func parseRIB(b []byte) []syscall.RoutingMessage {
	var out []syscall.RoutingMessage
	for len(b) >= 4 {
		n := int(b[0]) | int(b[1])<<8 // rtm_msglen, little-endian
		if n < 4 || n > len(b) {
			break
		}
		msg := make([]byte, n)
		copy(msg, b[:n])
		b = b[n:]
		// A dump holds route entries only, each sent as RTM_GET. Anything
		// else, or an entry shorter than its header, is passed over: the
		// standard library reads the header without checking the length.
		if n < syscall.SizeofRtMsghdr || msg[3] != syscall.RTM_GET {
			continue
		}
		out = append(out, parseOne(msg)...)
	}
	return out
}

// parseOne parses one message. A panic of the parser gives nothing instead of
// ending the helper.
func parseOne(msg []byte) (out []syscall.RoutingMessage) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	ms, err := syscall.ParseRoutingMessage(msg)
	if err != nil {
		return nil
	}
	return ms
}

// gatewaysOf gives the gateways of the default routes among msgs.
func gatewaysOf(msgs []syscall.RoutingMessage) []netip.Addr {
	var out []netip.Addr
	for _, m := range msgs {
		rm, ok := m.(*syscall.RouteMessage)
		if !ok {
			continue
		}
		sas, err := syscall.ParseRoutingSockaddr(rm)
		if err != nil {
			continue
		}
		if a, ok := gatewayOf(rm.Header.Flags, sas); ok {
			out = append(out, a)
		}
	}
	return out
}

// gatewayOf gives the gateway of one route when it is a default route: the
// gateway flag is set, the destination is the zero address and the mask, if
// any, is zero. sas is indexed by RTAX_DST, RTAX_GATEWAY, RTAX_NETMASK. A
// gateway that is not an IPv4 or IPv6 address (a link) gives none.
func gatewayOf(flags int32, sas []syscall.Sockaddr) (netip.Addr, bool) {
	if flags&syscall.RTF_GATEWAY == 0 || len(sas) <= syscall.RTAX_GATEWAY {
		return netip.Addr{}, false
	}
	dst, ok := sockAddr(sas[syscall.RTAX_DST])
	if !ok || !dst.IsUnspecified() {
		return netip.Addr{}, false
	}
	if len(sas) > syscall.RTAX_NETMASK && sas[syscall.RTAX_NETMASK] != nil {
		if m, ok := sockAddr(sas[syscall.RTAX_NETMASK]); ok && !m.IsUnspecified() {
			return netip.Addr{}, false
		}
	}
	gw, ok := sockAddr(sas[syscall.RTAX_GATEWAY])
	if !ok || gw.IsUnspecified() {
		return netip.Addr{}, false
	}
	return gw, true
}

// sockAddr gives the address of an IPv4 or IPv6 sockaddr, without a zone. The
// kernel keeps the scope of a link-local IPv6 address in its second 16-bit
// word; that is cleared.
func sockAddr(sa syscall.Sockaddr) (netip.Addr, bool) {
	switch s := sa.(type) {
	case *syscall.SockaddrInet4:
		return netip.AddrFrom4(s.Addr), true
	case *syscall.SockaddrInet6:
		b := s.Addr
		a := netip.AddrFrom16(b)
		if a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() {
			b[2], b[3] = 0, 0
			a = netip.AddrFrom16(b)
		}
		return a.Unmap(), true
	}
	return netip.Addr{}, false
}
