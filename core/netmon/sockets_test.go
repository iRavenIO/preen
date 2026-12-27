package netmon

import (
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
)

func find(cs []Conn, f func(Conn) bool) []Conn {
	var out []Conn
	for _, c := range cs {
		if f(c) {
			out = append(out, c)
		}
	}
	return out
}

func TestSnapshotTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	acc := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		acc <- c
	}()
	cl, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	srv := <-acc
	if srv == nil {
		t.Fatal("accept failed")
	}
	defer srv.Close()
	cport := uint16(cl.LocalAddr().(*net.TCPAddr).Port)

	cs, err := Snapshot([]int{os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	lo := netip.MustParseAddr("127.0.0.1")
	l := find(cs, func(c Conn) bool { return c.Proto == "tcp" && c.State == "listen" && c.LocalPort == port })
	if len(l) != 1 || l[0].PID != os.Getpid() || l[0].Family != 4 || l[0].LocalIP != lo {
		t.Fatalf("listener: %+v", l)
	}
	client := find(cs, func(c Conn) bool { return c.LocalPort == cport && c.RemotePort == port })
	server := find(cs, func(c Conn) bool { return c.LocalPort == port && c.RemotePort == cport })
	if len(client) != 1 || len(server) != 1 {
		t.Fatalf("ends: %+v %+v", client, server)
	}
	for _, c := range append(client, server...) {
		if c.State != "established" || c.Proto != "tcp" || c.LocalIP != lo || c.RemoteIP != lo {
			t.Fatalf("%+v", c)
		}
	}
}

func TestSnapshotUDPConnected(t *testing.T) {
	c, err := net.Dial("udp", "127.0.0.1:9")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	lport := uint16(c.LocalAddr().(*net.UDPAddr).Port)
	// an unconnected socket must not appear
	u, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	uport := uint16(u.LocalAddr().(*net.UDPAddr).Port)

	cs, err := Snapshot([]int{os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	got := find(cs, func(c Conn) bool { return c.Proto == "udp" && c.LocalPort == lport })
	if len(got) != 1 || got[0].RemotePort != 9 || got[0].State != "" || got[0].RemoteIP != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("%+v", got)
	}
	if bad := find(cs, func(c Conn) bool { return c.LocalPort == uport }); len(bad) != 0 {
		t.Fatalf("an unconnected udp socket was listed: %+v", bad)
	}
}

func TestSnapshotIPv6(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback")
	}
	defer ln.Close()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	cs, _ := Snapshot([]int{os.Getpid()})
	l := find(cs, func(c Conn) bool { return c.State == "listen" && c.LocalPort == port })
	if len(l) != 1 || l[0].Family != 6 || l[0].LocalIP != netip.MustParseAddr("::1") {
		t.Fatalf("%+v", l)
	}
}

func TestSnapshotUnreadAndBounds(t *testing.T) {
	r, err := SnapshotInfo([]int{os.Getpid(), 0x7FFFFFF0, -5})
	if err != nil {
		t.Fatal(err)
	}
	if r.Unread != 1 {
		t.Fatalf("unread %d, want 1 (the pid that does not exist)", r.Unread)
	}
	// 20000 sockets stop the snapshot
	many := make([]int, 0, 30000)
	for i := 0; i < 30000; i++ {
		many = append(many, os.Getpid())
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	r, _ = SnapshotInfo(many)
	if len(r.Conns) > maxSockets {
		t.Fatalf("%d sockets", len(r.Conns))
	}
	if len(r.Conns) == maxSockets && !r.Truncated {
		t.Fatal("limit reached without the flag")
	}
	if !r.Truncated {
		t.Fatalf("30000 passes over the same process gave only %d sockets and no flag", len(r.Conns))
	}
}

func TestSnapshotAll(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	r, err := SnapshotAllInfo()
	if err != nil {
		t.Fatal(err)
	}
	if l := find(r.Conns, func(c Conn) bool { return c.PID == os.Getpid() && c.State == "listen" && c.LocalPort == port }); len(l) != 1 {
		t.Fatalf("own listener not found among %d sockets", len(r.Conns))
	}
	if cs, err := SnapshotAll(); err != nil || len(cs) == 0 {
		t.Fatalf("%d %v", len(cs), err)
	}
}

// A TCP socket that is bound but neither listening nor connected has no
// remote address and is not LISTEN: it must not be listed.
func TestSnapshotSkipsBoundIdleTCP(t *testing.T) {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	sa, _ := syscall.Getsockname(fd)
	port := uint16(sa.(*syscall.SockaddrInet4).Port)
	cs, _ := Snapshot([]int{os.Getpid()})
	if bad := find(cs, func(c Conn) bool { return c.LocalPort == port }); len(bad) != 0 {
		t.Fatalf("idle bound socket listed: %+v", bad)
	}
	if err := syscall.Listen(fd, 1); err != nil {
		t.Fatal(err)
	}
	cs, _ = Snapshot([]int{os.Getpid()})
	if l := find(cs, func(c Conn) bool { return c.LocalPort == port && c.State == "listen" }); len(l) != 1 {
		t.Fatalf("listening socket not listed: %+v", l)
	}
}

// A process with more than 4096 descriptors is read only as far as 4096.
func TestSnapshotFDCap(t *testing.T) {
	var cs []net.Conn
	defer func() {
		for _, c := range cs {
			c.Close()
		}
	}()
	for i := 0; i < maxFDsPerProc+300; i++ {
		c, err := net.Dial("udp", "127.0.0.1:9")
		if err != nil {
			t.Skipf("cannot open %d sockets: %v", maxFDsPerProc+300, err)
		}
		cs = append(cs, c)
	}
	r, _ := SnapshotInfo([]int{os.Getpid()})
	if n := len(find(r.Conns, func(c Conn) bool { return c.RemotePort == 9 })); n == 0 || n > maxFDsPerProc {
		t.Fatalf("%d sockets listed from a process with %d open", n, len(cs))
	}
}

// Sockets past the descriptor cap are not read, and the snapshot says so.
func TestSnapshotPartialPIDs(t *testing.T) {
	old := maxFDsPerProc
	maxFDsPerProc = 4
	defer func() { maxFDsPerProc = old }()
	ln, err := net.Listen("tcp", "127.0.0.1:0") // the test process holds more than 4 descriptors
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	r, _ := SnapshotInfo([]int{os.Getpid()})
	if r.PartialPIDs != 1 || !r.Truncated {
		t.Fatalf("PartialPIDs %d, Truncated %v for a process over the cap", r.PartialPIDs, r.Truncated)
	}
	r, _ = SnapshotInfo([]int{os.Getpid(), os.Getpid()})
	if r.PartialPIDs != 2 {
		t.Fatalf("PartialPIDs %d for two passes over one process", r.PartialPIDs)
	}
	maxFDsPerProc = 1 << 20
	r, _ = SnapshotInfo([]int{os.Getpid()})
	if r.PartialPIDs != 0 || r.Truncated {
		t.Fatalf("PartialPIDs %d, Truncated %v with room for every descriptor", r.PartialPIDs, r.Truncated)
	}
}

func TestFdInfoSize(t *testing.T) {
	if fdInfoSize != 8 {
		t.Fatalf("fdInfoSize %d, the SDK struct was 8 bytes", fdInfoSize)
	}
}

func mapped(a, b, c, d byte) (x [16]byte) {
	x[10], x[11] = 0xff, 0xff
	x[12], x[13], x[14], x[15] = a, b, c, d
	return
}

func TestAddrsOfFamily(t *testing.T) {
	var zero [16]byte
	v6 := netip.MustParseAddr("2001:db8::1").As16()
	v6b := netip.MustParseAddr("2001:db8::2").As16()
	cases := []struct {
		name         string
		l, f         [16]byte
		v6           bool
		fam          int
		local, remot string
	}{
		{"v4 socket", [16]byte{10, 0, 0, 1}, [16]byte{93, 184, 216, 34}, false, 4, "10.0.0.1", "93.184.216.34"},
		{"v6 socket, v6 ends", v6, v6b, true, 6, "2001:db8::1", "2001:db8::2"},
		{"both mapped", mapped(10, 0, 0, 1), mapped(1, 2, 3, 4), true, 4, "10.0.0.1", "1.2.3.4"},
		{"mapped local, unspecified remote", mapped(10, 0, 0, 1), zero, true, 4, "10.0.0.1", "0.0.0.0"},
		{"unspecified local, mapped remote", zero, mapped(1, 2, 3, 4), true, 4, "0.0.0.0", "1.2.3.4"},
		{"listener on ::", zero, zero, true, 6, "::", "::"},
		{"v6 local, unspecified remote", v6, zero, true, 6, "2001:db8::1", "::"},
		{"mapped local, v6 remote", mapped(10, 0, 0, 1), v6, true, 6, "::ffff:10.0.0.1", "2001:db8::1"},
	}
	for _, c := range cases {
		fam, l, f := addrsOf(c.l, c.f, c.v6)
		if fam != c.fam || l != netip.MustParseAddr(c.local) || f != netip.MustParseAddr(c.remot) {
			t.Errorf("%s: family %d, %v -> %v", c.name, fam, l, f)
		}
		if (fam == 4) != (l.Is4() && f.Is4()) {
			t.Errorf("%s: family %d does not agree with %v, %v", c.name, fam, l, f)
		}
	}
}
