//go:build !preentest

package paths

// root returns the home folder and its symlink-resolved form. In a
// release build it is always the user's home; nothing can move it.
func root() (plain, resolved string) {
	loadHome()
	return homePlain, homeResolved
}

// sysRoot returns the system root and its symlink-resolved form. In a
// release build it is always "/": there is no variable behind it, so
// nothing can move it.
func sysRoot() (plain, resolved string) {
	return "/", "/"
}
