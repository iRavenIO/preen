//go:build preentest

// Package appkit holds the calls to AppKit that package memory needs. A test
// build has none: package memory answers from its test stubs, and Install does
// nothing.
package appkit

// Install does nothing in a test build.
func Install() {}
