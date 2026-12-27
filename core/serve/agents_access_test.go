package serve

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentsAccessMessage(t *testing.T) {
	home := protectHome(t)
	agentsWrite(t, filepath.Join(home, ".claude/settings.json"),
		`{"permissions":{"defaultMode":"bypassPermissions","allow":["a"]},"mcpServers":{"s":{"command":"/usr/bin/node","args":["ARGMARK"]}}}`)
	agentsWrite(t, filepath.Join(home, ".codex/AGENTS.md"), "Use tabs.\n")
	c := agentsClient(t, home, nil)
	c.send(`{"type":"agents_scan","request_id":"s","access":true}`)
	evs := c.until("agents_scan_done")
	var got []event
	for i, e := range evs {
		if e.str("type") == "agents_access" {
			got = append(got, e)
			// They stand together, right before the end.
			if i < len(evs)-3 {
				t.Errorf("agents_access at %d of %d", i, len(evs))
			}
		}
	}
	if len(got) != 2 || got[0].str("agent") != "Claude Code" || got[1].str("agent") != "Codex" {
		t.Fatalf("access %v", got)
	}
	if keys := agKeys(got[0]); keys != "agent cut hooks not_read permissions request_id servers settings type" {
		t.Errorf("fields: %s", keys)
	}
	all := toText(t, got[0])
	for _, want := range []string{`"program":"node"`, `"permission":"commands"`, `"answer":"yes"`, `"allow":1`, `"finding":{"id":`} {
		if !strings.Contains(all, want) {
			t.Errorf("lacks %s: %s", want, all)
		}
	}
	if strings.Contains(all, "ARGMARK") {
		t.Errorf("an argument left: %s", all)
	}
}

// An app from before this message takes an event it does not know for a fault.
func TestAgentsAccessComesOnlyWhenAsked(t *testing.T) {
	home := protectHome(t)
	agentsWrite(t, filepath.Join(home, ".claude/settings.json"), `{"permissions":{"defaultMode":"plan"}}`)
	c := agentsClient(t, home, nil)
	c.send(agScan)
	for _, e := range c.until("agents_scan_done") {
		if e.str("type") == "agents_access" {
			t.Fatalf("not asked for: %v", e)
		}
	}
}
