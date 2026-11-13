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

// fake is the test-build mover. It renames an item into <root>/.Trash and
// refuses anything outside the test root, so a test binary cannot reach the
// real Trash. A rename by path is allowed here and nowhere else.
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
	if !strings.HasPrefix(src, resRoot+"/") {
		return "", fmt.Errorf("trash: %s is outside the test root", absPath)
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
