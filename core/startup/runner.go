package startup

import "context"

// startFunc is the step that starts launchctl with an argument list. In a
// release build it is the one that goes through package owner; a test passes
// a stand-in that records what it was given.
type startFunc func(ctx context.Context, args []string) (runOutput, error)

// runRead starts launchctl through start with one of the read forms and
// nothing else: the check comes first, and start is not called for a list the
// check refuses.
func runRead(ctx context.Context, args []string, start startFunc) (runOutput, error) {
	if err := vetArgs(args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, append([]string(nil), args...))
}

// runChange is runRead for the four forms that change a login item of the
// person's own domain.
func runChange(ctx context.Context, args []string, start startFunc) (runOutput, error) {
	if err := vetChangeArgs(args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, append([]string(nil), args...))
}

// runReadFor is runRead for a person whose user id is given, not the engine's
// own. The check comes first here too.
func runReadFor(ctx context.Context, uid uint32, args []string, start startFunc) (runOutput, error) {
	if err := vetArgsFor(args, uid); err != nil {
		return runOutput{}, err
	}
	return start(ctx, append([]string(nil), args...))
}
