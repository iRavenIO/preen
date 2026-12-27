package catalogue

import (
	"reflect"
	"strings"
	"testing"
)

const claudeOwner = "com.anthropic.claudefordesktop"

// The AI assistants group sits in Virtual Machines, right after Android.
func TestAIAssistantEntriesGroup(t *testing.T) {
	c := builtin(t)
	for _, m := range c.Modules() {
		if m.ID != "virtual-machines" {
			continue
		}
		var ids []string
		for _, g := range m.Groups {
			ids = append(ids, g.ID)
			if g.ID == "ai-assistants" && g.Title != "AI assistants" {
				t.Errorf("group title %q", g.Title)
			}
		}
		if got := strings.Join(ids, " "); !strings.HasSuffix(got, "android ai-assistants") {
			t.Errorf("virtual-machines groups = %s", got)
		}
		return
	}
	t.Fatal("no virtual-machines module")
}

// Machines and versions are listed, never preselected, go to the Trash and
// are refused while the Claude app runs. The web caches are safe caches.
func TestAIAssistantEntriesPolicy(t *testing.T) {
	c := builtin(t)
	for _, tc := range []struct {
		id, module, group string
		risk              Risk
		remove            Remove
		kind              Kind
		paths             int
	}{
		{"vm.ai.claude-machine", "virtual-machines", "ai-assistants", RiskNeverAuto, RemoveTrash, KindFile, 5},
		{"vm.ai.claude-code-versions", "virtual-machines", "ai-assistants", RiskNeverAuto, RemoveTrash, KindDir, 2},
		{"cleanup.user-caches.claude-app", "cleanup", "user-caches", RiskSafe, RemoveDelete, KindAny, 8},
	} {
		e, ok := c.Entry(tc.id)
		if !ok {
			t.Errorf("%s missing", tc.id)
			continue
		}
		if e.Module != tc.module || e.Group != tc.group || e.Risk != tc.risk || e.Remove != tc.remove ||
			e.Kind != tc.kind || len(e.Paths) != tc.paths || !reflect.DeepEqual(e.Owners, []string{claudeOwner}) {
			t.Errorf("%s: %+v", tc.id, e)
		}
		if e.CanDeletePermanently {
			t.Errorf("%s: may not be deleted permanently", tc.id)
		}
	}
}

// A fake home with the Claude app's folders: each entry claims its own
// items and nothing else. ~/.claude and the app's other folders stay out.
func TestAIAssistantEntriesClaimFakeHome(t *testing.T) {
	c := builtin(t)
	vm := claudeDir + "/vm_bundles"
	want := map[string]string{
		vm + "/claudevm.bundle/rootfs.img.zst": "vm.ai.claude-machine",
		vm + "/claudevm.bundle/rootfs.img":     "vm.ai.claude-machine",
		vm + "/claudevm.bundle/initrd":         "vm.ai.claude-machine",
		vm + "/claudevm.bundle/initrd-micro":   "vm.ai.claude-machine",
		vm + "/claudevm.bundle/vmlinuz":        "vm.ai.claude-machine",
		claudeDir + "/claude-code/2.1.352":     "vm.ai.claude-code-versions",
		claudeDir + "/claude-code-vm/2.1.352":  "vm.ai.claude-code-versions",
		claudeDir + "/Cache.noindex":           "cleanup.user-caches.claude-app",
		claudeDir + "/Code Cache":              "cleanup.user-caches.claude-app",
		claudeDir + "/GPUCache":                "cleanup.user-caches.claude-app",
		claudeDir + "/GraphiteDawnCache":       "cleanup.user-caches.claude-app",
		claudeDir + "/Shared Dictionary":       "cleanup.user-caches.claude-app",
		claudeDir + "/DawnGraphiteCache":       "cleanup.user-caches.claude-app",
		claudeDir + "/DawnWebGPUCache":         "cleanup.user-caches.claude-app",
		claudeDir + "/GPUPersistentCache":      "cleanup.user-caches.claude-app",
	}
	rels := []string{
		vm + "/claudevm.bundle/rootfs.img.zst",
		vm + "/claudevm.bundle/rootfs.img",
		vm + "/claudevm.bundle/initrd",
		vm + "/claudevm.bundle/initrd-micro",
		vm + "/claudevm.bundle/vmlinuz",
		vm + "/claudevm.bundle/sessiondata.img",
		vm + "/claudevm.bundle/machineIdentifier",
		vm + "/claudevm.bundle/vmIP",
		vm + "/claudevm.bundle/gvisorMacAddress",
		vm + "/claudevm.bundle/.rootfs.img.origin",
		vm + "/warm",
		claudeDir + "/claude-code/2.1.352/claude",
		claudeDir + "/claude-code-vm/2.1.352/claude",
		claudeDir + "/claude-code-fixed/a/claude",
		claudeDir + "/claude-code-sessions/s1/x",
		claudeDir + "/claude-code-spare/x",
		claudeDir + "/Cache.noindex/x",
		claudeDir + "/Code Cache/js/x",
		claudeDir + "/GPUCache/x",
		claudeDir + "/GraphiteDawnCache/x",
		claudeDir + "/Shared Dictionary/x",
		claudeDir + "/Cache/x",
		claudeDir + "/DawnGraphiteCache/x",
		claudeDir + "/DawnWebGPUCache/x",
		claudeDir + "/GPUPersistentCache/x",
		claudeDir + "/Local Storage/x",
		claudeDir + "/Cookies",
		".claude/settings.json",
		".claude/projects/p/s.jsonl",
		"Sites/p/.claude/worktrees/w/x",
	}
	root := t.TempDir()
	build(t, root, rels)
	// Claim does not check the kind; the scanner drops a file where a folder is
	// wanted.
	if got := walkClaims(t, c, root); !reflect.DeepEqual(got, want) {
		t.Errorf("claims differ\n got: %v\nwant: %v", got, want)
	}
}
