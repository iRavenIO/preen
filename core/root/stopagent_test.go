//go:build preentest

package root

import (
	"context"
	"os"
	"testing"
)

const stopLabel = "com.example.stopme"

// stopWorld is one loaded agent of /Library/LaunchAgents and its plist.
func stopWorld(t *testing.T, edit func(*StartupRow)) (w *stWorld, plist string) {
	t.Helper()
	w = newST(t)
	plist = w.agentPlist(stopLabel, programKeys("/usr/local/bin/exampled"))
	r := agentRow(stopLabel)
	r.Loaded = "yes"
	if edit != nil {
		edit(&r)
	}
	w.set(r)
	return w, plist
}

func (w *stWorld) stopAgentRow(v StartupView, label string, dry bool) StartupResult {
	w.t.Helper()
	res, err := w.k.StopAgent(context.Background(), w.p, v.ID, rowOfView(w.t, v, label).ID, dry)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

func TestStopAgentStopsAndMovesNothing(t *testing.T) {
	w, plist := stopWorld(t, nil)
	v := w.snap()
	wantResult(t, w.stopAgentRow(v, stopLabel, true), StateWould, "")
	if len(w.agents) != 0 {
		t.Fatalf("a dry run stopped: %v", w.agents)
	}
	res := w.stopAgentRow(v, stopLabel, false)
	wantResult(t, res, StateDone, "")
	if len(w.agents) != 1 || !res.Stopped || !exists(plist) || w.f.changesAny() {
		t.Fatalf("stops %v, launchctl %v, %+v", w.agents, w.f.changes(), res)
	}
}

func TestStopAgentOfAnAgentThatIsNotLoadedAsksNothing(t *testing.T) {
	w, _ := stopWorld(t, func(r *StartupRow) { r.Loaded = "no" })
	wantResult(t, w.stopAgentRow(w.snap(), stopLabel, false), StateDone, "")
	if len(w.agents) != 0 {
		t.Fatalf("%v", w.agents)
	}
}

func TestStopAgentRefuses(t *testing.T) {
	refused := func(name string, w *stWorld, v StartupView, label string) {
		t.Helper()
		if res := w.stopAgentRow(v, label, false); res.State != StateRefused || len(w.agents) != 0 {
			t.Errorf("%s: %+v %v", name, res, w.agents)
		}
	}
	w, _ := stopWorld(t, func(r *StartupRow) { r.WhyNot, r.Locks = "apple", []string{"apple"} })
	refused("a locked row", w, w.snap(), stopLabel)

	w, plist := stopWorld(t, nil)
	v := w.snap()
	w.write(plist+".new", daemonXML(stopLabel, programKeys("/usr/local/bin/other")))
	if err := os.Rename(plist+".new", plist); err != nil {
		t.Fatal(err)
	}
	refused("another plist at the path", w, v, stopLabel)

	w = newST(t)
	w.write(w.lib("LaunchDaemons", "com.a.daemon.plist"), daemonXML("com.a.daemon", programKeys("/usr/local/bin/exampled")))
	d := daemonRow("com.a.daemon")
	d.Loaded = "yes"
	w.set(d)
	refused("a daemon", w, w.snap(), "com.a.daemon")
}

func TestStopAgentSaysWhenLaunchdKeepsIt(t *testing.T) {
	w, plist := stopWorld(t, nil)
	v := w.snap()
	w.agentX = 5
	res := w.stopAgentRow(v, stopLabel, false)
	wantResult(t, res, StateFailed, ReasonStopFailed)
	if !exists(plist) {
		t.Fatal("the plist is gone")
	}
}
