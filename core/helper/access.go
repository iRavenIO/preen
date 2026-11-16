package helper

import (
	"errors"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/root"
)

// Access says whether the helper can open the two folders that Full Disk Access
// guards (design section 8): the person's Trash and the system's privacy
// database folder. It opens them as folders and reads nothing inside them. Each
// answer is "yes", "no" or "unknown" (the folder is not there).
type Access struct {
	Trash string `json:"trash"`
	TCC   string `json:"tcc"`
}

// The answers of Access.
const (
	AccessYes     = "yes"
	AccessNo      = "no"
	AccessUnknown = "unknown"
)

// tccFolder is the place of the system's privacy database.
const tccFolder = "/Library/Application Support/com.apple.TCC"

// ProbeAccess is the real access probe: Config.Access defaults to it. A test
// replaces it with a seam.
func ProbeAccess(p root.Person) Access {
	a := Access{Trash: AccessUnknown, TCC: AccessUnknown}
	if tr, err := paths.SystemPath(p.Home() + "/.Trash"); err == nil {
		a.Trash = canOpenFolder(tr)
	}
	if tc, err := paths.SystemPath(tccFolder); err == nil {
		a.TCC = canOpenFolder(tc)
	}
	return a
}

func canOpenFolder(path string) string {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	switch {
	case err == nil:
		unix.Close(fd)
		return AccessYes
	case errors.Is(err, unix.ENOENT):
		return AccessUnknown
	}
	return AccessNo
}
