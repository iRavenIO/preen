//go:build preentest

package pkgdir

// systemIsPackage answers false in a test build: no test asks the real system.
// A test that needs another answer sets SystemSays.
func systemIsPackage(string) bool { return false }
