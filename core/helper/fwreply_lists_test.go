//go:build preentest

package helper

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

func TestFwStateListFields(t *testing.T) {
	v := firewall.View{
		State: firewall.State{Version: 1, Lists: map[string]bool{"trackers": true, "malware": false, "u-0123456789ab": false}},
		Lists: map[string]firewall.ListInfo{
			"trackers": {Available: true, Name: "Trackers and ads", Source: "Example hosts", Licence: "MIT", Domains: 12345, Version: 202612051200},
			"malware":  {},
		},
		UserLists: []firewall.UserListInfo{
			{ID: "u-0123456789ab", Name: "Work", Action: "allow", Added: 1764950400, Domains: 3},
			{ID: "u-ba9876543210", Name: "Kids", Action: "block", Added: 1764950500, Domains: 2},
		},
	}
	got := string(fwStateReply("r1", v))
	for _, want := range []string{
		`"lists":[{"id":"malware","on":false,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,"category":"security","action":"block","builtin":true,"default":true},` +
			`{"id":"phishing","on":true,`,
		`{"id":"trackers","on":true,"available":true,"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":12345,"version":202612051200,"category":"ads","action":"block","builtin":true,"default":false}`,
		`{"id":"fakenews","on":false,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,"category":"content","action":"block","builtin":true,"default":false},` +
			`{"id":"geo-kp","on":true,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,"category":"geography","action":"block","builtin":true,"default":true,"country":"KP","reason":"Waiting for data. Sign in to get it."},` +
			`{"id":"geo-ir","on":true,"available":false,"name":"","source":"","licence":"","domains":0,"version":0,"category":"geography","action":"block","builtin":true,"default":true,"country":"IR","reason":"Waiting for data. Sign in to get it."},` +
			`{"id":"u-0123456789ab","on":false,"available":true,"name":"Work","source":"","licence":"","domains":3,"version":1764950400,"category":"custom","action":"allow","builtin":false,"default":true},` +
			`{"id":"u-ba9876543210","on":true,"available":true,"name":"Kids","source":"","licence":"","domains":2,"version":1764950500,"category":"custom","action":"block","builtin":false,"default":true}]`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("reply\n got %s\nwant %s", got, want)
		}
	}
	// Only a list that is on and has no data says why: not one that is off,
	// has data or is the person's own.
	var rs fwStateMsg
	if err := json.Unmarshal([]byte(got), &rs); err != nil {
		t.Fatal(err)
	}
	for _, l := range rs.Lists {
		if (l.Reason != "") != (l.On && !l.Available) {
			t.Errorf("%s: on %v, available %v, reason %q", l.ID, l.On, l.Available, l.Reason)
		}
	}
	// A damaged data file is named as damaged, and only where it is on.
	bad := v
	bad.Lists = map[string]firewall.ListInfo{"phishing": {Damaged: true}, "malware": {Damaged: true}}
	var dm fwStateMsg
	if err := json.Unmarshal(fwStateReply("r3", bad), &dm); err != nil {
		t.Fatal(err)
	}
	for _, l := range dm.Lists {
		if l.ID == "phishing" && l.Reason != firewall.ReasonDamagedData || l.ID == "malware" && l.Reason != "" {
			t.Errorf("%s: reason %q", l.ID, l.Reason)
		}
	}
	// The catalogue order, then the own lists.
	var m fwStateMsg
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range m.Lists {
		ids = append(ids, l.ID)
	}
	want := append(firewall.ListIDs(), "u-0123456789ab", "u-ba9876543210")
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("order %v", ids)
	}
	// A view without list data says every built-in list is unavailable.
	got = string(fwStateReply("r2", firewall.View{}))
	if strings.Count(got, `"available":false,"name":"","source":"","licence":"","domains":0,"version":0`) != len(firewall.ListIDs()) {
		t.Fatalf("reply %s", got)
	}
}

func TestFwStateAtMost60Lists(t *testing.T) {
	var v firewall.View
	for i := 0; i < firewall.MaxUserLists+5; i++ {
		v.UserLists = append(v.UserLists, firewall.UserListInfo{ID: "u-" + strings.Repeat("0", 10) + string(rune('a'+i%6)) + string(rune('a'+i/6)), Name: "L", Action: "block"})
	}
	var m fwStateMsg
	if err := json.Unmarshal(fwStateReply("r", v), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Lists) != 60 || len(m.Lists) != len(firewall.Catalogue())+firewall.MaxUserLists {
		t.Fatalf("%d lists", len(m.Lists))
	}
}
