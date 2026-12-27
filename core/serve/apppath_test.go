package serve

import (
	"testing"

	"github.com/iRavenIO/preen/core/netview"
)

func TestSnapshotRowRefusesABadAppPath(t *testing.T) {
	row := hwNetRow{App: "Mail", PID: 1, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing", AppPath: "/Applications/Mail.app"}
	if err := row.check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Mail.app", "/bin/sh", "/Applications/x/../Mail.app", "/a\x1b.app"} {
		row.AppPath = bad
		if row.check() == nil {
			t.Errorf("%q is taken", bad)
		}
	}
}

func TestLiveEventWithABadAppIsRefused(t *testing.T) {
	ev := netview.LiveRequest{Seq: 1, At: 1, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing"}
	live := func(app, name string) *netview.Live {
		return &netview.Live{Seq: 1, Apps: []netview.LiveApp{}, Recording: true, Epoch: "0123456789abcdef",
			Events: []netview.BlockedRequest{{LiveRequest: ev, App: app, Name: name}}}
	}
	for _, c := range []struct {
		app, name string
		ok        bool
	}{{"com.x", "X", true}, {"", "", true}, {"com.x", "a\nb", false}, {"com.x", "", false}} {
		err := checkLive(live(c.app, c.name))
		if (err == nil) != c.ok {
			t.Errorf("%q %q: %v", c.app, c.name, err)
		}
	}
}
