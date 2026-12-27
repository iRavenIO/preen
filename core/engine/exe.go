package engine

import (
	"os"
	"path/filepath"
)

// realExe is the executable that runs this engine, with its links resolved. A
// bundle that holds it is never moved.
func realExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
