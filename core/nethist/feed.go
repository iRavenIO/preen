package nethist

import (
	"slices"
	"strings"
)

// A network filter tells of every flow when it ends. While it does, the look
// only shows what it first sees, and the filter's records are what is stored.
// Nothing is counted by both.

const (
	// maxWindows is how many times without a filter are remembered.
	maxWindows = 16
	// lookGrace is how long after its end a request of the look still speaks
	// for a record of the filter, and feedGrace how long one of the filter
	// still gives its record a start.
	lookGrace = 10
	feedGrace = 60
	// maxRecordAge is the oldest record taken, in seconds.
	maxRecordAge = 24 * 60 * 60
)

// gap is a time without a filter: from included, to not. to is 0 while it
// lasts.
type gap struct{ from, to int64 }

// Feed says whether a network filter records the flows now.
func (c *Recorder) Feed(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || on == c.feeding {
		return
	}
	c.feeding = on
	now := c.now().Unix()
	if !on {
		c.windows = append(c.windows, gap{from: now})
		if len(c.windows) > maxWindows {
			c.windows = slices.Delete(c.windows, 0, len(c.windows)-maxWindows)
		}
	} else if n := len(c.windows); n > 0 {
		c.windows[n-1].to = now
	}
}

func (c *Recorder) lookHad(t int64) bool {
	for _, w := range c.windows {
		if t >= w.from && (w.to == 0 || t < w.to) {
			return true
		}
	}
	return false
}

// taken is one record of a batch that is to be stored.
type taken struct {
	r Request
	// fed is the request of the look that showed this flow, or nil.
	fed *openReq
}

// Take stores the records of ended flows that the look does not have. At of a
// record is when its flow ended or was refused. dropped is how many flows the
// filter could not tell of. It fails only when the store cannot be written,
// and then nothing of the batch was stored or remembered.
func (c *Recorder) Take(records []Request, dropped uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	c.refresh()
	if c.off {
		return nil
	}
	now := c.now().Unix()
	c.prune(now)
	missed := int(min(dropped, 1<<30))
	// claimed is applied only once the batch is written, so that a batch sent
	// again finds the same requests.
	claimed := map[*openReq]bool{}
	seq := c.seq
	var out []taken
	for _, r := range records {
		t := min(r.At, now) // the clock may have been set back
		if t < now-maxRecordAge {
			missed++ // too old to be given a true place in the history
			continue
		}
		// A connection that never came about.
		if !r.Blocked && r.BytesIn == 0 && r.BytesOut == 0 {
			continue
		}
		if r.IP == "" && r.Host != "" {
			missed++ // the history holds no request without an address
			continue
		}
		r.At, r.Ended, r.Seq = t, t, 0
		if r.Valid() != nil || t < c.clearedAt || t < c.onAt {
			continue
		}
		if o := c.speaker(r, false, now, claimed); o != nil {
			claimed[o] = true
			continue
		}
		if c.lookHad(t) {
			continue
		}
		o := c.speaker(r, true, now, claimed)
		if o != nil {
			claimed[o] = true
			r = joined(o, r)
		}
		if r.Seq == 0 {
			seq++
			r.Seq = seq
		}
		out = append(out, taken{r, o})
	}
	stored := make([]Request, len(out))
	for i, t := range out {
		stored[i] = t.r
	}
	if err := c.s.AppendAll(stored); err != nil {
		return err
	}
	c.seq, c.missed = seq, c.missed+missed
	for o := range claimed {
		o.used = true
	}
	for _, t := range out {
		c.show(t)
	}
	return nil
}

// speaker finds the request of the look that is the flow of record r: one
// that is open, or ended a short while ago, and not spoken for.
func (c *Recorder) speaker(r Request, fed bool, now int64, claimed map[*openReq]bool) *openReq {
	grace := int64(lookGrace)
	if fed {
		grace = feedGrace
	}
	var found *openReq
	fits := func(o *openReq) {
		if o.fed != fed || o.used || claimed[o] || !sameFlow(o, r) {
			return
		}
		// The oldest first: flows of one kind mostly end in that order.
		if found == nil || o.r.At < found.r.At || (o.r.At == found.r.At && o.r.Seq < found.r.Seq) {
			found = o
		}
	}
	for _, o := range c.ended {
		if o.r.Ended >= now-grace {
			fits(o)
		}
	}
	for _, o := range c.open {
		fits(o)
	}
	return found
}

// sameFlow says whether record r can be the request o.
func sameFlow(o *openReq, r Request) bool {
	// A flow cannot have ended before the look first saw it.
	if o.r.IP != r.IP || o.r.Proto != r.Proto || o.r.At > r.At {
		return false
	}
	// The filter names the port of this Mac for a flow that came in.
	port := o.r.Port
	if r.Direction == "incoming" {
		port = o.local
	}
	if port != r.Port {
		return false
	}
	// The look knows a program outside an app by its path, the filter by its
	// signature, so there the name has to do.
	return o.r.AppKey == r.AppKey || (o.r.BundleID == "" && strings.EqualFold(o.r.App, r.App))
}

// joined is record r of a flow the look showed: the look's start, number, app
// and port, the filter's end, bytes and verdict.
func joined(o *openReq, r Request) Request {
	q := o.r
	r.Seq, r.At = q.Seq, q.At
	r.AppKey, r.App, r.BundleID, r.Path = q.AppKey, q.App, q.BundleID, q.Path
	r.Port, r.Direction = q.Port, q.Direction
	if r.Host == "" {
		r.Host = q.Host
	}
	r.BytesIn -= min(r.BytesIn, o.baseIn)
	r.BytesOut -= min(r.BytesOut, o.baseOut)
	return r
}

// show puts a stored record into what Live gives. The caller holds c.mu.
func (c *Recorder) show(t taken) {
	r := t.r
	if t.fed != nil {
		t.fed.r = r
		c.touch(r)
	} else {
		c.addEvent(r)
	}
	if _, ok := c.blockedReq[r.Seq]; r.Blocked && !ok {
		c.addBlocked(r)
	}
	c.addRecent(r)
}

// prune forgets the ended requests no record can speak of any more.
func (c *Recorder) prune(now int64) {
	c.ended = slices.DeleteFunc(c.ended, func(o *openReq) bool { return o.r.Ended < now-feedGrace })
	if len(c.ended) > MaxOpen {
		c.ended = slices.Delete(c.ended, 0, len(c.ended)-MaxOpen)
	}
}

// rememberLook keeps which sockets the look owns, before it forgets its
// requests. The caller holds c.mu.
func (c *Recorder) rememberLook() {
	for k, o := range c.open {
		if !o.fed {
			c.keepLook[sockKey{k.proto, k.local, k.remote}] = true
		}
	}
}
