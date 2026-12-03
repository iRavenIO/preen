//go:build preentest

package scanner

import "gitlab.com/koushamad/preen/core/procs"

// SetPhotosOpenByForTest replaces the look at the open files. It exists in
// test builds only. The returned function puts the old one back.
func SetPhotosOpenByForTest(f func([]procs.OpenTarget) []procs.OpenState) (restore func()) {
	prev := photosOpenBy
	photosOpenBy = f
	return func() { photosOpenBy = prev }
}
