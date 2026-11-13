//go:build !preentest

package engine

// hookSeams does nothing in a release build: the real process list is always
// used.
func hookSeams(*seams) {}
