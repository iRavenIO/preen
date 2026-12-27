//go:build preentest

package root

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func btmPerson(t *testing.T) (*world, Person) {
	t.Helper()
	w := peerWorld(t)
	p, err := FromPeer(w.uid)
	if err != nil {
		t.Fatal(err)
	}
	return w, p
}

func TestBTMResetOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		out    BTMOutput
		err    error
		state  string
		reason string
	}{
		{"done", BTMOutput{Exit: 0}, nil, StateDone, ""},
		{"non-zero", BTMOutput{Exit: 1, Stderr: "Operation not permitted\nmore"}, nil, StateFailed, ReasonOutcomeUnknown},
		{"auth refused", BTMOutput{Exit: 1, Stderr: "Error obtaining right com.apple.auth.admin: errAuthorizationInteractionNotAllowed"}, nil, StateFailed, ReasonResetRefused},
		{"other status with no auth error", BTMOutput{Exit: 2, Stderr: "something else"}, nil, StateFailed, ReasonOutcomeUnknown},
		{"timeout", BTMOutput{Exit: -1, TimedOut: true}, nil, StateFailed, ReasonOutcomeUnknown},
		{"signal", BTMOutput{Exit: -1, Signaled: true}, nil, StateFailed, ReasonOutcomeUnknown},
		{"cancel", BTMOutput{Exit: -1, Canceled: true}, nil, StateFailed, ReasonOutcomeUnknown},
		{"no start", BTMOutput{}, errors.New("not vetted"), StateFailed, ReasonRunError},
		{"error after start", BTMOutput{Exit: 0, AfterStart: true}, errors.New("wait failed"), StateFailed, ReasonOutcomeUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, p := btmPerson(t)
			var seen [][]string
			t.Cleanup(SetBTMForTest(func(_ context.Context, args []string) (BTMOutput, error) {
				seen = append(seen, args)
				return c.out, c.err
			}))
			res, err := BTMResetFor(context.Background(), w.log, p, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if res.State != c.state || res.Reason != c.reason {
				t.Fatalf("result %s/%s, want %s/%s (%s)", res.State, res.Reason, c.state, c.reason, res.Detail)
			}
			if len(seen) != 1 || !slices.Equal(seen[0], []string{"resetbtm"}) {
				t.Errorf("runs %q", seen)
			}
			if c.name == "non-zero" && (res.Detail != "sfltool ended with status 1: Operation not permitted" || res.Runs[0].Exit != 1) {
				t.Errorf("detail %q runs %+v", res.Detail, res.Runs)
			}
			if c.name == "error after start" && res.Detail != "sfltool started, then: wait failed" {
				t.Errorf("detail %q", res.Detail)
			}
			if got := w.log.states(); got != "btm-reset:asked,btm-reset:"+c.state {
				t.Errorf("lines %v", got)
			}
			last := w.log.lines[len(w.log.lines)-1]
			if last.Person != p.UID() || last.Reason != c.reason || len(last.Runs) != 1 || last.Runs[0].Form != "resetbtm" {
				t.Errorf("outcome line %+v", last)
			}
		})
	}
}

// A dry run runs nothing and writes nothing.
func TestBTMResetDryRunRunsNothing(t *testing.T) {
	w, p := btmPerson(t)
	t.Cleanup(SetBTMForTest(func(context.Context, []string) (BTMOutput, error) { t.Error("ran"); return BTMOutput{}, nil }))
	res, err := BTMResetFor(context.Background(), w.log, p, Options{DryRun: true})
	if err != nil || res.State != StateWould || len(res.Steps) != 1 || len(w.log.lines) != 0 {
		t.Fatalf("%+v %v lines %v", res, err, w.log.states())
	}
}

// When the asked line cannot be written the program never runs.
func TestBTMResetStopsWhenAskedCannotBeWritten(t *testing.T) {
	w, p := btmPerson(t)
	w.log.failOn = "asked"
	ran := false
	t.Cleanup(SetBTMForTest(func(context.Context, []string) (BTMOutput, error) { ran = true; return BTMOutput{}, nil }))
	res, _ := BTMResetFor(context.Background(), w.log, p, Options{})
	if ran || res.Reason != ReasonLogFailed {
		t.Fatalf("ran %v, result %+v", ran, res)
	}
}

// Not root, or a person no constructor made: refused, nothing runs.
func TestBTMResetRefusedAtTheGate(t *testing.T) {
	w, p := btmPerson(t)
	ran := false
	t.Cleanup(SetBTMForTest(func(context.Context, []string) (BTMOutput, error) { ran = true; return BTMOutput{}, nil }))
	res, _ := BTMResetFor(context.Background(), w.log, Person{}, Options{})
	if res.State != StateRefused || res.Reason != ReasonNoPerson {
		t.Errorf("hand-made person: %+v", res)
	}
	t.Cleanup(SetEffectiveUIDForTest(501))
	res, _ = BTMResetFor(context.Background(), w.log, p, Options{})
	if res.State != StateRefused || res.Reason != ReasonNeedsRoot || ran {
		t.Errorf("not root: %+v ran %v", res, ran)
	}
}

// The run does not follow the cancel of the request: a closed window or a
// cancel cannot stop sfltool part way. Only its own time limit can.
func TestBTMResetIgnoresTheCancelOfTheRequest(t *testing.T) {
	w, p := btmPerson(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var runErr error
	var done <-chan struct{}
	t.Cleanup(SetBTMForTest(func(c context.Context, _ []string) (BTMOutput, error) {
		cancel() // the window goes away while sfltool runs
		runErr, done = c.Err(), c.Done()
		return BTMOutput{Exit: 0}, nil
	}))
	res, err := BTMResetFor(ctx, w.log, p, Options{})
	if err != nil || res.State != StateDone {
		t.Fatalf("%+v %v", res, err)
	}
	if runErr != nil || done != nil {
		t.Fatalf("the run saw the cancel of the request (err %v, done %v)", runErr, done != nil)
	}
}

// A dry run checks the program: a program that fails the check gives no
// "would run".
func TestBTMResetDryRunVetsTheProgram(t *testing.T) {
	w, p := btmPerson(t)
	t.Cleanup(SetBTMVetForTest(func() error { return errors.New("not sealed") }))
	t.Cleanup(SetBTMForTest(func(context.Context, []string) (BTMOutput, error) { t.Error("ran"); return BTMOutput{}, nil }))
	res, err := BTMResetFor(context.Background(), w.log, p, Options{DryRun: true})
	if err != nil || res.State != StateRefused || res.Reason != ReasonNotSealed || len(w.log.lines) != 0 {
		t.Fatalf("%+v %v lines %v", res, err, w.log.states())
	}
}
