package firewall

import (
	"fmt"
	"os"
)

// StatStamp says, as text, which of the files exist and their size and
// modification time. It is "" when none is a regular file. A file is changed
// when its stamp differs. It costs one stat per path and reads nothing.
func StatStamp(paths ...string) string {
	var out string
	for _, path := range paths {
		if path == "" {
			continue
		}
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out += fmt.Sprintf("%s:%d:%d;", path, fi.Size(), fi.ModTime().UnixNano())
	}
	return out
}
