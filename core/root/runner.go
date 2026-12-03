package root

import "context"

// runOutput is what a finished launchctl left behind.
type runOutput struct {
	Exit   int
	Stdout string
	Stderr string
	// TimedOut and Canceled say that the command was stopped, by its timeout or
	// because the caller stopped waiting. Incomplete says that the output may
	// lack its end, and Cut that it was cut at its limit.
	TimedOut   bool
	Canceled   bool
	Incomplete bool
	Cut        bool
	// Signaled says that the program was ended by a signal.
	Signaled bool
}

// startFunc is the step that starts launchctl with an argument list. In a
// release build it is the one that goes through package owner; a test passes
// a stand-in that records what it was given.
type startFunc func(ctx context.Context, args []string) (runOutput, error)

// runVetted starts launchctl through start with one of the forms of vetArgs
// and nothing else: the check comes first, and start is not called for a list
// the check refuses.
func runVetted(ctx context.Context, c caller, args []string, start startFunc) (runOutput, error) {
	if err := vetArgs(c, args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, append([]string(nil), args...))
}

// runForm builds the argument list of one form of the switch actions from a
// checked label and runs it through runVetted.
func runForm(ctx context.Context, c caller, f daemonForm, label string, start startFunc) (runOutput, error) {
	args, err := formArgs(f, label)
	if err != nil {
		return runOutput{}, err
	}
	return runVetted(ctx, c, args, start)
}

// runVettedAgent starts launchctl through start with the one form that stops an
// agent of the person with the user id uid, and nothing else.
func runVettedAgent(ctx context.Context, c caller, uid uint32, args []string, start startFunc) (runOutput, error) {
	if err := vetAgentArgs(c, uid, args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, append([]string(nil), args...))
}
