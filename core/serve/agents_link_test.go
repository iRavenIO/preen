package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentsLinkedAndImported(t *testing.T) {
	home := protectHome(t)
	real := filepath.Join(home, "dotfiles/claude.md")
	at := filepath.Join(home, ".claude/CLAUDE.md")
	inc := filepath.Join(home, "dotfiles/inc.md")
	agentsWrite(t, real, "@~/dotfiles/inc.md\n"+agBad)
	agentsWrite(t, inc, agBad)
	agentsWrite(t, filepath.Join(home, ".claude/x"), "")
	if err := os.Symlink(real, at); err != nil {
		t.Fatal(err)
	}
	c := agentsClient(t, home, nil)
	files, _ := agentsRun(c, agScan)
	l, i := files[at], files[inc]
	if !strings.HasSuffix(l.str("display_real_path"), "dotfiles/claude.md") || l.str("imported_by") != "" {
		t.Errorf("linked: %v", l)
	}
	if !strings.HasSuffix(i.str("imported_by"), "CLAUDE.md") || i.str("display_real_path") != "" {
		t.Errorf("imported: %v", i)
	}
	for what, p := range map[string]string{"linked": at, "imported": inc} {
		agTextRefused(t, what, agText(c, p, files[p].str("sha256")), "linked")
	}
	if e := agPlan(c, inc, i.str("sha256")); e.str("type") != "agents_plan_refused" || e.str("reason") != "imported" {
		t.Errorf("plan of an import: %v", e)
	}
}
