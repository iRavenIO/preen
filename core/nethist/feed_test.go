package nethist

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const remoteA = "93.184.216.34:443"

// rep is the filter's record of flow f, which ended at.
func rep(f Flow, at int64) Request {
	return Request{
		At: at, AppKey: f.AppKey, App: f.App, BundleID: f.BundleID, IP: f.Remote.Addr().String(), Port: f.Remote.Port(),
		Proto: f.Proto, Direction: f.Direction, BytesIn: f.BytesIn, BytesOut: f.BytesOut,
	}
}

func take(t *testing.T, rec *Recorder, rs ...Request) {
	t.Helper()
	if err := rec.Take(rs, 0); err != nil {
		t.Fatal(err)
	}
}

func stored(t *testing.T, s *Store, app string) []Request {
	t.Helper()
	p, err := s.History(app, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	return p.Requests
}

func wantTotals(t *testing.T, s *Store, requests, in uint64) {
	t.Helper()
	if got := s.Totals(); got.Requests != requests || got.BytesIn != in {
		t.Fatalf("totals: %d requests, %d bytes in; want %d, %d", got.Requests, got.BytesIn, requests, in)
	}
}

func TestAFedRequestIsShownAndNotStored(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.Feed(true)
	f := flow(1, "a", remoteA, 100)
	rec.Tick([]Flow{f}, true)
	if l := rec.Live(0); len(l.Events) != 1 || l.Apps[0].Open != 1 || l.BytesIn != 0 || l.Apps[0].BytesIn != 0 {
		t.Fatalf("live %+v", l)
	}
	clk.Add(countEvery) // the open ones are counted now
	rec.Tick([]Flow{f}, true)
	wantTotals(t, s, 0, 0)
	rec.Tick(nil, true)
	wantTotals(t, s, 0, 0)
	rec.Tick([]Flow{f}, true)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	wantTotals(t, s, 0, 0)
}

func TestARecordTakesTheStartAndNumberOfTheFedRequest(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.Feed(true)
	f := flow(1, "a", remoteA, 100)
	rec.Tick([]Flow{f}, true)
	clk.Add(5 * time.Second)
	f.BytesIn = 300
	take(t, rec, rep(f, base+5))
	rec.Tick([]Flow{f}, true) // still in the table
	rec.Tick(nil, true)
	got := stored(t, s, "a")
	if len(got) != 1 || got[0].At != base || got[0].Ended != base+5 || got[0].Seq != 1 || got[0].BytesIn != 300 {
		t.Fatalf("%+v", got)
	}
	wantTotals(t, s, 1, 300)
	l := rec.Live(0)
	if len(l.Events) != 1 || l.Events[0].BytesIn != 300 || l.Events[0].Ended != base+5 || len(l.Apps[0].Recent) != 1 {
		t.Fatalf("live %+v", l)
	}
	// The look saw it go first: the start is still known.
	rec.Tick([]Flow{flow(2, "b", remoteA, 10)}, true)
	rec.Tick(nil, true)
	clk.Add(time.Second)
	take(t, rec, rep(flow(2, "b", remoteA, 10), base+6))
	if got := stored(t, s, "b"); len(got) != 1 || got[0].At != base+5 {
		t.Fatalf("%+v", got)
	}
}

func TestARequestFromBeforeTheFeedStaysWithTheLook(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	f := flow(1, "a", remoteA, 100)
	rec.Tick([]Flow{f}, true)
	rec.Feed(true)
	clk.Add(2 * time.Second)
	rec.Tick([]Flow{f}, true)
	take(t, rec, rep(f, base+2)) // while open: the look has it
	wantTotals(t, s, 0, 0)
	take(t, rec, rep(f, base+2)) // the owner is used up: a second flow
	wantTotals(t, s, 1, 100)
	rec.Tick(nil, true)
	wantTotals(t, s, 2, 200)
}

func TestAnEndedRequestOfTheLookSpeaksForTenSeconds(t *testing.T) {
	for _, c := range []struct {
		after int
		want  uint64
	}{{lookGrace, 1}, {lookGrace + 1, 2}} {
		clk := newClock(base)
		rec, s, _ := newRec(t, clk)
		f := flow(1, "a", remoteA, 100)
		rec.Tick([]Flow{f}, true)
		rec.Feed(true)
		rec.Tick(nil, true)
		clk.Add(time.Duration(c.after) * time.Second)
		take(t, rec, rep(f, clk.Now().Unix()))
		wantTotals(t, s, c.want, c.want*100)
	}
}

func TestWhatMakesARecordTheFlowOfTheLook(t *testing.T) {
	f := flow(1, "a", remoteA, 100)
	tool := flow(1, "a", remoteA, 100)
	tool.AppKey, tool.App, tool.BundleID = "path:/usr/bin/curl", "curl", ""
	in := flow(1, "a", remoteA, 100)
	in.Direction = "incoming"
	for name, c := range map[string]struct {
		look  Flow
		edit  func(*Request)
		match bool
	}{
		"same":            {f, func(*Request) {}, true},
		"address":         {f, func(r *Request) { r.IP = "93.184.216.35" }, false},
		"port":            {f, func(r *Request) { r.Port = 80 }, false},
		"protocol":        {f, func(r *Request) { r.Proto = "UDP" }, false},
		"app":             {f, func(r *Request) { r.AppKey = "other.app" }, false},
		"before the look": {f, func(r *Request) { r.At = base - 1 }, false},
		"tool by name":    {tool, func(r *Request) { r.AppKey, r.BundleID = "com.apple.curl", "com.apple.curl" }, true},
		"another tool": {tool, func(r *Request) {
			r.AppKey, r.App = "name:wget", "wget"
		}, false},
		"incoming local":  {in, func(r *Request) { r.Port = 40001 }, true},
		"incoming remote": {in, func(*Request) {}, false},
	} {
		clk := newClock(base)
		rec, s, _ := newRec(t, clk)
		// Recording starts before base, so only the match decides.
		rec.windows = nil
		rec.Tick([]Flow{c.look}, true)
		clk.Add(time.Second)
		r := rep(c.look, base+1)
		c.edit(&r)
		take(t, rec, r)
		want := uint64(1)
		if c.match {
			want = 0
		}
		if got := s.Totals().Requests; got != want {
			t.Errorf("%s: %d stored, want %d", name, got, want)
		}
	}
}

func TestWhenTheFeedEndsItsRequestsStayItsOwn(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.Feed(true)
	fed := flow(1, "a", remoteA, 100)
	rec.Tick([]Flow{fed}, true)
	rec.Feed(false)
	mine := flow(2, "b", remoteA, 7)
	rec.Tick([]Flow{fed, mine}, true)
	rec.Tick(nil, true)
	wantTotals(t, s, 1, 7)
}

func TestTheTimesWithoutAFilter(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk) // without one since base
	at := func(sec int64) { clk.t = time.Unix(base+sec, 0) }
	at(10)
	rec.Feed(true)
	at(20)
	rec.Feed(false)
	at(80)
	rec.Feed(true)
	at(100)
	var n uint64
	for _, c := range []struct {
		t      int64
		stored bool
	}{{-1, true}, {0, false}, {9, false}, {10, true}, {19, true}, {20, false}, {79, false}, {80, true}} {
		take(t, rec, rep(flow(1, "a", remoteA, 1), base+c.t))
		if c.stored {
			n++
		}
		if got := s.Totals().Requests; got != n {
			t.Fatalf("at %d: %d stored, want %d", c.t, got, n)
		}
	}
}

func TestOnlyTheLastTimesWithoutAFilterAreKept(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	for range maxWindows {
		clk.Add(time.Second)
		rec.Feed(true)
		clk.Add(time.Second)
		rec.Feed(false)
	}
	take(t, rec, rep(flow(1, "a", remoteA, 1), base)) // the first is forgotten
	take(t, rec, rep(flow(1, "a", remoteA, 1), base+2))
	wantTotals(t, s, 1, 1)
}

func TestWhichRecordsAreStored(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	clk.Add(48 * time.Hour)
	rec.Feed(true)
	rec.windows = nil
	now := clk.Now().Unix()
	one := func(edit func(*Request)) Request {
		r := rep(flow(1, "a", remoteA, 10), now)
		edit(&r)
		return r
	}
	drop := []Request{
		one(func(r *Request) { r.BytesIn, r.BytesOut = 0, 0 }),
		one(func(r *Request) { r.IP = "127.0.0.1" }),
		one(func(r *Request) { r.IP = "192.168.1.9" }),
		one(func(r *Request) { r.IP = "" }),
		one(func(r *Request) { r.IP, r.Host = "", "example.com" }),
		one(func(r *Request) { r.Port = 0 }),
		one(func(r *Request) { r.Proto = "OTHER" }),
		one(func(r *Request) { r.At = now - maxRecordAge - 1 }),
	}
	if err := rec.Take(drop, 5); err != nil {
		t.Fatal(err)
	}
	wantTotals(t, s, 0, 0)
	// Five the filter could not tell of, one without an address, one too old.
	if got := rec.Live(0).Missed; got != 7 {
		t.Fatalf("missed %d", got)
	}
	take(t, rec,
		one(func(r *Request) { r.BytesIn = 0 }),
		one(func(r *Request) { r.BytesIn, r.BytesOut, r.Blocked, r.BlockedRule = 0, 0, true, "r-1" }),
		one(func(r *Request) { r.At = now + 500 }),
		one(func(r *Request) { r.At = now - maxRecordAge }),
	)
	got := stored(t, s, "a")
	if len(got) != 4 || s.Totals().Apps[0].Blocked != 1 {
		t.Fatalf("%+v", got)
	}
	for _, r := range got {
		if r.At > now || r.Ended != r.At {
			t.Errorf("times %+v", r)
		}
	}
	if l := rec.Live(0); len(l.Blocked) != 1 || len(l.Events) != 4 {
		t.Fatalf("live %+v", l)
	}
}

func TestWhatPfBlocksStaysWithTheLook(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.windows = nil
	rec.Feed(true)
	f := flow(1, "a", remoteA, 0)
	f.Blocked, f.BlockedBy = true, "example.com"
	rec.Tick([]Flow{f}, true)
	r := rep(f, base)
	r.BytesOut = 40
	take(t, rec, r)
	rec.Tick(nil, true)
	if got := stored(t, s, "a"); len(got) != 1 || got[0].BlockedBy != "example.com" {
		t.Fatalf("%+v", got)
	}
}

func TestRecordsWithRecordingOff(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.windows = nil
	rec.Feed(true)
	f := flow(1, "a", remoteA, 100)
	rec.Tick([]Flow{f}, true)
	if err := rec.SetRecord(false); err != nil {
		t.Fatal(err)
	}
	wantTotals(t, s, 0, 0) // a fed one is not stored when it is turned off
	rec.windows = nil
	clk.Add(10 * time.Second)
	if err := rec.Take([]Request{rep(f, base+10)}, 3); err != nil {
		t.Fatal(err)
	}
	wantTotals(t, s, 0, 0)
	if rec.Live(0).Missed != 0 || len(stored(t, s, "a")) != 0 {
		t.Fatal("something was kept while off")
	}
	clk.Add(10 * time.Second)
	if err := rec.SetRecord(true); err != nil {
		t.Fatal(err)
	}
	f.BytesIn = 500
	rec.Tick([]Flow{f}, true) // seen again: what it carried is taken off
	take(t, rec, rep(flow(2, "b", remoteA, 9), base+15))
	wantTotals(t, s, 0, 0) // ended while it was off, told late
	f.BytesIn = 800
	clk.Add(2 * time.Second)
	take(t, rec, rep(f, base+22))
	wantTotals(t, s, 1, 300)
}

func TestClearWhileFed(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.windows = nil
	old := flow(1, "a", remoteA, 100) // the look's, from before the feed
	rec.Tick([]Flow{old}, true)
	rec.Feed(true)
	fed := flow(2, "b", remoteA, 100)
	rec.Tick([]Flow{old, fed}, true)
	clk.Add(10 * time.Second)
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	take(t, rec, rep(flow(3, "c", remoteA, 5), base+9)) // ended before the Clear
	wantTotals(t, s, 0, 0)
	old.BytesIn, fed.BytesIn = 130, 170
	rec.Tick([]Flow{old, fed}, true)
	clk.Add(2 * time.Second)
	take(t, rec, rep(old, base+12), rep(fed, base+12))
	wantTotals(t, s, 1, 70) // the fed one, without what it had carried
	rec.Tick(nil, true)
	wantTotals(t, s, 2, 100)
}

func TestABatchIsStoredWholeOrNotAtAll(t *testing.T) {
	const day = 24 * 60 * 60
	midnight := int64(base/day+1) * day
	clk := newClock(midnight + 100)
	rec, s, dir := newRec(t, clk)
	rec.windows = nil
	rec.Feed(true)
	f := flow(1, "a", remoteA, 100)
	clk.t = time.Unix(midnight-60, 0)
	rec.Tick([]Flow{f}, true)
	clk.t = time.Unix(midnight+100, 0)
	batch := []Request{rep(flow(2, "b", remoteA, 1), midnight-50), rep(f, midnight+100)}
	batch[1].At = midnight - 40
	batch = append(batch, rep(flow(3, "c", remoteA, 2), midnight+50))
	// The second day's file cannot be opened.
	blocker := filepath.Join(dir, dayName(midnight+50))
	if err := os.Symlink(filepath.Join(dir, "nowhere"), blocker); err != nil {
		t.Fatal(err)
	}
	if err := rec.Take(batch, 4); err == nil {
		t.Fatal("no error")
	}
	wantTotals(t, s, 0, 0)
	if n := len(stored(t, s, "a")) + len(stored(t, s, "b")); n != 0 || rec.Live(0).Missed != 0 {
		t.Fatalf("%d kept of a failed batch", n)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := rec.Take(batch, 4); err != nil {
		t.Fatal(err)
	}
	wantTotals(t, s, 3, 103)
	if got := stored(t, s, "a"); len(got) != 1 || got[0].At != midnight-60 || rec.Live(0).Missed != 4 {
		t.Fatalf("%+v", got)
	}
}

// sim is a Mac with a filter and a helper, second by second.
type simFlow struct {
	f          Flow
	start, end int64
	// known says the filter saw it begin and has not restarted since.
	known bool
	// lost names why the history may lack it, twice why it may hold it two
	// times; both are reasons the README gives.
	lost, twice bool
}

func TestALongRunCountsEachFlowOnce(t *testing.T) {
	for seed := range int64(6) {
		simulate(t, seed)
	}
}

func simulate(t *testing.T, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	clk := newClock(base)
	rec, s, dir := newRec(t, clk)
	var flows, live []*simFlow
	var queue []Request
	queued := map[uint16]*simFlow{}
	linked, downUntil, helperGoneUntil := false, int64(3), int64(0)
	filterUp := true
	const length = 3000
	for now := int64(base); now < base+length; now++ {
		clk.t = time.Unix(now, 0)
		if rng.Intn(3) == 0 && len(flows) < 2000 {
			n := len(flows)
			dur := int64(rng.Intn(3))
			if rng.Intn(4) == 0 {
				dur = int64(rng.Intn(90))
			}
			sf := &simFlow{f: flow(n+1, "a", fmt.Sprintf("93.184.216.34:%d", 1000+n), uint64(10+rng.Intn(1000))),
				start: now, end: now + dur, known: filterUp}
			sf.f.Local = flow(1, "a", remoteA, 0).Local
			flows, live = append(flows, sf), append(live, sf)
		}
		// Flows end.
		keep := live[:0]
		for _, sf := range live {
			if sf.end > now {
				keep = append(keep, sf)
				continue
			}
			if sf.known {
				queue = append(queue, rep(sf.f, now))
				queued[sf.f.Remote.Port()] = sf
				if !linked {
					sf.lost = true // ended with no filter connected
				}
			}
		}
		live = keep
		if helperGoneUntil > now {
			continue
		}
		if helperGoneUntil == now && now != 0 {
			s = openStore(t, dir, Options{Now: clk.Now})
			rec = NewRecorder(s, RecorderOptions{Now: clk.Now})
		}
		if linked && len(queue) > 0 {
			take(t, rec, queue...)
			queue = nil
		}
		if now%2 == 0 {
			var seen []Flow
			for _, sf := range live {
				seen = append(seen, sf.f)
			}
			rec.Tick(seen, true)
			for _, o := range rec.open {
				sf := flows[o.r.Port-1000]
				if o.fed && !sf.known {
					sf.lost = true // shown as the filter's, which never knew it
				}
			}
		}
		switch {
		case linked && rng.Intn(150) == 0: // the connection is lost
			rec.Feed(false)
			linked, downUntil = false, now+int64(rng.Intn(70))
		case rng.Intn(400) == 0: // the filter restarts
			rec.Feed(false)
			linked, downUntil = false, now+int64(1+rng.Intn(10))
			for _, sf := range live {
				sf.known = false
				if o := rec.open[flowKey{sf.f.PID, "TCP", sf.f.Local, sf.f.Remote}]; o == nil || o.fed {
					sf.lost = true
				}
			}
			for _, r := range queue {
				queued[r.Port].lost = true
			}
			queue = nil
		case rng.Intn(500) == 0 && now < base+length-100: // the helper restarts
			for _, o := range rec.open {
				if !o.fed {
					flows[o.r.Port-1000].twice = true // stored by the helper that left
				}
			}
			// What the old helper knew of the times without a filter is gone.
			for _, r := range queue {
				queued[r.Port].twice = true
			}
			if err := rec.Close(); err != nil {
				t.Fatal(err)
			}
			s.Close()
			linked, downUntil, helperGoneUntil = false, now+10, now+int64(1+rng.Intn(8))
		case !linked && now >= downUntil:
			// Records that waited go after the filter said it is on.
			rec.Feed(true)
			linked = true
		}
	}
	// Let everything end and arrive.
	got := map[uint16][]Request{}
	for _, r := range allStored(t, s) {
		got[r.Port] = append(got[r.Port], r)
	}
	var lost, total, in uint64
	for _, sf := range flows {
		if sf.end > base+length-100 {
			continue // may not be over
		}
		rs := got[sf.f.Remote.Port()]
		switch {
		case len(rs) == 0 && !sf.lost:
			t.Errorf("seed %d: flow %d (%d to %d) is lost", seed, sf.f.PID, sf.start-base, sf.end-base)
		case len(rs) == 0:
			lost++
		case len(rs) > 1 && !sf.twice:
			t.Errorf("seed %d: flow %d (%d to %d) is counted %d times", seed, sf.f.PID, sf.start-base, sf.end-base, len(rs))
		}
		for _, r := range rs {
			if r.BytesIn != sf.f.BytesIn || r.BytesOut != sf.f.BytesOut {
				t.Errorf("seed %d: flow %d has %d bytes, want %d", seed, sf.f.PID, r.BytesIn, sf.f.BytesIn)
			}
		}
	}
	for _, rs := range got {
		for _, r := range rs {
			total++
			in += r.BytesIn
		}
	}
	wantTotals(t, s, total, in)
	if len(flows) < 500 || lost > uint64(len(flows)/3) {
		t.Errorf("seed %d: %d flows, %d lost: the run proves little", seed, len(flows), lost)
	}
}

func allStored(t *testing.T, s *Store) []Request {
	t.Helper()
	var all []Request
	var next Cursor
	for {
		p, err := s.History("a", next, 200)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p.Requests...)
		if next = p.Next; next == "" {
			return all
		}
	}
}
