//go:build preentest

package engine

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

func ownerQuitSetup(t *testing.T, apps map[string]string) (*Engine, *scanner.Session) {
	t.Helper()
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/f"), "x")
	r1 := SetRunningForTest(map[string]string{"com.example.tool": "Tool"})
	t.Cleanup(r1)
	r2 := SetOwnerAppsForTest(apps)
	t.Cleanup(r2)
	e, err := New(Options{RecordsDir: filepath.Join(t.TempDir(), "r")})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return e, sess
}

func ownerQuitPlan(t *testing.T, e *Engine, sess *scanner.Session, quit []string) *plan.Plan {
	t.Helper()
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids, QuitOwners: quit})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanQuitOwnersAccepted(t *testing.T) {
	e, sess := ownerQuitSetup(t, map[string]string{"com.example.tool": "/Applications/Tool.app"})
	p := ownerQuitPlan(t, e, sess, []string{"com.example.tool"})
	if len(p.Accepted) != 1 || len(p.Rejected) != 0 || len(p.OwnerQuits) != 1 {
		t.Fatalf("accepted %d rejected %+v quits %+v", len(p.Accepted), p.Rejected, p.OwnerQuits)
	}
	q := p.OwnerQuits[0]
	if q.Name != "Tool" || q.BundlePath != "/Applications/Tool.app" || q.Items != 1 {
		t.Errorf("%+v", q)
	}
}

func TestPlanQuitOwnersBackgroundRefused(t *testing.T) {
	e, sess := ownerQuitSetup(t, nil)
	p := ownerQuitPlan(t, e, sess, []string{"com.example.tool"})
	if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonOwnerRunning {
		t.Fatalf("%+v", p)
	}
}

func TestScanMarksOwnerQuittable(t *testing.T) {
	_, sess := ownerQuitSetup(t, map[string]string{"com.example.tool": "/Applications/Tool.app"})
	it := sess.Items()[0]
	if it.Blocked != scanner.BlockedOwnerRunning || it.BlockedOwner != "com.example.tool" || !it.OwnerQuittable {
		t.Errorf("%+v", it)
	}
}

func TestOverviewPlanQuitOwners(t *testing.T) {
	t.Cleanup(SetRunningForTest(map[string]string{"com.example.tool": "Tool"}))
	t.Cleanup(SetOwnerAppsForTest(map[string]string{"com.example.tool": "/Applications/Tool.app"}))
	o := newOvEnv(t, func(s *seams) {
		s.scanOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
		s.planOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
		s.execOwners = func(o []string) (bool, string, error) { return hookCheck().Running(o) }
	})
	put(t, filepath.Join(o.home, "Library/Caches/com.example.tool/f"), "x")
	res, err := o.e.Overview(context.Background(), OverviewOptions{}, OverviewHooks{})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, it := range res.Session.Items() {
		if it.BlockedOwner == "com.example.tool" {
			id = it.ID
		}
	}
	if id == "" {
		t.Fatal("the overview found no item of the owner")
	}
	without, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if len(without.Storage.Accepted) != 0 || len(without.Storage.Rejected) != 1 || without.Storage.Rejected[0].Reason != plan.ReasonOwnerRunning {
		t.Fatalf("without quit_owners: %+v", without.Storage)
	}
	with, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{id}, QuitOwners: []string{"com.example.tool"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(with.Storage.Accepted) != 1 || len(with.Storage.OwnerQuits) != 1 || with.Storage.OwnerQuits[0].Items != 1 {
		t.Fatalf("with quit_owners: %+v", with.Storage)
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{id}, QuitOwners: []string{"com.nobody"}}); !errors.Is(err, plan.ErrQuitOwnerUnknown) {
		t.Errorf("unknown owner: %v", err)
	}
}
