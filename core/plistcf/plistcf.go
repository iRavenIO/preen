// Package plistcf asks CoreFoundation whether it reads some bytes as a
// property list. On macOS the package needs cgo (as core/codesig does); built
// with CGO_ENABLED=0 it does not compile there. The preference scan calls a file broken only when
// CoreFoundation refuses it too, so a format that Preen's own reader does not
// know (OpenStep text, 128-bit integers, XML 1.1) is never called broken.
package plistcf

import "errors"

// MaxInput is the most bytes Reads looks at.
const MaxInput = 4 << 20

var (
	// ErrTooLarge: the input is over MaxInput. It is unknown, not broken.
	ErrTooLarge = errors.New("plistcf: input is too large to ask")
	// ErrUnavailable: CoreFoundation could not be asked (not macOS, or no memory).
	ErrUnavailable = errors.New("plistcf: CoreFoundation is not available")
)

// Reads reports whether CoreFoundation reads data as a property list. An empty
// input is refused. An error means the answer is unknown.
func Reads(data []byte) (bool, error) {
	if len(data) > MaxInput {
		return false, ErrTooLarge
	}
	return reads(data)
}
