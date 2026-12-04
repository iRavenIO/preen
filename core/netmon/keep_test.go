package netmon

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestParseResolvConf(t *testing.T) {
	var many strings.Builder
	for i := 1; i <= 17; i++ {
		fmt.Fprintf(&many, "nameserver 9.9.9.%d\n", i)
	}
	big := strings.Repeat("# filler line of a big file\n", resolvConfMax/28+10)
	// The 64 KiB end falls just after "nameserver 9.9.9.9" of 9.9.9.99.
	cut := strings.Repeat("#", resolvConfMax-len("nameserver 9.9.9.9")-1) + "\nnameserver 9.9.9.99\n"
	cases := []struct {
		name, in, want string
	}{
		{"two servers", "# a comment\nnameserver 9.9.9.9\nnameserver 149.112.112.112\n", "[9.9.9.9 149.112.112.112]"},
		{"a zone", "nameserver fe80::1%en0\n", "[fe80::1]"},
		{"IPv6", "search example.com\nnameserver 2620:fe::fe\n", "[2620:fe::fe]"},
		{"junk lines", "nameserver\nnameserver not-an-address\nnameservers 1.1.1.1\n nameserver\t8.8.8.8 # x\ndomain x\n\x00\xff\n", "[8.8.8.8]"},
		{"mapped", "nameserver ::ffff:8.8.4.4\n", "[8.8.4.4]"},
		{"17 servers", many.String(), "[9.9.9.1 9.9.9.2 9.9.9.3 9.9.9.4 9.9.9.5 9.9.9.6 9.9.9.7 9.9.9.8 9.9.9.9 9.9.9.10 9.9.9.11 9.9.9.12 9.9.9.13 9.9.9.14 9.9.9.15 9.9.9.16]"},
		{"over 64 KiB", "nameserver 1.1.1.1\n" + big + "nameserver 8.8.8.8\n", "[1.1.1.1]"},
		{"a line cut at 64 KiB", cut, "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(parseResolvConf([]byte(c.in))); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDefaultGatewaysFromMessages(t *testing.T) {
	v4 := func(a string) syscall.Sockaddr { return &syscall.SockaddrInet4{Addr: netip.MustParseAddr(a).As4()} }
	v6 := func(a string) syscall.Sockaddr { return &syscall.SockaddrInet6{Addr: netip.MustParseAddr(a).As16()} }
	link := &syscall.SockaddrDatalink{Index: 4}
	sas := func(dst, gw, mask syscall.Sockaddr) []syscall.Sockaddr {
		out := make([]syscall.Sockaddr, syscall.RTAX_MAX)
		out[syscall.RTAX_DST], out[syscall.RTAX_GATEWAY], out[syscall.RTAX_NETMASK] = dst, gw, mask
		return out
	}
	gw := int32(syscall.RTF_UP | syscall.RTF_GATEWAY)
	cases := []struct {
		name  string
		flags int32
		sas   []syscall.Sockaddr
		want  string
	}{
		{"IPv4 default", gw, sas(v4("0.0.0.0"), v4("192.168.1.1"), v4("0.0.0.0")), "192.168.1.1"},
		{"IPv4 default without a mask", gw, sas(v4("0.0.0.0"), v4("10.0.0.1"), nil), "10.0.0.1"},
		{"IPv6 default, scope in the address", gw, sas(v6("::"), v6("fe80:4::1"), nil), "fe80::1"},
		{"IPv6 default", gw, sas(v6("::"), v6("2001:db8::1"), v6("::")), "2001:db8::1"},
		{"no gateway flag", syscall.RTF_UP, sas(v4("0.0.0.0"), v4("192.168.1.1"), nil), "none"},
		{"not the default", gw, sas(v4("10.8.0.0"), v4("10.8.0.1"), v4("255.255.0.0")), "none"},
		{"zero address, not a zero mask", gw, sas(v4("0.0.0.0"), v4("10.8.0.1"), v4("255.255.255.255")), "none"},
		{"a link as gateway", gw, sas(v4("0.0.0.0"), link, nil), "none"},
		{"no destination", gw, sas(nil, v4("10.0.0.1"), nil), "none"},
		{"too short", gw, []syscall.Sockaddr{v4("0.0.0.0")}, "none"},
	}
	for _, c := range cases {
		got := "none"
		if a, ok := gatewayOf(c.flags, c.sas); ok {
			got = a.String()
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	// A message that is not a route is skipped.
	if got := gatewaysOf([]syscall.RoutingMessage{&syscall.InterfaceMessage{}}); len(got) != 0 {
		t.Errorf("interface message: %v", got)
	}
	// The real table is read only to see that the call works; what it holds
	// is not a pass condition.
	t.Logf("default gateways of this Mac: %d", len(defaultGateways()))
}

func TestKeepAddrsNoDuplicates(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(conf, []byte("nameserver 192.168.1.1\nnameserver 9.9.9.9\nnameserver 9.9.9.9\nnameserver fe80::1%en0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldConf, oldGW := resolvConf, gateways
	t.Cleanup(func() { resolvConf, gateways = oldConf, oldGW })
	resolvConf = conf
	gateways = func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("::ffff:192.168.1.1"),
			netip.MustParseAddr("fe80::1"), netip.MustParseAddr("2001:db8::1")}
	}
	if got := fmt.Sprint(KeepAddrs()); got != "[9.9.9.9 192.168.1.1 2001:db8::1 fe80::1]" {
		t.Fatalf("got %s", got)
	}
	// No file gives the gateways alone.
	resolvConf = filepath.Join(dir, "missing")
	if got := fmt.Sprint(KeepAddrs()); got != "[192.168.1.1 2001:db8::1 fe80::1]" {
		t.Fatalf("no file: %s", got)
	}
}

// routeMsg builds one route message as the kernel sends it: a header of
// SizeofRtMsghdr bytes, then the destination and the gateway as sockaddr_in.
func routeMsg(flags int32, dst, gw [4]byte) []byte {
	n := syscall.SizeofRtMsghdr + 32
	b := make([]byte, n)
	b[0], b[1] = byte(n), byte(n>>8)
	b[2] = syscall.RTM_VERSION
	b[3] = syscall.RTM_GET
	put32 := func(at int, v int32) {
		b[at], b[at+1], b[at+2], b[at+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	put32(8, flags)
	put32(12, syscall.RTA_DST|syscall.RTA_GATEWAY)
	for i, a := range [][4]byte{dst, gw} {
		sa := b[syscall.SizeofRtMsghdr+16*i:]
		sa[0], sa[1] = 16, syscall.AF_INET
		copy(sa[4:8], a[:])
	}
	return b
}

func TestDefaultGatewaysFromBytes(t *testing.T) {
	gw := int32(syscall.RTF_UP | syscall.RTF_GATEWAY)
	// Each message is 124 bytes, so the second starts on a 4-byte boundary
	// that is not an 8-byte one.
	dump := append(routeMsg(gw, [4]byte{0, 0, 0, 0}, [4]byte{192, 168, 1, 1}),
		routeMsg(gw, [4]byte{0, 0, 0, 0}, [4]byte{10, 0, 0, 1})...)
	dump = append(dump, routeMsg(gw, [4]byte{10, 8, 0, 0}, [4]byte{10, 8, 0, 1})...)
	dump = append(dump, 0xff, 0xff, 5, 4) // a length past the end ends the walk
	if got := fmt.Sprint(gatewaysOf(parseRIB(dump))); got != "[192.168.1.1 10.0.0.1]" {
		t.Fatalf("got %s", got)
	}
}

func TestParseRIBShortMessageDoesNotPanic(t *testing.T) {
	gw := int32(syscall.RTF_UP | syscall.RTF_GATEWAY)
	// A message of 8 bytes that says it is a route: shorter than its header.
	short := []byte{8, 0, syscall.RTM_VERSION, syscall.RTM_GET, 0, 0, 0, 0}
	dump := append(short, routeMsg(gw, [4]byte{0, 0, 0, 0}, [4]byte{192, 168, 1, 1})...)
	if got := fmt.Sprint(gatewaysOf(parseRIB(dump))); got != "[192.168.1.1]" {
		t.Fatalf("got %s", got)
	}
}
