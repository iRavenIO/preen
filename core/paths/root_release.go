//go:build !preentest

package paths

// root returns the home folder and its symlink-resolved form. In a
// release build it is always the user's home; nothing can move it.
func root() (plain, resolved string) {
	loadHome()
	return homePlain, homeResolved
}
