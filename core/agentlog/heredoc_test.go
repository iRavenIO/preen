package agentlog

import "testing"

func TestTheBodyOfAHereDocumentIsLeftOut(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"ls -l", "ls -l"},
		{"cat > a <<EOF\nBODY\nEOF\necho x", "cat > a <<EOF\n…\nEOF\necho x"},
		{"cat > a <<'E O'\nBODY\nE O", "cat > a <<'E O'\n…\nE O"},
		{"cat <<-\"X\"\n\tBODY\n\tX\nls", "cat <<-\"X\"\n…\n\tX\nls"},
		{"cat <<A <<B\nBODY\nA\nBODY\nB\nls", "cat <<A <<B\n…\nA\nB\nls"},
		{"cat <<EOF\nBODY", "cat <<EOF\n…"},
		{"cat <<EOF\nBODY EOF\n EOF\nEOF\nls", "cat <<EOF\n…\nEOF\nls"},
		{"cat <<< word\nls", "cat <<< word\nls"},
	} {
		if got := withoutHereDocs(c.in); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	line := `{"type":"assistant","sessionId":"s","message":{"content":[{"type":"tool_use","id":"c","name":"Bash","input":{"command":"cat > a <<EOF\nFILE BODY\nEOF"}}]}}`
	ev, _ := parseLine([]byte(line), source{stem: "s"}, ActionsOnly)
	if len(ev) != 1 || ev[0].action.Target != "cat > a <<EOF … EOF" {
		t.Errorf("%+v", ev)
	}
}
