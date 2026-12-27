package main

import (
	"context"
	"testing"

	"github.com/iRavenIO/preen/core/agentcheck"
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
