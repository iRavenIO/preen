//go:build preentest

package root

// wifiVet in a test build passes: the tools are stand-ins below the fake root,
// which package owner still checks, and no test build runs the real ones.
func wifiVet(string) error { return nil }
