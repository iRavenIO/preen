//go:build !preentest

package engine

// scanOwner is the owner the root scan judges an item by: the owner it has.
func scanOwner(uid uint32) uint32 { return uid }
