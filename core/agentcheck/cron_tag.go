//go:build preentest

package agentcheck

import "context"

// A test build never reads the real cron table: without a runner from the
// options there is none.
func runCrontab(context.Context, string, []string) (CronOutput, error) {
	return CronOutput{Exit: 1, Stderr: []byte("crontab: no crontab for a test build")}, nil
}
