package vitals

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/memory"
)

type fake struct {
	now      time.Time
	cpu      CPUTicks
	net      []IfCounter
	trash    fsx.Usage
	trashErr error
	trashN   int
	batt     BatteryReading
	free     int64
	purgeN   int
}

func (f *fake) reader() *Reader {
	return &Reader{sys: Sys{
		Memory: func() (memory.Stats, error) {
			return memory.Stats{Installed: 16 << 30, Used: 8 << 30, App: 4 << 30, Wired: 2 << 30,
				Compressed: 2 << 30, Cached: 3 << 30, Free: 1 << 30, SwapUsed: 5, Pressure: "normal"}, nil
		},
		Disk: func(string) (int64, int64, error) { return 1000, f.free, nil },
		Purgeable: func(string) (int64, error) {
			f.purgeN++
			return f.free + 100, nil
		},
		CPU:     func() (CPUTicks, error) { return f.cpu, nil },
		Boot:    func() (time.Time, error) { return f.now.Add(-90 * time.Second), nil },
		Battery: func() (BatteryReading, error) { return f.batt, nil },
		Net:     func() ([]IfCounter, error) { return f.net, nil },
		Trash: func(context.Context, string) (fsx.Usage, error) {
			f.trashN++
			return f.trash, f.trashErr
		},
		Now: func() time.Time { return f.now },
	}}
}

var opts = Options{Home: "/Users/x", Trash: true}

func TestFirstReadingHasNulls(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0), free: 400, cpu: CPUTicks{10, 100}, net: []IfCounter{{"en0", 10, 20}}}
	got, err := f.reader().Read(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if got.CPU.Percent != nil || got.Network.InBPS != nil || got.Network.OutBPS != nil {
		t.Fatalf("first reading must have null cpu and network: %+v", got)
	}
	if got.CPU.UptimeSeconds != 90 || got.Disk.Total != 1000 || got.Memory.Swap != 5 {
		t.Fatalf("bad figures: %+v", got)
	}
}

func TestSecondReadingFigures(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0), cpu: CPUTicks{10, 100}, net: []IfCounter{{"en0", 1000, 2000}, {"en1", 0, 0}}}
	r := f.reader()
	r.Read(context.Background(), opts)
	f.now = f.now.Add(2 * time.Second)
	f.cpu = CPUTicks{40, 200}
	f.net = []IfCounter{{"en0", 5000, 2400}, {"en1", 100, 0}, {"utun0", 99999, 99999}}
	got, _ := r.Read(context.Background(), opts)
	if got.CPU.Percent == nil || *got.CPU.Percent != 30 {
		t.Fatalf("cpu percent: %v", got.CPU.Percent)
	}
	if got.Network.InBPS == nil || *got.Network.InBPS != 2050 || *got.Network.OutBPS != 200 {
		t.Fatalf("network: %v %v", *got.Network.InBPS, *got.Network.OutBPS)
	}
}

func TestCounterWrapIsZero(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0), net: []IfCounter{{"en0", 5000, 5000}, {"en1", 100, 100}}}
	r := f.reader()
	r.Read(context.Background(), opts)
	f.now = f.now.Add(time.Second)
	f.net = []IfCounter{{"en0", 10, 4000}, {"en1", 300, 100}}
	got, _ := r.Read(context.Background(), opts)
	if *got.Network.InBPS != 200 || *got.Network.OutBPS != 0 {
		t.Fatalf("wrap: %d %d", *got.Network.InBPS, *got.Network.OutBPS)
	}
}

func TestTrashOncePerMinute(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0), trash: fsx.Usage{OnDisk: 77}}
	r := f.reader()
	ctx := context.Background()
	got, _ := r.Read(ctx, Options{Home: "/Users/x"})
	if got.Trash != nil || f.trashN != 0 {
		t.Fatal("trash measured though not asked")
	}
	got, _ = r.Read(ctx, opts)
	if got.Trash == nil || got.Trash.Bytes != 77 || got.Trash.State != TrashOK || f.trashN != 1 {
		t.Fatalf("first: %+v n=%d", got.Trash, f.trashN)
	}
	f.now = f.now.Add(59 * time.Second)
	f.trash.OnDisk = 88
	got, _ = r.Read(ctx, opts)
	if f.trashN != 1 || got.Trash.Bytes != 77 {
		t.Fatalf("remeasured too early: n=%d %+v", f.trashN, got.Trash)
	}
	got, _ = r.Read(ctx, Options{Home: "/Users/x"})
	if f.trashN != 1 || got.Trash == nil || got.Trash.Bytes != 77 {
		t.Fatal("cached value must come back without a measure")
	}
	f.now = f.now.Add(2 * time.Second)
	got, _ = r.Read(ctx, opts)
	if f.trashN != 2 || got.Trash.Bytes != 88 {
		t.Fatalf("not remeasured: n=%d %+v", f.trashN, got.Trash)
	}
}

func TestTrashStates(t *testing.T) {
	for _, c := range []struct {
		err   error
		u     fsx.Usage
		state string
	}{
		{unix.EACCES, fsx.Usage{}, TrashNoAccess},
		{unix.EPERM, fsx.Usage{}, TrashNoAccess},
		{nil, fsx.Usage{OnDisk: 5, Partial: true}, TrashPartial},
		{nil, fsx.Usage{Refused: true}, TrashPartial},
		{errors.New("boom"), fsx.Usage{}, TrashPartial},
		{unix.ENOENT, fsx.Usage{}, TrashOK},
	} {
		f := &fake{now: time.Unix(1000, 0), trash: c.u, trashErr: c.err}
		got, err := f.reader().Read(context.Background(), opts)
		if err != nil || got.Trash.State != c.state {
			t.Errorf("%v: state %q err %v, want %q", c.err, got.Trash.State, err, c.state)
		}
	}
}

func TestPurgeableCachedHalfMinute(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0), free: 400}
	r := f.reader()
	got, _ := r.Read(context.Background(), opts)
	if got.Disk.Free != 400 || got.Disk.FreePurgeable != 500 || got.Disk.Total != 1000 {
		t.Fatalf("%+v", got.Disk)
	}
	f.now = f.now.Add(10 * time.Second)
	f.free = 300
	got, _ = r.Read(context.Background(), opts)
	if f.purgeN != 1 || got.Disk.Free != 300 || got.Disk.FreePurgeable != 400 {
		t.Fatalf("n=%d %+v", f.purgeN, got.Disk)
	}
	f.now = f.now.Add(25 * time.Second)
	r.Read(context.Background(), opts)
	if f.purgeN != 2 {
		t.Fatalf("n=%d", f.purgeN)
	}
}

func TestBatteryAbsent(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0)}
	got, _ := f.reader().Read(context.Background(), opts)
	if got.Battery.Present || got.Battery.MinutesLeft != nil {
		t.Fatalf("%+v", got.Battery)
	}
}

func TestMemoryFailureFails(t *testing.T) {
	f := &fake{now: time.Unix(1000, 0)}
	r := f.reader()
	r.sys.Memory = func() (memory.Stats, error) { return memory.Stats{}, errors.New("no") }
	if _, err := r.Read(context.Background(), opts); err == nil {
		t.Fatal("want an error")
	}
	if _, err := f.reader().Read(context.Background(), Options{Home: "rel"}); err == nil {
		t.Fatal("want an error for a relative home")
	}
}

func TestJSONNames(t *testing.T) {
	m := 42
	f := &fake{now: time.Unix(1000, 0), batt: BatteryReading{Present: true, MinutesLeft: &m}}
	got, _ := f.reader().Read(context.Background(), opts)
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, k := range []string{
		`"memory":{"installed"`, `"used"`, `"app"`, `"wired"`, `"compressed"`, `"cached"`, `"free"`, `"swap"`, `"pressure"`,
		`"disk":{"total"`, `"free_purgeable"`, `"cpu":{"percent":null`, `"uptime_seconds"`,
		`"battery":{"present":true`, `"percent"`, `"charging"`, `"on_battery"`, `"minutes_left":42`, `"condition"`,
		`"trash":{"bytes"`, `"state":"ok"`, `"measured_at"`, `"network":{"in_bps":null,"out_bps":null}`,
	} {
		if !strings.Contains(s, k) {
			t.Errorf("missing %s in %s", k, s)
		}
	}
}
