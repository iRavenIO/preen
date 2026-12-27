//go:build preentest

package scanner

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAIAssistantItemsListedNotPreselected(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/vm_bundles/claudevm.bundle/rootfs.img"), 1000)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/vm_bundles/claudevm.bundle/sessiondata.img"), 1000)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/vm_bundles/claudevm.bundle/machineIdentifier"), 10)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/vm_bundles/claudevm.bundle/vmIP"), 10)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/vm_bundles/claudevm.bundle/gvisorMacAddress"), 10)
	mkfile(t, filepath.Join(home, "Library/Application Support/Claude/claude-code/2.1.0/x"), 1000)

	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "virtual-machines")
	for _, id := range []string{"vm.ai.claude-machine", "vm.ai.claude-code-versions"} {
		got := itemsOf(s, id)
		if len(got) != 1 {
			t.Errorf("%s: want one item, got %+v", id, got)
			continue
		}
		if got[0].SizeOnDisk <= 0 && got[0].NominalSize <= 0 {
			t.Errorf("%s: size is 0: %+v", id, got[0])
		}
		if got[0].Preselected {
			t.Errorf("%s: preselected", id)
		}
		if id == "vm.ai.claude-machine" && !strings.HasSuffix(got[0].Path, "claudevm.bundle/rootfs.img") {
			t.Errorf("%s: want rootfs.img only, got %s", id, got[0].Path)
		}
	}
}
