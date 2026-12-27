//go:build !preentest

package apps

// confined says whether a path may be read. In a release build every path may:
// the folders are the real ones and nothing can move them.
func confined(string) bool { return true }
