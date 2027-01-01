package store

// What one tick of the watch costs on a busy day, with made-up sessions.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/speedtest"
)

func processorTime() time.Duration {
	var u unix.Rusage
	_ = unix.Getrusage(unix.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// calls gives the lines of calls of a tool with their results.
func madeCalls(session string, from, to int, at time.Time, pad string) string {
	var b strings.Builder
	stamp := at.UTC().Format("2006-01-02T15:04:05.000Z")
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, `{"type":"assistant","sessionId":%q,"cwd":"/w/p","timestamp":%q,"uuid":"u%d","message":{"id":"m%d","role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":3,"output_tokens":%d,"cache_read_input_tokens":1000},"content":[{"type":"tool_use","id":"c%d","name":"Bash","input":{"command":"go test ./p%d %s"}}]}}`+"\n",
			session, stamp, i, i, 1+i%50, i, i, pad)
		fmt.Fprintf(&b, `{"type":"user","sessionId":%q,"cwd":"/w/p","timestamp":%q,"uuid":"r%d","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c%d","is_error":false,"content":"ok"}]}}`+"\n",
			session, stamp, i, i)
	}
	return b.String()
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestTickCost(t *testing.T) {
	if testing.Short() || raceOn {
		t.Skip("writes 300 MB and measures processor time")
	}
	ctx := context.Background()
	now := time.Now()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	e := newEnv(t, Options{Cache: &SessionCache{}, Now: func() time.Time { return noon }}, agentlog.NewClaude()).on()
	const files, perFile = 33, 3031 // 100,000 calls: an action and a usage each
	dir := filepath.Join(e.o.Home, ".claude", "projects", "-w-p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pad := strings.Repeat("-run Name ", 225)
	path := func(i int) string { return filepath.Join(dir, fmt.Sprintf("s%d.jsonl", i)) }
	for i := range files {
		appendTo(t, path(i), madeCalls(fmt.Sprintf("s%d", i), i*perFile, (i+1)*perFile, noon.Add(-time.Hour), pad))
	}
	e.collect()

	token := ""
	tick := func() (parts [4]time.Duration) {
		last := processorTime()
		lap := func(i int) {
			n := processorTime()
			parts[i], last = n-last, n
		}
		e.collect()
		lap(0)
		c, err := e.Tail(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		token = c.Token
		lap(1)
		rows, err := e.Activity(ctx, time.UTC)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		lap(2)
		if _, err := e.Status(); err != nil {
			t.Fatal(err)
		}
		lap(3)
		return parts
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	first := tick()
	runtime.GC()
	runtime.ReadMemStats(&after)
	grown := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) >> 20
	t.Logf("first tick (collect, tail, activity, status): %v; kept %d MB", first, grown)
	// The sums of the day only: the memory of duplicates was made by the first
	// collection, before the measure.
	if grown >= 20 {
		t.Errorf("%d MB is kept between ticks, want under 20", grown)
	}

	var all []time.Duration
	var sum [4]time.Duration
	next := files * perFile
	for range 7 {
		appendTo(t, path(0), madeCalls("s0", next, next+10, noon.Add(-time.Minute), pad)) // 20 lines
		next += 10
		p := tick()
		for i := range p {
			sum[i] += p[i] / 7
		}
		all = append(all, p[0]+p[1]+p[2]+p[3])
	}
	slices.Sort(all)
	v, err := e.Status()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("log %d MB, tick: median %v (mean of collect, tail, activity, status: %v)", v.Bytes>>20, all[3], sum)
	if speedtest.Over(all[3], 100*time.Millisecond) {
		speedtest.Slow(t, "a tick takes %v of processor time, want under 20ms", all[3])
	}
}
