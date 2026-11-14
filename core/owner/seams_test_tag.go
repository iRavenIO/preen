//go:build preentest

package owner

import (
	"os"
	"path/filepath"
	"sync"

	"gitlab.com/koushamad/preen/core/paths"
)

var (
	uidMu       sync.Mutex
	uidOverride *uint32
)

// candidatePath looks an absolute candidate up below the fake root, the way
// paths maps "~". With no test root set it fails, so a test build never runs
// a real tool.
func candidatePath(p string) (string, error) {
	root, err := paths.Expand("~")
	if err != nil {
		return "", err
	}
	return filepath.Join(root, p), nil
}

func currentUID() uint32 {
	uidMu.Lock()
	defer uidMu.Unlock()
	if uidOverride != nil {
		return *uidOverride
	}
	return uint32(os.Getuid())
}

// SetUIDForTest sets the user id that ownership is checked against. It exists
// only in test builds. The returned function puts the previous setting back.
func SetUIDForTest(uid uint32) (restore func()) {
	uidMu.Lock()
	prev := uidOverride
	uidOverride = &uid
	uidMu.Unlock()
	return func() {
		uidMu.Lock()
		uidOverride = prev
		uidMu.Unlock()
	}
}
