//go:build !preentest

package serve

import "github.com/iRavenIO/preen/core/root"

// maintenanceVet asks that a maintenance tool is a program of the sealed system
// volume.
func maintenanceVet(path string) error { return root.VetSealedBinary(path) }
