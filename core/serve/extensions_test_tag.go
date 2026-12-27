//go:build preentest

package serve

// extensionsVet in a test build passes: the tool is a stand-in below the fake
// root, which is not on the sealed volume.
func extensionsVet(string) error { return nil }
