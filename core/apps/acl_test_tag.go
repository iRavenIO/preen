//go:build preentest

package apps

import "sync"

var (
	aclMu   sync.Mutex
	aclStub func(dir string) (bool, error)
)

// folderHasACL is the test stand-in for the access-list read. By default no
// folder has a list.
func folderHasACL(dir string) (bool, error) {
	aclMu.Lock()
	f := aclStub
	aclMu.Unlock()
	if f == nil {
		return false, nil
	}
	return f(dir)
}

// SetFolderACLForTest replaces the read of a folder's access list. It exists
// only in test builds. The returned function puts the previous one back.
func SetFolderACLForTest(f func(dir string) (bool, error)) (restore func()) {
	aclMu.Lock()
	prev := aclStub
	aclStub = f
	aclMu.Unlock()
	return func() {
		aclMu.Lock()
		aclStub = prev
		aclMu.Unlock()
	}
}
