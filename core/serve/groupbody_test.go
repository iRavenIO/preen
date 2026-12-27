package serve

import (
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
)

func TestGroupBodySaysWhatCannotBeChosen(t *testing.T) {
	b := groupBodyOf(scanner.GroupSummary{ID: "g", Cannot: 3, CannotSize: 7}, "G")
	if b.Cannot != 3 || b.CannotSize != 7 || b.Title != "G" {
		t.Fatalf("%+v", b)
	}
}
