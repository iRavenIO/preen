package firewall

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// The window's own test makes each line of the file, so a rule that the
// firewall would refuse is seen on one side or the other.
func TestTakesTheRulesOfTheWindow(t *testing.T) {
	b, err := os.ReadFile("testdata/rules_from_window.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	if len(lines) != 10 {
		t.Fatalf("%d rules", len(lines))
	}
	for _, line := range lines {
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		r := Rule{}
		if err := d.Decode(&r); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		r.ID = NewID()
		if _, err := r.Normalized(); err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
}
