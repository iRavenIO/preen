package paths

import (
	"errors"
	"path/filepath"
)

// SystemRoot returns the folder that the system app folders live under.
// In a release build it is "/" and nothing can change it: there is no
// setting, variable, parameter or request behind it. In a test build it
// is the folder set by SetSystemRootForTest, and with none set it is an
// error, so every caller fails closed.
func SystemRoot() (string, error) {
	plain, resolved := sysRoot()
	if plain == "" || resolved == "" {
		return "", errors.New("paths: system root unknown")
	}
	return plain, nil
}

// SystemPath maps an absolute, clean path such as "/Applications" below
// the system root: "/Applications" in a release build, and a path inside
// the fake system root in a test build.
func SystemPath(name string) (string, error) {
	if !filepath.IsAbs(name) || !isClean(name) {
		return "", errors.New("paths: system path must be absolute and clean: " + name)
	}
	root, err := SystemRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, name), nil
}
