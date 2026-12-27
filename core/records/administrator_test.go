package records

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A line of an item the helper moved says who moved it and names the helper's
// own line. Both fields are left out of every other line, so old logs and old
// readers are not affected.
func TestAdministratorLineRoundTrips(t *testing.T) {
	s, dir := open(t)
	plain := rec(Trashed, "/p/plain")
	admin := rec(Trashed, "/Library/Caches/x")
	admin.By, admin.RootLine = "administrator", "m-0001"
	for _, r := range []Record{plain, admin} {
		if err := s.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	got := readAll(t, s)
	if len(got) != 2 || got[0].By != "" || got[0].RootLine != "" {
		t.Fatalf("plain line %+v", got)
	}
	if got[1].By != "administrator" || got[1].RootLine != "m-0001" {
		t.Errorf("administrator line %+v", got[1])
	}
	raw, err := os.ReadFile(filepath.Join(dir, logName))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if strings.Contains(lines[0], `"by"`) || strings.Contains(lines[0], "root_line") {
		t.Errorf("a plain line holds the new fields: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"by":"administrator"`) || !strings.Contains(lines[1], `"root_line":"m-0001"`) {
		t.Errorf("an administrator line misses them: %s", lines[1])
	}
}
