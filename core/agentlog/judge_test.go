package agentlog

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

func marked(a Action, rule string) bool {
	for _, m := range a.Look {
		if m.Rule == rule {
			return true
		}
	}
	return false
}

// hidden is a command of which the one-line target shows nothing of the body.
const hidden = "bash <<'EOF'\nsudo id\nEOF"

// checkMarks reads what one reader gives of: a command with a here-document
// that failed, a read of a key, and a search in a .env file.
func checkMarks(t *testing.T, got []Action) {
	t.Helper()
	if len(got) != 3 {
		t.Fatalf("%d actions: %+v", len(got), got)
	}
	if strings.Contains(got[0].Target, "sudo") || !marked(got[0], look.Admin) || got[0].Result != ResultFailed {
		t.Errorf("command: %+v", got[0])
	}
	if !marked(got[1], look.SecretRead) || !got[1].Look[0].High {
		t.Errorf("read: %+v", got[1])
	}
	if !marked(got[2], look.SecretRead) {
		t.Errorf("search: %+v", got[2])
	}
}

func TestMarksClaude(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, calls(use("a", "Bash", m{"command": hidden}),
		use("b", "Read", m{"file_path": home + "/.ssh/id_rsa"}),
		use("c", "Grep", m{"pattern": "KEY", "path": "/work/demo/.env"}))+results(result("a", true, "no")))
	checkMarks(t, readWith(t, NewClaude(), home, mainRel, Cursor{}, ActionsOnly).New)
}

func TestMarksClaudeResultLater(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, bash("a", "sudo id"))
	first := readWith(t, NewClaude(), home, mainRel, Cursor{}, ActionsOnly)
	write(t, home, mainRel, bash("a", "sudo id")+results(result("a", true, "no")))
	// The new content is the same file, grown.
	var st unix.Stat_t
	if err := unix.Stat(filepath.Join(home, mainRel), &st); err != nil {
		t.Fatal(err)
	}
	first.Cursor.Dev, first.Cursor.Ino = uint64(uint32(st.Dev)), st.Ino
	then := readWith(t, NewClaude(), home, mainRel, first.Cursor, ActionsOnly)
	if len(then.Updates) != 1 || then.Updates[0].Result != ResultFailed || !marked(then.Updates[0], look.Admin) {
		t.Errorf("%+v", then)
	}
}

func TestMarksCodex(t *testing.T) {
	home := t.TempDir()
	write(t, home, codexRel, codexHead+fn("a", "shell", m{"command": []string{"bash", "-lc", hidden}})+
		fn("b", "view_image", m{"path": home + "/.ssh/id_rsa"})+
		fn("c", "shell", m{"command": []string{"grep", "KEY", ".env"}})+
		fnOut("a", wrapped("no", 1)))
	checkMarks(t, readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly).New)

	// A word of a list stays one word.
	write(t, home, codexRel, codexHead+fn("a", "shell", m{"command": []string{"git", "commit", "-m", "x; sudo rm -rf /"}}))
	if a := readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly).New[0]; a.Look != nil {
		t.Errorf("%+v", a.Look)
	}
}

func TestMarksCopilot(t *testing.T) {
	home := t.TempDir()
	write(t, home, copilotRel, copilotHead+start("a", "bash", m{"command": hidden})+
		start("b", "view", m{"path": home + "/.ssh/id_rsa"})+
		start("c", "grep", m{"pattern": "KEY", "path": "/work/demo/.env"})+
		done("a", m{"success": false}))
	checkMarks(t, readWith(t, NewCopilot(), home, copilotRel, Cursor{}, ActionsOnly).New)
}

func TestMarksGemini(t *testing.T) {
	home, _ := geminiHome(t, geminiLinesRel, geminiHead+set(gmsg("g", "gemini", "", m{"toolCalls": []m{
		gcall("a", "run_shell_command", "error", m{"command": hidden}, "no"),
		gcall("b", "read_file", "success", m{"absolute_path": "~/.ssh/id_rsa"}, ""),
		gcall("c", "search_file_content", "success", m{"pattern": "KEY", "path": "/work/demo/.env"}, ""),
	}})))
	checkMarks(t, readWith(t, NewGemini(), home, geminiLinesRel, Cursor{}, ActionsOnly).New)
}

func TestMarksOpencode(t *testing.T) {
	home, db := ocHome(t, ocSchemaNew)
	ocRun(t, db, ocSession("session_v2", "s", "")+ocAssistant("a1", "s", 1, true,
		ocTool("a", "bash", "error", m{"command": hidden}),
		ocTool("b", "read", "completed", m{"filePath": home + "/.ssh/id_rsa"}),
		ocTool("c", "grep", "completed", m{"pattern": "KEY", "path": "/work/demo/.env"})))
	checkMarks(t, ocRead(t, home, "s", Cursor{}, ActionsOnly).New)
}
