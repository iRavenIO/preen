package updates

// How a list is shown. The window and the command line share it, so that both
// name the same order and the same versions.

import (
	"cmp"
	"slices"
	"strings"

	"github.com/iRavenIO/preen/core/scanner"
)

// maxShownVersion is the most of a version that is shown.
const maxShownVersion = 64

var order = []State{StateNewer, StateOwnUpdater, StateNewerInApp, StateNeedsNewerMacOS, StateNotForThisMac, StateFailed, StateNotSecure, StateCurrent, StateStore, StateCannotCheck}

// Sort orders the apps by what there is to do with them, then by name.
func Sort(apps []Result) {
	slices.SortStableFunc(apps, func(a, b Result) int {
		return cmp.Or(
			cmp.Compare(slices.Index(order, a.State), slices.Index(order, b.State)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Path, b.Path))
	})
}

// Versions gives the installed version and, with a release, the offered one,
// as a person reads them. Two that read the same and are different builds both
// name the build.
func (r Result) Versions() (installed, offered string) {
	installed = scanner.ShownText(cmp.Or(r.Version, r.Build), maxShownVersion)
	if r.Release == nil {
		return installed, ""
	}
	offered = scanner.ShownText(cmp.Or(r.Release.Version, r.Release.Build), maxShownVersion)
	if offered == installed && r.Release.Build != r.Build {
		installed += " (" + scanner.ShownText(r.Build, maxShownVersion) + ")"
		offered += " (" + scanner.ShownText(r.Release.Build, maxShownVersion) + ")"
	}
	return installed, offered
}
