package helper

import "context"

// Listener takes connections for a Handler until its context ends. The real one
// is the XPC listener (xpc_darwin.go); a build with the preentest tag has an
// in-process pipe in its place (pipe_test_tag.go).
type Listener interface {
	Serve(ctx context.Context) error
}

// ListenConfig is what a listener needs.
type ListenConfig struct {
	// Service is the Mach service name (ServiceName).
	Service string
	// Requirement is the code-signing requirement every peer must meet,
	// from AppRequirement. The listener sets it on each peer connection before
	// the connection is resumed, so that no message of a peer that fails it is
	// ever read.
	Requirement string
	Handler     *Handler
}
