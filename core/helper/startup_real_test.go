//go:build preentest

package helper

import (
	"os"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/startup"
)

// The rows of the real root engine, on the fake system root: package startup's
// own seams stand in for launchctl and the signer. A snapshot of the person is
// taken, and a change of a row of it goes through the real keeper: a dry run
// answers (here with the lock of a row whose state is not known), a real one
// without the confirmation does not run.
func TestStartupOverTheRealRootEngine(t *testing.T) {
	r := newRealEnv(t)
	uid := uint32(os.Getuid())
	t.Cleanup(startup.SetLaunchctlForTest(func(args []string) (int, string, error) { return 113, "", nil }))
	t.Cleanup(startup.SetSignerForTest(func(path string) (codesig.Facts, error) {
		return codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}, nil
	}))
	r.file("Library/LaunchDaemons/com.example.gone.daemon.plist", `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`+
		`<key>Label</key><string>com.example.gone.daemon</string><key>ProgramArguments</key><array><string>/usr/local/bin/gone</string></array>`+
		`<key>EnvironmentVariables</key><dict><key>TOKEN</key><string>secret-value</string></dict></dict></plist>`)
	c := r.dial(uid)
	m := r.call(c, `{"id":"s1","op":"startup"}`)
	if m["type"] != "startup_rows" {
		t.Skipf("the rows could not be read on this machine in a test build: %v", m)
	}
	rows := m["rows"].([]any)
	row := rows[0].(map[string]any)
	// launchd's answers were stubbed as "not found" for everything, so whether the
	// item is switched on is not known: the row is locked, and offers nothing.
	if len(rows) != 1 || row["label"] != "com.example.gone.daemon" || row["id"] != "d1" || row["change"] != "administrator" ||
		row["broken"] != true || row["why_not"] != "state-unknown" || len(row["actions"].([]any)) != 0 {
		t.Fatalf("rows %v", rows)
	}
	// Nothing of the plist's environment is in the reply.
	if raw, _, err := c.Call([]byte(`{"op":"startup"}`)); err != nil || strings.Contains(string(raw), "secret-value") || strings.Contains(string(raw), "TOKEN") {
		t.Errorf("the reply holds the environment of the plist: %v", err)
	}
	snap := m["snapshot"].(string)
	dry := r.call(c, `{"op":"startup_change","snapshot":"`+snap+`","row":"d1","action":"remove","dry_run":true}`)
	wantType(t, dry, "startup_done")
	if dry["row_id"] != "d1" || dry["dry_run"] != true || dry["state"] != "refused" || dry["reason"] != "state-unknown" {
		t.Errorf("dry run %v", dry)
	}
	wantErr(t, r.call(c, `{"op":"startup_change","snapshot":"`+snap+`","row":"d1","action":"remove","dry_run":false}`), CodeConfirmMismatch)
	wantErr(t, r.call(c, `{"op":"startup_change","snapshot":"`+snap+`","row":"d9","action":"remove","dry_run":true}`), CodeUnknownRow)
	// Another user id has no person here, and so no snapshot.
	wantErr(t, r.call(r.dial(uid+1), `{"op":"startup_change","snapshot":"`+snap+`","row":"d1","action":"remove","dry_run":true}`), CodeNoPerson)
	if _, err := os.Stat(r.sys + "/Library/LaunchDaemons/com.example.gone.daemon.plist"); err != nil {
		t.Errorf("the plist was touched: %v", err)
	}
}
