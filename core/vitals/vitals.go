// Package vitals reads the figures of the menu bar panel: memory, disk, CPU,
// battery, Trash size and network speed. It only reads, needs no special
// rights and changes nothing on the Mac.
package vitals

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
)

// Trash states.
const (
	TrashOK       = "ok"
	TrashNoAccess = "no-access"
	TrashPartial  = "partial"
)

// trashEvery is the shortest time between two measures of the Trash.
const trashEvery = time.Minute

// purgeEvery is the shortest time between two reads of the purgeable figure.
// The volume query behind it costs about 10 ms, far over the budget of one
// answer; the extra space it finds changes slowly.
const purgeEvery = 30 * time.Second

type MemoryReading struct {
	Installed  uint64 `json:"installed"`
	Used       uint64 `json:"used"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Free       uint64 `json:"free"`
	Swap       uint64 `json:"swap"`
	Pressure   string `json:"pressure"`
}

type DiskReading struct {
	Total         int64 `json:"total"`
	Free          int64 `json:"free"`
	FreePurgeable int64 `json:"free_purgeable"`
}

type CPUReading struct {
	// Percent is nil on the first reading: a percentage needs two readings.
	Percent       *float64 `json:"percent"`
	UptimeSeconds int64    `json:"uptime_seconds"`
}

type BatteryReading struct {
	Present   bool `json:"present"`
	Percent   int  `json:"percent"`
	Charging  bool `json:"charging"`
	OnBattery bool `json:"on_battery"`
	// MinutesLeft is the time until empty on battery, until full while
	// charging. It is nil while macOS still works it out.
	MinutesLeft *int `json:"minutes_left"`
}

type TrashReading struct {
	Bytes      int64     `json:"bytes"`
	State      string    `json:"state"`
	MeasuredAt time.Time `json:"measured_at"`
}

type NetworkReading struct {
	// InBPS and OutBPS are nil on the first reading.
	InBPS  *uint64 `json:"in_bps"`
	OutBPS *uint64 `json:"out_bps"`
}

// Reading is one answer of the vitals request.
type Reading struct {
	Memory  MemoryReading  `json:"memory"`
	Disk    DiskReading    `json:"disk"`
	CPU     CPUReading     `json:"cpu"`
	Battery BatteryReading `json:"battery"`
	// Trash is nil until the Trash was measured once.
	Trash   *TrashReading  `json:"trash"`
	Network NetworkReading `json:"network"`
}

// Options says what one reading does.
type Options struct {
	// Home is the home folder: the disk is the volume that holds it and the
	// Trash is Home/.Trash.
	Home string
	// Trash asks for the Trash size. It is measured at most once a minute;
	// in between the last value is returned. Without it the last value, if
	// any, is returned and nothing is measured.
	Trash bool
}

// CPUTicks are the cumulative CPU ticks of the host.
type CPUTicks struct{ Busy, Total uint64 }

// IfCounter is the byte counters of one network interface.
type IfCounter struct {
	Name    string
	In, Out uint64
}

// Sys is every system call of the package, so that tests feed fixed values.
type Sys struct {
	Memory func() (memory.Stats, error)
	// Disk is the cheap statfs: volume total and free bytes.
	Disk func(path string) (total, free int64, err error)
	// Purgeable is the slow volume query (about 10 ms): free bytes with
	// purgeable space. The reader asks for it at most every purgeEvery.
	Purgeable func(path string) (freePurgeable int64, err error)
	CPU       func() (CPUTicks, error)
	Boot      func() (time.Time, error)
	Battery   func() (BatteryReading, error)
	Net       func() ([]IfCounter, error)
	Trash     func(ctx context.Context, path string) (fsx.Usage, error)
	Now       func() time.Time
}

// Reader keeps the last CPU ticks and network counters. Several callers may
// use it; one reading runs at a time.
type Reader struct {
	mu  sync.Mutex
	sys Sys

	haveCPU  bool
	lastCPU  CPUTicks
	haveNet  bool
	lastNet  map[string]IfCounter
	lastNetT time.Time

	havePurge  bool
	purgeAt    time.Time
	purgeExtra int64

	trash   *TrashReading
	trashAt time.Time
}

// NewReader returns a reader that uses the real system calls.
func NewReader() *Reader { return &Reader{sys: realSys()} }

// Read takes one reading. A failed memory or disk read fails the reading;
// a failed CPU, battery or network read leaves only that part empty.
func (r *Reader) Read(ctx context.Context, opts Options) (Reading, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Reading{}, err
	}
	if opts.Home == "" || !filepath.IsAbs(opts.Home) {
		return Reading{}, errors.New("vitals: the home folder must be an absolute path")
	}
	now := r.sys.Now()
	var out Reading

	ms, err := r.sys.Memory()
	if err != nil {
		return Reading{}, err
	}
	out.Memory = MemoryReading{
		Installed: ms.Installed, Used: ms.Used, App: ms.App, Wired: ms.Wired,
		Compressed: ms.Compressed, Cached: ms.Cached, Free: ms.Free,
		Swap: ms.SwapUsed, Pressure: ms.Pressure,
	}

	total, free, err := r.sys.Disk(opts.Home)
	if err != nil {
		return Reading{}, err
	}
	if !r.havePurge || now.Sub(r.purgeAt) >= purgeEvery || now.Before(r.purgeAt) {
		if p, err := r.sys.Purgeable(opts.Home); err == nil {
			r.purgeExtra = 0
			if p > free {
				r.purgeExtra = p - free
			}
			r.havePurge, r.purgeAt = true, now
		}
	}
	out.Disk = DiskReading{Total: total, Free: free, FreePurgeable: free + r.purgeExtra}

	r.readCPU(&out)
	if b, err := r.sys.Battery(); err == nil {
		out.Battery = b
	}
	r.readNet(&out, now)
	if err := r.readTrash(ctx, &out, opts, now); err != nil {
		return Reading{}, err
	}
	return out, nil
}

func (r *Reader) readCPU(out *Reading) {
	if boot, err := r.sys.Boot(); err == nil {
		if up := r.sys.Now().Sub(boot); up > 0 {
			out.CPU.UptimeSeconds = int64(up / time.Second)
		}
	}
	t, err := r.sys.CPU()
	if err != nil {
		return
	}
	if r.haveCPU && t.Total > r.lastCPU.Total {
		dt := t.Total - r.lastCPU.Total
		var db uint64
		if t.Busy > r.lastCPU.Busy {
			db = t.Busy - r.lastCPU.Busy
		}
		if db > dt {
			db = dt
		}
		p := float64(db) * 100 / float64(dt)
		out.CPU.Percent = &p
	}
	r.lastCPU, r.haveCPU = t, true
}

// carriers are the kinds of interfaces whose bytes are also counted on the
// interface they run over: tunnels of a VPN and bridges.
var carriers = []string{"utun", "ipsec", "ppp", "gif", "stf", "bridge"}

func carried(name string) bool {
	return slices.ContainsFunc(carriers, func(p string) bool { return strings.HasPrefix(name, p) })
}

func (r *Reader) readNet(out *Reading, now time.Time) {
	list, err := r.sys.Net()
	if err != nil {
		return
	}
	cur := make(map[string]IfCounter, len(list))
	for _, c := range list {
		if !carried(c.Name) {
			cur[c.Name] = c
		}
	}
	secs := now.Sub(r.lastNetT).Seconds()
	if r.haveNet && secs > 0 {
		var in, outB uint64
		for name, c := range cur {
			prev, ok := r.lastNet[name]
			if !ok {
				continue
			}
			// A counter that went down (the interface was reset or came back) counts as 0.
			if c.In >= prev.In {
				in += c.In - prev.In
			}
			if c.Out >= prev.Out {
				outB += c.Out - prev.Out
			}
		}
		i, o := uint64(float64(in)/secs), uint64(float64(outB)/secs)
		out.Network.InBPS, out.Network.OutBPS = &i, &o
	}
	r.lastNet, r.lastNetT, r.haveNet = cur, now, true
}

func (r *Reader) readTrash(ctx context.Context, out *Reading, opts Options, now time.Time) error {
	if opts.Trash && (r.trash == nil || now.Sub(r.trashAt) >= trashEvery || now.Before(r.trashAt)) {
		u, err := r.sys.Trash(ctx, filepath.Join(opts.Home, ".Trash"))
		t := &TrashReading{MeasuredAt: now}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES):
			t.State = TrashNoAccess
		case errors.Is(err, unix.ENOENT):
			t.State = TrashOK
		case err != nil || u.Partial || u.Refused:
			t.State, t.Bytes = TrashPartial, u.OnDisk
		default:
			t.State, t.Bytes = TrashOK, u.OnDisk
		}
		r.trash, r.trashAt = t, now
	}
	if r.trash != nil {
		c := *r.trash
		out.Trash = &c
	}
	return nil
}

func parentOf(p string) string { return filepath.Dir(p) }
func baseOf(p string) string   { return filepath.Base(p) }
