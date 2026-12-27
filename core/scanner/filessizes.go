package scanner

// Items of the tree of folder sizes that may go to the Trash. A node gets an item only when every test below passes.
// The same inspection runs again when the plan is made and right before the
// move, so that what came in after the scan is seen.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
	"github.com/iRavenIO/preen/core/sizes"
)

// The group and rule of the folder-size items.
const (
	GroupSizes = "sizes"
	RuleSizes  = "files.sizes"
)

// SizeIDPrefix starts the id of every folder-size item.
const SizeIDPrefix = "size-"

// Why a node of the tree may not be removed.
const (
	NodeRoot           = "root"
	NodeSmaller        = "smaller"
	NodeProtected      = "protected"
	NodeHoldsProtected = "holds-protected"
	NodeAppData        = "app-data"
	NodeHidden         = "hidden"
	NodeSynced         = "holds-synced"
	NodeAppLibrary     = "app-library"
	NodeVM             = "virtual-machine"
	NodeBuild          = "build-folder"
	NodeOtherVolume    = "other-volume"
	NodeCloud          = "cloud-only"
	NodePartial        = "partial"
	NodeLocked         = "locked"
	NodeGone           = "gone"
	NodeElsewhere      = "offered-elsewhere"
	// NodeUnchecked: the look at the whole tree failed.
	NodeUnchecked = "unchecked"
)

// IsNodeFolder says whether the item is a whole folder of Folder sizes, and not
// a file or a package. A folder is asked about on its own, so a change in the
// last days does not refuse it: the question says when it changed.
func IsNodeFolder(it Item) bool {
	return it.Node && !it.Package && it.Identity.Type == unix.S_IFDIR
}

// ChangedWords says how long ago a folder changed, when that is within a week.
func ChangedWords(newest, now time.Time) string {
	if newest.IsZero() {
		return ""
	}
	switch days := int(now.Sub(newest).Hours() / 24); {
	case days <= 0:
		return "Changed today"
	case days == 1:
		return "Changed 1 day ago"
	case days < DefaultRecentDays:
		return fmt.Sprintf("Changed %d days ago", days)
	}
	return ""
}

// SizeRow is what a node of the tree may do: ID names its item, or Why says why
// it has none. Module names the module that offers it, for NodeElsewhere.
type SizeRow struct {
	ID, Why, Module string
	// Synced is set for an item that also leaves a cloud.
	Synced string
}

// NeedsOwnYes says whether an item of Folder sizes is asked about on its own:
// a whole folder, or anything that also leaves a cloud.
func NeedsOwnYes(it Item) bool { return it.Node && (IsNodeFolder(it) || it.Synced != "") }

// SyncedWords is the sentence on the line of an item that also leaves a cloud,
// or "".
func SyncedWords(synced string) string {
	switch synced {
	case "":
		return ""
	case SyncedICloud:
		return "Also leaves iCloud and your other devices."
	}
	return "Also leaves the cloud it syncs with and your other devices."
}

// NodeWhyText says a reason of a node in plain words. module is the one that
// offers the item, for NodeElsewhere.
func NodeWhyText(why, module string) string {
	switch why {
	case NodeUnchecked:
		return "Preen could not check whether this can be removed."
	case NodeRoot:
		return "the folder being shown"
	case NodeSmaller:
		return "several smaller items"
	case NodeProtected:
		return "protected"
	case NodeHoldsProtected:
		return "holds a protected place"
	case NodeAppData:
		return "app data"
	case NodeHidden:
		return "hidden"
	case NodeSynced:
		return "holds a synced folder"
	case NodeAppLibrary:
		return "app library"
	case NodeVM:
		return "virtual machine"
	case NodeBuild:
		return "build folder, see Developer"
	case NodeOtherVolume:
		return "other volume"
	case NodeCloud:
		return "kept in the cloud only"
	case NodePartial:
		return "Preen could not look at all of it"
	case NodeLocked:
		return "locked"
	case NodeElsewhere:
		return "offered in " + module
	}
	return why
}

// NodeID is the id of the item of a path. It is the same in every process, so
// that the command line can name what an earlier run printed.
func NodeID(path string, dev, ino uint64) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", path, dev, ino))
	return SizeIDPrefix + hex.EncodeToString(h[:16])
}

// holdsWhy turns marks into the reason, the gravest first.
func holdsWhy(h sizes.Holds) string {
	switch {
	case h&sizes.HoldsProtected != 0:
		return NodeHoldsProtected
	case h&sizes.HoldsMount != 0:
		return NodeOtherVolume
	case h&sizes.HoldsSynced != 0:
		return NodeSynced
	case h&sizes.HoldsCloud != 0:
		return NodeCloud
	case h&sizes.HoldsAppLibrary != 0:
		return NodeAppLibrary
	case h&sizes.HoldsVM != 0:
		return NodeVM
	}
	return ""
}

// NodeUse is what an inspection of an item found.
type NodeUse struct {
	Identity                 fsx.Identity
	OnDisk, Nominal, Entries int64
	Modified, Added, Newest  time.Time
}

// InspectNode looks at one file or folder again. resolved is its path with the
// home resolved; no link on the way is followed. A non-empty why says the item
// may not go: something of a kind Preen never moves is in it, or it could not
// be read in full.
func InspectNode(ctx context.Context, resolved string, names pkgdir.Names) (use NodeUse, why string, err error) {
	if names == nil {
		return use, NodePartial, errors.New("scanner: no names to check a folder with")
	}
	parent, name := filepath.Split(resolved)
	parent = filepath.Clean(parent)
	dir, err := fsx.OpenRoot(parent)
	if err != nil {
		return use, NodeGone, err
	}
	defer dir.Close()
	list, err := listFilesDir(dir)
	if err != nil {
		return use, NodePartial, err
	}
	var d *fsx.Detail
	for i := range list {
		if list[i].Name == name {
			d = &list[i]
		}
	}
	if d == nil {
		return use, NodeGone, nil
	}
	id, st, err := dir.Lstat(name)
	if err != nil {
		return use, NodeGone, err
	}
	self, err := dir.Identity()
	if err != nil {
		return use, NodePartial, err
	}
	use.Identity, use.Added = id, d.Added
	use.Modified = time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	switch {
	case id.Dev != self.Dev:
		return use, NodeOtherVolume, nil
	case st.Flags&unix.SF_DATALESS != 0:
		return use, NodeCloud, nil
	case LockedWhy(st.Flags, st.Uid, currentUID()) != "":
		return use, NodeLocked, nil
	}
	if own := sizes.Classify(names, name); own != 0 {
		return use, holdsWhy(own), nil
	}
	switch id.Type {
	case unix.S_IFREG:
		use.OnDisk, use.Nominal, use.Entries = st.Blocks*512, st.Size, 1
	case unix.S_IFDIR:
		if !d.HaveExt || d.SyncRoot() {
			return use, NodeSynced, nil
		}
		res, err := sizes.Walk(ctx, sizes.NewSource(resolved, names), sizes.Options{MaxNodes: 1}, nil)
		if err != nil {
			return use, NodePartial, err
		}
		if res.Dev != id.Dev || res.Ino != id.Ino || len(res.Nodes) == 0 {
			return use, NodeGone, nil
		}
		root := res.Nodes[0]
		use.OnDisk, use.Nominal, use.Entries = root.OnDisk, root.Logical, root.Entries
		if root.Newest.After(use.Modified) {
			use.Modified = root.Newest
		}
		if why := holdsWhy(root.Holds); why != "" {
			return use, why, nil
		}
		if root.Partial {
			return use, NodePartial, nil
		}
	default:
		return use, NodeProtected, nil
	}
	use.Newest = newestOf(use.Modified, id.Birth, use.Added)
	return use, "", nil
}

// SizeItems decides for every node of the tree of folder (as the person sees
// it, "" for the home) whether it may go, and adds the items of those that may
// to the session. The answer has one row for each node, in the nodes' order.
func (sc *Scanner) SizeItems(ctx context.Context, sess *Session, folder string, nodes []sizes.Node) ([]SizeRow, error) {
	if sess == nil {
		sess = newSession([]string{FilesModule}, nil)
	}
	r := &run{sc: sc, ctx: ctx, sess: sess, cat: sc.Catalogue}
	if err := r.begin(); err != nil {
		return nil, err
	}
	w := &filesWalk{r: r}
	for _, e := range r.cat.Entries() {
		if e.Found != nil {
			w.found = append(w.found, e)
		}
	}
	var base []string
	if folder != "" && !r.isHome(folder) {
		rel, ok := r.homeRel(folder)
		if !ok {
			return nil, errors.New("scanner: the folder is not inside the home folder")
		}
		base = rel
	}
	others := map[string]string{}
	for _, it := range sess.Items() {
		if it.Module != FilesModule {
			others[strings.ToLower(it.Path)] = it.Module
		}
	}

	rows := make([]SizeRow, len(nodes))
	rels := make([][]string, len(nodes))
	inherit := make([]string, len(nodes))
	index := map[int]int{}
	var at sizeParent
	defer at.close()
	for i, n := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		index[n.ID] = i
		if n.Parent == 0 {
			rels[i], rows[i].Why = base, NodeRoot
			inherit[i] = wholeWhy(base)
			continue
		}
		p, ok := index[n.Parent]
		if !ok {
			rows[i].Why = NodeProtected
			continue
		}
		if n.Kind == sizes.KindSmaller {
			rows[i].Why = NodeSmaller
			continue
		}
		rel := append(append([]string(nil), rels[p]...), n.Name)
		rels[i] = rel
		why := inherit[p]
		if why == "" {
			why = wholeWhy(rel)
		}
		if why != "" {
			rows[i].Why, inherit[i] = why, why
			continue
		}
		rows[i] = r.sizeRow(w, &at, rel, n, others, inherit, i)
	}
	return rows, nil
}

// wholeWhy is the reason that a path's names alone give to it and to all below.
func wholeWhy(rel []string) string {
	for i, c := range rel {
		switch {
		case i == 0 && (strings.EqualFold(c, "Library") || strings.EqualFold(c, "Applications")):
			return NodeAppData
		case strings.HasPrefix(c, "."):
			return NodeHidden
		case strings.EqualFold(c, "node_modules"):
			return NodeBuild
		}
	}
	return ""
}

// sizeParent is the folder whose children are being looked at.
type sizeParent struct {
	rel    string
	dir    *fsx.Dir
	list   map[string]fsx.Detail
	names  []string
	synced string
}

func (p *sizeParent) close() {
	if p.dir != nil {
		p.dir.Close()
		p.dir = nil
	}
}

func (r *run) openParent(at *sizeParent, rel []string) bool {
	key := strings.Join(rel, "/")
	if at.dir != nil && at.rel == key {
		return true
	}
	at.close()
	dir, err := fsx.OpenRoot(filepath.Join(append([]string{r.resolvedHome}, rel...)...))
	if err != nil {
		return false
	}
	list, err := dir.ListDetail()
	if err != nil {
		dir.Close()
		return false
	}
	synced := ""
	if len(rel) > 0 {
		if synced, err = r.syncedAbove(rel); err != nil {
			dir.Close()
			return false
		}
	}
	*at = sizeParent{rel: key, dir: dir, list: map[string]fsx.Detail{}, synced: synced}
	for _, d := range list {
		at.list[d.Name] = d
		at.names = append(at.names, d.Name)
	}
	return true
}

func (r *run) sizeRow(w *filesWalk, at *sizeParent, rel []string, n sizes.Node, others map[string]string, inherit []string, i int) SizeRow {
	no := func(why string) SizeRow { return SizeRow{Why: why} }
	full := r.relPath(rel)
	if !r.openParent(at, rel[:len(rel)-1]) {
		return no(NodePartial)
	}
	d, ok := at.list[n.Name]
	if !ok {
		return no(NodeGone)
	}
	id, st, err := at.dir.Lstat(n.Name)
	if err != nil {
		return no(NodeGone)
	}
	folder := id.Type == unix.S_IFDIR
	if folder && n.Kind == sizes.KindFolder {
		build, err := w.isBuildFolder(at.dir, n.Name, at.names, rel)
		if err != nil || build {
			inherit[i] = NodeBuild
			return no(NodeBuild)
		}
	}
	if v := r.checker.Check(full); !v.Allowed {
		if v.Reason == paths.ReasonSubtreeContains || v.Reason == paths.ReasonRootContains {
			return no(NodeHoldsProtected)
		}
		return no(NodeProtected)
	}
	self, err := at.dir.Identity()
	switch {
	case err != nil:
		return no(NodePartial)
	case id.Dev != self.Dev || d.Dev != self.Dev:
		return no(NodeOtherVolume)
	case st.Flags&unix.SF_DATALESS != 0:
		return no(NodeCloud)
	}
	if why := holdsWhy(n.Holds | sizes.Classify(r.cat, n.Name)); why != "" {
		return no(why)
	}
	switch {
	case folder && (!d.HaveExt || d.SyncRoot()):
		return no(NodeSynced)
	case n.Partial:
		return no(NodePartial)
	case LockedWhy(st.Flags, st.Uid, currentUID()) != "":
		return no(NodeLocked)
	case id.Type != unix.S_IFREG && !folder:
		return no(NodeProtected)
	}
	if m := w.claimModule(full); m != "" {
		inherit[i] = NodeElsewhere
		return SizeRow{Why: NodeElsewhere, Module: m}
	}
	low := strings.ToLower(full)
	for p := low; p != "" && p != "/" && p != "."; p = filepath.Dir(p) {
		if m, ok := others[p]; ok {
			return SizeRow{Why: NodeElsewhere, Module: m}
		}
	}
	for p, m := range others {
		if strings.HasPrefix(p, low+"/") {
			return SizeRow{Why: NodeElsewhere, Module: m}
		}
	}
	it := Item{
		ID: NodeID(full, id.Dev, id.Ino), Session: r.sess.id, Path: full,
		RuleID: RuleSizes, Module: FilesModule, Group: GroupSizes, Title: n.Name,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, Identity: id,
	}
	it.Node = true
	it.Kind = r.cat.FileKind(n.Name)
	it.Package = folder && n.Kind == sizes.KindPackage
	if folder && !it.Package {
		it.Risk = catalogue.RiskNeverAuto
	}
	if it.Synced = at.synced; it.Synced != "" {
		it.Risk = catalogue.RiskNeverAuto
	}
	it.RecentDays = DefaultRecentDays
	it.SizeOnDisk, it.NominalSize, it.NodeEntries = n.OnDisk, n.Logical, n.Entries
	it.Modified, it.Added = time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)), d.Added
	it.Newest = newestOf(n.Newest, it.Modified, id.Birth, d.Added)
	it.LastUsed, it.LastUsedSource = it.Modified, LastOpenedModified
	r.markRecent(&it)
	r.sess.addNode(it)
	return SizeRow{ID: it.ID, Synced: it.Synced}
}
