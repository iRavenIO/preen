//go:build !preentest

package serve

import "github.com/iRavenIO/preen/core/root"

// extensionsVet asks that pluginkit is a program of the sealed system volume.
func extensionsVet(path string) error { return root.VetSealedBinary(path) }
