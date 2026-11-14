//go:build preentest

package serve

import (
	"context"
	"testing"

	"gitlab.com/koushamad/preen/core/scanner"
)

// stagedFake is a fake engine that also reports the stages of a scan.
type stagedFake struct {
	*fakeEngine
	stages []string
}

func (s *stagedFake) ScanStaged(ctx context.Context, m []string, emit func(scanner.Item), stage func(module, stage string)) (*scanner.Session, error) {
	for _, st := range s.stages {
		stage("applications", st)
	}
	return s.fakeEngine.scan(ctx, m, emit)
}

// Point 1: an item of an app carries the app fields; empty ones are left out,
// and an item of another module has none of them.
func TestItemEventCarriesTheAppFields(t *testing.T) {
	f := &fakeEngine{scan: func(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
		part := item(1)
		part.Module, part.Group, part.RuleID = "applications", "installed-apps", "apps.part"
		part.AppKey, part.App, part.AppName, part.Part, part.Match = "k1", "com.acme.foo", "Acme Foo", "support", "id"
		part.AppDefault = true
		shared := item(2)
		shared.Module, shared.Group, shared.RuleID = "applications", "installed-apps", "apps.part"
		shared.AppKeys, shared.App, shared.AppName, shared.Part, shared.Match = []string{"k1", "k2"}, "com.acme.dup", "A, B", "caches", "id"
		shared.Holds = "documents"
		emit(part)
		emit(shared)
		emit(item(3))
		return nil, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["applications"]}`)
	var bodies []map[string]any
	for _, e := range c.until("scan_done") {
		if e.str("type") == "item" {
			bodies = append(bodies, e["item"].(map[string]any))
		}
	}
	if len(bodies) != 3 {
		t.Fatalf("%d items", len(bodies))
	}
	p := bodies[0]
	if p["app_key"] != "k1" || p["app"] != "com.acme.foo" || p["app_name"] != "Acme Foo" || p["part"] != "support" ||
		p["match"] != "id" || p["app_default"] != true {
		t.Errorf("part: %v", p)
	}
	for _, k := range []string{"app_keys", "holds"} {
		if _, ok := p[k]; ok {
			t.Errorf("part has an empty %s: %v", k, p)
		}
	}
	s := bodies[1]
	keys, _ := s["app_keys"].([]any)
	if len(keys) != 2 || keys[0] != "k1" || keys[1] != "k2" || s["holds"] != "documents" {
		t.Errorf("shared: %v", s)
	}
	for _, k := range []string{"app_key", "app_default"} {
		if _, ok := s[k]; ok {
			t.Errorf("shared part has %s: %v", k, s)
		}
	}
	for _, k := range []string{"app_key", "app_keys", "app", "app_name", "part", "match", "holds", "app_default"} {
		if _, ok := bodies[2][k]; ok {
			t.Errorf("an item of another module has %s: %v", k, bodies[2])
		}
	}
	c.finish()
}

// Point 6: the stages of a scan are sent as progress events with a stage field,
// in order; a progress event that only counts has none.
func TestScanSendsTheStagesAsProgress(t *testing.T) {
	f := &stagedFake{fakeEngine: &fakeEngine{scan: func(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
		emit(item(1))
		return nil, nil
	}}, stages: []string{scanner.StageAppIndex, scanner.StageMatching, scanner.StageMeasuring}}
	srv := testServer(f.fakeEngine)
	srv.eng = f
	c := start(t, srv)
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["applications"]}`)
	var stages []string
	for _, e := range c.until("scan_done") {
		if e.str("type") != "progress" {
			continue
		}
		if st := e.str("stage"); st != "" {
			stages = append(stages, st)
		} else if _, ok := e["stage"]; ok {
			t.Errorf("an empty stage is sent: %v", e)
		}
		if _, ok := e["items"]; !ok {
			t.Errorf("a stage event lacks the counts: %v", e)
		}
	}
	want := []string{scanner.StageAppIndex, scanner.StageMatching, scanner.StageMeasuring}
	if len(stages) != 3 || stages[0] != want[0] || stages[1] != want[1] || stages[2] != want[2] {
		t.Errorf("stages %v, want %v", stages, want)
	}
	c.finish()
}
