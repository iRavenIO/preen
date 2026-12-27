package netmon

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeDevice hands out prepared BPF buffers, then waits as a read timeout
// does, or fails once fail is set.
type fakeDevice struct {
	name   string
	link   int
	buflen int

	mu     sync.Mutex
	bufs   [][]byte
	fail   error
	closed bool
	reads  int
	ext    bool // the records carry the extended header
}

func (d *fakeDevice) Read(buf []byte) (int, error) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return 0, errors.New("read after close")
	}
	d.reads++
	if d.fail != nil {
		err := d.fail
		d.mu.Unlock()
		return 0, err
	}
	if len(d.bufs) > 0 {
		b := d.bufs[0]
		d.bufs = d.bufs[1:]
		d.mu.Unlock()
		return copy(buf, b), nil
	}
	d.mu.Unlock()
	time.Sleep(2 * time.Millisecond) // the read timeout
	return 0, nil
}

func (d *fakeDevice) ExtendedHeader() bool { return d.ext }
func (d *fakeDevice) LinkType() int        { return d.link }
func (d *fakeDevice) BufLen() int          { return d.buflen }
func (d *fakeDevice) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("closed twice")
	}
	d.closed = true
	return nil
}

func (d *fakeDevice) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

func (d *fakeDevice) push(b []byte) {
	d.mu.Lock()
	d.bufs = append(d.bufs, b)
	d.mu.Unlock()
}

type fakeNet struct {
	ext    bool
	mu     sync.Mutex
	ifaces []Iface
	devs   map[string]*fakeDevice
	opens  map[string]int
	fail   map[string]error
	link   int
}

func newFakeNet(ifaces ...Iface) *fakeNet {
	return &fakeNet{ifaces: ifaces, devs: map[string]*fakeDevice{}, opens: map[string]int{}, fail: map[string]error{}, link: DLT_EN10MB}
}

func (f *fakeNet) list() []Iface {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Iface(nil), f.ifaces...)
}

func (f *fakeNet) open(name string) (Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens[name]++
	if err := f.fail[name]; err != nil {
		return nil, err
	}
	d := &fakeDevice{name: name, link: f.link, buflen: 1 << 16, ext: f.ext}
	f.devs[name] = d
	return d, nil
}

func (f *fakeNet) dev(name string) *fakeDevice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.devs[name]
}

func (f *fakeNet) openCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens[name]
}

func (f *fakeNet) opened() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for n := range f.opens {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("%s did not happen", what)
}

// mac is a test hardware address ending in n.
func mac(n byte) net.HardwareAddr { return net.HardwareAddr{0x02, 0, 0, 0, 0, n} }

var (
	myMAC = mac(1)
	gwMAC = mac(0xFE)
	en0   = Iface{Name: "en0", Addrs: []netip.Addr{netip.MustParseAddr("10.0.0.1")}, MAC: myMAC}
)

// macs sets the destination and source MAC of an Ethernet frame.
func macs(frame []byte, dst, src net.HardwareAddr) []byte {
	copy(frame[0:6], dst)
	copy(frame[6:12], src)
	return frame
}

// v4 is an IPv4 packet from src to dst carrying seg (UDP when udp is true).
func v4(src, dst string, udp bool, seg []byte) []byte {
	proto := byte(6)
	if udp {
		proto = 17
	}
	b := ip4(proto, seg, 0, 0, 0)
	copy(b[12:], netip.MustParseAddr(src).AsSlice())
	copy(b[16:], netip.MustParseAddr(dst).AsSlice())
	return b
}

// rec is one BPF buffer holding the frames given.
func rec(frames ...[]byte) []byte {
	var out []byte
	for _, f := range frames {
		out = append(out, bpfRec(f, len(f))...)
	}
	return out
}

// marker is a hello the Mac sends to 192.0.2.8 for marker.example, sent last
// so that a test knows the frames before it were read.
var markerIP = netip.MustParseAddr("192.0.2.8")

func waitMarker(t *testing.T, r *Reader) {
	t.Helper()
	eventually(t, "the marker", func() bool { return r.Lookup([]netip.Addr{markerIP})[markerIP] == "marker.example" })
}

// dnsExchange is one BPF buffer with a query from 10.0.0.1 and its answer.
func dnsExchange() []byte {
	q := queryMsg(0x0100, "example.com", 1)
	query := macs(eth(0x0800, false, ip4(17, udpSeg(50000, 53, q), 0, 0, 0)), gwMAC, myMAC) // 10.0.0.1 -> 192.0.2.7
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	l3 := ip4(17, udpSeg(53, 50000, resp), 0, 0, 0)
	copy(l3[12:], []byte{192, 0, 2, 7})
	copy(l3[16:], []byte{10, 0, 0, 1})
	answer := macs(eth(0x0800, false, l3), myMAC, gwMAC)
	return append(bpfRec(query, len(query)), bpfRec(answer, len(answer))...)
}

func newTestReader(f *fakeNet) *Reader {
	r := NewReader(f.open, f.list, func() time.Time { return t0 })
	return r
}

func TestReaderLearnsNameFromFakeDevice(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	f.dev("en0").push(dnsExchange())
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name", func() bool { return r.Lookup([]netip.Addr{want})[want] == "example.com" })
	if !r.Running() {
		t.Error("not running")
	}
}

func TestReaderStartTwiceOpensOnce(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	r.Start()
	time.Sleep(20 * time.Millisecond)
	if n := f.openCount("en0"); n != 1 {
		t.Fatalf("en0 opened %d times", n)
	}
}

func TestReaderSkipsInterfaceThatFails(t *testing.T) {
	en1 := Iface{Name: "en1", Addrs: []netip.Addr{netip.MustParseAddr("10.0.1.1")}, MAC: mac(2)}
	f := newFakeNet(en1, en0)
	f.fail["en1"] = errors.New("busy")
	r := newTestReader(f)
	var logMu sync.Mutex
	var lines []string
	r.Log = func(s string) { logMu.Lock(); lines = append(lines, s); logMu.Unlock() }
	r.relist = 5 * time.Millisecond
	defer r.Stop()
	r.Start()
	eventually(t, "open en0", func() bool { return f.dev("en0") != nil })
	eventually(t, "a second try of en1", func() bool { return f.openCount("en1") >= 2 })
	f.dev("en0").push(dnsExchange())
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name", func() bool { return r.Lookup([]netip.Addr{want})[want] == "example.com" })
	logMu.Lock()
	defer logMu.Unlock()
	if len(lines) != 1 || lines[0] != "names: en1 is not read: busy" {
		t.Errorf("log %q", lines)
	}
}

func TestReaderStopClosesAndClears(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	f.dev("en0").push(dnsExchange())
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name", func() bool { return r.Lookup([]netip.Addr{want})[want] != "" })
	r.Stop()
	if !f.dev("en0").isClosed() {
		t.Error("the device is open after Stop")
	}
	if r.Running() || len(r.Lookup([]netip.Addr{want})) != 0 {
		t.Error("a name after Stop")
	}
	r.Stop() // twice is nothing
	// A new start reads afresh, without the old names.
	r.Start()
	defer r.Stop()
	eventually(t, "a second open", func() bool { return f.openCount("en0") == 2 })
	if len(r.Lookup([]netip.Addr{want})) != 0 {
		t.Error("an old name came back")
	}
}

func TestReaderDropsDeviceOnReadError(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	r.relist = time.Hour
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	d := f.dev("en0")
	d.mu.Lock()
	d.fail = errors.New("device gone")
	d.mu.Unlock()
	eventually(t, "the close", d.isClosed)
	d.mu.Lock()
	reads := d.reads
	d.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reads != reads {
		t.Error("read after the error")
	}
}

func TestReaderReopensAfterRelist(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	r.relist = 5 * time.Millisecond
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	d := f.dev("en0")
	d.mu.Lock()
	d.fail = errors.New("device gone")
	d.mu.Unlock()
	eventually(t, "a new open", func() bool { return f.openCount("en0") >= 2 })
	// A new interface is opened and its address is the Mac's own.
	en5 := Iface{Name: "en5", Addrs: []netip.Addr{netip.MustParseAddr("10.0.5.1")}, MAC: mac(5)}
	f.mu.Lock()
	f.ifaces = append(f.ifaces, en5)
	f.mu.Unlock()
	eventually(t, "en5 open", func() bool { return f.dev("en5") != nil })
	if !r.isLocal(netip.MustParseAddr("10.0.5.1")) || r.isLocal(netip.MustParseAddr("10.0.6.1")) || r.isLocal(netip.MustParseAddr("::1")) {
		t.Error("local addresses")
	}
}

func TestReaderAtMostEightInterfaces(t *testing.T) {
	var list []Iface
	for i := 0; i < 12; i++ {
		list = append(list, Iface{Name: fmt.Sprintf("utun%d", i), Addrs: []netip.Addr{netip.MustParseAddr(fmt.Sprintf("fe80::%d", i+1))}, MAC: mac(byte(10 + i))})
	}
	list = append(list, Iface{Name: "en9"}) // no address: never opened
	list = append(list, Iface{Name: "en0", Addrs: []netip.Addr{netip.MustParseAddr("fe80::99"), netip.MustParseAddr("10.0.0.1")}, MAC: myMAC})
	f := newFakeNet(list...)
	r := newTestReader(f)
	r.relist = 5 * time.Millisecond
	defer r.Stop()
	r.Start()
	eventually(t, "eight open", func() bool { return len(f.opened()) == 8 })
	time.Sleep(30 * time.Millisecond)
	got := f.opened()
	if len(got) != MaxReaderIfaces {
		t.Fatalf("opened %v", got)
	}
	has := map[string]bool{}
	for _, n := range got {
		has[n] = true
	}
	if !has["en0"] || has["en9"] {
		t.Errorf("opened %v: the interface with a routable address comes first", got)
	}
}

func TestReaderIgnoresDamagedBuffer(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	d := f.dev("en0")
	good := dnsExchange()
	// Every cut of a good buffer, a header with a huge length, and noise.
	for cut := 0; cut < len(good); cut += 3 {
		d.push(good[:cut])
	}
	huge := bpfRec(make([]byte, 40), 40)
	huge[8], huge[9], huge[10], huge[11] = 0xFF, 0xFF, 0xFF, 0x7F
	d.push(huge)
	d.push([]byte{0xFF, 0xFF, 0xFF})
	d.push(good)
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name after the damage", func() bool { return r.Lookup([]netip.Addr{want})[want] == "example.com" })
	if d.isClosed() {
		t.Error("the device was closed for a damaged buffer")
	}
}

func TestReaderRefusesBadBufferLength(t *testing.T) {
	f := newFakeNet(en0)
	r := NewReader(func(name string) (Device, error) {
		d, _ := f.open(name)
		d.(*fakeDevice).buflen = 0
		return d, nil
	}, f.list, nil)
	defer r.Stop()
	r.Start()
	eventually(t, "the close", func() bool { d := f.dev("en0"); return d != nil && d.isClosed() })
	if d := f.dev("en0"); d.reads != 0 {
		t.Error("read with a buffer of 0")
	}
}

func TestReaderLookupWhenStopped(t *testing.T) {
	r := NewReader(nil, nil, nil)
	if got := r.Lookup([]netip.Addr{netip.MustParseAddr("1.2.3.4")}); got == nil || len(got) != 0 {
		t.Errorf("%v", got)
	}
	r.Start() // no opener and no list: runs and reads nothing
	r.Stop()
}

func markerFrame() []byte {
	return macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.8", false, tcpSeg(50443, 443, hello(sniExt("marker.example")), 0))), gwMAC, myMAC)
}

func TestReaderDropsSpoofedSourceMAC(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	// A neighbour sends a "query" with the Mac's address as source, to the
	// Mac's MAC, then the forged answer, and a hello in the Mac's name.
	q := queryMsg(0x0100, "example.com", 1)
	query := macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.7", true, udpSeg(50000, 53, q))), myMAC, gwMAC)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	answer := macs(eth(0x0800, false, v4("192.0.2.7", "10.0.0.1", true, udpSeg(53, 50000, resp))), myMAC, gwMAC)
	hi := macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.9", false, tcpSeg(50443, 443, hello(sniExt("evil.example")), 0))), myMAC, gwMAC)
	bcast := macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.10", false, tcpSeg(50443, 443, hello(sniExt("evil.example")), 0))), net.HardwareAddr{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, gwMAC)
	f.dev("en0").push(rec(query, answer, hi, bcast, markerFrame()))
	waitMarker(t, r)
	for _, a := range []string{"93.184.216.34", "192.0.2.9", "192.0.2.10"} {
		ip := netip.MustParseAddr(a)
		if got := r.Lookup([]netip.Addr{ip})[ip]; got != "" {
			t.Errorf("%s got the planted name %q", a, got)
		}
	}
}

func TestReaderDropsLoopbackAddressOnEthernet(t *testing.T) {
	f := newFakeNet(en0)
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	q := queryMsg(0x0100, "example.com", 1)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	query := macs(eth(0x0800, false, v4("127.0.0.1", "127.0.0.1", true, udpSeg(50000, 53, q))), gwMAC, myMAC)
	answer := macs(eth(0x0800, false, v4("127.0.0.1", "127.0.0.1", true, udpSeg(53, 50000, resp))), myMAC, gwMAC)
	hi := macs(eth(0x0800, false, v4("127.0.0.1", "192.0.2.9", false, tcpSeg(50443, 443, hello(sniExt("evil.example")), 0))), gwMAC, myMAC)
	f.dev("en0").push(rec(query, answer, hi, markerFrame()))
	waitMarker(t, r)
	for _, a := range []string{"93.184.216.34", "192.0.2.9"} {
		ip := netip.MustParseAddr(a)
		if got := r.Lookup([]netip.Addr{ip})[ip]; got != "" {
			t.Errorf("%s got the planted name %q", a, got)
		}
	}
}

func TestReaderLoopbackInterfaceLearns(t *testing.T) {
	lo0 := Iface{Name: "lo0", Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}, Loopback: true}
	f := newFakeNet(lo0)
	f.link = DLT_NULL
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("lo0") != nil })
	q := queryMsg(0x0100, "example.com", 1)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	f.dev("lo0").push(rec(nullLink(2, v4("127.0.0.1", "127.0.0.1", true, udpSeg(50000, 53, q))),
		nullLink(2, v4("127.0.0.1", "127.0.0.1", true, udpSeg(53, 50000, resp)))))
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name", func() bool { return r.Lookup([]netip.Addr{want})[want] == "example.com" })
}

func TestReaderSkipsEthernetWithoutMAC(t *testing.T) {
	bare := Iface{Name: "en3", Addrs: []netip.Addr{netip.MustParseAddr("10.0.3.1")}}
	f := newFakeNet(bare)
	r := newTestReader(f)
	r.relist = 5 * time.Millisecond
	var mu sync.Mutex
	var lines []string
	r.Log = func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() }
	defer r.Stop()
	r.Start()
	eventually(t, "the close", func() bool { d := f.dev("en3"); return d != nil && d.isClosed() })
	time.Sleep(30 * time.Millisecond) // several relists
	if d := f.dev("en3"); d.reads != 0 {
		t.Error("read an Ethernet interface without a MAC")
	}
	if n := f.openCount("en3"); n != 1 {
		t.Errorf("opened %d times", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 || !strings.Contains(lines[0], "en3") {
		t.Errorf("log %q", lines)
	}
}

func TestReaderNullLinkDirectionByAddress(t *testing.T) {
	utun := Iface{Name: "utun3", Addrs: []netip.Addr{netip.MustParseAddr("10.0.0.1")}}
	f := newFakeNet(utun)
	f.link = DLT_NULL
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("utun3") != nil })
	q := queryMsg(0x0100, "example.com", 1)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	// Both sides the Mac's, and a loopback source: no direction, dropped.
	f.dev("utun3").push(rec(
		nullLink(2, v4("10.0.0.1", "10.0.0.1", true, udpSeg(50000, 53, q))),
		nullLink(2, v4("10.0.0.1", "10.0.0.1", true, udpSeg(53, 50000, resp))),
		nullLink(2, v4("127.0.0.1", "192.0.2.9", false, tcpSeg(50443, 443, hello(sniExt("evil.example")), 0))),
		nullLink(2, v4("10.0.0.1", "192.0.2.8", false, tcpSeg(50443, 443, hello(sniExt("marker.example")), 0)))))
	waitMarker(t, r)
	for _, a := range []string{"93.184.216.34", "192.0.2.9"} {
		ip := netip.MustParseAddr(a)
		if got := r.Lookup([]netip.Addr{ip})[ip]; got != "" {
			t.Errorf("%s got %q", a, got)
		}
	}
	// One side the Mac's: out, then in.
	f.dev("utun3").push(rec(
		nullLink(2, v4("10.0.0.1", "192.0.2.7", true, udpSeg(50001, 53, q))),
		nullLink(2, v4("192.0.2.7", "10.0.0.1", true, udpSeg(53, 50001, resp)))))
	want := netip.MustParseAddr("93.184.216.34")
	eventually(t, "the name", func() bool { return r.Lookup([]netip.Addr{want})[want] == "example.com" })
}

func TestReaderSnapshotNilWhenStopped(t *testing.T) {
	r := NewReader(nil, nil, nil)
	if got := r.Snapshot(); got != nil {
		t.Fatalf("not started: %v", got)
	}
	f := newFakeNet(en0)
	r = newTestReader(f)
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	f.dev("en0").push(dnsExchange())
	want := NameAddr{Name: "example.com", Addr: netip.MustParseAddr("93.184.216.34")}
	eventually(t, "the snapshot", func() bool {
		for _, na := range r.Snapshot() {
			if na == want {
				return true
			}
		}
		return false
	})
	r.Stop()
	if got := r.Snapshot(); got != nil {
		t.Fatalf("stopped: %v", got)
	}
}

// extRec is one record with the extended header: the flags say whether the
// Mac sent the frame.
func extRec(data []byte, sent bool) []byte {
	const hdr = 64
	out := make([]byte, bpfWordAlign(uint64(hdr+len(data))))
	binary.LittleEndian.PutUint32(out[8:], uint32(len(data)))
	binary.LittleEndian.PutUint32(out[12:], uint32(len(data)))
	binary.LittleEndian.PutUint16(out[16:], hdr)
	if sent {
		out[19] = 1
	}
	copy(out[hdr:], data)
	return out
}

// A neighbour that forges the Mac's own MAC and address as the source of its
// "query" and then answers it: the direction the kernel reports shows that the
// Mac did not send it, so no name is planted.
func TestReaderDropsAForgedOwnMACWithTheDirectionFlag(t *testing.T) {
	f := newFakeNet(en0)
	f.ext = true
	r := newTestReader(f)
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	q := queryMsg(0x0100, "example.com", 1)
	query := macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.7", true, udpSeg(50000, 53, q))), gwMAC, myMAC)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	answer := macs(eth(0x0800, false, v4("192.0.2.7", "10.0.0.1", true, udpSeg(53, 50000, resp))), myMAC, gwMAC)
	hi := macs(eth(0x0800, false, v4("10.0.0.1", "198.51.100.5", false, tcpSeg(50001, 443, hello(sniExt("planted.example")), 0))), gwMAC, myMAC)
	f.dev("en0").push(append(append(extRec(query, false), extRec(answer, false)...), extRec(hi, false)...))
	// What the Mac sends is still learned, and an answer marked as sent is not.
	f.dev("en0").push(append(extRec(query, true), extRec(answer, true)...))
	f.dev("en0").push(extRec(markerFrame(), true))
	waitMarker(t, r)
	planted := []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("198.51.100.5")}
	if got := r.Lookup(planted); len(got) != 0 {
		t.Fatalf("planted names: %v", got)
	}
	f.dev("en0").push(append(extRec(query, true), extRec(answer, false)...))
	eventually(t, "the real name", func() bool { return r.Lookup(planted[:1])[planted[0]] == "example.com" })
}

// Unmarked frames with the Mac's own address are what a neighbour can send:
// however long they come, they never end the check of the direction.
func TestReaderKeepsTheDirectionCheckWhenNoFrameIsMarked(t *testing.T) {
	f := newFakeNet(en0)
	f.ext = true
	var passed atomic.Int64
	var said atomic.Int32
	r := NewReader(f.open, f.list, func() time.Time { return t0.Add(time.Duration(passed.Load())) })
	r.Log = func(line string) {
		if strings.Contains(line, "marked as sent") {
			said.Add(1)
		}
	}
	defer r.Stop()
	r.Start()
	eventually(t, "open", func() bool { return f.dev("en0") != nil })
	q := queryMsg(0x0100, "example.com", 1)
	query := macs(eth(0x0800, false, v4("10.0.0.1", "192.0.2.7", true, udpSeg(50000, 53, q))), gwMAC, myMAC)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	answer := macs(eth(0x0800, false, v4("192.0.2.7", "10.0.0.1", true, udpSeg(53, 50000, resp))), myMAC, gwMAC)
	name := []netip.Addr{netip.MustParseAddr("93.184.216.34")}
	both := append(extRec(query, false), extRec(answer, false)...)
	f.dev("en0").push(append(both, extRec(markerFrame(), false)...))
	time.Sleep(50 * time.Millisecond)
	passed.Store(int64(61 * time.Second))
	f.dev("en0").push(both)
	f.dev("en0").push(both)
	// The answer is marked as received, the question as sent: the marker that
	// follows shows the frames before it were handled.
	f.dev("en0").push(extRec(markerFrame(), true))
	waitMarker(t, r)
	if got := r.Lookup(name); len(got) != 0 {
		t.Fatalf("planted names: %v", got)
	}
	if said.Load() != 1 {
		t.Errorf("said %d times", said.Load())
	}
}
