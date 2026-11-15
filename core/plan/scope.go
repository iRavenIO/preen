package plan

import (
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/scanner"
)

// scopeRefusal is the refusal of an item whose module is not in the request's
// scope, or nil. An empty scope limits nothing. It is asked only for an item
// that every other check accepted, so it never takes the place of another
// refusal.
func scopeRefusal(it scanner.Item, scope []string) *Rejected {
	if len(scope) == 0 {
		return nil
	}
	for _, m := range scope {
		if m == it.Module {
			return nil
		}
	}
	return &Rejected{ItemID: it.ID, Path: it.Path, Reason: ReasonNotInScope,
		Detail: fmt.Sprintf("the module %q is not part of this plan (it covers %s)", it.Module, strings.Join(scope, ", "))}
}
