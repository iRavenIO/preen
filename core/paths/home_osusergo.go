//go:build osusergo

package paths

// With the osusergo tag the standard library reads the home folder from
// $HOME instead of the user database, which would let the environment move
// the root. This build is refused on purpose.
var _ = osusergoWouldReadHomeFromTheEnvironment
