package datafile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// TextDamaged is the line for a data file that is there and cannot be used.
const TextDamaged = "The data file is damaged."

// Present says whether a file of the kind is at one of its places, usable or
// not. Only a place that says the file does not exist counts as none.
func Present(p Places, kind string) bool {
	slot := ""
	if p.Slot != "" {
		slot = filepath.Join(p.Slot, kind+".pdat")
	}
	for _, f := range []string{p.BuiltIn, slot} {
		if f == "" {
			continue
		}
		if _, err := os.Lstat(f); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// Unusable says whether a kind has a file and no usable data: such a file is
// damaged, which is not the same as waiting for data.
func Unusable(p Places, kind, preenVersion string) bool {
	if !Present(p, kind) {
		return false
	}
	_, err := LoadSpec(p, kind, preenVersion)
	return err != nil
}
