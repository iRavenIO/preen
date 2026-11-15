//go:build preentest

package main

import (
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/startup"
)

// The sentence of a result follows the action and what the read afterwards
// showed, so that it never says something the other lines contradict.
func TestResultSentencesFollowTheActionAndTheReadBack(t *testing.T) {
	for _, c := range []struct {
		name    string
		res     startup.Result
		has     []string
		hasNone []string
	}{
		{"unverified", startup.Result{Action: startup.ActionOff, Reason: startup.ReasonUnverified},
			[]string{"could not read the state of launchd afterwards", "not known what changed"}, []string{"ended well"}},
		{"disable failed, still on", startup.Result{Action: startup.ActionOff, Reason: startup.ReasonDisableFailed, Enabled: startup.On, Loaded: startup.No},
			[]string{"switch was not written", "switched on, not loaded"}, []string{"nothing changed"}},
		{"disable failed, nothing read", startup.Result{Action: startup.ActionOff, Reason: startup.ReasonDisableFailed},
			[]string{"switch was not written"}, []string{"read afterwards showed"}},
		{"stop failed on disable", startup.Result{Action: startup.ActionOff, Reason: startup.ReasonStopFailed},
			[]string{"off from the next login", "still runs now"}, []string{"not moved"}},
		{"stop failed on remove", startup.Result{Action: startup.ActionRemove, Reason: startup.ReasonStopFailed},
			[]string{"could not be stopped", "the plist was not moved"}, []string{"off from the next login"}},
		{"other reasons keep the table", startup.Result{Action: startup.ActionOn, Reason: startup.ReasonApple},
			[]string{"belongs to macOS or to Apple"}, nil},
	} {
		got := startupResultSentence(c.res)
		for _, s := range c.has {
			if !strings.Contains(got, s) {
				t.Errorf("%s: %q lacks %q", c.name, got, s)
			}
		}
		for _, s := range c.hasNone {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q holds %q", c.name, got, s)
			}
		}
	}
	if s := startupReason(startup.ReasonThisSession); !strings.Contains(s, "cannot tell whether it runs") {
		t.Errorf("this-session: %q", s)
	}
}
