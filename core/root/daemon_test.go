//go:build preentest

package root

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Mutation caught: stop-daemon accepts a label that no passing plist carries,
// or runs a different command line than bootout of that label.
func TestStopDaemonStopsOnlyTheLabelOfAPassingPlist(t *testing.T) {
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.daemon(gone+".helper.plist", gone+".helper")
	w.loaded[gone+".helper"] = true
	res, err := StopDaemon(context.Background(), w.log, gone, gone+".helper", Options{})
	if err != nil || res.State != StateDone || !res.Stopped || w.bootCount() != 1 || w.boots[0] != gone+".helper" {
		t.Fatalf("%+v %v %v", res, err, w.boots)
	}
	if got := w.log.states(); got != "stop-daemon:asked,stop-daemon:done" {
		t.Errorf("lines %s", got)
	}
	// Nothing was removed.
	if !exists(w.lib("LaunchDaemons", gone+".helper.plist")) {
		t.Error("the plist was touched")
	}
}

func TestStopDaemonRefusals(t *testing.T) {
	cases := map[string]struct {
		id, label string
		prep      func(w *world)
		reason    string
	}{
		"no plist for the label": {gone, gone + ".nope", func(w *world) { w.daemon(gone+".plist", gone) }, ReasonGone},
		"label of another app":   {gone, "com.other.app", func(w *world) { w.daemon("com.other.app.plist", "com.other.app") }, ReasonWrongName},
		"apple label":            {gone, "com.apple.mDNSResponder", func(w *world) { w.daemon("com.apple.mDNSResponder.plist", "com.apple.mDNSResponder") }, ReasonWrongName},
		"apple id":               {"com.apple.mDNSResponder", "com.apple.mDNSResponder", func(w *world) { w.daemon("com.apple.mDNSResponder.plist", "com.apple.mDNSResponder") }, ReasonApple},
		"label with a slash":     {gone, "../x", func(w *world) {}, ReasonBadPath},
		"label with a path":      {gone, gone + "/../../x", func(w *world) {}, ReasonBadPath},
		"plist label differs":    {gone, gone, func(w *world) { w.daemon(gone+".plist", "com.apple.mDNSResponder") }, ReasonLabel},
		"app installed":          {gone, gone, func(w *world) { w.daemon(gone+".plist", gone); w.install("G", gone) }, ReasonInstalled},
		"two part id":            {"com.gone", "com.gone", func(w *world) { w.daemon("com.gone.plist", "com.gone") }, ReasonFewParts},
		"unparseable plist":      {gone, gone, func(w *world) { w.write(w.lib("LaunchDaemons", gone+".plist"), "junk") }, ReasonPlist},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			c.prep(w)
			res, err := StopDaemon(context.Background(), w.log, c.id, c.label, Options{})
			if err != nil {
				t.Fatal(err)
			}
			w.wantRefused(res, c.reason)
			if w.bootCount() != 0 {
				t.Error("launchctl was called")
			}
		})
	}
}

// Mutation caught: a failing launchctl is reported as done.
func TestStopDaemonFailure(t *testing.T) {
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.bootExit = 3
	w.loaded[gone] = true
	res, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	w.wantFailed(res, ReasonStopFailed)
	if !strings.Contains(res.Detail, "status 3") || !strings.Contains(res.Detail, "stderr text") {
		t.Errorf("detail %q", res.Detail)
	}
	if last := w.log.lines[len(w.log.lines)-1]; last.State != "failed" {
		t.Errorf("last %+v", last)
	}
}

// Mutation caught: stop-daemon needs the Trash, which it never uses.
func TestStopDaemonNeedsNoTrash(t *testing.T) {
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	os.Remove(w.home + "/.Trash")
	res, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	if res.State != StateDone {
		t.Errorf("%+v", res)
	}
}
