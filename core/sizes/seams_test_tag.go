//go:build preentest

package sizes

import "github.com/iRavenIO/preen/core/fsx"

// SetListForTest lets a test change what a folder's listing says. It returns
// the function that puts the real listing back.
func SetListForTest(change func(*fsx.Detail)) func() {
	real := listDetail
	listDetail = func(d *fsx.Dir) ([]fsx.Detail, error) {
		list, err := real(d)
		for i := range list {
			change(&list[i])
		}
		return list, err
	}
	return func() { listDetail = real }
}
