//go:build preentest

package scanner

// defaultVolumes finds nothing in test builds, so that what a scan prints
// does not depend on the machine it runs on.
func defaultVolumes() []string { return nil }
