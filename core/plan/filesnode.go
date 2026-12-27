package plan

import (
	"context"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/scanner"
)

// Shown is what a question said of one item of Folder sizes.
type Shown struct {
	Identity      fsx.Identity
	Entries, Size int64
	Newest        time.Time
	Synced        string
}

// ChangedWhileAsked is why an item that grew or changed under the question
// does not go.
const ChangedWhileAsked = "It changed while you were asked. Look again."

// ShownOf is what a question says of an item.
func ShownOf(it scanner.Item) Shown {
	return Shown{Identity: it.Identity, Entries: it.NodeEntries, Size: it.SizeOnDisk, Newest: it.Newest, Synced: it.Synced}
}

// grew says whether the item holds more than was shown; less is no reason to
// stop.
func grew(was Shown, it scanner.Item) bool {
	return it.Identity != was.Identity || it.NodeEntries > was.Entries || it.SizeOnDisk > was.Size ||
		it.Newest.After(was.Newest) || it.Synced != was.Synced && it.Synced != ""
}

// nodeLook opens an item of the tree of folder sizes again and refuses it when
// it may no longer go. The size, count and dates of
// the plan are the ones read here; the executor holds the item to them.
func (p *Planner) nodeLook(it *scanner.Item, removal Removal, st *makeState, shown map[string]Shown) *Rejected {
	rej := func(r Reason, detail string) *Rejected {
		return &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: detail}
	}
	if removal.Permanent() {
		return rej(ReasonPolicy, "a file or folder of Folder sizes goes to the Trash, never anywhere else")
	}
	if !scanner.IsFiles(*it) || it.Group != scanner.GroupSizes {
		return rej(ReasonPolicy, "not an item of Folder sizes")
	}
	h, err := st.homeForms()
	if err != nil || !strings.HasPrefix(it.Path, h.Plain+"/") {
		return rej(ReasonProtected, "the item is not inside the home folder")
	}
	use, why, err := scanner.InspectNode(context.Background(), h.Resolved+it.Path[len(h.Plain):], p.d.Names)
	switch {
	case why == scanner.NodeGone:
		return rej(Reason(scanner.NodeGone), "it is not there any more")
	case why != "":
		return rej(Reason(why), nodeDetail(why))
	case err != nil:
		return rej(Reason(scanner.NodePartial), nodeDetail(scanner.NodePartial))
	case use.Identity != it.Identity:
		return rej(ReasonChanged, "something else is at this path since the scan")
	}
	it.SizeOnDisk, it.NominalSize, it.NodeEntries = use.OnDisk, use.Nominal, use.Entries
	it.Modified, it.Added, it.Newest = use.Modified, use.Added, use.Newest
	it.FreesKnown = false
	// The clouds it would leave are read again: one may have been turned on
	// since the scan.
	rel := strings.Split(it.Path[len(h.Plain)+1:], "/")
	synced, err := scanner.SyncedAt(context.Background(), h.Resolved, rel[:len(rel)-1])
	if err != nil {
		return rej(Reason(scanner.NodePartial), nodeDetail(scanner.NodePartial))
	}
	if it.Synced = synced; synced != "" {
		it.Risk = catalogue.RiskNeverAuto
	}
	if was, ok := shown[it.ID]; ok && grew(was, *it) {
		return rej(ReasonChanged, ChangedWhileAsked)
	}
	return nil
}

// nodeDetail says in a sentence why an item of Folder sizes may not go.
func nodeDetail(why string) string {
	switch why {
	case scanner.NodeHoldsProtected:
		return "it holds a protected place"
	case scanner.NodeSynced:
		return "it is or holds a synced folder"
	case scanner.NodeAppLibrary:
		return "it is or holds an app library"
	case scanner.NodeVM:
		return "it is or holds a virtual machine"
	case scanner.NodeOtherVolume:
		return "it is or holds another volume"
	case scanner.NodeCloud:
		return "it holds something that is kept in the cloud only"
	case scanner.NodeLocked:
		return "it is locked or belongs to another user"
	case scanner.NodePartial:
		return "Preen could not look at all of it"
	}
	return "Preen does not remove it"
}
