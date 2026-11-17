//go:build !preentest

package perms

// defaultToolState is the look-up of a program on this Mac.
func defaultToolState(p string) string { return lookUpTool(p) }
