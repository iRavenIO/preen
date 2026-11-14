package apps

import (
	"errors"
	"strings"
)

// KnownToLaunchServices asks Launch Services, the same way the index does,
// whether an app with the bundle id exists anywhere on this Mac. It asks for
// the id as written and for its lower-case form; found on either is known. An
// error means it could not be asked, and no answer is then given: a caller
// that decides on removal must treat an error as "may be installed". An empty
// id, or one that holds a zero byte, is an error and is never asked.
//
// The plan and the executor use it to check a leftover again, so that an app
// installed after the scan keeps its data.
func KnownToLaunchServices(id string) (known bool, err error) {
	if id == "" || strings.IndexByte(id, 0) >= 0 {
		return false, errors.New("apps: not a bundle id")
	}
	forms := []string{id}
	if low := strings.ToLower(id); low != id {
		forms = append(forms, low)
	}
	var first error
	for _, f := range forms {
		found, err := launchServices(f)
		switch {
		case err != nil:
			if first == nil {
				first = err
			}
		case found:
			return true, nil
		}
	}
	if first != nil {
		return false, first
	}
	return false, nil
}
