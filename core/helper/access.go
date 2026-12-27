package helper

import (
	"errors"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/root"
)

// Access says whether the helper can open the two folders that Full Disk Access
// guards: the person's Trash and the system's privacy
// database folder. It opens them as folders and reads nothing inside them. Each
// answer is "yes", "no" or "unknown" (the folder is not there or is not a
// folder).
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
	// The person can put anything in the place of their Trash: no link is
	// followed and nothing that does not answer is waited for.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	switch {
	case err == nil:
		unix.Close(fd)
		return AccessYes
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES):
		return AccessNo
	}
	return AccessUnknown
}
