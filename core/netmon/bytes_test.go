package netmon

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func pcbHead(count uint32) []byte {
	b := make([]byte, xinpgenLen)
	binary.LittleEndian.PutUint32(b, xinpgenLen)
	binary.LittleEndian.PutUint32(b[4:], count)
	return b
}

// pcbRec is one record of length l (padded to 8) with the given kind.
func pcbRec(kind uint32, l int, fill func([]byte)) []byte {
	b := make([]byte, roundUp8(uint64(l)))
	binary.LittleEndian.PutUint32(b, uint32(l))
	binary.LittleEndian.PutUint32(b[4:], kind)
	if fill != nil {
		fill(b[:l])
	}
	return b
}

func inpRec(local, remote netip.AddrPort) []byte {
	return pcbRec(xsoInpcb, 104, func(b []byte) {
		binary.BigEndian.PutUint16(b[inpFport:], remote.Port())
		binary.BigEndian.PutUint16(b[inpLport:], local.Port())
		if local.Addr().Is4() {
			b[inpVflag] = inpIPv4
			l, f := local.Addr().As4(), remote.Addr().As4()
			copy(b[inpLaddr+12:], l[:])
			copy(b[inpFaddr+12:], f[:])
		} else {
			b[inpVflag] = inpIPv6
			l, f := local.Addr().As16(), remote.Addr().As16()
			copy(b[inpLaddr:], l[:])
			copy(b[inpFaddr:], f[:])
		}
	})
}

func statsRec(in, out uint64) []byte {
	return pcbRec(xsoStats, statsHead+4*statsClass, func(b []byte) {
		// Split over two traffic classes to check the sum.
		binary.LittleEndian.PutUint64(b[statsHead+8:], in-1)
		binary.LittleEndian.PutUint64(b[statsHead+24:], out-1)
		binary.LittleEndian.PutUint64(b[statsHead+statsClass+8:], 1)
		binary.LittleEndian.PutUint64(b[statsHead+statsClass+24:], 1)
	})
}

func socketSet(local, remote netip.AddrPort, in, out uint64, tcp bool) []byte {
	var b []byte
	b = append(b, inpRec(local, remote)...)
	b = append(b, pcbRec(xsoSocket, 104, nil)...)
	b = append(b, pcbRec(xsoRcvbuf, 32, nil)...)
	b = append(b, pcbRec(xsoSndbuf, 32, nil)...)
	b = append(b, statsRec(in, out)...)
	if tcp {
		b = append(b, pcbRec(xsoTcpcb, 204, nil)...)
	}
	return b
}

func joinPCB(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func TestParsePCBList(t *testing.T) {
	l4 := netip.MustParseAddrPort("192.168.1.2:50000")
	r4 := netip.MustParseAddrPort("93.184.216.34:443")
	l6 := netip.MustParseAddrPort("[2001:db8::2]:50001")
	r6 := netip.MustParseAddrPort("[2606:4700::1]:443")
	lm := netip.MustParseAddrPort("[::ffff:192.168.1.2]:50002")
	rm := netip.MustParseAddrPort("[::ffff:1.1.1.1]:53")
	listen := netip.MustParseAddrPort("0.0.0.0:0")
	good := joinPCB(
		pcbHead(3),
		socketSet(l4, r4, 100, 50, true),
		pcbRec(0x400, 40, nil), // an unknown kind between two sockets
		socketSet(l6, r6, 7, 9, true),
		socketSet(netip.MustParseAddrPort("0.0.0.0:22"), listen, 5, 5, true),
		pcbHead(3),
	)
	cases := []struct {
		name  string
		b     []byte
		proto string
		want  map[FlowKey]Bytes
		err   bool
	}{
		{name: "good", b: good, proto: "tcp", want: map[FlowKey]Bytes{
			{Proto: "tcp", Local: l4, Remote: r4}: {In: 100, Out: 50},
			{Proto: "tcp", Local: l6, Remote: r6}: {In: 7, Out: 9},
		}},
		{name: "udp without tcpcb, mapped addresses", proto: "udp", b: joinPCB(pcbHead(1), socketSet(lm, rm, 3, 4, false), pcbHead(1)),
			want: map[FlowKey]Bytes{{Proto: "udp", Local: netip.MustParseAddrPort("192.168.1.2:50002"), Remote: netip.MustParseAddrPort("1.1.1.1:53")}: {In: 3, Out: 4}}},
		{name: "empty list", proto: "tcp", b: joinPCB(pcbHead(0), pcbHead(0)), want: map[FlowKey]Bytes{}},
		{name: "same key twice is dropped", proto: "tcp", b: joinPCB(pcbHead(2), socketSet(l4, r4, 2, 2, true), socketSet(l4, r4, 3, 3, true), pcbHead(2)), want: map[FlowKey]Bytes{}},
		{name: "incomplete set is dropped", proto: "tcp", b: joinPCB(pcbHead(1), inpRec(l4, r4), statsRec(2, 2), socketSet(l6, r6, 4, 4, true), pcbHead(1)),
			want: map[FlowKey]Bytes{{Proto: "tcp", Local: l6, Remote: r6}: {In: 4, Out: 4}}},
		{name: "cut short", proto: "tcp", b: good[:len(good)-30], err: true},
		{name: "cut inside a record header", proto: "tcp", b: good[:xinpgenLen+4], err: true},
		{name: "no closing header", proto: "tcp", b: good[:len(good)-xinpgenLen], err: true},
		{name: "header only", proto: "tcp", b: pcbHead(0), err: true},
		{name: "too short for a header", proto: "tcp", b: make([]byte, 10), err: true},
		{name: "bad header length", proto: "tcp", b: func() []byte {
			b := joinPCB(pcbHead(0), pcbHead(0))
			binary.LittleEndian.PutUint32(b, 99)
			return b
		}(), err: true},
		{name: "length 0", proto: "tcp", b: joinPCB(pcbHead(1), make([]byte, 8), pcbHead(1)), err: true},
		{name: "length past the end", proto: "tcp", b: func() []byte {
			b := joinPCB(pcbHead(1), socketSet(l4, r4, 1, 1, true), pcbHead(1))
			binary.LittleEndian.PutUint32(b[xinpgenLen:], 1<<20)
			return b
		}(), err: true},
		{name: "address record too short", proto: "tcp", b: joinPCB(pcbHead(1), pcbRec(xsoInpcb, 40, nil), pcbHead(1)), err: true},
		{name: "count record of a bad length", proto: "tcp", b: joinPCB(pcbHead(1), pcbRec(xsoStats, 50, nil), pcbHead(1)), err: true},
		{name: "unknown protocol", proto: "icmp", b: good, err: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parsePCBList(c.b, c.proto)
			if c.err {
				if !errors.Is(err, ErrNoSizes) {
					t.Fatalf("err = %v, want ErrNoSizes", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Fatalf("%v: got %v, want %v (all %v)", k, got[k], v, got)
				}
			}
		})
	}
}

// TestSocketBytesKeysMatchConn reads the real table, read-only, and checks
// that a connection of this process has the same key in both reads.
func TestSocketBytesKeysMatchConn(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	acc := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			acc <- c
		}
		close(acc)
	}()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, ok := <-acc
	if !ok {
		t.Fatal("no accept")
	}
	defer s.Close()
	if _, err := c.Write([]byte("hello there")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 11)
	s.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := s.Read(buf); err != nil {
		t.Fatal(err)
	}

	counts, err := SocketBytes()
	if err != nil {
		t.Fatalf("SocketBytes: %v", err)
	}
	r, err := SnapshotInfo([]int{os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	want := netip.MustParseAddrPort(c.LocalAddr().String())
	found := false
	for _, conn := range r.Conns {
		k := KeyOf(conn)
		if k.Local != want {
			continue
		}
		found = true
		b, ok := counts[k]
		if !ok {
			t.Fatalf("key %v of a Conn is not in SocketBytes (%d keys)", k, len(counts))
		}
		if b.Out < 11 {
			t.Fatalf("sent %d bytes, want at least 11", b.Out)
		}
	}
	if !found {
		t.Fatalf("the client socket %v is not in the snapshot", want)
	}
}

// pcbProblems is the guard of bytes_darwin.go: its C part may include only
// errno.h and sys/sysctl.h, call only sysctlbyname and only to read (no new
// value), name only the two socket lists, and its Go part may import only
// unsafe and use only its own helpers and plain C types.
func pcbProblems(src string) []string {
	var out []string
	i := strings.Index(src, "import \"C\"")
	if i < 0 {
		return []string{"no import C"}
	}
	start, end := strings.LastIndex(src[:i], "/*"), strings.LastIndex(src[:i], "*/")
	if start < 0 || end < start {
		return []string{"no C preamble"}
	}
	comments := regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	pre := comments.ReplaceAllString(src[start+2:end], "")
	for _, m := range regexp.MustCompile(`#\s*(include|cgo)\s+(.*)`).FindAllStringSubmatch(pre, -1) {
		if inc := strings.TrimSpace(m[2]); m[1] != "include" || (inc != "<errno.h>" && inc != "<sys/sysctl.h>") {
			out = append(out, m[1]+" "+inc)
		}
	}
	keywords := map[string]bool{"if": true, "return": true, "sysctlbyname": true, "sizeof": true}
	for _, m := range regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\(`).FindAllStringSubmatch(pre, -1) {
		if !keywords[m[1]] && !strings.HasPrefix(m[1], "preen_") {
			out = append(out, "calls "+m[1])
		}
	}
	calls := strings.Count(pre, "sysctlbyname(")
	if reads := len(regexp.MustCompile(`sysctlbyname\([^;]*?,\s*NULL,\s*0\)`).FindAllString(pre, -1)); reads != calls {
		out = append(out, "sysctlbyname sets a value")
	}
	for _, m := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(pre, -1) {
		if m[1] != "net.inet.tcp.pcblist_n" && m[1] != "net.inet.udp.pcblist_n" {
			out = append(out, "names "+m[1])
		}
	}
	goPart := comments.ReplaceAllString(src[i+len("import \"C\""):], "")
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:import\s+)?(?:[A-Za-z_.]+\s+)?"([^"]+)"\s*$`).FindAllStringSubmatch(goPart, -1) {
		if m[1] != "unsafe" {
			out = append(out, "imports "+m[1])
		}
	}
	for _, m := range regexp.MustCompile(`\bC\.([A-Za-z_][A-Za-z0-9_]*)`).FindAllStringSubmatch(goPart, -1) {
		if !strings.HasPrefix(m[1], "preen_") && m[1] != "int" && m[1] != "size_t" {
			out = append(out, "Go uses C."+m[1])
		}
	}
	return out
}

func TestPCBFileGuard(t *testing.T) {
	src, err := os.ReadFile("bytes_darwin.go")
	if err != nil {
		t.Fatal(err)
	}
	if p := pcbProblems(string(src)); len(p) != 0 {
		t.Fatalf("bytes_darwin.go: %v", p)
	}
	bad := "package netmon\n/*\n#include <stdlib.h>\n#cgo LDFLAGS: -lx\n" +
		"static int preen_a(void *b, size_t n) { system(\"x\"); return sysctlbyname(\"kern.x\", NULL, NULL, b, n); }\n" +
		"*/\nimport \"C\"\nimport \"os\"\nfunc f() { C.free(nil); os.Exit(1) }\n"
	got := strings.Join(pcbProblems(bad), "|")
	for _, want := range []string{"include <stdlib.h>", "cgo LDFLAGS", "calls system", "sysctlbyname sets a value",
		"names kern.x", "imports os", "Go uses C.free"} {
		if !strings.Contains(got, want) {
			t.Errorf("the guard missed %q in %s", want, got)
		}
	}
}
