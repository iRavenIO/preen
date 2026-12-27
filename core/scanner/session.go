package scanner

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
)

// Item is one thing a scan found that a rule allows to be removed.
type Item struct {
	ID, Session, Path, RuleID, Module, Group, Title string
	Risk                                            catalogue.Risk
	Remove                                          catalogue.Remove
	Preselected                                     bool // risk safe or the Trash group, fully read and not blocked
	SizeOnDisk, NominalSize                         int64
	LastUsed                                        time.Time // zero means unknown
	Partial                                         bool
	Owners                                          []string // the entry's owners, or the bundle id the name shows
	Identity                                        fsx.Identity
	// SetFolder is, for a set of files, the folder they lie in. Their owner may
	// write new files before the run, so the folder is what says where they are.
	SetFolder fsx.Identity
	// Members are the files of an item that is a set, in the order of removal.
	// Path is one of them: the last for a browser, the first for recent items.
	// Empty for every other item.
	Members []Member
	IsLink  bool
	// Blocked is empty, BlockedOwnerRunning or BlockedOwnerUnknown, or, for an
	// app bundle, one of the reasons that no process can lift (BlockedNeedsAdmin,
	// BlockedSystemExtension, BlockedNoID, BlockedApple, BlockedOtherDevice). It
	// is for display: the plan and the executor ask again and decide.
	Blocked string
	// BlockedBy is the name of the running app when Blocked is
	// BlockedOwnerRunning.
	BlockedBy string
	// BlockedBackground is set when the running owner is known to be a
	// background process of macOS and not an app a person quits. It is for
	// the wording of the summary only; the plan and the executor ignore it.
	BlockedBackground bool
	// BlockedOwner is the owner key of the running app when Blocked is
	// BlockedOwnerRunning. OwnerQuittable says the window may quit that app.
	BlockedOwner   string
	OwnerQuittable bool
	// OwnerKind says which kind of owner holds the item, for the wording: app,
	// path, self, background or other. It is set with BlockedOwnerRunning.
	OwnerKind string

	// Label is the name of the listed thing the item stands for: a
	// simulator's name, a runtime's platform and version, a model's name. It
	// is empty for items found by walking paths.
	Label string
	// SizeFromTool is set when the sizes are what the tool reported, because
	// the item is outside the home and was not walked.
	SizeFromTool bool
	// ToolRefuses is set when the tool says it will not remove the item (a
	// runtime that is not deletable). The item is listed, and the plan can
	// refuse it. A note says so too.
	ToolRefuses bool
	// Value is the value an owner command takes from the item (a device id, a
	// runtime id, a model name), checked against the entry's pattern. It is
	// empty when the command takes none.
	Value string
	// Command is the argument list of the owner command that removes the
	// item, with Value filled in, for display and for the plan. It is nil
	// for items of entries that do not remove by command.
	Command []string

	// The fields below are set by the applications module only; the other
	// modules leave them empty.
	//
	// AppKey is one opaque value per app bundle for this session: two bundles
	// with one bundle id have different keys. A part that several bundles claim
	// has no AppKey, and AppKeys holds the key of each of them. A leftover has
	// neither.
	AppKey  string
	AppKeys []string
	// App is the bundle id of the app (for a shared part, the shared id, for a
	// leftover the id its name carries). AppName is the name to show for it:
	// for a leftover the id, for a shared part the names of the apps.
	App     string
	AppName string
	// Part is the kind of part (support, caches, container, ...). Match is how
	// the path was tied to its app: id, container or name. A leftover has no
	// Match.
	Part  string
	Match string
	// Holds says why a part is not ticked together with its app: "documents",
	// or the title of another module's item inside it.
	Holds string
	// AppDefault is true for a part that is ticked together with its app.
	AppDefault bool
	// ViaFinder is set on a bundle that the person cannot move alone (it is
	// owned by another user, or its folder cannot be written) and that has
	// nothing else against it. The plan asks the system to move it, which asks
	// for an administrator password, and it needs its own yes. It is never
	// ticked with its app. Note is the short sentence that says so.
	ViaFinder bool
	Note      string
	// NeedsHelper is set on a bundle that root owns. The Finder cannot be asked
	// for it (the engine cannot answer a password dialog), so only Preen's helper
	// can remove it. The row is listed with its size and blocked; it is not
	// ViaFinder. A scan that has the helper's part clears it in serve, for a
	// bundle the helper links.
	NeedsHelper bool
	// Unused is set on an app bundle whose last-opened date is known and is more
	// than six calendar months before the scan (apps.Unused). It is the rule
	// only: whether the app is worth suggesting is decided elsewhere.
	Unused bool

	// The fields below are set by the root scan of the applications module
	// only; everything else leaves them empty.
	//
	// AppPath is the bundle of the app as the system names it, for a part the
	// bundle its id ties it to, and AppIdentity that bundle as the scan saw it:
	// the person's engine links the root items to its own app row by both.
	// Stops are the labels of the jobs of the app in the system domain and of
	// /Library/LaunchAgents that the root plan ends first, sorted, on a bundle.
	// Signature is how the bundle is signed (a kind of package codesig, or
	// "unknown" when it could not be read) and SignedBy the developer name of
	// its certificate. The team id is never kept.
	AppPath     string
	AppIdentity fsx.Identity
	Stops       []string
	Signature   string
	SignedBy    string

	// Version, Identifier and Developer are set for a plug-in only: what its
	// Info.plist says and who signed it. Its kind is in Kind.
	Version, Identifier, Developer string

	// The fields below are set by the Files module only; the other modules leave them empty.
	FilesFields
}

// NoteViaFinder is the Note of a bundle that goes through the Finder.
const NoteViaFinder = "moving it asks for an administrator password"

// IndexApp is one app of the app index of a scan, whether or not the scan
// offered its bundle as an item. A selector that names an app is judged over
// all of them, so that an app that is not offered still counts as a second fit.
type IndexApp struct {
	// Key is the app key the bundle item carries, when Offered.
	Key string
	// FileName is the bundle's file name without .app; BundleName and
	// DisplayName are the names the property list gives, empty when it has none.
	FileName, BundleName, DisplayName, ID, Path string
	Offered                                     bool
	// Why says in a few words why the bundle is not offered, empty when it is.
	Why string
}

// Blocked values.
const (
	BlockedOwnerRunning = "owner-running"
	BlockedOwnerUnknown = "owner-unknown"

	// Reasons an app bundle is listed but cannot be removed by this program
	// alone. BlockedBy carries a short text for each. A reason of this kind
	// takes the place of owner-running when both hold.
	BlockedNeedsAdmin      = "needs-admin"
	BlockedSystemExtension = "system-extension"
	BlockedNoID            = "no-id"
	BlockedApple           = "apple"
	BlockedOtherDevice     = "other-device"
	// BlockedMacOS is an app that macOS itself protects:
	// under /System, restricted, or on the sealed system volume. BlockedBy
	// carries apps.MacOSText.
	BlockedMacOS = "macos"
	// BlockedUnreadable is a bundle whose chain of folders could not be read,
	// so that no verdict about macOS could be made. It is listed, never offered.
	BlockedUnreadable = "unreadable"
	// BlockedStartupLocked is a bundle with a startup item in the system
	// domain that cannot be stopped. BlockedBy says why.
	BlockedStartupLocked = "startup-locked"
	// BlockedProtected is Preen's own app, or the app that holds the program
	// that is running the engine.
	BlockedProtected = "protected"
	// BlockedOwnerUnexpected is set by the root scan on an item whose owner is
	// not one its entry expects, or is another person's account. BlockedBy says
	// whose it is. It is listed, and never offered for removal.
	BlockedOwnerUnexpected = "owner-unexpected"
	// BlockedNotAllowed is set by the root scan on an item that the lists of
	// the root engine refuse to act on (the protected list, a second name, another
	// device). BlockedBy says why.
	BlockedNotAllowed = "not-allowed"
)

// PartSystem is the Part of an item that is a file of an app under /Library,
// for all users of the Mac. This program lists it and never removes it.
const PartSystem = "system"

func (it Item) clone() Item {
	it.Owners = append([]string(nil), it.Owners...)
	it.Members = append([]Member(nil), it.Members...)
	it.Command = append([]string(nil), it.Command...)
	if len(it.Command) == 0 {
		it.Command = nil
	}
	it.AppKeys = append([]string(nil), it.AppKeys...)
	if len(it.AppKeys) == 0 {
		it.AppKeys = nil
	}
	it.Stops = append([]string(nil), it.Stops...)
	if len(it.Stops) == 0 {
		it.Stops = nil
	}
	if len(it.AlsoIn) > 0 {
		it.AlsoIn = append([]string(nil), it.AlsoIn...)
	} else {
		it.AlsoIn = nil
	}
	return it
}

// Note reasons.
const (
	ReasonLink        = "link"
	ReasonUnreadable  = "unreadable"
	ReasonProtected   = "protected"
	ReasonOtherDevice = "other-device"
	// ReasonNoAccess means the system refused to open a folder for lack of
	// permission, such as Full Disk Access.
	ReasonNoAccess = "no-access"
	// ReasonOtherVolume tells that a rule does not cover another mounted
	// volume. The note's path is the volume.
	ReasonOtherVolume = "other-volume"

	// ReasonToolMissing means no binary of the entry's tool passed the checks.
	ReasonToolMissing = "tool-missing"
	// ReasonToolFailed means the tool's list failed, timed out or did not
	// parse. The note's Detail says which.
	ReasonToolFailed = "tool-failed"
	// ReasonSharedBlobs reports the model blobs that several models use. Bytes
	// is their total size on disk, counted once.
	ReasonSharedBlobs = "shared-blobs"
	// ReasonStoredTwice says another item of the module holds the same
	// content: a file with the same content-hash name, or the same file name
	// and size above StoredTwiceMin.
	ReasonStoredTwice = "stored-twice"
	// ReasonSizeFromTool says the item's size is what the tool reported,
	// because the item lies outside the home folder.
	ReasonSizeFromTool = "size-from-tool"
	// ReasonUnexpectedPath means a listed record names a place where the
	// entry's kind of item does not live.
	ReasonUnexpectedPath = "unexpected-path"
	// ReasonBadValue means a listed record's value is refused by the entry's
	// pattern or would lead out of the folder it belongs in.
	ReasonBadValue = "bad-value"
	// ReasonNotFound means a listed thing has no file on disk.
	ReasonNotFound = "not-found"
	// ReasonUnsupportedList means the scanner has no reading for that list.
	ReasonUnsupportedList = "unsupported-list"
	// ReasonDuplicate means a listed thing leads to a path that another item
	// already holds, so it is not offered a second time.
	ReasonDuplicate = "duplicate"
	// ReasonOtherUser is the one note of the root scan for an account of
	// another person: the number of its items that are not shown. Its detail
	// holds the numeric user id and the count, and nothing else: no path, no
	// size, no account name.
	ReasonOtherUser = "other-user"
	// ReasonEmpty is the one note per group of the root scan that says how many
	// items of 0 bytes on disk were left out. Detail says it in words.
	ReasonEmpty = "empty"
	// ReasonToolRefuses says the tool reports the item as not removable.
	ReasonToolRefuses = "tool-refuses"
	// ReasonNoRoots says no folder was named for a search. The note belongs to
	// the group, and its rule is the group's id.
	ReasonNoRoots = "no-roots"
	// ReasonDepthLimit says a search stopped at its depth limit: folders
	// below it were not looked at. The note's path is the search folder.
	ReasonDepthLimit = "depth-limit"
	// ReasonWalkCap says a search stopped at the number of folders it looks
	// at. The note's path is the search folder.
	ReasonWalkCap = "walk-cap"
	// ReasonCheckIncomplete says the stored-twice check of an item stopped
	// before it had looked at everything.
	ReasonCheckIncomplete = "check-incomplete"

	// ReasonIndexIncomplete says the app index could not be trusted, so the
	// leftover search offered nothing. Detail gives the reasons.
	ReasonIndexIncomplete = "index-incomplete"
	// ReasonNoID says some installed apps have no bundle id, so their data
	// cannot be told from a leftover by id. Detail gives the count.
	ReasonNoID = "no-id"
	// ReasonOfferedElsewhere says a path of an app is offered by another module
	// of the same scan, and so not here. Detail names the path and the app.
	ReasonOfferedElsewhere = "offered-elsewhere"
	// ReasonTooRecent says leftovers were held back because something inside
	// changed in the last 30 days, or could not be measured in full. Detail
	// gives the count. The note's path is the folder they are in.
	ReasonTooRecent = "too-recent"
	// ReasonNoEvidence says leftover candidates were held back because no
	// container, scripts or saved-state entry shows their id ever belonged to an
	// app. Detail gives the count; the note's path is the folder they are in.
	ReasonNoEvidence = "no-evidence"
	// ReasonNoIDApp says leftover candidates were held back because their id
	// looks like the data of an installed app that has no bundle id. Detail
	// gives the count and the apps.
	ReasonNoIDApp = "no-id-app"
	// ReasonBundleRefused says bundles of the index were not offered because
	// the bundle path check refused them. Detail gives the count and the
	// reasons.
	ReasonBundleRefused = "bundle-refused"
	// ReasonStepStopped says a step of a step-mode scan ended before it had
	// looked at everything: the rule id is the step's module and Detail the
	// state it ended in (failed, timed-out or skipped). What the step had not
	// reached is not listed.
	ReasonStepStopped = "step-stopped"
	// ReasonSystemHeld says files of apps under /Library were not offered. The
	// note's path is the folder, Detail gives the count and the cause.
	ReasonSystemHeld = "system-held"

	// Reasons of the Files module.
	//
	// ReasonHidden counts the hidden entries (a name that starts with a dot)
	// the walk did not look at. ReasonCloudFiles counts the files kept in the
	// cloud only: they use no space here, are never read and are not offered;
	// Bytes is their logical size. ReasonBuildFolders counts the build folders
	// left out here; Developer lists the ones in the project folders. ReasonPhotosLibrary
	// names a Photos library, which only Photos manages; Bytes is its size.
	// ReasonCloudFolder names a folder kept in the cloud only, which is not
	// listed because listing it may download it. ReasonProcessPolicy says the
	// process policies that keep a scan from downloading cloud files or
	// changing access times could not be set, so the Files scan did not run.
	// ReasonSkippedFolder says the picked folder was refused by the scan itself.
	ReasonHidden        = "hidden"
	ReasonCloudFiles    = "cloud-only-files"
	ReasonBuildFolders  = "build-folders"
	ReasonPhotosLibrary = "photos-library"
	ReasonCloudFolder   = "cloud-only-folder"
	ReasonProcessPolicy = "process-policy"
	ReasonSkippedFolder = "folder-refused"

	// Reasons of the duplicate scan. Each note
	// counts what the scan left out or could not do; none is silent.
	// ReasonDupHardLinks counts names of one file folded into one candidate,
	// ReasonDupReadErrors files dropped because they could not be read,
	// ReasonDupChanged files dropped because they were not the scanned file or
	// changed while read, ReasonDupReadCap says the 1 TB bound stopped the reading,
	// ReasonDupClones counts files whose content was taken from a clone and not
	// read, ReasonDupNotRun says the duplicate scan did not run.
	ReasonDupHardLinks  = "dup-hard-links"
	ReasonDupReadErrors = "dup-read-errors"
	ReasonDupChanged    = "dup-changed"
	ReasonDupReadCap    = "dup-read-cap"
	ReasonDupClones     = "dup-clones-not-read"
	// ReasonDupResourceFork counts files left out because their resource fork
	// is not compared.
	ReasonDupResourceFork = "dup-resource-fork"
	ReasonDupNotRun       = "dup-not-run"
	// ReasonDupGroupDropped counts groups left out because fewer than two of their
	// copies could be listed, or because a copy is not the file another list shows.
	ReasonDupGroupDropped = "dup-group-dropped"
)

// RuleNote tells why a rule offered nothing for a place, so that the absence
// is not silent.
//
// Detail is a short plain-text remark, and Bytes a size, when the reason has
// one. Both are empty for most reasons.
type RuleNote struct {
	RuleID, Path, Reason string
	Detail               string
	Bytes                int64
}

// State is where a scan session stands.
type State int

const (
	Running State = iota
	Finished
	Cancelled
	Failed
	// OutOfTime is a root scan its limit of time ended. What it listed can be
	// planned; a cancelled scan cannot.
	OutOfTime
)

func (s State) String() string {
	switch s {
	case Running:
		return "running"
	case Finished:
		return "finished"
	case OutOfTime:
		return NoteOutOfTime
	case Cancelled:
		return "cancelled"
	case Failed:
		return "failed"
	}
	return "unknown"
}

// Session holds what one scan found. It is safe for concurrent use.
type Session struct {
	id      string
	modules []string

	mu    sync.RWMutex
	state State
	ended time.Time
	items []Item
	byID  map[string]int
	// nodes holds the items of the tree of folder sizes. They are found by id
	// only: Items and Groups do not list them, so no whole selection reaches one.
	nodes  map[string]Item
	notes  []RuleNote
	groups []groupDef
	index  []IndexApp
	steps  []StepRecord
	// parts holds when the data of each step's part was scanned (PartTimes).
	parts map[string]time.Time
}

// groupDef is a group of the scanned modules and the ids of its rules.
type groupDef struct {
	id    string
	rules []string
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newSession(modules []string, entries []catalogue.Entry) *Session {
	s := &Session{
		id:      newID(),
		modules: append([]string(nil), modules...),
		byID:    map[string]int{},
	}
	at := map[string]int{}
	for _, e := range entries {
		i, ok := at[e.Group]
		if !ok {
			i = len(s.groups)
			at[e.Group] = i
			s.groups = append(s.groups, groupDef{id: e.Group})
		}
		s.groups[i].rules = append(s.groups[i].rules, e.ID)
	}
	for i := range s.groups {
		sort.Strings(s.groups[i].rules)
	}
	return s
}

// addGroup adds a group with the given rules, unless the session has it.
func (s *Session) addGroup(id string, rules ...string) {
	for _, g := range s.groups {
		if g.id == id {
			return
		}
	}
	g := groupDef{id: id, rules: append([]string(nil), rules...)}
	sort.Strings(g.rules)
	s.groups = append(s.groups, g)
}

// ID returns the opaque session id.
func (s *Session) ID() string { return s.id }

// State returns the current state.
func (s *Session) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// EndedAt returns when the scan stopped, or the zero time while it runs.
func (s *Session) EndedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ended
}

// ListedPictures reports whether the scan listed pictures for Similar photos.
func (s *Session) ListedPictures() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, g := range s.groups {
		if g.id == GroupSimilarPhotos {
			return true
		}
	}
	return false
}

// onlyALine is an item that is told and never freed from here.
func (it Item) onlyALine() bool {
	return it.Blocked == BlockedOldLibrary || it.Blocked == BlockedFirefoxHistory
}

// CountedSize is what the item adds to a figure of bytes. An old library or a
// Firefox history line is a line of its own and is never freed from here, so it
// adds nothing.
func (it Item) CountedSize() int64 {
	if it.onlyALine() {
		return 0
	}
	return it.SizeOnDisk
}

// Modules returns the modules the scan was asked for.
func (s *Session) Modules() []string { return append([]string(nil), s.modules...) }

// Item returns the item with the given id from this session.
func (s *Session) Item(id string) (Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.byID[id]
	if !ok {
		if it, ok := s.nodes[id]; ok {
			return it.clone(), true
		}
		return Item{}, false
	}
	return s.items[i].clone(), true
}

// Items returns every item found so far, in the order they were found.
func (s *Session) Items() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Item, len(s.items))
	for i, it := range s.items {
		out[i] = it.clone()
	}
	return out
}

// IndexApps returns every app of the app index of this scan, offered or not. It
// is empty when the applications module was not scanned or its index could not
// be built.
func (s *Session) IndexApps() []IndexApp {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]IndexApp(nil), s.index...)
}

func (s *Session) setIndex(list []IndexApp) {
	s.mu.Lock()
	s.index = list
	s.mu.Unlock()
}

// Notes returns the notes recorded so far.
func (s *Session) Notes() []RuleNote {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]RuleNote(nil), s.notes...)
}

// NoteOutOfTime is the reason of the note of a scan its limit of time ended.
const NoteOutOfTime = "out-of-time"

// blockedCutShort is why an item whose measuring the limit cut is not offered.
const blockedCutShort = "The scan ran out of time before this was measured to its end, so Preen leaves it alone."

// Group states.
const (
	GroupOK       = "ok"
	GroupEmpty    = "empty"
	GroupNoAccess = "no-access"
)

// GroupSummary tells what a scan found in one group.
type GroupSummary struct {
	ID    string
	Rules []string // rule ids of the group, sorted
	Items int
	// Size is the size on disk of the items that count: not the ones in
	// Cannot, not the ones another module offers, not an old library and not a
	// Firefox history line.
	Size         int64
	Selected     int // preselected items
	SelectedSize int64
	// State is GroupOK, GroupEmpty or GroupNoAccess. GroupNoAccess is set only
	// when a folder could not be read and the group lists nothing.
	State string
	// Unread is set when a folder of the group could not be read for lack of access.
	Unread bool
	// Cannot and CannotSize count the items of the group that can never be
	// chosen (blocked as owner-unexpected or not-allowed). They are listed as items, but Items and Size leave them out.
	Cannot     int
	CannotSize int64
}

// neverChosen says whether an item blocked for this reason can be selected by
// nothing the person does. Such an item is no part of its group's figure.
func neverChosen(blocked string) bool {
	switch blocked {
	case BlockedOwnerUnexpected, BlockedNotAllowed, BlockedKept, BlockedServerCopy, BlockedPathRule,
		BlockedMacOS, BlockedApple, BlockedProtected, BlockedNoID, BlockedStartupLocked, BlockedUnreadable:
		return true
	}
	return false
}

// Groups returns one summary for every group of the scanned modules, in
// catalogue order of first appearance, also for groups with no items. A
// group with a no-access note is GroupNoAccess only when it lists nothing;
// a group that lists items keeps its state and has Unread set.
func (s *Session) Groups() []GroupSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byGroup := map[string]*GroupSummary{}
	byRule := map[string]string{}
	out := make([]GroupSummary, len(s.groups))
	for i, g := range s.groups {
		out[i] = GroupSummary{ID: g.id, Rules: append([]string{}, g.rules...)}
		byGroup[g.id] = &out[i]
		for _, r := range g.rules {
			byRule[r] = g.id
		}
	}
	for _, it := range s.items {
		g := byGroup[it.Group]
		if g == nil || it.Elsewhere != "" {
			// An item that another module offers in this session is shown but
			// counted there, so a total counts a path once.
			continue
		}
		if neverChosen(it.Blocked) {
			g.Cannot++
			g.CannotSize += it.SizeOnDisk
			continue
		}
		g.Items++
		// Such a line is in its group and no part of its size: it is never
		// freed from here.
		if it.onlyALine() {
			continue
		}
		g.Size += it.SizeOnDisk
		if it.Preselected {
			g.Selected++
			g.SelectedSize += it.SizeOnDisk
		}
	}
	noAccess := map[string]bool{}
	for _, n := range s.notes {
		if n.Reason == ReasonNoAccess {
			noAccess[byRule[n.RuleID]] = true
		}
	}
	for i := range out {
		out[i].Unread = noAccess[out[i].ID]
		switch {
		case out[i].Unread && out[i].Items == 0 && out[i].Cannot == 0:
			out[i].State = GroupNoAccess
		case out[i].Items == 0:
			out[i].State = GroupEmpty
		default:
			out[i].State = GroupOK
		}
	}
	return out
}

// Steps returns the record of each step of a step-mode scan, in order. It is
// empty for a plain scan.
func (s *Session) Steps() []StepRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]StepRecord(nil), s.steps...)
}

func (s *Session) addStep(rec StepRecord) StepRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, rec)
	return rec
}

// setStep changes the record of a step and returns the new record.
func (s *Session) setStep(id string, f func(*StepRecord)) StepRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.steps {
		if s.steps[i].ID == id {
			f(&s.steps[i])
			return s.steps[i]
		}
	}
	return StepRecord{}
}

// countStep adds one item of the given size to the counters of a step.
func (s *Session) countStep(id string, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.steps {
		if s.steps[i].ID == id {
			s.steps[i].Items++
			s.steps[i].Bytes += size
			return
		}
	}
}

func (s *Session) add(it Item) {
	s.mu.Lock()
	s.byID[it.ID] = len(s.items)
	s.items = append(s.items, it)
	s.mu.Unlock()
}

func (s *Session) addNode(it Item) {
	s.mu.Lock()
	if s.nodes == nil {
		s.nodes = map[string]Item{}
	}
	s.nodes[it.ID] = it
	s.mu.Unlock()
}

func (s *Session) note(n RuleNote) {
	s.mu.Lock()
	s.notes = append(s.notes, n)
	s.mu.Unlock()
}

func (s *Session) end(st State, at time.Time) {
	s.mu.Lock()
	s.state, s.ended = st, at
	s.mu.Unlock()
}

// Registry keeps sessions by id. It is safe for concurrent use.
type Registry struct {
	mu   sync.RWMutex
	byID map[string]*Session
}

// Add stores s under its id.
func (r *Registry) Add(s *Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = map[string]*Session{}
	}
	r.byID[s.id] = s
}

// Get returns the session with the given id.
func (r *Registry) Get(id string) (*Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byID[id]
	return s, ok
}

// Prune drops every session for which drop says true and returns their ids.
func (r *Registry) Prune(drop func(*Session) bool) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var gone []string
	for id, s := range r.byID {
		if drop(s) {
			delete(r.byID, id)
			gone = append(gone, id)
		}
	}
	return gone
}

// The kinds of a running owner (Item.OwnerKind).
const (
	OwnerKindApp        = "app"
	OwnerKindPath       = "path"
	OwnerKindSelf       = "self"
	OwnerKindBackground = "background"
	OwnerKindOther      = "other"
)
