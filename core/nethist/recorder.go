package nethist

import (
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// MaxOpen is how many requests are followed at once.
	MaxOpen = 4096
	// MaxEvents is the most requests one Live gives in Events.
	MaxEvents = 500
	// RecentPerApp is how many requests each app shows.
	RecentPerApp = 5
	// countEvery is how often the open requests are counted into the totals.
	countEvery = 60 * time.Second
	// recentBudget is how much of the day files the recorder reads at start.
	recentBudget = 32 << 20
	// maxMissedKeys bounds the memory used to count each missed flow once.
	maxMissedKeys = 16384
)

// Flow is one remote connection seen now, with what is known of it.
type Flow struct {
	PID         int
	AppKey      string
	App         string
	BundleID    string
	Path        string
	Host        string
	Proto       string // "TCP" or "UDP"
	Local       netip.AddrPort
	Remote      netip.AddrPort
	Direction   string // "outgoing" or "incoming"
	Country     string
	CountryName string
	Place       string
	Lon, Lat    *float64
	BytesIn     uint64
	BytesOut    uint64
	// Connecting says a TCP connection has not connected yet (SYN-SENT). It
	// is not stored.
	Connecting bool
	// Blocked says the firewall drops this connection, by BlockedBy. Only
	// the helper sets them.
	Blocked   bool
	BlockedBy string
	// BlockedList or BlockedRule is the id of what blocked it.
	BlockedList, BlockedRule string
}

// MaxBlocked is the most blocked requests one Live gives.
const MaxBlocked = 200

// RecorderOptions tunes a Recorder.
type RecorderOptions struct {
	// Now gives the time; time.Now when nil.
	Now func() time.Time
	// Epoch names this run of the recorder. A client that saw another epoch
	// starts again from Seq 0.
	Epoch string
}

// LiveApp is one app with its open requests and its last five requests.
type LiveApp struct {
	AppTotal
	Open   int       `json:"open"`
	Recent []Request `json:"recent"`
}

// Live is the state of the recording now.
type Live struct {
	Epoch      string    `json:"epoch"`
	Seq        uint64    `json:"seq"`
	Since      int64     `json:"since"`
	BytesIn    uint64    `json:"bytes_in"`
	BytesOut   uint64    `json:"bytes_out"`
	Sizes      bool      `json:"sizes"`
	Unreadable int       `json:"unreadable"`
	Missed     int       `json:"missed"`
	Apps       []LiveApp `json:"apps"`
	Events     []Request `json:"events"`
	// Blocked holds the blocked requests since this recorder started, newest
	// first, at most MaxBlocked.
	Blocked []Request `json:"blocked"`
}

type flowKey struct {
	pid           int
	proto         string
	local, remote netip.AddrPort
}

type openReq struct {
	r                   Request
	countedIn, countOut uint64
}

// Recorder turns the connections seen every few seconds into requests and
// stores each one when it ends. Its methods are safe for use from several
// goroutines.
type Recorder struct {
	mu     sync.Mutex
	s      *Store
	now    func() time.Time
	epoch  string
	seq    uint64
	open   map[flowKey]*openReq
	missed int
	// missedKeys holds the flows already counted in missed while they last.
	missedKeys map[flowKey]bool
	sizes      bool
	lastCount  time.Time
	unreadable int
	failed     int
	closed     bool
	// recent holds each app's last ended requests, newest first.
	recent map[string][]Request
	// events holds the newest requests by Seq, oldest first.
	events []uint64
	bySeq  map[uint64]Request
	// blocked holds the newest blocked requests by Seq, oldest first.
	blocked    []uint64
	blockedReq map[uint64]Request
}

// NewRecorder starts a recorder on s. It reads the newest requests of each
// app from the store, and goes on from the store's last Seq.
func NewRecorder(s *Store, o RecorderOptions) *Recorder {
	if o.Now == nil {
		o.Now = time.Now
	}
	rec, bad := s.recent(RecentPerApp, recentBudget)
	return &Recorder{
		s: s, now: o.Now, epoch: o.Epoch, seq: s.LastSeq(),
		open: map[flowKey]*openReq{}, missedKeys: map[flowKey]bool{},
		lastCount: o.Now(), unreadable: bad, recent: rec, bySeq: map[uint64]Request{},
		blockedReq: map[uint64]Request{},
	}
}

// Failed counts the requests the store refused to write.
func (c *Recorder) Failed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failed
}

// Tick takes every remote connection seen now. sizes says whether the byte
// counts are real. A connection first seen begins a request; one seen before
// updates its bytes (never down) and a host learned later; one not seen now
// has ended and is stored.
func (c *Recorder) Tick(flows []Flow, sizes bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	now := c.now()
	c.sizes = sizes
	seen := make(map[flowKey]bool, len(flows))
	seenMissed := map[flowKey]bool{}
	for _, f := range flows {
		proto := strings.ToUpper(f.Proto)
		remote := netip.AddrPortFrom(f.Remote.Addr().Unmap(), f.Remote.Port())
		local := netip.AddrPortFrom(f.Local.Addr().Unmap(), f.Local.Port())
		if !remoteAddr(remote.Addr()) || remote.Addr().Zone() != "" || remote.Port() == 0 {
			continue
		}
		k := flowKey{pid: f.PID, proto: proto, local: local, remote: remote}
		if o := c.open[k]; o != nil {
			seen[k] = true
			if f.BytesIn > o.r.BytesIn {
				o.r.BytesIn = f.BytesIn
			}
			if f.BytesOut > o.r.BytesOut {
				o.r.BytesOut = f.BytesOut
			}
			if f.Host != "" && f.Host != o.r.Host && checkText("host", f.Host, maxText, false) == nil {
				o.r.Host = f.Host
			}
			c.touch(o.r)
			continue
		}
		if seen[k] {
			continue
		}
		if len(c.open) >= MaxOpen {
			c.miss(k, seenMissed)
			continue
		}
		r := Request{
			Seq: c.seq + 1, At: now.Unix(), AppKey: f.AppKey, App: f.App, BundleID: f.BundleID, Path: f.Path,
			Host: f.Host, IP: remote.Addr().String(), Port: remote.Port(), Proto: proto, Direction: f.Direction,
			Country: f.Country, CountryName: f.CountryName, Place: f.Place, Lon: f.Lon, Lat: f.Lat,
			BytesIn: f.BytesIn, BytesOut: f.BytesOut,
		}
		// The marks are taken when the flow is first seen; a label without
		// the mark is dropped.
		if f.Blocked {
			r.Blocked, r.BlockedBy = true, f.BlockedBy
			r.BlockedList, r.BlockedRule = f.BlockedList, f.BlockedRule
		}
		if r.Valid() != nil {
			c.miss(k, seenMissed)
			continue
		}
		c.seq++
		seen[k] = true
		c.open[k] = &openReq{r: r}
		c.addEvent(r)
		if r.Blocked {
			c.addBlocked(r)
		}
	}
	for k := range c.missedKeys {
		if !seenMissed[k] {
			delete(c.missedKeys, k)
		}
	}
	for k, o := range c.open {
		if !seen[k] {
			c.end(k, o, now)
		}
	}
	if now.Sub(c.lastCount) >= countEvery {
		c.countOpen()
		c.s.Flush()
		c.lastCount = now
	}
}

// miss counts a flow that is not recorded, once while it lasts.
func (c *Recorder) miss(k flowKey, seen map[flowKey]bool) {
	seen[k] = true
	if c.missedKeys[k] {
		return
	}
	c.missed++
	if len(c.missedKeys) < maxMissedKeys {
		c.missedKeys[k] = true
	}
}

// countOpen passes the open requests' new bytes to the store.
func (c *Recorder) countOpen() {
	for _, o := range c.open {
		di, do := o.r.BytesIn-o.countedIn, o.r.BytesOut-o.countOut
		if di == 0 && do == 0 {
			continue
		}
		c.s.AddOpen(o.r.AppKey, di, do)
		o.countedIn, o.countOut = o.r.BytesIn, o.r.BytesOut
	}
}

// end stores an open request that ended now.
func (c *Recorder) end(k flowKey, o *openReq, now time.Time) {
	delete(c.open, k)
	o.r.Ended = max(now.Unix(), o.r.At)
	if c.s.Append(o.r) != nil {
		c.failed++
	}
	c.touch(o.r)
	rs := append([]Request{o.r}, c.recent[o.r.AppKey]...)
	if len(rs) > RecentPerApp {
		rs = rs[:RecentPerApp]
	}
	c.recent[o.r.AppKey] = rs
}

func (c *Recorder) addEvent(r Request) {
	c.events = append(c.events, r.Seq)
	c.bySeq[r.Seq] = r
	if len(c.events) > MaxEvents {
		delete(c.bySeq, c.events[0])
		c.events = append(c.events[:0:0], c.events[1:]...)
	}
}

func (c *Recorder) addBlocked(r Request) {
	c.blocked = append(c.blocked, r.Seq)
	c.blockedReq[r.Seq] = r
	if len(c.blocked) > MaxBlocked {
		delete(c.blockedReq, c.blocked[0])
		c.blocked = append(c.blocked[:0:0], c.blocked[1:]...)
	}
}

// touch updates the copies of r kept for Events and Blocked.
func (c *Recorder) touch(r Request) {
	if _, ok := c.bySeq[r.Seq]; ok {
		c.bySeq[r.Seq] = r
	}
	if _, ok := c.blockedReq[r.Seq]; ok {
		c.blockedReq[r.Seq] = r
	}
}

// Close stores every open request as ended now and writes the totals. Later
// ticks are ignored.
func (c *Recorder) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	now := c.now()
	for k, o := range c.open {
		c.end(k, o, now)
	}
	c.closed = true
	return c.s.Flush()
}

// Clear removes the stored history and forgets every request in memory. A
// connection still open is seen again as a new request at the next tick.
func (c *Recorder) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.s.Clear()
	c.open = map[flowKey]*openReq{}
	c.missedKeys = map[flowKey]bool{}
	c.missed, c.unreadable, c.failed = 0, 0, 0
	c.recent = map[string][]Request{}
	c.events = nil
	c.bySeq = map[uint64]Request{}
	c.blocked = nil
	c.blockedReq = map[uint64]Request{}
	return err
}

// Live gives the state now. after is the Seq the client saw last; Events
// holds the requests after it, oldest first, at most MaxEvents (the newest).
// An after past Seq comes from an older epoch and is taken as 0.
func (c *Recorder) Live(after uint64) Live {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.s.Totals()
	l := Live{
		Epoch: c.epoch, Seq: c.seq, Since: t.Since, BytesIn: t.BytesIn, BytesOut: t.BytesOut,
		Sizes: c.sizes, Unreadable: c.unreadable, Missed: c.missed,
		Apps: []LiveApp{}, Events: []Request{}, Blocked: []Request{},
	}
	apps := map[string]*LiveApp{}
	for _, a := range t.Apps {
		apps[a.Key] = &LiveApp{AppTotal: a}
	}
	openBy := map[string][]Request{}
	for _, o := range c.open {
		r := o.r
		a := apps[r.AppKey]
		if a == nil {
			a = &LiveApp{AppTotal: AppTotal{Key: r.AppKey, Name: r.App, BundleID: r.BundleID, Path: r.Path, First: r.At, Last: r.At}}
			apps[r.AppKey] = a
		}
		a.Open++
		a.Last = max(a.Last, r.At)
		a.First = min(a.First, r.At)
		di, do := r.BytesIn-o.countedIn, r.BytesOut-o.countOut
		a.BytesIn += di
		a.BytesOut += do
		l.BytesIn += di
		l.BytesOut += do
		if l.Since == 0 || r.At < l.Since {
			l.Since = r.At
		}
		openBy[r.AppKey] = append(openBy[r.AppKey], r)
	}
	for k, a := range apps {
		rs := append(append([]Request{}, openBy[k]...), c.recent[k]...)
		sort.SliceStable(rs, func(i, j int) bool { return newer(rs[i], rs[j]) })
		if len(rs) > RecentPerApp {
			rs = rs[:RecentPerApp]
		}
		a.Recent = rs
		l.Apps = append(l.Apps, *a)
	}
	sort.Slice(l.Apps, func(i, j int) bool {
		if l.Apps[i].Last != l.Apps[j].Last {
			return l.Apps[i].Last > l.Apps[j].Last
		}
		return l.Apps[i].Key < l.Apps[j].Key
	})
	if after > c.seq {
		after = 0
	}
	for _, seq := range c.events {
		if seq > after {
			l.Events = append(l.Events, c.bySeq[seq])
		}
	}
	if len(l.Events) > MaxEvents {
		l.Events = l.Events[len(l.Events)-MaxEvents:]
	}
	for i := len(c.blocked) - 1; i >= 0; i-- {
		l.Blocked = append(l.Blocked, c.blockedReq[c.blocked[i]])
	}
	return l
}
