package apps

import (
	"fmt"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/paths"
)

// Root is one folder the index reads apps from.
type Root struct {
	// Name is what the folder stands for: "/Applications", "~/Applications",
	// and so on. It is the same in every build.
	Name string
	// Path is the resolved folder that is really opened. In a release build
	// it is the real folder; in a test build it lies below the fake root.
	Path string
	// System marks Apple's own apps. They are read for ids only.
	System bool
	// Home marks the folder inside the home, where a missing folder is normal.
	Home bool
	// Required marks a folder that every Mac has. If it is missing the index
	// is incomplete.
	Required bool
}

// Names of the roots.
const (
	RootApplications     = "/Applications"
	RootUtilities        = "/Applications/Utilities"
	RootHomeApplications = "~/Applications"
	RootSystemApps       = "/System/Applications"
	RootSystemUtilities  = "/System/Applications/Utilities"
)

// Roots lists the folders the index reads, in the order it reads them. With
// no usable home folder, and in a test build with no fake root, it returns an
// error: nothing is read from a place that cannot be vouched for.
func Roots() ([]Root, error) {
	plain, err := paths.Expand("~")
	if err != nil {
		return nil, fmt.Errorf("apps: %w", err)
	}
	return RootsFor(plain)
}

// RootsFor is Roots for the home folder of a named person: an engine that
// runs as root reads the apps of the person it acts for, not of root. The
// home must be an absolute, clean path; the system roots are the same as for
// Roots.
func RootsFor(plainHome string) ([]Root, error) {
	if !filepath.IsAbs(plainHome) || filepath.Clean(plainHome) != plainHome {
		return nil, fmt.Errorf("apps: home folder %q is not a clean absolute path", plainHome)
	}
	home, err := filepath.EvalSymlinks(plainHome)
	if err != nil {
		return nil, fmt.Errorf("apps: home folder: %w", err)
	}
	spec := []struct {
		name                   string
		system, isHome, needed bool
	}{
		{RootApplications, false, false, true},
		{RootUtilities, false, false, false},
		{RootHomeApplications, false, true, false},
		{RootSystemApps, true, false, true},
		{RootSystemUtilities, true, false, false},
	}
	// The system roots stand below the system root: "/" in a release build, a
	// fake folder beside the fake home in a test build. Its link-resolved form
	// is used, as the home's is, because the folders are opened with no link
	// allowed.
	sysBase, err := paths.SystemRoot()
	if err != nil {
		return nil, fmt.Errorf("apps: %w", err)
	}
	sysRes, err := filepath.EvalSymlinks(sysBase)
	if err != nil {
		return nil, fmt.Errorf("apps: system root: %w", err)
	}
	out := make([]Root, 0, len(spec))
	for _, s := range spec {
		var p string
		if s.isHome {
			p = filepath.Join(home, "Applications")
		} else {
			// SystemPath checks the name; its result is the same below the
			// plain system root.
			if _, err := paths.SystemPath(s.name); err != nil {
				return nil, fmt.Errorf("apps: %w", err)
			}
			p = filepath.Join(sysRes, s.name)
		}
		out = append(out, Root{Name: s.name, Path: p, System: s.system, Home: s.isHome, Required: s.needed})
	}
	return out, nil
}

// AppRoot returns the folder that stands for /Applications: the real one in a
// release build, a folder below the fake root in a test build.
func AppRoot() (string, error) {
	rs, err := Roots()
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		if r.Name == RootApplications {
			return r.Path, nil
		}
	}
	return "", fmt.Errorf("apps: no %s root", RootApplications)
}
