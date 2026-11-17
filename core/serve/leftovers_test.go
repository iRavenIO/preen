package serve

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/perms"
)

func leftoverSnapshot() *perms.Snapshot {
	return &perms.Snapshot{ID: "s1", Taken: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC),
		Sources: []perms.Source{
			{Name: perms.SourcePersonTCC, State: perms.StateOK, Version: 37, Place: perms.PlaceContainer},
			{Name: perms.SourceSystemTCC, State: perms.StateUnknown, Reason: perms.ReasonVault, Detail: perms.ReasonText(perms.ReasonVault)},
			{Name: perms.SourceNotifications, State: perms.StateUnknown, Reason: perms.ReasonMoved, Detail: perms.ReasonText(perms.ReasonMoved)},
			{Name: perms.SourceStartup, State: perms.StateUnknown, Reason: perms.ReasonReadFailed, Detail: "x"},
		},
		Rows: []perms.Row{
			{ID: "r1", Source: perms.SourcePersonTCC, Service: "kTCCServiceCamera", Client: "com.gone.app", Shown: "com.gone.app", ClientKind: perms.KindBundle,
				State: perms.AuthDenied, Remove: perms.RemoveSettings, Tie: perms.Tie{Section: perms.SectionGone, AppID: "com.gone.app"}, Bucket: perms.BucketLeftover, DB: perms.DBPerson, ReadBy: perms.ReadByPerson},
			{ID: "r2", Source: perms.SourcePersonTCC, Service: "kTCCServiceAccessibility", Client: "/opt/x/tool", Shown: "/opt/x/tool", ClientKind: perms.KindPath, Tool: perms.ToolPresent,
				Remove: perms.RemoveSettings, Tie: perms.Tie{Section: perms.SectionUntie, Why: perms.WhyNoBundle}, Bucket: perms.BucketTool, DB: perms.DBPerson, ReadBy: perms.ReadByPerson},
			{ID: "r3", Source: perms.SourcePersonTCC, Service: "kTCCServiceAppleEvents", Client: "com.a", Shown: "com.a", ClientKind: perms.KindBundle, Role: perms.RoleControls,
				Target: "com.b", TargetShown: "com.b", Remove: perms.RemoveTccutil, DB: perms.DBPerson, ReadBy: perms.ReadByPerson},
		}}
}

func TestEventCarriesTheLeftoverSections(t *testing.T) {
	ev := permissionsOf("7", leftoverSnapshot())
	if !reflect.DeepEqual(ev.Leftovers, []string{"r1"}) || !reflect.DeepEqual(ev.CommandLineTools, []string{"r2"}) {
		t.Errorf("leftovers %v tools %v", ev.Leftovers, ev.CommandLineTools)
	}
	if ev.Sources[0].Place != perms.PlaceContainer {
		t.Errorf("place %q", ev.Sources[0].Place)
	}
	if ev.Rows[1].Tool != perms.ToolPresent || ev.Rows[1].DB != perms.DBPerson || ev.Rows[1].ReadBy != perms.ReadByPerson ||
		ev.Rows[1].ServiceKey != "Accessibility" {
		t.Errorf("row %+v", ev.Rows[1])
	}
	if ev.Rows[2].Target != "com.b" {
		t.Errorf("automation row %+v", ev.Rows[2])
	}
	// A source that could not be read is named; the lists are never silently short.
	want := []string{perms.SourceSystemTCC, perms.SourceNotifications}
	if !reflect.DeepEqual(ev.LeftoversUnknown, want) {
		t.Errorf("unknown %v, want %v", ev.LeftoversUnknown, want)
	}
	for _, s := range ev.Sources[1:3] {
		if s.Reason == "" || s.Detail == "" {
			t.Errorf("an unknown source without its reason: %+v", s)
		}
	}
	if ev.FullDiskAccessNeeded {
		t.Error("vault is not a want of Full Disk Access")
	}
}

func TestEventPassesTheWithheldReasonThrough(t *testing.T) {
	s := leftoverSnapshot()
	s.LeftoversWhy = perms.WhyIndexIncomplete
	s.Rows = s.Rows[1:]
	ev := permissionsOf("7", s)
	if ev.LeftoversReason != perms.WhyIndexIncomplete || len(ev.Leftovers) != 0 {
		t.Errorf("%+v", ev)
	}
	b, _ := json.Marshal(ev)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	if string(m["leftovers"]) != "[]" || string(m["tools"]) != `["r2"]` {
		t.Errorf("leftovers %s tools %s", m["leftovers"], m["tools"])
	}
}

func TestEventAddsFieldsAndKeepsTheOldOnes(t *testing.T) {
	b, _ := json.Marshal(permissionsOf("7", leftoverSnapshot()))
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"type", "request_id", "snapshot", "taken", "sources", "apps", "rows", "by_service", "gone", "untied",
		"full_disk_access_needed", "notes", "leftovers", "tools"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
}

// The event's id lists and the per-row bucket of the command line's JSON both
// come from Row.Bucket (cmd/preen permRowOf copies it; its test
// TestPermissionsLeftovers reads the same buckets from the same sim). Here the
// lists are checked against the buckets of every row.
func TestEventListsAgreeWithRowBuckets(t *testing.T) {
	snap := leftoverSnapshot()
	ev := permissionsOf("7", snap)
	var left, tools []string
	for _, r := range snap.Rows {
		switch r.Bucket {
		case perms.BucketLeftover:
			left = append(left, r.ID)
		case perms.BucketTool:
			tools = append(tools, r.ID)
		}
	}
	if !reflect.DeepEqual(ev.Leftovers, left) || !reflect.DeepEqual(ev.CommandLineTools, tools) {
		t.Errorf("event %v %v, buckets %v %v", ev.Leftovers, ev.CommandLineTools, left, tools)
	}
}
