// Package trash moves an item to the Trash so that Finder can put it back.
// In a release build the move is done by the system; a test build has a
// stand-in that cannot reach anything outside the fake home.
package trash

// Mover moves one item to the Trash.
type Mover interface {
	// Move puts the item at absPath into the Trash and returns where it
	// went. A failure leaves the item where it was.
	Move(absPath string) (trashedTo string, err error)
}
