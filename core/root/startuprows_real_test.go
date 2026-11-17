//go:build preentest

package root

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/startup"
)

// T1 of the review of the relay step: the rows of the real reader, on the fake
// system root, go through the real Remove. The reader gives the plist path below
// the fake root; the one place where rows enter this package turns it back into
// the plain logical form, so the name check holds, and the check itself is not
// loosened.

type lcAsk struct {
	mu   sync.Mutex
	asks []string
}

// launchctlOf answers the questions of the reader about the domains of the person
// and says that no job is loaded.
func launchctlOf(a *lcAsk, uid uint32) func(args []string) (int, string, error) {
	return func(args []string) (int, string, error) {
		line := strings.Join(args, " ")
		a.mu.Lock()
		a.asks = append(a.asks, line)
		a.mu.Unlock()
		switch line {
		case "print system", fmt.Sprintf("print gui/%d", uid):
			dom := strings.TrimPrefix(line, "print ")
			return 0, dom + " = {\n\ttype = login\n\thandle = 0\n\tservice count = 0\n\n\tservices = {\n\t}\n\n\tendpoints = {\n\t}\n}\n", nil
		case "print-disabled system", fmt.Sprintf("print-disabled gui/%d", uid):
			return 0, "\n\tdisabled services = {\n\t}\n\n", nil
		case "list":
			return 0, "PID\tStatus\tLabel\n", nil
		}
		return 113, "Could not find service", nil
	}
}

func TestTheRealRowReaderFeedsARealRemove(t *testing.T) {
	w := newST(t)
	readSystemRows = realSystemRows
	var asks lcAsk
	t.Cleanup(startup.SetLaunchctlForTest(launchctlOf(&asks, w.p.UID())))
	t.Cleanup(startup.SetSignerForTest(func(string) (codesig.Facts, error) {
		return codesig.Facts{Kind: codesig.Unsigned}, nil
	}))
	t.Cleanup(startup.SetSelfForTest(os.Getpid(), "/opt/preen/engine", nil, true))
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	v := w.snap()
	row := rowOfView(t, v, "com.d.broken")
	if row.Plist != "/Library/LaunchDaemons/com.d.broken.plist" {
		t.Fatalf("the plist of the row is %q, not the plain logical form", row.Plist)
	}
	if !strings.Contains(strings.Join(row.Actions, ","), "remove") {
		t.Fatalf("actions %v (row %+v, asks %v)", row.Actions, row, asks.asks)
	}
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateDone, "")
	if exists(plist) || len(res.Records) != 1 || res.Restore == nil || !res.Restore.Available {
		t.Fatalf("result %+v, plist there: %v", res, exists(plist))
	}
	rr, err := w.mw.restore(res.Records[0])
	if err != nil || rr.State != StateDone || !exists(plist) {
		t.Fatalf("restore %+v %v", rr, err)
	}
}

// The name check is not loosened: a plist whose name is not its label is refused
// with the real reader too.
func TestTheRealRowReaderStillMeetsTheNameCheck(t *testing.T) {
	w := newST(t)
	readSystemRows = realSystemRows
	var asks lcAsk
	t.Cleanup(startup.SetLaunchctlForTest(launchctlOf(&asks, w.p.UID())))
	t.Cleanup(startup.SetSignerForTest(func(string) (codesig.Facts, error) {
		return codesig.Facts{Kind: codesig.Unsigned}, nil
	}))
	t.Cleanup(startup.SetSelfForTest(os.Getpid(), "/opt/preen/engine", nil, true))
	plist := w.lib("LaunchDaemons", "com.d.file.plist")
	w.write(plist, daemonXML("com.d.other", programKeys("/usr/local/bin/gone")))
	v := w.snap()
	for _, r := range v.Rows {
		if strings.Contains(r.Plist, "com.d.file") && strings.Contains(strings.Join(r.Actions, ","), "remove") {
			t.Errorf("a plist whose name is not its label offers remove: %+v", r)
		}
	}
	if !exists(plist) {
		t.Error("the plist moved")
	}
}
