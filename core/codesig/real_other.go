//go:build !darwin

package codesig

func realReader(string, bool) (Info, error) { return Info{}, ErrNotDarwin }

func realStrict(string, bool) (Info, error) { return Info{}, ErrNotDarwin }
