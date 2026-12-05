//go:build preentest

package helper

import (
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/firewall"
)

func TestFwStateListFields(t *testing.T) {
	v := firewall.View{
		State: firewall.State{Version: 1, Lists: map[string]bool{"trackers": true}},
		Lists: map[string]firewall.ListInfo{
			"trackers": {Available: true, Name: "Trackers and ads", Source: "Example hosts", Licence: "MIT", Domains: 12345, Version: 202612051200},
			"malware":  {},
		},
	}
	got := string(fwStateReply("r1", v))
	want := `"lists":[{"id":"malware","on":false,"available":false,"name":"","source":"","licence":"","domains":0,"version":0},` +
		`{"id":"trackers","on":true,"available":true,"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":12345,"version":202612051200}]`
	if !strings.Contains(got, want) {
		t.Fatalf("reply\n got %s\nwant %s", got, want)
	}
	// A view without list data says every list is unavailable.
	got = string(fwStateReply("r2", firewall.View{}))
	if strings.Count(got, `"available":false,"name":"","source":"","licence":"","domains":0,"version":0`) != 2 {
		t.Fatalf("reply %s", got)
	}
}
