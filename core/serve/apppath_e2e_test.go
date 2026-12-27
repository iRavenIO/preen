//go:build preentest

package serve_test

import (
	"context"
	"testing"

	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/root"
)

type pathRows struct{ helper.Engine }

func (pathRows) NetSnapshot(context.Context, root.Person) (netview.Report, error) {
	return netview.Report{Rows: []netview.Row{
		{App: "A", PID: 7, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing", AppPath: "/Applications/A.app"},
		{App: "B", PID: 8, IP: "8.8.4.4", Port: 443, Proto: "TCP", Direction: "outgoing", AppPath: "not/a/path"},
	}}, nil
}

// The path of an app goes from the helper's row to the line the window reads.
func TestAppPathGoesFromTheHelperToTheWindow(t *testing.T) {
	a := newE2E(t, func(c *helper.Config) { c.Engine = pathRows{c.Engine} })
	a.send(map[string]any{"type": "net_snapshot", "request_id": "n1"})
	evs := a.until("net_snapshot")
	last := evs[len(evs)-1]
	rows, _ := last["rows"].([]any)
	if last["helper"] != true || len(rows) != 2 {
		t.Fatalf("%v", last)
	}
	if got := rows[0].(map[string]any)["app_path"]; got != "/Applications/A.app" {
		t.Errorf("app_path = %v", got)
	}
	if got, ok := rows[1].(map[string]any)["app_path"]; ok {
		t.Errorf("a path that is no app went through: %v", got)
	}
}
