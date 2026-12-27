//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/wifi/wifitest"
)

func TestWifiForgetLogsCountsAndNoName(t *testing.T) {
	w, p := btmPerson(t)
	f := wifitest.New(t, "SecretPlace", "OtherPlace")
	res, err := WifiForgetFor(context.Background(), w.log, p, "en1", []string{"SecretPlace", "NeverSeenPlace"})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != StateFailed || len(res.States) != 2 || len(f.Removals()) != 1 {
		t.Fatalf("%+v %q", res, f.Removals())
	}
	lines, err := json.Marshal([]any{w.log.lines, res})
	if err != nil {
		t.Fatal(err)
	}
	all := string(lines)
	if !strings.Contains(all, "asked to forget 2, gone 1") {
		t.Errorf("no count in %s", all)
	}
	if strings.Contains(all, "Place") {
		t.Errorf("a name is in the log or the result: %s", all)
	}
}

func TestWifiForgetRefusesAReplacedTool(t *testing.T) {
	w, p := btmPerson(t)
	f := wifitest.New(t, "SecretPlace")
	root, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	// A tool that anyone can write is not the system's.
	if err := os.Chmod(root+"/usr/sbin/networksetup", 0o777); err != nil {
		t.Fatal(err)
	}
	res, err := WifiForgetFor(context.Background(), w.log, p, "en1", []string{"SecretPlace"})
	if err != nil || res.States != nil || res.State == StateDone || len(f.Removals()) != 0 {
		t.Fatalf("%+v %v %q", res, err, f.Removals())
	}
	if strings.Contains(res.Detail, "SecretPlace") {
		t.Error("the detail names a network")
	}
}
