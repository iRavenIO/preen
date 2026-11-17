package root

import (
	"context"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
)

// problem is why a check refused: a reason word and a sentence.
type problem struct {
	reason, detail string
	// tried says that a move was tried and did not end as asked, so it is a
	// failure and not a refusal, although nothing is left in the Trash.
	tried bool
}

func problemf(reason, format string, args ...any) *problem {
	return &problem{reason: reason, detail: fmt.Sprintf(format, args...)}
}

// minIDParts is the fewest dot-separated parts a bundle id may have here.
const minIDParts = 3

// idChar says whether c may be in a bundle id, or in the name of an entry that
// extends one: ASCII letters and digits, the dot, the hyphen and the
// underscore. Nothing else can make a path, a flag or a launchctl argument out
// of an id.
func idChar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return c == '.' || c == '-' || c == '_'
}

func allIDChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if !idChar(s[i]) {
			return false
		}
	}
	return true
}

// checkID is every rule about the id that needs no look at the machine: its
// shape, at least three parts, not Apple's, not an id many apps share and not
// one of a command line tool or a system service.
func checkID(cat *catalogue.Catalogue, id string) *problem {
	switch {
	case id == "" || len(id) > 255 || !allIDChars(id):
		return problemf(ReasonBadID, "%q is not a bundle id (letters, digits, dots, hyphens and underscores only)", id)
	case apps.IDParts(id) < minIDParts:
		return problemf(ReasonFewParts, "%s has fewer than %d parts", id, minIDParts)
	case apps.IsAppleID(id):
		return problemf(ReasonApple, "%s is an Apple id", id)
	case cat.GenericID(id):
		return problemf(ReasonGeneric, "%s is an id that many apps share", id)
	case cat.NeverLeftover(id):
		return problemf(ReasonSystemID, "%s belongs to a command line tool or a system service", id)
	}
	return nil
}

// checkGone refuses when anything installed has the id: the root engine builds
// the list of installed apps itself, from the person's folders and what every
// user runs, and asks Launch Services itself. An id is taken as installed when
// an app carries it or a nested bundle does, a running program has it, an
// installed id is a leading part of it at a dot, it is a leading part of an
// installed id, or Launch Services resolves it. A list that is not complete, or a Launch
// Services that cannot answer, refuses too: a partial list must never turn an
// installed app's files into leftovers.
func checkGone(ctx context.Context, id string, person Person) *problem {
	// The running programs that count are those of every user: the files are
	// the whole Mac's, and another logged-in person or a service user may run
	// the app.
	ix, err := apps.BuildForEveryone(ctx, person.phys)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return problemf(ReasonCancelled, "%v", cerr)
		}
		return problemf(ReasonIndexUnsure, "the list of installed apps could not be built: %v", err)
	}
	if ix.Installed(id) {
		return problemf(ReasonInstalled, "an app that is installed or running carries %s, or Launch Services knows it", id)
	}
	if owner, ok := ix.HasPrefixOwner(id); ok {
		return problemf(ReasonInstalled, "%s belongs to the installed app %s", id, owner)
	}
	if ix.IsPrefixOfInstalled(id) {
		return problemf(ReasonInstalled, "%s is the start of the id of an installed app", id)
	}
	known, err := apps.KnownToLaunchServices(id)
	switch {
	case err != nil:
		return problemf(ReasonIndexUnsure, "Launch Services could not be asked about %s: %v", id, err)
	case known:
		return problemf(ReasonInstalled, "Launch Services knows an app with the id %s", id)
	}
	// The index flips to incomplete when a later lookup fails, so it is read
	// after the last one.
	if why := ix.Incomplete(); len(why) > 0 {
		if len(why) > 3 {
			why = append(why[:3:3], fmt.Sprintf("and %d more", len(why)-3))
		}
		return problemf(ReasonIndexUnsure, "the list of installed apps is not complete: %s", strings.Join(why, "; "))
	}
	return nil
}
