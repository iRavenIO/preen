//go:build !darwin

package codesig

func realReader(string, bool) (Info, error) { return Info{}, ErrNotDarwin }
