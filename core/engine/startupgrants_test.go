package engine

import (
	"errors"
	"reflect"
	"testing"

	"gitlab.com/koushamad/preen/core/perms"
)

func prow(service, plain, client, kind, state, db string) perms.Row {
	return perms.Row{Service: service, Plain: plain, Client: client, ClientKind: kind, State: state, DB: db}
}

func okSources() []perms.Source {
	return []perms.Source{{Name: perms.SourcePersonTCC, State: perms.StateOK}, {Name: perms.SourceSystemTCC, State: perms.StateOK}}
}

// The join is by exact equality: a longer path, a shorter path, a bundle id that
// begins the same, and a folder that holds the program are not matches.
func TestJoinGrantsIsByExactEquality(t *testing.T) {
	snap := &perms.Snapshot{Sources: okSources(), Rows: []perms.Row{
		prow("kTCCServiceCamera", "Camera", "/usr/local/bin/tool", perms.KindPath, "allowed", perms.DBPerson),
		prow("kTCCServiceCamera", "Camera", "/usr/local/bin/tool2", perms.KindPath, "allowed", perms.DBPerson),
		prow("kTCCServiceCamera", "Camera", "/usr/local/bin", perms.KindPath, "allowed", perms.DBPerson),
		prow("kTCCServiceMicrophone", "Microphone", "com.example.app", perms.KindBundle, "denied", perms.DBPerson),
		prow("kTCCServiceMicrophone", "Microphone", "com.example.app.helper", perms.KindBundle, "allowed", perms.DBPerson),
		prow("kTCCServiceMicrophone", "Microphone", "com.example", perms.KindBundle, "allowed", perms.DBPerson),
		prow("kTCCServiceCamera", "Camera", "com.example.app", perms.KindPath, "allowed", perms.DBPerson),
	}}
	got := JoinGrants([]GrantQuery{{ID: "a", Program: "/usr/local/bin/tool", App: "com.example.app"}, {ID: "b", Program: "/opt/other"}}, snap, nil)
	want := []RowGrant{{From: "program", Name: "Camera", State: "allowed"}, {From: "app", Name: "Microphone", State: "denied"}}
	if g := got["a"]; g.State != GrantsOK || !reflect.DeepEqual(g.Grants, want) {
		t.Errorf("a = %+v", g)
	}
	if g := got["b"]; g.State != GrantsOK || len(g.Grants) != 0 {
		t.Errorf("b = %+v", g)
	}
}

// For an interpreter job the program grants are the script's, not the
// interpreter's, and the order is the design's. Grants of the app and of the
// script show; a grant to the interpreter does not.
func TestJoinGrantsInterpreterScriptAndOrder(t *testing.T) {
	snap := &perms.Snapshot{Sources: okSources(), Rows: []perms.Row{
		prow("kTCCServiceMicrophone", "Microphone", "/Library/x/run.sh", perms.KindPath, "allowed", perms.DBPerson),
		prow("kTCCServiceSystemPolicyAllFiles", "Full Disk Access", "/Library/x/run.sh", perms.KindPath, "allowed", perms.DBSystem),
		prow("kTCCServiceAccessibility", "Accessibility", "com.example.app", perms.KindBundle, "allowed", perms.DBSystem),
		prow("kTCCServiceCalendar", "Calendars", "/Library/x/run.sh", perms.KindPath, "allowed", perms.DBPerson),
		prow("kTCCServiceSystemPolicyAllFiles", "Full Disk Access", "/usr/bin/python3", perms.KindPath, "allowed", perms.DBSystem),
		prow("startup", "Open at login", "/Library/x/run.sh", perms.KindPath, "allowed", perms.DBStartup),
	}}
	g := JoinGrants([]GrantQuery{{ID: "r", Program: "/usr/bin/python3", Script: "/Library/x/run.sh", App: "com.example.app"}}, snap, nil)["r"]
	var names []string
	for _, x := range g.Grants {
		names = append(names, x.From+":"+x.Name)
	}
	want := []string{"program:Full Disk Access", "app:Accessibility", "program:Microphone", "program:Calendars"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("grants %v, want %v", names, want)
	}
	// An interpreter with no known script has no program grants; the app's stay.
	g = JoinGrants([]GrantQuery{{ID: "r", Program: "/usr/bin/python3", App: "com.example.app"}}, snap, nil)["r"]
	if g.State != GrantsOK || len(g.Grants) != 1 || g.Grants[0].From != "app" {
		t.Errorf("an interpreter without a script: %+v", g)
	}
}

// A privacy source that is not in the snapshot at all is not read: unknown.
func TestJoinGrantsMissingSourceIsUnknown(t *testing.T) {
	snap := &perms.Snapshot{Sources: []perms.Source{{Name: perms.SourcePersonTCC, State: perms.StateOK}},
		Rows: []perms.Row{prow("kTCCServiceCamera", "Camera", "/x", perms.KindPath, "allowed", perms.DBPerson)}}
	if g := JoinGrants([]GrantQuery{{ID: "r", Program: "/x"}}, snap, nil)["r"]; g.State != GrantsUnknown || g.Reason != "not-read" || len(g.Grants) != 0 {
		t.Errorf("%+v", g)
	}
	if g := JoinGrants([]GrantQuery{{ID: "r", Program: "/x"}}, &perms.Snapshot{}, nil)["r"]; g.State != GrantsUnknown {
		t.Errorf("no sources: %+v", g)
	}
}

// A source that could not be read says unknown with its reason, never "no grants".
func TestJoinGrantsUnknownSource(t *testing.T) {
	snap := &perms.Snapshot{Sources: []perms.Source{
		{Name: perms.SourcePersonTCC, State: perms.StateOK},
		{Name: perms.SourceSystemTCC, State: perms.StateUnknown, Reason: "no-access"},
	}, Rows: []perms.Row{prow("kTCCServiceCamera", "Camera", "/x", perms.KindPath, "allowed", perms.DBPerson)}}
	g := JoinGrants([]GrantQuery{{ID: "r", Program: "/x"}}, snap, nil)["r"]
	if g.State != GrantsUnknown || g.Reason != "no-access" || len(g.Grants) != 0 {
		t.Errorf("%+v", g)
	}
	g = JoinGrants([]GrantQuery{{ID: "r", Program: "/x"}}, nil, errors.New("boom"))["r"]
	if g.State != GrantsUnknown || g.Reason != "permissions-unavailable" {
		t.Errorf("%+v", g)
	}
}
