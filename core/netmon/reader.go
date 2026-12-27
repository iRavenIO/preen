package netmon

import (
	"net/netip"
	"sync"
	"time"
)

// The limits of the name reader.
const (
	// MaxReaderIfaces is the most interfaces read at once.
	MaxReaderIfaces = 8
	// readerRelist is how often the interfaces are listed again.
	readerRelist = 30 * time.Second
	// The bounds a device's buffer length must lie in; a device outside them
	// is closed.
	minDeviceBuf = 4096
	maxDeviceBuf = 16 << 20
)

// Device is one open capture on one interface. bpf_darwin.go has the real one.
// A Read that finds no packet within its timeout gives 0 bytes and no error;
// any error ends the device.
type Device interface {
	Read(buf []byte) (int, error)
	LinkType() int
	BufLen() int
	Close() error
}

// Opener opens a capture on the interface named.
type Opener func(iface string) (Device, error)

// Iface is one network interface: its name, addresses, hardware address
// (net.Interface.HardwareAddr; a plain byte slice so that this file needs no
// network package) and whether it is a loopback interface.
type Iface struct {
	Name     string
	Addrs    []netip.Addr
	MAC      []byte
	Loopback bool
}

// Reader reads DNS and TLS packets on the Mac's interfaces and learns names
// from them. Packets are parsed and dropped; only names and addresses stay,
// in memory, until Stop. Safe for several goroutines.
type Reader struct {
	// Log takes one line about an interface that did not open; nothing when nil.
	Log func(string)

	open   Opener
	ifaces func() []Iface
	now    func() time.Time
	relist time.Duration

	mu  sync.Mutex
	cur *readerRun

	onName func(addr netip.Addr) // guarded by mu

	localMu sync.RWMutex
	local   map[netip.Addr]bool
}

// readerRun is one span between Start and Stop.
type readerRun struct {
	learner *Learner
	stop    chan struct{}
	wg      sync.WaitGroup

	mu     sync.Mutex
	open   map[string]bool // interfaces with a live loop
	logged map[string]bool // interfaces whose failure was logged
	noMAC  map[string]bool // Ethernet interfaces without a MAC: never read
}

// NewReader makes a reader that is not running.
func NewReader(open Opener, ifaces func() []Iface, now func() time.Time) *Reader {
	if now == nil {
		now = time.Now
	}
	return &Reader{open: open, ifaces: ifaces, now: now, relist: readerRelist}
}

// isLocal says whether a is an address of a listed interface. A loopback
// address never is: it counts only for a frame of a loopback interface.
func (r *Reader) isLocal(a netip.Addr) bool {
	a = a.Unmap()
	if a.IsLoopback() {
		return false
	}
	r.localMu.RLock()
	defer r.localMu.RUnlock()
	return r.local[a]
}

// SetOnName sets a hook that is called with the address of each name the
// reader learns, from the reader's own goroutines and with no lock held. Call
// it before Start: a run that has begun keeps the hook it began with.
func (r *Reader) SetOnName(f func(addr netip.Addr)) {
	r.mu.Lock()
	r.onName = f
	r.mu.Unlock()
}

// Start begins reading, if it does not read already. It never blocks: the
// interfaces are listed and opened by a goroutine of its own.
func (r *Reader) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur != nil {
		return
	}
	run := &readerRun{learner: NewLearner(r.isLocal), stop: make(chan struct{}),
		open: map[string]bool{}, logged: map[string]bool{}, noMAC: map[string]bool{}}
	if r.onName != nil {
		run.learner.Names.SetOnAdd(r.onName)
	}
	r.cur = run
	run.wg.Add(1)
	go r.manage(run)
}

// Stop closes every device, waits for the loops to end and drops every name
// and query held.
func (r *Reader) Stop() {
	r.mu.Lock()
	run := r.cur
	r.cur = nil
	r.mu.Unlock()
	if run == nil {
		return
	}
	close(run.stop)
	run.wg.Wait()
	run.learner.Names.Clear()
	run.learner.Queries = &Queries{}
}

// Running says whether the reader was started and not stopped.
func (r *Reader) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur != nil
}

// Lookup gives the name held for each address that has one; empty when the
// reader does not run.
func (r *Reader) Lookup(ips []netip.Addr) map[netip.Addr]string {
	r.mu.Lock()
	run := r.cur
	r.mu.Unlock()
	if run == nil {
		return map[netip.Addr]string{}
	}
	return run.learner.Names.Lookup(ips, r.now())
}

// Snapshot gives every live name and address the reader holds; nil when the
// reader does not run.
func (r *Reader) Snapshot() []NameAddr {
	r.mu.Lock()
	run := r.cur
	r.mu.Unlock()
	if run == nil {
		return nil
	}
	return run.learner.Names.Snapshot(r.now())
}

// manage lists the interfaces now and every 30 seconds, until Stop.
func (r *Reader) manage(run *readerRun) {
	defer run.wg.Done()
	defer func() { _ = recover() }() // a fault in a lister or opener ends the listing, not the helper
	t := time.NewTicker(r.relist)
	defer t.Stop()
	for {
		r.refresh(run)
		select {
		case <-run.stop:
			return
		case <-t.C:
		}
	}
}

// refresh takes the interface list again: the local addresses are replaced
// and each interface not yet read is opened, up to MaxReaderIfaces.
func (r *Reader) refresh(run *readerRun) {
	var list []Iface
	if r.ifaces != nil {
		list = r.ifaces()
	}
	// An interface with an address beyond its link (loopback included) comes
	// before one with link-local addresses only, so that the eight read are
	// the ones that carry traffic.
	local := map[netip.Addr]bool{}
	byName := map[string]Iface{}
	var first, rest []string
	for _, i := range list {
		if len(i.Addrs) == 0 || i.Name == "" {
			continue
		}
		if _, dup := byName[i.Name]; dup {
			continue
		}
		byName[i.Name] = i
		routable := false
		for _, a := range i.Addrs {
			if a.IsValid() {
				a = a.Unmap().WithZone("")
				local[a] = true
				routable = routable || !(a.IsLinkLocalUnicast() || a.IsUnspecified())
			}
		}
		if routable {
			first = append(first, i.Name)
		} else {
			rest = append(rest, i.Name)
		}
	}
	names := append(first, rest...)
	if len(names) > MaxReaderIfaces {
		names = names[:MaxReaderIfaces]
	}
	r.localMu.Lock()
	r.local = local
	r.localMu.Unlock()
	for _, name := range names {
		select {
		case <-run.stop:
			return
		default:
		}
		run.mu.Lock()
		busy := run.open[name] || run.noMAC[name] || len(run.open) >= MaxReaderIfaces
		run.mu.Unlock()
		if busy || r.open == nil {
			continue
		}
		dev, err := r.open(name)
		if err == nil && dev == nil {
			continue
		}
		if err == nil && (dev.BufLen() < minDeviceBuf || dev.BufLen() > maxDeviceBuf) {
			dev.Close() // a buffer the reader cannot use
			continue
		}
		if err != nil {
			run.mu.Lock()
			first := !run.logged[name]
			run.logged[name] = true
			run.mu.Unlock()
			if first && r.Log != nil {
				r.Log("names: " + name + " is not read: " + err.Error())
			}
			continue
		}
		ifc := byName[name]
		if dev.LinkType() == DLT_EN10MB && len(ifc.MAC) != 6 {
			// Without its own MAC the reader cannot tell a frame the Mac sent
			// from one a neighbour forged.
			dev.Close()
			run.mu.Lock()
			run.noMAC[name] = true
			run.mu.Unlock()
			if r.Log != nil {
				r.Log("names: " + name + " is not read: Ethernet without a MAC address")
			}
			continue
		}
		run.mu.Lock()
		run.open[name] = true
		run.mu.Unlock()
		run.wg.Add(1)
		go r.loop(run, ifc, dev)
	}
}

// loop reads one device until Stop or an error, then closes it.
func (r *Reader) loop(run *readerRun, ifc Iface, dev Device) {
	name := ifc.Name
	defer run.wg.Done()
	defer func() {
		_ = recover() // a damaged packet never ends the helper
		dev.Close()
		run.mu.Lock()
		delete(run.open, name)
		run.mu.Unlock()
	}()
	link := dev.LinkType()
	d, ok := dev.(directed)
	ext := ok && d.ExtendedHeader()
	way := flagCheck{}
	buf := make([]byte, dev.BufLen())
	for {
		select {
		case <-run.stop:
			return
		default:
		}
		n, err := dev.Read(buf)
		if err != nil || n < 0 || n > len(buf) {
			return
		}
		now := r.now()
		for _, rec := range splitBPF(buf[:n], ext) {
			frame := rec.frame
			p, ok := ParseFrame(frame, link)
			if !ok {
				continue
			}
			dir, ok := r.frameDir(ifc, link, frame, p)
			// The check is never given up: what would be the evidence, unmarked
			// frames from the Mac's own address, a neighbour can send.
			if ok && ext && way.unmarked(dir, rec.sent, now) && r.Log != nil {
				r.Log("names: " + name + ": no frame was marked as sent; no names are learned there until one is")
			}
			if ok && (!ext || agrees(dir, rec.sent)) {
				run.learner.Handle(p, dir, now)
			}
		}
	}
}

// flagWait is how long frames of the Mac's own may arrive unmarked before the
// log says so.
const flagWait = 60 * time.Second

// flagCheck watches whether a device marks the frames the Mac sends.
type flagCheck struct {
	marked, said bool
	since        time.Time // the first unmarked frame from the Mac's own address
}

// unmarked says once that such frames have come for flagWait and not one frame
// was marked as sent.
func (c *flagCheck) unmarked(dir Dir, sent bool, now time.Time) bool {
	if sent {
		c.marked = true
	}
	if c.marked || c.said || dir != DirOut {
		return false
	}
	if c.since.IsZero() {
		c.since = now
	}
	c.said = now.Sub(c.since) >= flagWait
	return c.said
}

// agrees says whether the direction taken from the frame is the one the kernel
// saw. A frame that was received with the Mac's own address as its source is
// forged and dropped. A loopback interface carries both ways.
func agrees(dir Dir, sent bool) bool {
	return dir == DirLoop || (dir == DirOut) == sent
}

// frameDir works out who sent a frame. On Ethernet it is the MAC: the
// interface's own as source is a frame the Mac sent, as destination one sent
// to it; any other frame (broadcast, multicast, a neighbour's) is dropped. A
// loopback interface carries the Mac to itself. On any other link (utun) it is
// the addresses: exactly one side must be the Mac's. A loopback address on a
// link that is not loopback is forged and dropped.
func (r *Reader) frameDir(ifc Iface, link int, frame []byte, p Packet) (Dir, bool) {
	if ifc.Loopback && link != DLT_EN10MB {
		return DirLoop, true
	}
	if p.SrcIP.Unmap().IsLoopback() || p.DstIP.Unmap().IsLoopback() {
		return 0, false
	}
	if link == DLT_EN10MB {
		if len(ifc.MAC) != 6 || len(frame) < 12 {
			return 0, false
		}
		switch {
		case string(frame[6:12]) == string(ifc.MAC):
			return DirOut, true
		case string(frame[0:6]) == string(ifc.MAC):
			return DirIn, true
		}
		return 0, false
	}
	src, dst := r.isLocal(p.SrcIP), r.isLocal(p.DstIP)
	switch {
	case src && !dst:
		return DirOut, true
	case dst && !src:
		return DirIn, true
	}
	return 0, false
}
