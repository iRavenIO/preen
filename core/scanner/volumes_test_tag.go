//go:build preentest

package scanner

// volumesError is what a test makes the listing of the other disks fail with.
var volumesError error

// defaultVolumes finds nothing in test builds, so that what a scan prints
// does not depend on the machine it runs on.
func defaultVolumes() ([]string, error) { return nil, volumesError }
