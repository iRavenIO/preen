package perms

import (
	"path/filepath"

	"gitlab.com/koushamad/preen/core/progpath"
)

// lookUpTool is startup's rule for a program: only an absolute path that leads
// to nothing on the system's own volumes is missing; found is present; anything
// else cannot be told. Package progpath holds the look-up that startup and the
// root engine share; this maps its answer the way startup does.
func lookUpTool(p string) string {
	if !filepath.IsAbs(p) {
		return ToolUnknown
	}
	_, f := progpath.LookUp(p, false, progpath.PlainVolume)
	switch f {
	case progpath.FoundNot:
		return ToolMissing
	case progpath.FoundYes:
		return ToolPresent
	}
	return ToolUnknown
}
