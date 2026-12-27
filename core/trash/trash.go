// Package trash moves an item to the Trash so that Finder can put it back.
// In a release build the move is done by the system; a test build has a
// stand-in that cannot reach anything outside the fake home.
package trash

import "errors"

// Mover moves one item to the Trash.
type Mover interface {
	// Move puts the item at absPath into the Trash and returns where it
	// went. On an error the item is normally still where it was; the mover
	// does not check it, so the caller looks before it says so. trashedTo is
	// empty when the system gave no place; the item has moved then.
	Move(absPath string) (trashedTo string, err error)
}

// ErrRecycleTimeout is the error of a Recycle whose answer did not come in
// time. The item may or may not have been moved: the caller looks. Its text is
// what the person is told.
var ErrRecycleTimeout = errors.New("no answer came in two minutes; if you answer the password dialog later, macOS may still move the app")

// ErrRecycleNoPlace is the error of a Recycle that was answered without a place
// in the Trash. The item may have been moved: the caller looks.
var ErrRecycleNoPlace = errors.New("macOS gave no place in the Trash")

// ErrRecycleRoot is the error of a Recycle asked by a process that runs as
// root. An app is never moved by root.
var ErrRecycleRoot = errors.New("an app is never moved by root; run preen as yourself")

// Recycler moves one item to the Trash by asking the system to recycle it,
// which is what dragging the item to the Trash does. For an item the person
// cannot move alone the system shows its own password dialog, and the program
// never sees the password.
type Recycler interface {
	// Recycle asks the system to recycle the item at absPath, which must be an
	// app bundle that passes paths.CheckBundle, and waits for the answer. It
	// returns where the item went. A refusal and a cancelled dialog are errors
	// that carry the system's message; an answer with no place is
	// ErrRecycleNoPlace; a late answer is ErrRecycleTimeout; a caller that runs
	// as root gets ErrRecycleRoot. It never tries another way.
	Recycle(absPath string) (trashedTo string, err error)
}
