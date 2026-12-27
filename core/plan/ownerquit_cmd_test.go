//go:build preentest

package plan

import (
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/plan/cmdtest"
)

func TestQuitOwnersNeedsRunningCommandUnchanged(t *testing.T) {
	e := newCmdEnv(t)
	d := e.f.Mkdir(filepath.Join(e.f.Home, "Library", "Caches", "m1"))
	it := e.put(e.f.Item(cmdtest.Run, d, "m1"))
	e.running["com.example.srv"] = true
	e.deps.OwnerApp = func(string) (OwnerApp, bool, error) {
		return OwnerApp{Name: "Srv", BundlePath: "/Applications/Srv.app"}, true, nil
	}
	e.build()
	pl, err := e.p.Make(Request{Session: "s", Items: []string{it.ID}, Confirmed: map[string]bool{it.ID: true},
		QuitOwners: []string{"com.example.srv"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 1 || len(pl.Accepted[0].QuitOwners) != 0 || len(pl.OwnerQuits) != 0 {
		t.Errorf("%+v", pl)
	}
}
