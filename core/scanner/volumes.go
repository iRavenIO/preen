package scanner

import (
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/sys/unix"
)

// volInfo is what otherVolumes needs to know about one entry of /Volumes.
type volInfo struct {
	dev uint64
	dir bool // a real directory, not a link
}

// otherVolumes returns the entries of root that are real directories on a
// device other than root's own and other than the home folder's. It only
// lists root and asks stat about each entry, and never opens a volume. An
// error means the other disks are not known.
func otherVolumes(root string, homeDev uint64, stat func(path string) (volInfo, error)) ([]string, error) {
	own, err := stat(root)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		p := filepath.Join(root, n)
		v, err := stat(p)
		if err != nil || !v.dir || v.dev == own.dev || v.dev == homeDev {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// lstatVol reads a path without following a link.
func lstatVol(path string) (volInfo, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return volInfo{}, err
	}
	return volInfo{dev: uint64(st.Dev), dir: st.Mode&unix.S_IFMT == unix.S_IFDIR}, nil
}
