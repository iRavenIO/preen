package catalogue

import (
	"sort"
	"strings"
	"testing"
)

// preselectsRule is the scanner's rule for ticking an item, read from the
// entry alone: the safe entries, and the Trash group, unless NoPreselect says
// no. (The scanner adds per-item checks: partial, blocked, tool refusal.)
func preselectsRule(e Entry) bool {
	return (e.Risk == RiskSafe || e.Group == GroupTrash) && !e.NoPreselect
}

// Only safe entries and the Trash group may be ticked. A later entry that
// widens this list must change this test on purpose.
// Mutation caught: a review or never-auto entry joins the preselected rules.
func TestBuiltinPreselectedRulesThatAreNotSafe(t *testing.T) {
	var got []string
	for _, e := range builtin(t).Entries() {
		if preselectsRule(e) && e.Risk != RiskSafe {
			got = append(got, e.ID)
		}
		if e.Risk == RiskNeverAuto && preselectsRule(e) {
			t.Errorf("%s is never-auto and would be ticked", e.ID)
		}
	}
	sort.Strings(got)
	if want := "cleanup.trash"; strings.Join(got, ",") != want {
		t.Errorf("preselected rules that are not safe\n got %v\nwant %s", got, want)
	}
	e, ok := builtin(t).Entry("cleanup.trash")
	if !ok || e.Risk != RiskReview || e.Group != GroupTrash || e.Remove != RemoveDelete {
		t.Errorf("cleanup.trash: found %v, %+v", ok, e)
	}
}

// The full list of preselected built-in rules, safe ones included.
// Mutation caught: an entry becomes safe or loses NoPreselect unnoticed.
func TestBuiltinPreselectedRulesAreListed(t *testing.T) {
	var got []string
	for _, e := range builtin(t).Entries() {
		if preselectsRule(e) {
			got = append(got, e.ID)
		}
	}
	sort.Strings(got)
	want := preselectedWant
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("preselected rules changed\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var preselectedWant = []string{
	"browser.arc-cache",
	"browser.brave-cache",
	"browser.chrome-cache",
	"browser.edge-cache",
	"browser.firefox-cache",
	"browser.opera-cache",
	"browser.safari-cache",
	"browser.vivaldi-cache",
	"cleanup.crash-reports.crashreporter",
	"cleanup.crash-reports.diagnostic",
	"cleanup.trash",
	"cleanup.user-caches",
	"cleanup.user-logs",
	"developer.build.cargo-target",
	"developer.build.derived-data",
	"developer.build.gradle",
	"developer.build.node-modules",
	"developer.build.python-venv",
	"developer.build.swift-build",
	"developer.build.web-caches",
	"developer.editors.vscode",
	"developer.packages.bun",
	"developer.packages.cargo",
	"developer.packages.go-modules",
	"developer.packages.npm",
	"developer.packages.uv",
	"developer.simulators.caches",
	"developer.simulators.unavailable",
	"developer.xcode.derived-data",
	"developer.xcode.device-logs",
	"developer.xcode.device-support",
	"developer.xcode.previews",
}
