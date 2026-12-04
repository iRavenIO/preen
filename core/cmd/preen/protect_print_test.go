package main

import (
	"bytes"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/protect/scan"
)

func TestPrintScanSummaryLineAndNoFileFinding(t *testing.T) {
	var b bytes.Buffer
	printScan(&b, scan.Result{
		Summary: "1 item needs a look.",
		Counts:  scan.Counts{Files: 10, Read: 4, Processes: 3, LaunchItems: 2, Extensions: 7, LoginItems: 5},
		Findings: []scan.Finding{{Group: scan.GroupAdware, NoFile: true, Family: "F", Source: "Preen", RuleID: "r",
			StartedBy: "Firefox extension (p1): N"}},
	})
	out := b.String()
	for _, want := range []string{
		"Looked at 10 files (4 read), 3 running programs, 2 launch items, 7 browser extensions, 5 login items.",
		"(no file found)", "Started by: Firefox extension (p1): N",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}
