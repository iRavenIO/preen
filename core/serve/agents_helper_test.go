package serve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/agentcheck/act"
	"github.com/iRavenIO/preen/core/paths"
)

// No test reads the real cron table or the real launchd folders, in a plain
// build either: a check that gives no table of its own ends the run.
func init() {
	agentsCrontab = func(context.Context, string, []string) (agentcheck.CronOutput, error) {
		panic("a test reached the real cron table")
	}
	agentsFolders = []string{}
}

// agentsMac gives the check a cron table and launchd folders of the test's own.
func agentsMac(t *testing.T, out agentcheck.CronOutput, folders ...string) {
	t.Helper()
	cron, dirs := agentsCrontab, agentsFolders
	t.Cleanup(func() { agentsCrontab, agentsFolders = cron, dirs })
	agentsCrontab = func(context.Context, string, []string) (agentcheck.CronOutput, error) { return out, nil }
	// Never nil, which would mean the real folders.
	agentsFolders = append([]string{}, folders...)
}

func cronTable(lines string) agentcheck.CronOutput {
	return agentcheck.CronOutput{Stdout: []byte(lines)}
}

// No test reaches the real Trash or reads the real protected places: a test
// that moves gives a mover of its own.
func init() {
	agentsMover = noMover{}
	agentsChecker = func() (act.Checker, error) { return allowAll{}, nil }
}

type noMover struct{}

func (noMover) Move(string) (string, error) { panic("a test reached the move without a fake") }

type allowAll struct{}

func (allowAll) Check(string) paths.Verdict { return paths.Verdict{Allowed: true} }

// agentsFake is a Trash in a folder of the test.
type agentsFake struct {
	dir   string
	fail  bool
	moved []string
}

func (f *agentsFake) Move(p string) (string, error) {
	if f.fail {
		return "", errors.New("no")
	}
	f.moved = append(f.moved, p)
	to := filepath.Join(f.dir, filepath.Base(p))
	return to, os.Rename(p, to)
}

func agentsTrash(t *testing.T) *agentsFake {
	t.Helper()
	old := agentsMover
	t.Cleanup(func() { agentsMover = old })
	f := &agentsFake{dir: t.TempDir()}
	agentsMover = f
	return f
}
