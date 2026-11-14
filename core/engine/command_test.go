//go:build preentest

package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
)

// A fake go: it names the module cache and, for "clean", removes it. Every
// call is logged. No real tool is ever started.
const fakeGo = `#!/bin/sh
echo "$*" >> "$HOME/.fakego.log"
case "$1" in
env) echo "$HOME/go/pkg/mod" ;;
clean) rm -rf "$HOME/go/pkg/mod" ;;
esac
`

func goModulesItem(t *testing.T, e *Engine) scanner.Item {
	t.Helper()
	// A module that is not ready is refused by Engine.Scan, so the scanner is
	// asked directly, as TestListSeamReachesTheScanner does.
	sess, err := e.scanner.Scan(context.Background(), []string{"developer"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.sessions.Add(sess)
	for _, it := range sess.Items() {
		if it.RuleID == "developer.packages.go-modules" {
			return it
		}
	}
	t.Fatalf("no go module cache item: %+v", sess.Items())
	return scanner.Item{}
}

func TestCommandItemIsPlannedAsCommandAndRunByItsTool(t *testing.T) {
	home := fakeHome(t)
	bin := filepath.Join(home, "opt/homebrew/bin/go")
	put(t, bin, fakeGo)
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(home, "go/pkg/mod")
	put(t, filepath.Join(mod, "x/f"), "data")
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, newFakes().seams())
	if err != nil {
		t.Fatal(err)
	}
	it := goModulesItem(t, e)
	if it.Path != mod || strings.Join(it.Command, " ") != "clean -modcache" {
		t.Fatalf("%+v", it)
	}
	calls := func() string {
		b, _ := os.ReadFile(filepath.Join(home, ".fakego.log"))
		return string(b)
	}
	makePlan := func() *plan.Plan {
		p, err := e.Plan(plan.Request{Session: it.Session, Items: []string{it.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Accepted) != 1 || p.Accepted[0].Action != plan.ActionCommand || string(p.Accepted[0].Action) != "command" {
			t.Fatalf("plan %+v", p)
		}
		return p
	}

	// A dry run asks where the data is, and nothing more.
	var dry []executor.Result
	if _, err := e.Execute(context.Background(), makePlan().ID, true, func(r executor.Result) { dry = append(dry, r) }); err != nil {
		t.Fatal(err)
	}
	if len(dry) != 1 || dry[0].State != executor.Deleted || !dry[0].DryRun {
		t.Fatalf("%+v", dry)
	}
	if strings.Contains(calls(), "clean") {
		t.Errorf("a dry run ran the removing command: %q", calls())
	}
	if _, err := os.Stat(mod); err != nil {
		t.Errorf("a dry run removed the cache: %v", err)
	}

	// A real run removes it through the tool.
	var real []executor.Result
	if _, err := e.Execute(context.Background(), makePlan().ID, false, func(r executor.Result) { real = append(real, r) }); err != nil {
		t.Fatal(err)
	}
	if len(real) != 1 || real[0].State != executor.Deleted || real[0].DryRun {
		t.Fatalf("%+v", real)
	}
	if _, err := os.Stat(mod); err == nil {
		t.Error("the cache is still there")
	}
	if got := strings.Count(calls(), "clean -modcache"); got != 1 {
		t.Errorf("clean ran %d times: %q", got, calls())
	}
	var last records.Record
	err = e.Records().ReadEntries(func(en records.Entry) error {
		if en.Run == nil && !en.Record.DryRun {
			last = en.Record
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.Binary != bin || strings.Join(last.Args, " ") != "clean -modcache" || last.Exit == nil || *last.Exit != 0 {
		t.Errorf("log %+v", last)
	}
}
