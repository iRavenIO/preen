//go:build !darwin

package codesig

type entry struct {
	mode     uint32
	size     int64
	dev, ino uint64
}

func (e entry) isLink() bool      { return false }
func (e entry) isDir() bool       { return false }
func (e entry) isRegular() bool   { return false }
func (e entry) same(o entry) bool { return false }

func lookChain(string) (entry, error) { return entry{}, ErrNotDarwin }
