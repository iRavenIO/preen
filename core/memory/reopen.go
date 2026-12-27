package memory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrReopenNotSame says the bundle at the path is not the app that was quit.
var ErrReopenNotSame = errors.New("the app at that place is not the one that was quit")

// ErrReopenFailed says macOS did not open the app.
var ErrReopenFailed = errors.New("macOS did not open the app")

// ReopenApp opens the application bundle at bundlePath again, without
// bringing it to the front, after checking that its bundle id is id. It is
// for an app that a clean quit; it never opens anything else.
func ReopenApp(ctx context.Context, bundlePath, id string) error {
	if !filepath.IsAbs(bundlePath) || filepath.Clean(bundlePath) != bundlePath || !strings.HasSuffix(bundlePath, ".app") {
		return fmt.Errorf("reopen: %q is not an app bundle path", bundlePath)
	}
	if id == "" {
		return errors.New("reopen: no bundle id")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	res, installed := openApp(bundlePath, id)
	if !installed {
		return errors.New("reopen: this engine cannot open apps")
	}
	switch res {
	case 1:
		return nil
	case 2:
		return ErrReopenNotSame
	}
	return ErrReopenFailed
}
