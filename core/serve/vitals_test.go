package serve

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/vitals"
)

// fakeVitals stands in for *vitals.Reader. It records every Options it gets.
type fakeVitals struct {
	mu    sync.Mutex
	calls []vitals.Options
	read  func(ctx context.Context, opts vitals.Options) (vitals.Reading, error)
}

func (f *fakeVitals) Read(ctx context.Context, opts vitals.Options) (vitals.Reading, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	f.mu.Unlock()
	if f.read != nil {
		return f.read(ctx, opts)
	}
	pct := 12.5
	r := vitals.Reading{
		Memory:  vitals.MemoryReading{Installed: 16, Used: 9, Pressure: "normal"},
		Disk:    vitals.DiskReading{Total: 1000, Free: 400, FreePurgeable: 450},
		CPU:     vitals.CPUReading{Percent: &pct, UptimeSeconds: 60},
		Battery: vitals.BatteryReading{Present: true, Percent: 80},
	}
	if opts.Trash {
		r.Trash = &vitals.TrashReading{Bytes: 77, State: vitals.TrashOK, MeasuredAt: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	}
	return r, nil
}

func (f *fakeVitals) got() []vitals.Options {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]vitals.Options(nil), f.calls...)
}

func vitalsServer(t *testing.T, f *fakeVitals) *server {
	t.Helper()
	s := testServer(&fakeEngine{store: openStore(t)})
	s.vit = f
	return s
}

func TestVitalsAnswerHasEverySection(t *testing.T) {
	c := start(t, vitalsServer(t, &fakeVitals{}))
	c.hello()
	c.send(`{"type":"vitals","request_id":"7"}`)
	e := c.next()
	if e.str("type") != "vitals" || e.str("request_id") != "7" {
		t.Fatalf("event = %v", e)
	}
	for _, k := range []string{"memory", "disk", "cpu", "battery", "network"} {
		if _, ok := e[k].(map[string]any); !ok {
			t.Errorf("section %s = %v", k, e[k])
		}
	}
	if v, ok := e["trash"]; !ok || v != nil {
		t.Errorf("trash = %v (present %v), want null", v, ok)
	}
	if d := e["disk"].(map[string]any); d["free_purgeable"] != float64(450) {
		t.Errorf("disk = %v", d)
	}
	if cpu := e["cpu"].(map[string]any); cpu["percent"] != 12.5 {
		t.Errorf("cpu = %v", cpu)
	}
	c.send(`{"type":"vitals","request_id":"8","trash":true}`)
	e = c.next()
	if tr, ok := e["trash"].(map[string]any); !ok || tr["bytes"] != float64(77) || tr["state"] != "ok" {
		t.Errorf("trash = %v", e["trash"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestVitalsPassesHomeAndTrashFlag(t *testing.T) {
	f := &fakeVitals{}
	s := vitalsServer(t, f)
	home, _ := s.home()
	c := start(t, s)
	c.hello()
	c.send(`{"type":"vitals","request_id":"a"}`)
	c.next()
	c.send(`{"type":"vitals","request_id":"b","trash":true}`)
	c.next()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	got := f.got()
	if len(got) != 2 {
		t.Fatalf("calls = %v", got)
	}
	for i, o := range got {
		if !filepath.IsAbs(o.Home) || o.Home != home {
			t.Errorf("call %d home = %q, want %q", i, o.Home, home)
		}
	}
	if got[0].Trash || !got[1].Trash {
		t.Errorf("trash flags = %v, %v", got[0].Trash, got[1].Trash)
	}
}

func TestVitalsFailureHidesTheError(t *testing.T) {
	f := &fakeVitals{read: func(context.Context, vitals.Options) (vitals.Reading, error) {
		return vitals.Reading{}, errors.New("statfs /Users/secret/Library: denied")
	}}
	c := start(t, vitalsServer(t, f))
	c.hello()
	c.send(`{"type":"vitals","request_id":"v"}`)
	e := c.expectError("v", "vitals-failed")
	if e.str("message") != "the figures could not be read" {
		t.Errorf("message = %q", e.str("message"))
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/Users/secret") {
		t.Errorf("the path reached the client: %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "/Users/secret") {
		t.Errorf("the raw error is not in the log: %q", c.errw.String())
	}
}

func TestVitalsOneReaderForTheSession(t *testing.T) {
	f := &fakeVitals{}
	s := vitalsServer(t, f)
	c := start(t, s)
	c.hello()
	c.send(`{"type":"vitals","request_id":"1"}`)
	c.send(`{"type":"vitals","request_id":"2"}`)
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		e := c.next()
		if e.str("type") != "vitals" {
			t.Fatalf("event = %v", e)
		}
		seen[e.str("request_id")] = true
	}
	if !seen["1"] || !seen["2"] {
		t.Errorf("answers = %v", seen)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if n := len(f.got()); n != 2 {
		t.Errorf("the fake was read %d times, want 2", n)
	}
	if s.vit != vitalsReader(f) {
		t.Error("the server changed its reader")
	}
}

func TestVitalsCancelled(t *testing.T) {
	started := make(chan struct{})
	f := &fakeVitals{read: func(ctx context.Context, _ vitals.Options) (vitals.Reading, error) {
		close(started)
		<-ctx.Done()
		return vitals.Reading{}, ctx.Err()
	}}
	c := start(t, vitalsServer(t, f))
	c.hello()
	c.send(`{"type":"vitals","request_id":"v"}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"v"}`)
	c.expectError("v", "cancelled")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestHelloListsVitals(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	e := c.next()
	caps, _ := e["capabilities"].([]any)
	found := false
	for _, v := range caps {
		if v == "vitals" {
			found = true
		}
	}
	if !found {
		t.Errorf("capabilities = %v", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
