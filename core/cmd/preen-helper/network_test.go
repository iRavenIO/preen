//go:build preentest

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/netview"
)

func (r *rig) withRules(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	file, fwDir := filepath.Join(dir, "firewall.json"), filepath.Join(dir, "firewall")
	if err := firewall.Save(file, firewall.State{Version: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	r.d.firewall = func(nr nameReader) fwService {
		s := newFirewall(nr, &pfStandIn{}, file, fwDir, filepath.Join(fwDir, "learned.json"), "00000100")
		s.Keep = nil
		return s
	}
}

func TestRunServesTheNetworkFilter(t *testing.T) {
	r := newRig(t, "00000100")
	r.withRules(t)
	r.start(context.Background())
	app := r.dial(100)
	req, err := helper.NetworkRequirement(fakeTeam, 100)
	if err != nil {
		t.Fatal(err)
	}
	c := r.dialServed(helper.NetworkServiceName, helper.PeerSpec{UID: 0, Meets: req})
	call := c.Go([]byte(`{"op":"filter_hello","protocol":1,"build":"1"}`))
	call.Wait()
	if m := ask(t, app, `{"op":"fw_list"}`); m["filter"] == nil || m["filter"].(map[string]any)["connected"] != true {
		t.Errorf("fw_list %v", m)
	}
	// Security negative: the monitor's program is not let in here.
	other, err := helper.Dial(helper.NetworkServiceName, helper.PeerSpec{UID: 0, Meets: monitorReq(t, 100)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.Call([]byte(`{"op":"filter_hello","protocol":1,"build":"1"}`)); !errors.Is(err, helper.ErrDropped) {
		t.Errorf("the monitor on the filter's service: %v", err)
	}
	c.Close()
	r.exit(app)
}

func TestRunServesTheAppWhenTheNetworkServiceFails(t *testing.T) {
	r := newRig(t, "00000100")
	r.withRules(t)
	r.d.checkReq = func(req string) error {
		if strings.Contains(req, helper.FilterBundleID) {
			return errors.New("status -67050")
		}
		return nil
	}
	r.start(context.Background())
	app := r.dial(100)
	if m := ask(t, app, `{"op":"fw_list"}`); m["filter"] != nil {
		t.Errorf("fw_list %v", m)
	}
	if _, err := helper.Dial(helper.NetworkServiceName, helper.PeerSpec{}); err == nil {
		t.Error("the filter's service is served")
	}
	r.exit(app)
}

// The records of the filter reach the history that the app reads.
func TestRunRecordsWhatTheFilterTells(t *testing.T) {
	r := newRig(t, "00000100")
	r.withRules(t)
	dir := filepath.Join(t.TempDir(), "nethist")
	r.d.history = func(helper.NameSource) (*helper.History, error) {
		return helper.OpenHistory(dir, helper.HistorySource{
			Flows: func(context.Context) ([]netview.FlowRow, error) { return nil, nil },
		})
	}
	r.start(context.Background())
	app := r.dial(100)
	req, err := helper.NetworkRequirement(fakeTeam, 100)
	if err != nil {
		t.Fatal(err)
	}
	c := r.dialServed(helper.NetworkServiceName, helper.PeerSpec{UID: 0, Meets: req})
	for _, raw := range []string{
		`{"op":"filter_hello","protocol":1,"build":"1"}`,
		`{"op":"filter_state","state":"on","rules":0}`,
	} {
		c.Go([]byte(raw)).Wait()
	}
	// The history's first time without a filter ends in the next second: the
	// record is of a later one.
	now := time.Now().Unix() + 1
	for limit := time.Now().Add(10 * time.Second); time.Now().Unix() < now; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal("the clock does not move")
		}
	}
	c.Go(fmt.Appendf(nil, `{"op":"filter_records","batch":1,"dropped":0,"records":[{"name":"Mail","bundle_id":"com.apple.mail",`+
		`"address":"8.8.8.8","port":993,"proto":"tcp","direction":"out","bytes_in":5,"bytes_out":6,"blocked":false,"time":%d}]}`, now)).Wait()
	m := ask(t, app, `{"op":"net_history","app":"com.apple.mail","before":"","limit":10}`)
	if got, _ := m["requests"].([]any); len(got) != 1 {
		t.Errorf("net_history %v", m)
	}
	c.Close()
	r.exit(app)
}
