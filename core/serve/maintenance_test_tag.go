//go:build preentest

package serve

// maintenanceVet in a test build passes: the tools are stand-ins below the fake
// root, which are not on the sealed volume.
func maintenanceVet(string) error { return nil }
