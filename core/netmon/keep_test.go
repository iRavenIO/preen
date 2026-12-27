package netmon

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// keepSeams replaces the seams of a Keeper for one test: the resolver file,
// the gateways, the scutil runner, the clock and the log. No test runs the
// real scutil.
type keepSeams struct {
	*Keeper
	conf   string
	scutil func(limit time.Duration) ([]byte, error)
	logs   []string
	now    time.Time
	limits []time.Duration
}

func newKeepSeams(t *testing.T) *keepSeams {
	t.Helper()
	k := &keepSeams{conf: filepath.Join(t.TempDir(), "resolv.conf"), now: time.Unix(1765000000, 0)}
	oldConf, oldGW := resolvConf, gateways
	t.Cleanup(func() { resolvConf, gateways = oldConf, oldGW })
	resolvConf = k.conf
	gateways = func() []netip.Addr { return nil }
	k.scutil = func(time.Duration) ([]byte, error) { return nil, nil }
	k.Keeper = &Keeper{
		Scutil: func(l time.Duration) ([]byte, error) { k.limits = append(k.limits, l); return k.scutil(l) },
		Log:    func(s string) { k.logs = append(k.logs, s) },
		Now:    func() time.Time { return k.now },
	}
	return k
}

func (k *keepSeams) writeConf(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(k.conf, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKeepAddrsNoDuplicates(t *testing.T) {
	k := newKeepSeams(t)
	k.writeConf(t, "nameserver 192.168.1.1\nnameserver 9.9.9.9\nnameserver 9.9.9.9\nnameserver fe80::1%en0\n")
	gateways = func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("::ffff:192.168.1.1"),
			netip.MustParseAddr("fe80::1"), netip.MustParseAddr("2001:db8::1")}
	}
	if got := fmt.Sprint(k.KeepAddrs()); got != "[9.9.9.9 192.168.1.1 2001:db8::1 fe80::1]" {
		t.Fatalf("got %s", got)
	}
	// No file and no earlier read gives the gateways alone.
	k = newKeepSeams(t)
	gateways = func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("fe80::1")}
	}
	if got := fmt.Sprint(k.KeepAddrs()); got != "[192.168.1.1 2001:db8::1 fe80::1]" {
		t.Fatalf("no file: %s", got)
	}
}

const scutilReport = `DNS configuration

resolver #1
  search domain[0] : lan
  nameserver[0] : 192.168.1.1
  nameserver[1] : fe80::1%en0
  if_index : 12 (en0)
  flags    : Request A records
resolver #2
  domain   : corp.example
  nameserver[0] : 10.8.0.2
  if_index : 20 (utun3)
`

func TestKeptResolversIncludeVPNResolvers(t *testing.T) {
	k := newKeepSeams(t)
	k.writeConf(t, "nameserver 192.168.1.1\n")
	k.scutil = func(time.Duration) ([]byte, error) { return []byte(scutilReport), nil }
	if got := fmt.Sprint(k.KeepAddrs()); got != "[10.8.0.2 192.168.1.1 fe80::1]" {
		t.Fatalf("got %s", got)
	}
}

func TestScutilOutputParsesOnlyNameserverLines(t *testing.T) {
	in := "nameserver[0] : 9.9.9.9\n" +
		"  nameserver[1]\t:\t2620:fe::fe\n" +
		"nameserver[2] : not-an-address\n" +
		"nameserver[x] : 8.8.8.8\n" +
		"nameserver[] : 8.8.4.4\n" +
		"nameserver : 1.1.1.1\n" +
		"nameserver[3] 1.0.0.1\n" +
		"nameserver[4] : 1.1.1.1 extra\n" +
		"nameserver[5] : 0.0.0.0\n" +
		"nameserver[6] : 300.1.1.1\n" +
		"nameservers[7] : 4.4.4.4\n" +
		"search domain[0] : 5.5.5.5\n" +
		"# nameserver[8] : 6.6.6.6\n" +
		"if_index : 7.7.7.7\n" +
		"nameserver[99999] : 3.3.3.3\n" +
		"nameserver[9] : ::ffff:8.8.4.4\n" +
		"nameserver[10] : \x00\xff\n"
	if got := fmt.Sprint(parseScutilDNS([]byte(in))); got != "[9.9.9.9 2620:fe::fe 8.8.4.4]" {
		t.Fatalf("got %s", got)
	}
	// An address that does not parse never becomes a kept address.
	k := newKeepSeams(t)
	k.scutil = func(time.Duration) ([]byte, error) {
		return []byte("nameserver[0] : 999.1.1.1\nnameserver[1] : $(touch x)\n"), nil
	}
	k.writeConf(t, "nameserver 9.9.9.9\n")
	if got := fmt.Sprint(k.KeepAddrs()); got != "[9.9.9.9]" {
		t.Fatalf("KeepAddrs %s", got)
	}
}

func TestScutilRunsWithFixedArgumentsAndALimit(t *testing.T) {
	// This package runs no program (the release guard of the package checks
	// it): the runner is given to the Keeper, and gets only the limit, never a
	// program, an argument or a shell. The limit is 2 seconds, on every read.
	k := newKeepSeams(t)
	k.writeConf(t, "nameserver 9.9.9.9\n")
	k.KeepAddrs()
	k.KeepAddrs()
	if len(k.limits) != 2 || k.limits[0] != 2*time.Second || k.limits[1] != 2*time.Second {
		t.Fatalf("limits %v", k.limits)
	}
	// A Keeper with no runner reads the file alone.
	only := &Keeper{}
	if got := fmt.Sprint(only.KeepAddrs()); got != "[9.9.9.9]" {
		t.Fatalf("no runner: %s", got)
	}
}

func TestKeptResolversAreCapped(t *testing.T) {
	k := newKeepSeams(t)
	var sb strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&sb, "  nameserver[%d] : 9.9.%d.%d\n", i, i/250, i%250+1)
	}
	k.scutil = func(time.Duration) ([]byte, error) { return []byte(sb.String()), nil }
	k.writeConf(t, "nameserver 9.9.9.9\n")
	gateways = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.168.1.1")} }
	got := k.KeepAddrs()
	if len(got) != keepMax {
		t.Fatalf("%d addresses", len(got))
	}
	found := false
	for _, a := range got {
		found = found || a == netip.MustParseAddr("192.168.1.1")
	}
	if !found {
		t.Error("the gateway was cut")
	}
}

func TestFailedResolverReadKeepsThePreviousList(t *testing.T) {
	k := newKeepSeams(t)
	k.writeConf(t, "nameserver 9.9.9.9\n")
	k.scutil = func(time.Duration) ([]byte, error) { return []byte(scutilReport), nil }
	want := fmt.Sprint(k.KeepAddrs())
	if want != "[9.9.9.9 10.8.0.2 192.168.1.1 fe80::1]" {
		t.Fatalf("first read %s", want)
	}
	for name, fail := range map[string]func(){
		"file unreadable": func() { os.Remove(k.conf) },
		"scutil fails": func() {
			k.writeConf(t, "nameserver 9.9.9.9\n")
			k.scutil = func(time.Duration) ([]byte, error) { return nil, errors.New("exit 1") }
		},
		"scutil times out": func() {
			k.writeConf(t, "nameserver 9.9.9.9\n")
			k.scutil = func(time.Duration) ([]byte, error) { return nil, errors.New("timed out") }
		},
	} {
		fail()
		if got := fmt.Sprint(k.KeepAddrs()); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	// One line, at most once a minute.
	if len(k.logs) != 1 {
		t.Fatalf("logs %q", k.logs)
	}
	k.now = k.now.Add(61 * time.Second)
	k.KeepAddrs()
	if len(k.logs) != 2 {
		t.Fatalf("logs %q", k.logs)
	}
	// A good read replaces the list.
	k.writeConf(t, "nameserver 1.1.1.1\n")
	k.scutil = func(time.Duration) ([]byte, error) {
		return []byte("nameserver[0] : 8.8.8.8\n"), nil
	}
	if got := fmt.Sprint(k.KeepAddrs()); got != "[1.1.1.1 8.8.8.8]" {
		t.Fatalf("after a good read %s", got)
	}
}

func TestEmptyResolverReadKeepsThePreviousList(t *testing.T) {
	k := newKeepSeams(t)
	k.writeConf(t, "nameserver 9.9.9.9\n")
	if got := fmt.Sprint(k.KeepAddrs()); got != "[9.9.9.9]" {
		t.Fatalf("first %s", got)
	}
	k.writeConf(t, "# nothing\n")
	if got := fmt.Sprint(k.KeepAddrs()); got != "[9.9.9.9]" {
		t.Fatalf("empty read gave %s", got)
	}
	if len(k.logs) != 1 {
		t.Fatalf("logs %q", k.logs)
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
