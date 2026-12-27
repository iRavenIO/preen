//go:build preentest

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/protect/ignore"
)

const monitorHello = `{"op":"monitor_hello","protocol":1,"build":"200"}`

func monitorReq(t *testing.T, floor uint64) string {
	t.Helper()
	req, err := helper.MonitorRequirement(fakeTeam, floor)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func (r *rig) dialMonitor(floor uint64) *helper.Client {
	r.t.Helper()
	req := monitorReq(r.t, floor)
	return r.dialServed(helper.MonitorServiceName, helper.PeerSpec{UID: 0, Meets: req})
}

func ask(t *testing.T, c *helper.Client, raw string) map[string]any {
	t.Helper()
	b, _, err := c.Call([]byte(raw))
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRunServesTheMonitorBesideTheApp(t *testing.T) {
	r := newRig(t, "00000100")
	r.start(context.Background())
	app := r.dial(100)
	mon := r.dialMonitor(100)
	if h := hello(t, app); fmt.Sprint(h["capabilities"]) != "[protect monitor]" {
		t.Errorf("hello %v", h)
	}
	if m := ask(t, mon, monitorHello); m["type"] != "monitor_hello" {
		t.Fatalf("%v", m)
	}
	if m := ask(t, app, `{"op":"monitor_status"}`); m["connected"] != true || m["build"] != "200" {
		t.Errorf("status %v", m)
	}

	// Security negative: each program is dropped on the service of the other.
	appReq, err := helper.AppRequirement(fakeTeam, 100)
	if err != nil {
		t.Fatal(err)
	}
	for service, meets := range map[string]string{helper.MonitorServiceName: appReq, helper.ServiceName: monitorReq(t, 100)} {
		c, err := helper.Dial(service, helper.PeerSpec{UID: 0, Meets: meets})
		if err != nil {
			t.Fatal(err)
		}
		if b, _, err := c.Call([]byte(`{"op":"hello"}`)); !errors.Is(err, helper.ErrDropped) {
			t.Errorf("%s let the other program in: %s %v", service, b, err)
		}
	}
	if m := ask(t, mon, `{"op":"exit"}`); m["type"] != "error" {
		t.Errorf("exit over the monitor service: %v", m)
	}
	if m := ask(t, app, monitorHello); m["type"] != "error" {
		t.Errorf("monitor_hello over the app service: %v", m)
	}

	mon.Close()
	if m := ask(t, app, `{"op":"monitor_status"}`); m["connected"] != false {
		t.Errorf("status after the monitor left: %v", m)
	}
	r.exit(app)
}

func TestRunStaysWhileOnlyAMonitorIsConnected(t *testing.T) {
	r := newRig(t, "00000100")
	r.start(context.Background())
	mon := r.dialMonitor(100)
	ask(t, mon, monitorHello)
	r.clk.add(time.Hour)
	select {
	case err := <-r.result:
		t.Fatalf("the helper idled out with a monitor connected: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	mon.Close()
	r.clk.add(time.Hour)
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
}

// deadListener ends at once, as one the system would not start.
type deadListener struct{}

func (deadListener) Serve(context.Context) error { return errors.New("could not start") }

func TestRunServesTheAppWhenTheMonitorServiceFails(t *testing.T) {
	cases := map[string]struct {
		edit func(*rig)
		caps string
	}{
		"listener": {func(r *rig) {
			listen := r.d.listen
			r.d.listen = func(c helper.ListenConfig) (helper.Listener, error) {
				if c.Service == helper.MonitorServiceName {
					return nil, errors.New("no listener")
				}
				return listen(c)
			}
		}, "[protect]"},
		"requirement": {func(r *rig) {
			r.d.checkReq = func(req string) error {
				if strings.Contains(req, helper.MonitorBundleID) {
					return errors.New("status -67050")
				}
				return nil
			}
		}, "[protect]"},
		// The listener was made and ends early: the app goes on being served.
		"ends early": {func(r *rig) {
			listen := r.d.listen
			r.d.listen = func(c helper.ListenConfig) (helper.Listener, error) {
				if c.Service == helper.MonitorServiceName {
					return deadListener{}, nil
				}
				return listen(c)
			}
		}, "[protect monitor]"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "00000100")
			c.edit(r)
			r.start(context.Background())
			app := r.dial(100)
			if h := hello(t, app); fmt.Sprint(h["capabilities"]) != c.caps {
				t.Errorf("hello %v", h)
			}
			if _, err := helper.Dial(helper.MonitorServiceName, helper.PeerSpec{Meets: monitorReq(t, 100)}); err == nil {
				t.Error("the monitor service is served")
			}
			r.exit(app)
		})
	}
}

func TestRunOlderBuildServesNoMonitor(t *testing.T) {
	r := newRig(t, "00000100")
	if _, err := helper.ApplyFloor(r.dir, 500); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	app := r.dial(500)
	if h := hello(t, app); fmt.Sprint(h["capabilities"]) != "[protect]" {
		t.Errorf("hello %v", h)
	}
	if _, err := helper.Dial(helper.MonitorServiceName, helper.PeerSpec{Meets: monitorReq(t, 500)}); err == nil {
		t.Error("an older build serves the monitor")
	}
	// An older build acts on nothing, the exit op included.
	app.Close()
	cancel()
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	if r.listened != 1 {
		t.Errorf("%d listeners", r.listened)
	}
}

// Root's keep list is in the home above the log folder, links resolved.
func TestMonitorKeepListOfRoot(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, link := filepath.Join(dir, "home"), filepath.Join(dir, "link")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	const logs = "/Library/Application Support/preen"
	list := keepList(link + logs)
	if list == nil {
		t.Fatal("no list")
	}
	if err := list.Add(ignore.Entry{SHA256: strings.Repeat("a", 64), Path: "/x/y"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "Library/Application Support/Preen", ignore.FileName)); err != nil {
		t.Error(err)
	}
	for _, logDir := range []string{"", home, logs, filepath.Join(dir, "gone") + logs} {
		if l := keepList(logDir); l != nil {
			t.Errorf("%q: %v", logDir, l)
		}
	}
}
