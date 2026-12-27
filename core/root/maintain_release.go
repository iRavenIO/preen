//go:build !preentest

package root

// maintainVet asks that a maintenance tool is a program of the sealed system
// volume.
func maintainVet(path string) error { return vetSealedBinary(path) }
