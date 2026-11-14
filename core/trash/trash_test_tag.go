//go:build preentest

package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
)

// fake is the test-build mover. It renames an item into <home>/.Trash and
// refuses anything outside the fake home and the fake system root, so a test
// binary cannot reach the real Trash or the real /Applications. A rename by
// path is allowed here and nowhere else.
//
// With no fake home set, nothing is moved. With the fake system root set too,
// an item below it is moved as well, into the fake home's Trash; with no fake
// system root set only the fake home is accepted, as it was before the system
// root existed.
type fake struct{}

// Default returns the stand-in mover.
func Default() Mover { return fake{} }

func (fake) Move(absPath string) (string, error) {
	if !paths.TestRootSet() {
		return "", errors.New("trash: no test root is set")
	}
	root, err := paths.Expand("~")
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	resRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	if !filepath.IsAbs(absPath) || filepath.Clean(absPath) != absPath || strings.IndexByte(absPath, 0) >= 0 {
		return "", fmt.Errorf("trash: not a clean absolute path: %q", absPath)
	}
	// The parent is resolved, the item itself is not: a link is moved as a link.
	parent, err := filepath.EvalSymlinks(filepath.Dir(absPath))
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	name := filepath.Base(absPath)
	src := filepath.Join(parent, name)
	trashDir := filepath.Join(resRoot, ".Trash")
	// The fake home is always allowed. The fake system root is allowed only
	// when it is set, and the two never overlap (the paths package panics
	// when a test tries it).
	allowed := []string{resRoot}
	if paths.SystemRootSet() {
		sys, err := paths.SystemRoot()
		if err != nil {
			return "", fmt.Errorf("trash: %w", err)
		}
		resSys, err := filepath.EvalSymlinks(sys)
		if err != nil {
			return "", fmt.Errorf("trash: %w", err)
		}
		allowed = append(allowed, resSys)
	}
	inside := false
	for _, root := range allowed {
		if strings.HasPrefix(src, root+"/") {
			inside = true
		}
	}
	if !inside {
		return "", fmt.Errorf("trash: %s is outside the test roots", absPath)
	}
	if src == trashDir || strings.HasPrefix(src, trashDir+"/") {
		return "", errors.New("trash: item is already in the Trash")
	}
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	if fi, err := os.Lstat(trashDir); err != nil || !fi.IsDir() {
		return "", errors.New("trash: the Trash is not a folder")
	}
	dst := filepath.Join(trashDir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(trashDir, fmt.Sprintf("%s %d", name, i))
	}
	if err := os.Rename(src, dst); err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	return dst, nil
}
