//go:build !preentest

package owner

import "os"

// candidatePath is the path a candidate binary is looked up at. In a release
// build it is the candidate itself: nothing can move where binaries are found.
func candidatePath(p string) (string, error) { return p, nil }

// currentUID is the user id that "owned by the user" is measured against.
func currentUID() uint32 { return uint32(os.Getuid()) }
