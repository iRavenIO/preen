package nethist

import (
	"net/netip"
	"slices"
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
	// Record is RecordOn, RecordOff or RecordUnknown. RecordChosen says a
	// person chose it, and RecordOffSince when it was turned off.
	Record         string `json:"record"`
	RecordChosen   bool   `json:"record_chosen"`
	RecordOffSince int64  `json:"record_off_since"`
}

type flowKey struct {
	pid           int
	proto         string
	local, remote netip.AddrPort
}

// sockKey names one socket: the same protocol, local end and remote end, whatever
// process holds it.
type sockKey struct {
	proto         string
	local, remote netip.AddrPort
}

// baseline is what a socket had already carried when Clear ran, in the raw
// counts the socket table gives. It belongs to the socket, not to a process.
// Only the bytes and the time of the Clear are kept.
type baseline struct {
	in, out uint64
	at      int64
}

type openReq struct {
	r                   Request
	countedIn, countOut uint64
	// rawIn and rawOut are the last raw counts of the socket, with no baseline taken off.
	rawIn, rawOut uint64
	// fed says the network filter records this request: it is shown, never
	// stored and never counted from here.
	fed bool
	// used says a record of the filter has spoken for this request.
	used bool
	// local is the port of this Mac, which the filter names for a flow that
	// came in. baseIn and baseOut are what was taken off at a Clear.
	local           uint16
	baseIn, baseOut uint64
}

// Recorder turns the connections seen every few seconds into requests and
// stores each one when it ends. Its methods are safe for use from several
// goroutines.
type Recorder struct {
	mu    sync.Mutex
	s     *Store
	now   func() time.Time
	epoch string
	seq   uint64
	open  map[flowKey]*openReq
	// base holds, for each socket open at the last Clear, what it had carried then.
	base   map[sockKey]baseline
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

	// off says nothing is written now. set is the setting as last read, and
	// lastKnown the last choice that could be read.
	off       bool
	set       Setting
	lastKnown *bool
	// rebase says recording was turned on again: what each socket has carried
	// is taken off at the next tick with sizes, from the time onAt.
	rebase bool
	onAt   int64

	// feeding says a network filter records the flows now. windows are the
	// times without one, oldest first: the look had what ended in them.
	feeding bool
	windows []gap
	// ended holds the requests that ended a short while ago, for the records
	// of the filter that come after the look saw them go.
	ended []*openReq
	// keepLook holds the sockets the look owned when it forgot its requests,
	// so that it still owns them when it sees them again.
	keepLook  map[sockKey]bool
	clearedAt int64
}

// NewRecorder starts a recorder on s. It reads the newest requests of each
// app from the store, and goes on from the store's last Seq.
func NewRecorder(s *Store, o RecorderOptions) *Recorder {
	if o.Now == nil {
		o.Now = time.Now
	}
	rec, bad := s.recent(RecentPerApp, recentBudget)
	c := &Recorder{
		s: s, now: o.Now, epoch: o.Epoch, seq: s.LastSeq(),
		open: map[flowKey]*openReq{}, base: map[sockKey]baseline{}, missedKeys: map[flowKey]bool{},
		lastCount: o.Now(), unreadable: bad, recent: rec, bySeq: map[uint64]Request{},
		blockedReq: map[uint64]Request{}, keepLook: map[sockKey]bool{},
		// No filter is connected yet, so the look has what ends from now on.
		windows: []gap{{from: o.Now().Unix()}},
	}
	c.read()
	// Nothing of the time before recording was turned on is written.
	if c.set.Chosen && c.set.On && c.set.Since <= c.now().Unix() {
		c.onAt = c.set.Since
	}
	c.off = !c.wanted()
	// The person has switched recording on: what a connection open before
	// this start has carried may be from the time it was off, or is stored
	// already, so it is counted from now on.
	if c.onAt != 0 && !c.off {
		c.rebase, c.onAt = true, c.now().Unix()
	}
	return c
}

// read takes the setting of the folder now. The caller holds c.mu.
func (c *Recorder) read() {
	c.set = c.s.Setting()
	if c.set.Known {
		on := c.set.On
		c.lastKnown = &on
	}
}

// wanted says whether to record: the last choice that could be read, and
// nothing when none ever could.
func (c *Recorder) wanted() bool { return c.lastKnown != nil && *c.lastKnown }

// refresh reads the setting and follows it: another program that shares the
// folder may have changed it. The caller holds c.mu.
func (c *Recorder) refresh() {
	c.read()
	switch on := c.wanted(); {
	case on && c.off:
		c.turnOn()
	case !on && !c.off:
		c.turnOff()
	}
}

// turnOff stores the open requests as they are now and writes nothing after
// that. They stay open in memory for the live view.
func (c *Recorder) turnOff() {
	now := c.now().Unix()
	for _, o := range c.open {
		if o.fed {
			continue
		}
		r := o.r
		r.Ended = max(now, r.At)
		c.keep(r)
	}
	c.s.Flush()
	c.off = true
}

// turnOn starts anew: the requests followed while off are forgotten, and the
// bytes they carried are never counted.
func (c *Recorder) turnOn() {
	c.off, c.rebase, c.onAt = false, true, c.now().Unix()
	for _, o := range c.open {
		c.dropBlocked(o.r.Seq)
	}
	c.rememberLook()
	c.ended = nil
	c.open = map[flowKey]*openReq{}
	c.base = map[sockKey]baseline{}
	c.missedKeys = map[flowKey]bool{}
}

// SetRecord keeps the person's choice and follows it at once. Nothing changes
// when it cannot be kept.
func (c *Recorder) SetRecord(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if err := c.s.WriteSetting(on); err != nil {
		return err
	}
	c.refresh()
	return nil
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
	c.refresh()
	now := c.now()
	c.sizes = sizes
	seen := make(map[flowKey]bool, len(flows))
	seenMissed := map[flowKey]bool{}
	present := map[sockKey]bool{}
	owner := c.owners(flows)
	for _, f := range flows {
		k, ok := normalFlow(f)
		if !ok {
			continue
		}
		proto, remote := k.proto, k.remote
		if owner[sockKey{k.proto, k.local, k.remote}] != f.PID {
			continue
		}
		sk := sockKey{k.proto, k.local, k.remote}
		present[sk] = true
		if c.rebase {
			c.base[sk] = baseline{in: f.BytesIn, out: f.BytesOut, at: c.onAt}
		}
		fin, fout, at := c.adjust(sk, f)
		if o := c.open[k]; o != nil {
			seen[k] = true
			if o.fed && o.used {
				continue // the filter's record says more than the look
			}
			o.rawIn, o.rawOut = max(o.rawIn, f.BytesIn), max(o.rawOut, f.BytesOut)
			if fin > o.r.BytesIn {
				o.r.BytesIn = fin
			}
			if fout > o.r.BytesOut {
				o.r.BytesOut = fout
			}
			if f.Host != "" && f.Host != o.r.Host && checkText("host", f.Host, maxText, false) == nil {
				o.r.Host = f.Host
			}
			c.remark(o, f)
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
			BytesIn: fin, BytesOut: fout,
		}
		if at != 0 {
			r.At = at
		}
		// A label without the mark is dropped. The marks are taken again at
		// each tick (remark).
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
		// The filter cannot know what pf drops, so a blocked one stays with
		// the look: it is what the Firewall Log shows.
		c.open[k] = &openReq{r: r, rawIn: f.BytesIn, rawOut: f.BytesOut,
			fed:   c.feeding && !c.keepLook[sk] && !r.Blocked,
			local: k.local.Port(), baseIn: f.BytesIn - fin, baseOut: f.BytesOut - fout}
		c.addEvent(r)
		if r.Blocked {
			c.addBlocked(r)
		}
	}
	if sizes {
		c.rebase = false
	}
	for k := range c.missedKeys {
		if !seenMissed[k] {
			delete(c.missedKeys, k)
		}
	}
	for k := range c.base {
		if !present[k] {
			delete(c.base, k)
		}
	}
	for k := range c.keepLook {
		if !present[k] {
			delete(c.keepLook, k)
		}
	}
	c.prune(now.Unix())
	for k, o := range c.open {
		if !seen[k] {
			c.end(k, o, now)
		}
	}
	if !c.off && now.Sub(c.lastCount) >= countEvery {
		c.countOpen()
		c.s.Flush()
		c.lastCount = now
	}
}

// normalFlow gives the key of f, or false when f is not a remote connection
// the recorder follows.
func normalFlow(f Flow) (flowKey, bool) {
	remote := netip.AddrPortFrom(f.Remote.Addr().Unmap(), f.Remote.Port())
	local := netip.AddrPortFrom(f.Local.Addr().Unmap(), f.Local.Port())
	if !remoteAddr(remote.Addr()) || remote.Addr().Zone() != "" || remote.Port() == 0 {
		return flowKey{}, false
	}
	return flowKey{pid: f.PID, proto: strings.ToUpper(f.Proto), local: local, remote: remote}, true
}

// owners picks the process each socket seen now belongs to, so a socket two
// processes share (after a fork) is one request. A socket belongs to the
// process that already holds its open request, if that process still has it;
// else to the lowest pid. When the holder of an open request is gone and
// another process still has the socket, the open request moves to that
// process without ending.
func (c *Recorder) owners(flows []Flow) map[sockKey]int {
	pids := map[sockKey][]int{}
	for _, f := range flows {
		k, ok := normalFlow(f)
		if !ok {
			continue
		}
		sk := sockKey{k.proto, k.local, k.remote}
		pids[sk] = append(pids[sk], f.PID)
	}
	held := map[sockKey][]int{}
	for k := range c.open {
		sk := sockKey{k.proto, k.local, k.remote}
		if _, ok := pids[sk]; ok {
			held[sk] = append(held[sk], k.pid)
		}
	}
	owner := make(map[sockKey]int, len(pids))
	for sk, ps := range pids {
		low := ps[0]
		for _, p := range ps {
			low = min(low, p)
		}
		owner[sk] = low
		// The lowest holder that still has the socket keeps it.
		keep, found := 0, false
		for _, h := range held[sk] {
			for _, p := range ps {
				if p == h && (!found || h < keep) {
					keep, found = h, true
				}
			}
		}
		if found {
			owner[sk] = keep
			continue
		}
		// No holder has it now: move an open request to the new owner.
		if hs := held[sk]; len(hs) > 0 {
			from := hs[0]
			for _, h := range hs {
				from = min(from, h)
			}
			ok := flowKey{pid: from, proto: sk.proto, local: sk.local, remote: sk.remote}
			nk := flowKey{pid: low, proto: sk.proto, local: sk.local, remote: sk.remote}
			if o := c.open[ok]; o != nil && c.open[nk] == nil {
				delete(c.open, ok)
				c.open[nk] = o
			}
		}
	}
	return owner
}

// adjust gives the byte counts of f without what it had carried at the last
// Clear, and the time its new request starts at (0 for none). A baseline is
// dropped when the counters went below it: that is a new socket on the key.
func (c *Recorder) adjust(k sockKey, f Flow) (in, out uint64, at int64) {
	b, ok := c.base[k]
	if !ok {
		return f.BytesIn, f.BytesOut, 0
	}
	if f.BytesIn < b.in || f.BytesOut < b.out {
		delete(c.base, k)
		return f.BytesIn, f.BytesOut, 0
	}
	return f.BytesIn - b.in, f.BytesOut - b.out, b.at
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
		if o.fed {
			continue
		}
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
	if o.fed && o.used {
		return // already stored from the filter's record
	}
	o.r.Ended = max(now.Unix(), o.r.At)
	c.touch(o.r)
	if !c.off {
		if !o.fed {
			c.keep(o.r)
		}
		c.ended = append(c.ended, o)
	}
}

// keep writes an ended request and puts it with its app's last ones.
func (c *Recorder) keep(r Request) {
	if c.s.Append(r) != nil {
		c.failed++
	}
	c.addRecent(r)
}

func (c *Recorder) addRecent(r Request) {
	rs := append([]Request{r}, c.recent[r.AppKey]...)
	if len(rs) > RecentPerApp {
		rs = rs[:RecentPerApp]
	}
	c.recent[r.AppKey] = rs
}

func (c *Recorder) addEvent(r Request) {
	c.events = append(c.events, r.Seq)
	c.bySeq[r.Seq] = r
	if len(c.events) > MaxEvents {
		delete(c.bySeq, c.events[0])
		c.events = append(c.events[:0:0], c.events[1:]...)
	}
}

// remark takes the marks of f again for an open request: the rules may have
// changed since the flow was first seen. A rule that now drops the flow marks
// it; one that no longer does unmarks it. A mark that does not make a valid
// request is ignored, and the request keeps what it had.
func (c *Recorder) remark(o *openReq, f Flow) {
	r := o.r
	r.Blocked, r.BlockedBy, r.BlockedList, r.BlockedRule = false, "", "", ""
	if f.Blocked {
		r.Blocked, r.BlockedBy = true, f.BlockedBy
		r.BlockedList, r.BlockedRule = f.BlockedList, f.BlockedRule
	}
	if r.Blocked == o.r.Blocked && r.BlockedBy == o.r.BlockedBy && r.BlockedList == o.r.BlockedList && r.BlockedRule == o.r.BlockedRule {
		return
	}
	if r.Valid() != nil {
		return
	}
	was := o.r.Blocked
	o.r = r
	switch {
	case r.Blocked && !was:
		c.addBlocked(r)
	case !r.Blocked && was:
		c.dropBlocked(r.Seq)
	}
}

// dropBlocked takes a request out of the blocked list.
func (c *Recorder) dropBlocked(seq uint64) {
	delete(c.blockedReq, seq)
	for i, s := range c.blocked {
		if s == seq {
			c.blocked = append(c.blocked[:i:i], c.blocked[i+1:]...)
			return
		}
	}
}

// addBlocked adds a request to the blocked list, which is ordered by Seq,
// oldest first; a request marked late takes its place by Seq.
func (c *Recorder) addBlocked(r Request) {
	i := len(c.blocked)
	for i > 0 && c.blocked[i-1] > r.Seq {
		i--
	}
	c.blocked = append(c.blocked, 0)
	copy(c.blocked[i+1:], c.blocked[i:])
	c.blocked[i] = r.Seq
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
	c.refresh()
	now := c.now()
	for k, o := range c.open {
		c.end(k, o, now)
	}
	c.closed = true
	if c.off {
		return nil
	}
	return c.s.Flush()
}

// Clear removes the stored history and forgets every request in memory. A
// connection still open is seen again as a new request at the next tick. That
// request starts at the time of the Clear and carries only the bytes that pass
// after it.
func (c *Recorder) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.s.Clear()
	at := c.now().Unix()
	c.clearedAt = at
	c.rememberLook()
	c.ended = nil
	base := make(map[sockKey]baseline, len(c.open))
	for k, o := range c.open {
		base[sockKey{k.proto, k.local, k.remote}] = baseline{in: o.rawIn, out: o.rawOut, at: at}
	}
	for k, b := range c.base {
		if _, ok := base[k]; !ok {
			base[k] = b
		}
	}
	c.base = base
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
	if !c.closed {
		c.refresh()
	}
	t := c.s.Totals()
	l := Live{
		Epoch: c.epoch, Seq: c.seq, Since: t.Since, BytesIn: t.BytesIn, BytesOut: t.BytesOut,
		Sizes: c.sizes, Unreadable: c.unreadable, Missed: c.missed,
		Apps: []LiveApp{}, Events: []Request{}, Blocked: []Request{},
		Record: RecordUnknown,
	}
	if c.set.Known {
		l.Record, l.RecordChosen = RecordOn, c.set.Chosen
		if !c.set.On {
			l.Record, l.RecordOffSince = RecordOff, c.set.Since
		}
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
		openBy[r.AppKey] = append(openBy[r.AppKey], r)
		if c.off || o.fed {
			// The totals are what is recorded, and nothing is added now.
			continue
		}
		di, do := r.BytesIn-o.countedIn, r.BytesOut-o.countOut
		a.BytesIn += di
		a.BytesOut += do
		l.BytesIn += di
		l.BytesOut += do
		if l.Since == 0 || r.At < l.Since {
			l.Since = r.At
		}
	}
	for k, a := range apps {
		rs := append([]Request{}, openBy[k]...)
		// A request stored when recording was turned off can still be open.
		for _, r := range c.recent[k] {
			if !slices.ContainsFunc(openBy[k], func(o Request) bool { return o.Seq == r.Seq }) {
				rs = append(rs, r)
			}
		}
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
