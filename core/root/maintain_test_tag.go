//go:build preentest

package root

// maintainVet in a test build passes unless a test says otherwise: the tools are
// stand-ins below the fake root, which package owner still checks, and no test
// build runs the real ones.
var maintainVet = func(string) error { return nil }
