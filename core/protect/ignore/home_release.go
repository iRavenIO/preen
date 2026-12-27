//go:build !preentest

package ignore

// testHome is empty in a release build: no seam moves the list.
func testHome() string { return "" }
