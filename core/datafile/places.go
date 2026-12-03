package datafile

import (
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
)

// Places says where a kind's files are. An empty field means there is none.
type Places struct {
	// BuiltIn is the full path of the file inside the app.
	BuiltIn string
	// Slot is the folder of the update file, <Slot>/<kind>.pdat.
	Slot string
}

const (
	userSlotRel = "~/Library/Application Support/Preen/data"
	rootSlot    = "/Library/Application Support/Preen/data"
)

// DefaultPlaces gives the places of a kind. The built-in file exists only when
// the program runs from inside an app bundle (Contents/MacOS or
// Contents/Helpers). Nothing comes from the environment.
func DefaultPlaces(kind string, root bool) Places {
	var p Places
	if b, ok := testBuiltIn(kind); ok {
		p.BuiltIn = b
	} else {
		p.BuiltIn = bundleFile(kind)
	}
	if root {
		p.Slot = rootSlot
	} else if s, err := paths.Expand(userSlotRel); err == nil {
		p.Slot = s
	}
	return p
}

func bundleFile(kind string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	contents := filepath.Dir(dir)
	if n := filepath.Base(dir); n != "MacOS" && n != "Helpers" {
		return ""
	}
	if filepath.Base(contents) != "Contents" || !strings.HasSuffix(filepath.Base(filepath.Dir(contents)), ".app") {
		return ""
	}
	return filepath.Join(contents, "Resources", "data", kind+".pdat")
}
