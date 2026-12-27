//go:build preentest

package perms

// defaultToolState in a test build never looks at the Mac: a test sets
// Inputs.Tool, or the program is unknown.
func defaultToolState(string) string { return ToolUnknown }

// LookUpToolForTest runs the real rule on a path, for a test that builds its
// own files.
func LookUpToolForTest(p string) string { return lookUpTool(p) }
