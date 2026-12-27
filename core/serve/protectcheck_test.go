package serve

import (
	"context"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

func fakeCheck(t *testing.T, f func(context.Context, scan.Options, string) (scan.Result, error)) {
	t.Helper()
	old := protectCheckPath
	protectCheckPath = f
	t.Cleanup(func() { protectCheckPath = old })
}

// The answer of a check is a scan of its own: a plan is made from it.
func TestProtectCheckAnswersAsAScan(t *testing.T) {
	s, _, _ := fileServer(t, defaultProtFiles()...)
	var asked []string
	whole := s.protFile
	fakeCheck(t, func(ctx context.Context, o scan.Options, path string) (scan.Result, error) {
		asked = append(asked, path)
		return whole(ctx, o, path)
	})
	c := start(t, s)
	c.hello()
	for _, p := range []string{"", "a/b", "/a/../b"} {
		c.sendJSON(map[string]any{"type": "protect_check", "request_id": "bad", "path": p})
		c.expectError("bad", "bad-request")
	}
	c.sendJSON(map[string]any{"type": "protect_check", "request_id": "c", "path": "/some/folder"})
	e := c.next()
	if e.str("type") != "protect_scan_done" || e.str("request_id") != "c" || e.str("scan") == "" {
		t.Fatalf("answer = %v", e)
	}
	c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "p", "scan": e.str("scan"), "picks": []string{}, "keeps": []string{}, "delete_permanently": false})
	if p := c.next(); p.str("type") != "protect_plan_done" {
		t.Errorf("plan = %v", p)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "/some/folder" {
		t.Errorf("checked %q", asked)
	}
}

func TestProtectCheckStopsOnCancel(t *testing.T) {
	s, _, _ := fileServer(t, defaultProtFiles()...)
	running := make(chan struct{})
	fakeCheck(t, func(ctx context.Context, _ scan.Options, _ string) (scan.Result, error) {
		close(running)
		<-ctx.Done()
		return scan.Result{Cancelled: true}, nil
	})
	c := start(t, s)
	c.hello()
	c.sendJSON(map[string]any{"type": "protect_check", "request_id": "c", "path": "/some/folder"})
	<-running
	c.sendJSON(map[string]any{"type": "cancel", "request_id": "k", "target": "c"})
	c.expectError("c", "cancelled")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
