package nethist

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// flow is an outgoing TCP flow of app from pid to remote with n bytes in
// and n/10 out.
func flow(pid int, app, remote string, n uint64) Flow {
	return Flow{
		PID: pid, AppKey: app, App: "App " + app, BundleID: "com.example." + app, Proto: "TCP",
		Local: netip.MustParseAddrPort(fmt.Sprintf("192.168.1.2:%d", 40000+pid)), Remote: netip.MustParseAddrPort(remote),
		Direction: "outgoing", Country: "US", CountryName: "United States", BytesIn: n, BytesOut: n / 10,
	}
}

func newRec(t *testing.T, clk *clock) (*Recorder, *Store, string) {
	t.Helper()
	dir := storeDir(t)
	s := openStore(t, dir, Options{Now: clk.Now})
	return NewRecorder(s, RecorderOptions{Now: clk.Now, Epoch: "e1"}), s, dir
}

func TestRecorderBeginAndEnd(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	f := flow(1, "a", "93.184.216.34:443", 100)
	rec.Tick([]Flow{f}, true)
	l := rec.Live(0)
	if l.Seq != 1 || len(l.Apps) != 1 || l.Apps[0].Open != 1 || len(l.Events) != 1 || !l.Sizes || l.Epoch != "e1" {
		t.Fatalf("live %+v", l)
	}
	if r := l.Apps[0].Recent[0]; r.Seq != 1 || r.At != base || r.Ended != 0 || r.IP != "93.184.216.34" || r.Port != 443 {
		t.Fatalf("open request %+v", r)
	}
	if l.BytesIn != 100 || l.Apps[0].BytesIn != 100 || l.Since != base {
		t.Fatalf("live bytes %+v", l)
	}
	clk.Add(2 * time.Second)
	rec.Tick([]Flow{f}, true)
	if s.Totals().Requests != 0 {
		t.Fatal("stored while still open")
	}
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	p, err := s.History("a", "", 10)
	if err != nil || len(p.Requests) != 1 {
		t.Fatalf("%v %+v", err, p)
	}
	if r := p.Requests[0]; r.At != base || r.Ended != base+4 || r.BytesIn != 100 || r.BytesOut != 10 || r.Proto != "TCP" {
		t.Fatalf("stored %+v", r)
	}
	l = rec.Live(0)
	if l.Apps[0].Open != 0 || l.Apps[0].Requests != 1 || l.BytesIn != 100 || l.Apps[0].Recent[0].Ended != base+4 {
		t.Fatalf("live after end %+v", l)
	}
	// The same connection again is a new request.
	rec.Tick([]Flow{f}, true)
	if l := rec.Live(1); l.Seq != 2 || len(l.Events) != 1 || l.Events[0].Seq != 2 {
		t.Fatalf("again %+v", l)
	}
}

func TestRecorderNeverRecordsLocal(t *testing.T) {
	clk := newClock(base)
	rec, s, dir := newRec(t, clk)
	var flows []Flow
	for i, r := range []string{
		"127.0.0.1:443", "[::1]:443", "192.168.1.5:443", "10.1.2.3:443", "172.16.0.1:443", "[fd00::1]:443",
		"169.254.10.1:443", "[fe80::1]:443", "224.0.0.251:5353", "[ff02::fb]:5353", "0.0.0.0:443", "[::]:443",
		"[::ffff:192.168.1.1]:443", "[::ffff:127.0.0.1]:443", "93.184.216.34:0",
		"100.64.0.1:443", "100.127.1.1:443", "240.0.0.1:443", "255.255.255.255:443", "[fc00::1]:443",
		"[::ffff:100.64.0.1]:443",
	} {
		flows = append(flows, flow(i+1, "a", r, 10))
	}
	flows = append(flows, Flow{PID: 99, AppKey: "a", App: "a", Proto: "TCP", Direction: "outgoing"})
	rec.Tick(flows, true)
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	l := rec.Live(0)
	if l.Seq != 0 || len(l.Apps) != 0 || len(l.Events) != 0 {
		t.Fatalf("live %+v", l)
	}
	if tot := s.Totals(); tot.Requests != 0 {
		t.Fatalf("totals %+v", tot)
	}
	if matches, _ := filepathGlob(dir); len(matches) != 0 {
		t.Fatalf("day files %v", matches)
	}
}

func TestRecorderBytesNeverGoDown(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	for _, n := range []uint64{100, 40, 0, 200, 150} {
		rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", n)}, true)
		clk.Add(2 * time.Second)
	}
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 200 || r.BytesOut != 20 {
		t.Fatalf("open %+v", r)
	}
	rec.Tick(nil, true)
	p, _ := s.History("a", "", 10)
	if r := p.Requests[0]; r.BytesIn != 200 || r.BytesOut != 20 {
		t.Fatalf("stored %+v", r)
	}
}

func TestRecorderHostLearnedLater(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	f := flow(1, "a", "93.184.216.34:443", 1)
	rec.Tick([]Flow{f}, true)
	if r := rec.Live(0).Events[0]; r.Host != "" {
		t.Fatalf("host %q", r.Host)
	}
	f.Host = "example.com"
	rec.Tick([]Flow{f}, true)
	l := rec.Live(0)
	if l.Apps[0].Recent[0].Host != "example.com" || l.Events[0].Host != "example.com" {
		t.Fatalf("live %+v", l)
	}
	f.Host = "" // a later tick without the name keeps it
	rec.Tick([]Flow{f}, true)
	rec.Tick(nil, true)
	p, _ := s.History("a", "", 10)
	if p.Requests[0].Host != "example.com" {
		t.Fatalf("stored %+v", p.Requests[0])
	}
}

func TestRecorderOpenLimit(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	var flows []Flow
	for i := 0; i < MaxOpen+10; i++ {
		flows = append(flows, flow(i+1, "a", fmt.Sprintf("93.184.%d.%d:443", i/250, i%250+1), 1))
	}
	rec.Tick(flows, false)
	l := rec.Live(0)
	if l.Missed != 10 || l.Apps[0].Open != MaxOpen || l.Sizes {
		t.Fatalf("missed %d open %d", l.Missed, l.Apps[0].Open)
	}
	clk.Add(2 * time.Second)
	rec.Tick(flows, false)
	if l := rec.Live(0); l.Missed != 10 {
		t.Fatalf("missed counted twice: %d", l.Missed)
	}
}

func TestLiveOrderAndRecentFive(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	// Seven requests of a, each ended before the next.
	for i := 0; i < 7; i++ {
		rec.Tick([]Flow{flow(1, "a", fmt.Sprintf("93.184.216.%d:443", i+1), 1)}, true)
		clk.Add(2 * time.Second)
	}
	// c and b begin together, later than a; one of a's stays open.
	rec.Tick([]Flow{
		flow(1, "a", "93.184.216.7:443", 1),
		flow(2, "c", "1.1.1.1:443", 1),
		flow(3, "b", "8.8.8.8:443", 1),
	}, true)
	l := rec.Live(0)
	var order []string
	for _, a := range l.Apps {
		order = append(order, a.Key)
	}
	// b and c began last, at the same time: by key. a's open request is older.
	if !reflect.DeepEqual(order, []string{"b", "c", "a"}) {
		t.Fatalf("order %v", order)
	}
	clk.Add(10 * time.Second)
	rec.Tick([]Flow{flow(2, "c", "1.1.1.1:443", 1), flow(4, "c", "9.9.9.9:443", 1)}, true)
	l = rec.Live(0)
	order = nil
	for _, a := range l.Apps {
		order = append(order, a.Key)
	}
	if !reflect.DeepEqual(order, []string{"c", "b", "a"}) {
		t.Fatalf("order %v", order)
	}
	var a LiveApp
	for _, x := range l.Apps {
		if x.Key == "a" {
			a = x
		}
	}
	if len(a.Recent) != 5 {
		t.Fatalf("recent %d", len(a.Recent))
	}
	if got := seqs(a.Recent); !reflect.DeepEqual(got, []uint64{7, 6, 5, 4, 3}) {
		t.Fatalf("recent seqs %v", got)
	}
	// The ring is filled from the store when a recorder starts.
	rec.Close()
	rec2 := NewRecorder(rec.s, RecorderOptions{Now: clk.Now, Epoch: "e2"})
	l = rec2.Live(0)
	for _, x := range l.Apps {
		if x.Key == "a" && !reflect.DeepEqual(seqs(x.Recent), []uint64{7, 6, 5, 4, 3}) {
			t.Fatalf("recent after restart %v", seqs(x.Recent))
		}
	}
	if l.Seq != 10 || l.Epoch != "e2" {
		t.Fatalf("seq %d epoch %q", l.Seq, l.Epoch)
	}
}

func TestLiveEventsAfterSeq(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	for i := 0; i < 3; i++ {
		rec.Tick([]Flow{flow(i+1, "a", "93.184.216.34:443", 1)}, true)
		clk.Add(2 * time.Second)
	}
	if got := seqs(rec.Live(0).Events); !reflect.DeepEqual(got, []uint64{1, 2, 3}) {
		t.Fatalf("events %v", got)
	}
	if got := seqs(rec.Live(2).Events); !reflect.DeepEqual(got, []uint64{3}) {
		t.Fatalf("events after 2: %v", got)
	}
	if got := rec.Live(3).Events; len(got) != 0 {
		t.Fatalf("events after 3: %v", got)
	}
	var flows []Flow
	for i := 0; i < 600; i++ {
		flows = append(flows, flow(100+i, "a", "93.184.216.34:443", 1))
	}
	rec.Tick(flows, true)
	ev := rec.Live(0).Events
	if len(ev) != MaxEvents || ev[0].Seq != 104 || ev[len(ev)-1].Seq != 603 {
		t.Fatalf("events %d from %d to %d", len(ev), ev[0].Seq, ev[len(ev)-1].Seq)
	}
}

func TestLiveOlderEpoch(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 1), flow(2, "a", "1.1.1.1:443", 1)}, true)
	l := rec.Live(9999)
	if l.Seq != 2 || len(l.Events) != 2 || l.Epoch != "e1" {
		t.Fatalf("live %+v", l)
	}
}

func TestRecorderCloseFlushes(t *testing.T) {
	clk := newClock(base)
	rec, s, dir := newRec(t, clk)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 100)}, true)
	clk.Add(61 * time.Second)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 300)}, true)
	// Counted and written while open: a crash now keeps these bytes.
	crash := openStore(t, dir, Options{Now: clk.Now})
	if tot := crash.Totals(); tot.BytesIn != 300 || tot.BytesOut != 30 || tot.Requests != 0 {
		t.Fatalf("after a minute %+v", tot)
	}
	crash.Close()
	clk.Add(2 * time.Second)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 500)}, true)
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	rec.Tick([]Flow{flow(2, "a", "1.1.1.1:443", 1)}, true) // ignored after Close
	if tot := s.Totals(); tot.BytesIn != 500 || tot.Requests != 1 {
		t.Fatalf("live store %+v", tot)
	}
	s2 := openStore(t, dir, Options{Now: clk.Now})
	if tot := s2.Totals(); tot.BytesIn != 500 || tot.BytesOut != 50 || tot.Requests != 1 {
		t.Fatalf("after Close %+v", tot)
	}
	p, err := s2.History("a", "", 10)
	if err != nil || len(p.Requests) != 1 || p.Requests[0].Ended != base+63 || p.Requests[0].BytesIn != 500 {
		t.Fatalf("%v %+v", err, p)
	}
}

func filepathGlob(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(dir, "*.jsonl"))
}

func TestTotalsDoNotDropWhenAnEndedRequestCannotBeWritten(t *testing.T) {
	clk := newClock(base)
	rec, s, dir := newRec(t, clk)
	f := flow(1, "a", "93.184.216.34:443", 100)
	rec.Tick([]Flow{f}, true)
	clk.Add(countEvery)
	rec.Tick([]Flow{f}, true) // counts the open bytes ahead
	if tt := s.Totals(); tt.BytesIn != 100 || tt.Requests != 0 {
		t.Fatalf("ahead %+v", tt)
	}
	if err := os.Mkdir(filepath.Join(dir, dayName(base)), 0o700); err != nil {
		t.Fatal(err)
	}
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	if rec.Failed() != 1 {
		t.Fatalf("failed %d", rec.Failed())
	}
	tt := s.Totals()
	if tt.BytesIn != 100 || tt.BytesOut != 10 || tt.Requests != 1 {
		t.Fatalf("totals dropped %+v", tt)
	}
}

func TestClearRecordsAnOpenConnectionFromTheClearOn(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 100)}, true)
	clk.Add(10 * time.Second)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 150)}, true)
	clk.Add(5 * time.Second)
	clearAt := clk.Now().Unix()
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	if tt := s.Totals(); tt.Requests != 0 || tt.BytesIn != 0 {
		t.Fatalf("totals after clear %+v", tt)
	}
	clk.Add(5 * time.Second)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 180)}, true)
	l := rec.Live(0)
	if len(l.Apps) != 1 || l.Apps[0].Open != 1 || l.BytesIn != 30 {
		t.Fatalf("live %+v", l)
	}
	if r := l.Apps[0].Recent[0]; r.At != clearAt || r.BytesIn != 30 || r.BytesOut != 3 {
		t.Fatalf("request %+v", r)
	}
	clk.Add(5 * time.Second)
	rec.Tick(nil, true)
	p, err := s.History("a", "", 10)
	if err != nil || len(p.Requests) != 1 {
		t.Fatalf("%v %+v", err, p)
	}
	if r := p.Requests[0]; r.At != clearAt || r.BytesIn != 30 || r.BytesOut != 3 {
		t.Fatalf("stored %+v", r)
	}
}

func TestClearBaselineIsDroppedForANewSocketOnTheSameKey(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 500)}, true)
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	clk.Add(5 * time.Second)
	now := clk.Now().Unix()
	// The counters are below the baseline: a new socket on the same key.
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 20)}, true)
	l := rec.Live(0)
	if r := l.Apps[0].Recent[0]; r.BytesIn != 20 || r.At != now {
		t.Fatalf("request %+v", r)
	}
	// The baseline is gone: later counters are not reduced.
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 700)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 700 {
		t.Fatalf("request %+v", r)
	}
}

func TestASocketSharedAfterAForkIsOneRequest(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	f1 := flow(1, "a", "93.184.216.34:443", 100)
	f2 := flow(2, "a", "93.184.216.34:443", 100)
	f2.Local = f1.Local
	rec.Tick([]Flow{f2, f1}, true)
	l := rec.Live(0)
	if l.Seq != 1 || l.Apps[0].Open != 1 || l.BytesIn != 100 {
		t.Fatalf("live %+v", l)
	}
	// The process that holds the request keeps it, even with a higher pid.
	rec2, _, _ := newRec(t, newClock(base))
	rec2.Tick([]Flow{f2}, true)
	rec2.Tick([]Flow{f1, f2}, true)
	if l := rec2.Live(0); l.Seq != 1 || l.Apps[0].Open != 1 || l.BytesIn != 100 {
		t.Fatalf("live %+v", l)
	}
	if _, ok := rec2.open[flowKey{pid: 2, proto: "TCP", local: f1.Local, remote: f1.Remote}]; !ok {
		t.Fatal("the holder lost its request")
	}
}

func TestASharedSocketGoesOnWhenItsFirstProcessEnds(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	f1 := flow(1, "a", "93.184.216.34:443", 100)
	f2 := flow(2, "a", "93.184.216.34:443", 100)
	f2.Local = f1.Local
	rec.Tick([]Flow{f1, f2}, true)
	clk.Add(2 * time.Second)
	f2.BytesIn = 130
	rec.Tick([]Flow{f2}, true)
	l := rec.Live(0)
	if l.Seq != 1 || l.Apps[0].Open != 1 || l.BytesIn != 130 || s.Totals().Requests != 0 {
		t.Fatalf("live %+v", l)
	}
	if r := l.Apps[0].Recent[0]; r.Ended != 0 || r.At != base {
		t.Fatalf("request %+v", r)
	}
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	if tt := s.Totals(); tt.Requests != 1 || tt.BytesIn != 130 {
		t.Fatalf("totals %+v", tt)
	}
}

func TestTwoClearsOnOneOpenConnectionCountOnlyAfterTheLast(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	const remote = "93.184.216.34:443"
	rec.Tick([]Flow{flow(1, "a", remote, 100)}, true)
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 150)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 50 || r.BytesOut != 5 {
		t.Fatalf("after the first clear %+v", r)
	}
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 160)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 10 || r.BytesOut != 1 {
		t.Fatalf("after the second clear %+v", r)
	}
}

func TestThreeClearsInARow(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	const remote = "93.184.216.34:443"
	rec.Tick([]Flow{flow(1, "a", remote, 100)}, true)
	for i := 0; i < 3; i++ {
		if err := rec.Clear(); err != nil {
			t.Fatal(err)
		}
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 130)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 30 || r.BytesOut != 3 {
		t.Fatalf("request %+v", r)
	}
	for i := 0; i < 2; i++ {
		if err := rec.Clear(); err != nil {
			t.Fatal(err)
		}
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 140)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 10 || r.BytesOut != 1 {
		t.Fatalf("request %+v", r)
	}
}

func TestAfterAClearAForkedChildKeepsTheSocketsBaseline(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	const remote = "93.184.216.34:443"
	parent := flow(1, "a", remote, 100)
	child := flow(2, "a", remote, 100)
	child.Local = parent.Local
	rec.Tick([]Flow{parent, child}, true)
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	// The parent has exited. Only the child holds the socket.
	clk.Add(time.Second)
	child.BytesIn, child.BytesOut = 130, 13
	rec.Tick([]Flow{child}, true)
	l := rec.Live(0)
	if len(l.Apps) != 1 || l.Apps[0].Open != 1 {
		t.Fatalf("live %+v", l)
	}
	if r := l.Apps[0].Recent[0]; r.BytesIn != 30 || r.BytesOut != 3 {
		t.Fatalf("request %+v", r)
	}
}

func TestABaselineIsDroppedWhenTheSocketIsGone(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	const remote = "93.184.216.34:443"
	rec.Tick([]Flow{flow(1, "a", remote, 100)}, true)
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	// One tick without the socket: its baseline goes.
	clk.Add(time.Second)
	rec.Tick(nil, true)
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 130)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 130 {
		t.Fatalf("request %+v", r)
	}
	// A new socket whose counters went below the baseline also drops it.
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 20)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 20 {
		t.Fatalf("request %+v", r)
	}
	clk.Add(time.Second)
	rec.Tick([]Flow{flow(1, "a", remote, 60)}, true)
	if r := rec.Live(0).Apps[0].Recent[0]; r.BytesIn != 60 {
		t.Fatalf("request %+v", r)
	}
}

// A helper that starts after the person switched recording on does not know
// what an open connection carried while it was off: it counts from then on.
func TestAfterAStartAnOpenConnectionIsRecordedFromThenOn(t *testing.T) {
	// The time of the switch is that of its file, so the clock starts after now.
	clk := newClock(time.Now().Unix() + 3600)
	rec, s, _ := newRec(t, clk)
	for _, on := range []bool{false, true} {
		if err := rec.SetRecord(on); err != nil {
			t.Fatal(err)
		}
		clk.Add(time.Second)
	}
	clk.Add(time.Minute)
	started := clk.Now().Unix()
	rec = NewRecorder(s, RecorderOptions{Now: clk.Now, Epoch: "e2"})
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 100)}, true)
	rec.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 130)}, true)
	l := rec.Live(0)
	if len(l.Apps) != 1 || l.BytesIn != 30 || l.Apps[0].Recent[0].At != started {
		t.Fatalf("live %+v", l)
	}
}
