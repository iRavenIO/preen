package helper

import (
	"os"
	"strings"
	"testing"
)

// fakeTeam is not a team id of anyone: the tests never name a real one.
const fakeTeam = "AAAAAAAAAA"

func TestAppRequirementGolden(t *testing.T) {
	cases := map[string]struct {
		floor uint64
	}{"requirement_floor.golden": {1234}, "requirement_nofloor.golden": {0}}
	for file, c := range cases {
		got, err := AppRequirement(fakeTeam, c.floor)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatalf("%s: %v (the golden is: %s)", file, err, got)
		}
		if got != strings.TrimRight(string(want), "\n") {
			t.Errorf("%s:\n got %s\nwant %s", file, got, want)
		}
	}
}

func TestAppRequirementHasEveryClause(t *testing.T) {
	got, err := AppRequirement(fakeTeam, 42)
	if err != nil {
		t.Fatal(err)
	}
	for _, clause := range []string{
		`identifier "dev.koushamad.preen"`,
		`anchor apple generic`,
		`certificate 1[field.1.2.840.113635.100.6.2.6]`,
		`certificate leaf[field.1.2.840.113635.100.6.1.13]`,
		`certificate leaf[subject.OU] = "` + fakeTeam + `"`,
		`info[CFBundleVersion] >= "00000042"`,
	} {
		if !strings.Contains(got, clause) {
			t.Errorf("no clause %q in %s", clause, got)
		}
	}
	// It is the app's identifier, never the helper's or the engine's.
	if strings.Contains(got, "preen.helper") || strings.Contains(got, "preen.engine") {
		t.Errorf("a program that is not the app: %s", got)
	}
}

func TestAppRequirementRefusesABadTeam(t *testing.T) {
	for _, team := range []string{"", "short", "AAAAAAAAAAA", "aaaaaaaaaa", `AAAA"AAAAA`, "AAAAA AAAA", "AAAAA\nAAAA", "AAAAAAAAA-"} {
		if got, err := AppRequirement(team, 1); err == nil {
			t.Errorf("team %q gave %s", team, got)
		}
	}
}

func TestMonitorRequirementGolden(t *testing.T) {
	for file, floor := range map[string]uint64{"requirement_monitor_floor.golden": 1234, "requirement_monitor_nofloor.golden": 0} {
		got, err := MonitorRequirement(fakeTeam, floor)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatalf("%s: %v (the golden is: %s)", file, err, got)
		}
		if got != strings.TrimRight(string(want), "\n") {
			t.Errorf("%s:\n got %s\nwant %s", file, got, want)
		}
	}
	if got, err := MonitorRequirement("short", 1); err == nil {
		t.Errorf("a bad team gave %s", got)
	}
}

// Security negative: neither program meets the requirement of the other.
func TestNeitherRequirementNamesTheOtherProgram(t *testing.T) {
	app, err := AppRequirement(fakeTeam, 42)
	if err != nil {
		t.Fatal(err)
	}
	mon, err := MonitorRequirement(fakeTeam, 42)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(app, `identifier "`+MonitorBundleID+`"`) || strings.Contains(mon, `identifier "`+AppBundleID+`"`) {
		t.Errorf("app %s\nmonitor %s", app, mon)
	}
}
