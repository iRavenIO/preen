package serve

import (
	"errors"
	"testing"

	"github.com/iRavenIO/preen/core/protect/act"
)

// starting are the requests that move or read files as a Protection scan or run.
var starting = []map[string]any{
	{"type": "protect_scan"},
	{"type": "protect_execute", "plan": "x"},
	{"type": "protect_root_plan", "picks": []string{"abc"}},
	{"type": "protect_restore", "record": quarID1, "dry_run": true},
}

func TestNoScanOrRunStartsWhileFilesArePutBack(t *testing.T) {
	entered, hold := make(chan struct{}), make(chan struct{})
	prev := restoreOwn
	restoreOwn = func(_, id string, apply bool) (act.RestoreResult, error) {
		close(entered)
		<-hold
		return act.RestoreResult{ID: id, DryRun: !apply}, nil
	}
	t.Cleanup(func() { restoreOwn = prev })
	s := protectServer(t, &fakeProtect{}, protectHome(t))
	c := start(t, s)
	c.hello()
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "r", "record": quarID1, "dry_run": true})
	<-entered
	for _, m := range starting {
		req := map[string]any{"request_id": "b"}
		for k, v := range m {
			req[k] = v
		}
		c.sendJSON(req)
		if e := c.expectError("b", codeBusy); e.str("message") != protectRunBusyText {
			t.Errorf("%v: message = %q", m["type"], e.str("message"))
		}
	}
	close(hold)
	if e := c.next(); e.str("type") != "protect_restore_done" {
		t.Fatalf("event = %v", e)
	}
	c.send(`{"type":"protect_scan","request_id":"after"}`)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("after the restore: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedRestoreGivesTheFlagBack(t *testing.T) {
	prev := restoreOwn
	restoreOwn = func(string, string, bool) (act.RestoreResult, error) {
		return act.RestoreResult{}, errors.New("no")
	}
	t.Cleanup(func() { restoreOwn = prev })
	c := start(t, protectServer(t, &fakeProtect{}, protectHome(t)))
	c.hello()
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "r", "record": quarID1, "dry_run": false})
	c.expectError("r", codeProtectFailed)
	c.send(`{"type":"protect_scan","request_id":"after"}`)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("after the failed restore: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNoScanStartsWhileTheHelperPutsFilesBack(t *testing.T) {
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": true})
	call := nextCall(t, c, "protect_restore")
	c.send(`{"type":"protect_scan","request_id":"b"}`)
	c.expectError("b", codeBusy)
	quarReply(c, call, quarRestoreReply(quarID1, true, ""))
	if e := c.next(); e.str("type") != "protect_root_restore_done" {
		t.Fatalf("event = %v", e)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if s.protExecuting {
		t.Error("the flag stayed taken")
	}
}
