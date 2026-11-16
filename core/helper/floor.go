package helper

import "gitlab.com/koushamad/preen/core/helper/floor"

// The floor (design 7.4) lives in package floor, which is pure Go so that the
// command line can forget it without linking the XPC listener. These are the
// names the helper and its program use.

// FloorFile is the name of the floor file in root's log folder.
const FloorFile = floor.File

// ErrFloorFile means the floor file cannot be trusted or read.
var ErrFloorFile = floor.ErrFile

// FloorState is what the floor says about this helper's own build.
type FloorState = floor.State

// ParseBuild reads a build number (floor.ParseBuild).
func ParseBuild(s string) (uint64, error) { return floor.ParseBuild(s) }

// ApplyFloor reads the floor of root's log folder and raises it (floor.Apply).
func ApplyFloor(dir string, build uint64) (FloorState, error) { return floor.Apply(dir, build) }

// FloorOf reads the floor without changing it (floor.Of).
func FloorOf(dir string) (uint64, error) { return floor.Of(dir) }
