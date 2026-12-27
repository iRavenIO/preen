//go:build !preentest

package perms

import (
	"os"
	"time"
)

// In a release build every one of these asks the system. Nothing here can be
// set.

// expectedOwner is the user the database must belong to: the engine's own user
// for the person's database, root for the system database.
func expectedOwner(w Which) uint32 {
	if w == SystemDB {
		return 0
	}
	return uint32(os.Getuid())
}

// beforeOpen runs between the look at the file and its opening.
func beforeOpen(Which) {}

// afterRead runs after the rows are read and before the file is looked at a
// last time.
func afterRead(Which) {}

// readTimeout is the time one database may take.
func readTimeout() time.Duration { return readTimeoutDefault }

// Kinds of file the plist readers look at.
const (
	fileSystem = "system" // a file of the whole Mac, owned by a system account
	filePerson = "person" // a file of this person
)

// plistOwnerOK says whether a file of the kind may belong to the user. A file of
// the Mac belongs to root or to a system account (an id below 500); a file of
// this person belongs to the engine's own user.
func plistOwnerOK(kind string, uid uint32) bool {
	if kind == fileSystem {
		return uid < 500
	}
	return uid == uint32(os.Getuid())
}

// effectiveUID is the user the engine runs as: a reset is made as the person
// only.
func effectiveUID() uint32 { return uint32(os.Geteuid()) }
