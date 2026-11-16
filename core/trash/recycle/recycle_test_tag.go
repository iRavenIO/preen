//go:build preentest

// Package recycle asks the system to recycle an app bundle, the way dragging
// it to the Trash does. It is the one place of the trash packages that links
// AppKit. Only the person's own programs import it; the packages a root engine
// uses never do (see TestRootPackagesLinkNoAppKit in core/linkcheck).
//
// A test build has no AppKit here: Default returns the stand-in of package
// trash, which cannot reach anything outside the fake home.
package recycle

import "gitlab.com/koushamad/preen/core/trash"

// Default returns the stand-in recycler of a test build.
func Default() trash.Recycler { return trash.DefaultRecycler() }
