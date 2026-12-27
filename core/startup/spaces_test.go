//go:build preentest

package startup

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func spacedPlist(args ...string) string {
	var b strings.Builder
	b.WriteString(`<key>Label</key><string>com.kousha.sp</string><key>ProgramArguments</key><array>`)
	for _, a := range args {
		b.WriteString("<string>" + a + "</string>")
	}
	b.WriteString("</array>")
	return launchPlistText(b.String())
}

func spacedRow(t *testing.T, m *fakeMac, body string) Row {
	t.Helper()
	put(t, filepath.Join(m.agentDir(), "com.kousha.sp.plist"), body)
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rowNamed(t, snap, "com.kousha.sp")
}

// A program whose path holds spaces is shown when the look-up by handle finds
// something at exactly that path, and stays hidden when it does not.
// Mutations caught: the look-up dropped (an unresolved path shown); the rule
// that refuses every space restored (a found path hidden).
func TestAProgramWithSpacesIsShownOnlyWhenItIsFound(t *testing.T) {
	m := newMac(t)
	put(t, filepath.Join(m.sys, "opt/my tool/run"), "x")
	r := spacedRow(t, m, spacedPlist("/opt/my tool/run"))
	if r.Program != "/opt/my tool/run" || r.ProgramHidden || r.ProgramState != ProgramPresent {
		t.Errorf("found: %+v", r)
	}
	r = spacedRow(t, m, spacedPlist("/opt/my tool/other"))
	if r.Program != "" || !r.ProgramHidden {
		t.Errorf("not found: %+v", r)
	}
	// The Program key as well.
	r = spacedRow(t, m, launchPlistText(`<key>Label</key><string>com.kousha.sp</string><key>Program</key><string>/opt/my tool/run</string>`))
	if r.Program != "/opt/my tool/run" || r.ProgramHidden {
		t.Errorf("Program key, found: %+v", r)
	}
	r = spacedRow(t, m, launchPlistText(`<key>Label</key><string>com.kousha.sp</string><key>Program</key><string>/opt/my tool/nowhere</string>`))
	if r.Program != "" || !r.ProgramHidden {
		t.Errorf("Program key, not found: %+v", r)
	}
	// A command line in one string is not a path that is there.
	r = spacedRow(t, m, spacedPlist("/opt/my tool/run --verbose"))
	if r.Program != "" || !r.ProgramHidden {
		t.Errorf("command line: %+v", r)
	}
}

// ? = @ : a control character and a length above 1024 stay hidden even when
// a file is there, so a secret in a path is never shown.
// Mutation caught: the marks or the length left out of the rule that lets a
// path with spaces through.
func TestAPathWithSpacesAndAMarkStaysHiddenEvenWhenItExists(t *testing.T) {
	m := newMac(t)
	for name, p := range map[string]string{
		"question mark": "/opt/my tool/run?key",
		"equals":        "/opt/my tool/run=key",
		"at":            "/opt/my tool/run@host",
		"colon":         "/opt/my tool/run:key",
		"tab":           "/opt/my\ttool/run",
		"newline":       "/opt/my&#10;tool/run",
	} {
		real := strings.ReplaceAll(p, "&#10;", "\n")
		put(t, filepath.Join(m.sys, real), "x")
		r := spacedRow(t, m, spacedPlist(p))
		if r.Program != "" || !r.ProgramHidden {
			t.Errorf("%s: %+v", name, r)
		}
		if b, _ := json.Marshal(r); strings.Contains(string(b), "key") && !strings.Contains(string(b), "com.kousha") {
			t.Errorf("%s: %s", name, b)
		}
	}
	long := "/opt/my tool/" + strings.Repeat("a", 1100)
	if r := spacedRow(t, m, spacedPlist(long)); r.Program != "" || !r.ProgramHidden {
		t.Errorf("long: %+v", r)
	}
}

// The script of an interpreter, the same rule: the first later argument that
// is a path, found or plain.
func TestAScriptWithSpacesIsShownOnlyWhenItIsFound(t *testing.T) {
	m := newMac(t)
	put(t, filepath.Join(m.sys, "Users/x/my scripts/run.sh"), "x")
	put(t, filepath.Join(m.sys, "Users/x/plain.sh"), "x")
	r := spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/run.sh"))
	if r.Program != "/bin/bash" || r.Script != "/Users/x/my scripts/run.sh" || r.ProgramState != ProgramPresent {
		t.Errorf("found: %+v", r)
	}
	r = spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/gone.sh"))
	if r.Program != "/bin/bash" || r.Script != "" {
		t.Errorf("not found: %+v", r)
	}
	// A path with spaces that is not there is passed over, as before, for the
	// plain script that follows.
	r = spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/gone.sh", "/Users/x/plain.sh"))
	if r.Script != "/Users/x/plain.sh" {
		t.Errorf("passed over: %+v", r)
	}
	// One that is there comes first, as the first later argument that is a path.
	r = spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/run.sh", "/Users/x/plain.sh"))
	if r.Script != "/Users/x/my scripts/run.sh" {
		t.Errorf("first: %+v", r)
	}
	// A mark keeps it hidden, found or not.
	put(t, filepath.Join(m.sys, "Users/x/my scripts/run.sh?x"), "x")
	r = spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/run.sh?x"))
	if r.Script != "" {
		t.Errorf("mark: %+v", r)
	}
	// An interpreter whose script is not shown is not acted on.
	if r := spacedRow(t, m, spacedPlist("/bin/bash", "/Users/x/my scripts/gone.sh")); r.WhyNot != ReasonStateUnknown {
		t.Errorf("lock: %+v", r)
	}
}
