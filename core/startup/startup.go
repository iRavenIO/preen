// Package startup lists what starts by itself when the Mac starts or the
// person logs in: launch agents, launch daemons, app services and login
// helpers. It reads folders through handles, parses plists in memory and asks
// launchctl read-only questions. It changes nothing: no form of launchctl that
// changes state exists in this package, and no file is written, moved or
// removed.
//
// What a job runs with, its arguments and its environment, is never stored,
// logged or returned: the plist parser of package apps hands over the named
// keys only, and the parsers of launchctl text drop the blocks of arguments
// and environment as they read.
package startup

import (
	"time"

	"gitlab.com/koushamad/preen/core/fsx"
)

// Identity is fsx.Identity: a plist as the folder's handle saw it.
type Identity = fsx.Identity

// Kinds of row.
const (
	KindAgent       = "agent"
	KindDaemon      = "daemon"
	KindAppService  = "app-service"
	KindLoginHelper = "login-helper"
)

// Scopes of row.
const (
	ScopeUser     = "user"
	ScopeAllUsers = "all-users"
	ScopeSystem   = "system"
)

// How a row was tied to an app (design 3.3).
const (
	MatchProgram         = "program"
	MatchRegistered      = "registered"
	MatchDeclared        = "declared"
	MatchDeclaredSeveral = "declared-several"
	MatchID              = "id"
)

// State of a row's plist.
const (
	StateOK         = "ok"
	StateUnreadable = "unreadable"
)

// Values of Enabled, Loaded and Running.
const (
	On      = "on"
	Off     = "off"
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// Values of ProgramState.
const (
	ProgramPresent = "present"
	ProgramMissing = "missing"
)

// Who can change a row.
const (
	ChangeYou            = "you"
	ChangeAdministrator  = "administrator"
	ChangeSystemSettings = "system-settings"
	ChangeWithApp        = "with-app"
	ChangeNobody         = "nobody"
)

// The reasons a row is locked (design section 6). ReasonNotYours is used by
// the removal of a later step and is never set on a row here.
const (
	ReasonApple           = "apple"
	ReasonPreen           = "preen"
	ReasonProtected       = "protected"
	ReasonThisSession     = "this-session"
	ReasonLoadedElsewhere = "loaded-elsewhere"
	ReasonLink            = "link"
	ReasonStateUnknown    = "state-unknown"
	ReasonIndexUnsure     = "index-unsure"
	ReasonNoSession       = "no-session"
	ReasonNotYours        = "not-yours"
	// ReasonManaged is the lock of an item that an organisation manages.
	// Nothing sets it yet: the background items of a later step do.
	ReasonManaged = "managed"
)

// lockOrder is the order of the table of design section 6. The first lock
// that holds for a row is its WhyNot.
var lockOrder = []string{
	ReasonApple, ReasonPreen, ReasonProtected, ReasonThisSession, ReasonManaged, ReasonLoadedElsewhere,
	ReasonLink, ReasonStateUnknown, ReasonIndexUnsure, ReasonNoSession,
}

// Row is one startup item.
type Row struct {
	// ID names the row inside one snapshot and means nothing outside it.
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Label string `json:"label"`
	// Plist is the path of the plist, when there is one. It is shown and
	// never taken back in a request.
	Plist string `json:"plist,omitempty"`
	// State is StateUnreadable for a plist that is a link, cannot be read or
	// cannot be parsed. Detail says why in a sentence that holds nothing of
	// the plist.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`

	// App is the bundle id of the app the item belongs to, AppName its name,
	// AppPath its folder, and Match how it was tied (design 3.3). Apps lists
	// the installed apps a plist names when it names several; then App is
	// empty. GoneApp is an app that launchd or the record names and that is
	// not installed.
	App     string   `json:"app,omitempty"`
	AppName string   `json:"app_name,omitempty"`
	AppPath string   `json:"app_path,omitempty"`
	Apps    []string `json:"apps,omitempty"`
	Match   string   `json:"match,omitempty"`
	GoneApp string   `json:"gone_app,omitempty"`

	// Program is what the item runs. For an interpreter Script is the first
	// later argument that is an absolute path. ProgramState is present,
	// missing or unknown.
	Program string `json:"program,omitempty"`
	Script  string `json:"script,omitempty"`
	// ProgramHidden is set when the plist names a program that is not shown,
	// because it is not an absolute path that is safe to show.
	ProgramHidden bool `json:"program_hidden,omitempty"`
	// ProgramAsWritten is the program as the plist names it, before a link was
	// followed. It is not sent: the root engine reads it where the design says
	// the program must be named directly.
	ProgramAsWritten string `json:"-"`
	// ScriptAsWritten is the same for the script of an interpreter.
	ScriptAsWritten string   `json:"-"`
	ProgramState    string   `json:"program_state"`
	Starts          []string `json:"starts,omitempty"`

	Enabled    string `json:"enabled"`
	Loaded     string `json:"loaded"`
	LoadedFrom string `json:"loaded_from,omitempty"`
	Running    string `json:"running"`
	PID        int    `json:"pid,omitempty"`

	Broken    bool   `json:"broken"`
	BrokenWhy string `json:"broken_why,omitempty"`

	// Signature says how the program is signed (a kind of package codesig) and
	// SignedBy the developer name of its certificate. Only the rows of the
	// system folders have them (SystemRows), and a row with no program has
	// neither. The team id is never kept in a row.
	Signature string `json:"signature,omitempty"`
	SignedBy  string `json:"signed_by,omitempty"`

	Change string `json:"change"`
	// WhyNot is the first lock that holds, and Locks all of them.
	WhyNot string   `json:"why_not,omitempty"`
	Locks  []string `json:"locks,omitempty"`

	// Identity is the plist as the folder's handle saw it, and Owner its
	// owner. They are kept for the checks of an action and never sent.
	Identity Identity `json:"-"`
	Owner    uint32   `json:"-"`
	// Domain is gui or system: where launchd holds the item.
	Domain string `json:"-"`
}

// Notes are the lines of a section that are not rows.
type Notes struct {
	// AppleJobs counts the plists of Apple's jobs in /System/Library, which
	// are not listed.
	AppleJobs      int  `json:"apple_jobs"`
	AppleJobsKnown bool `json:"apple_jobs_known"`
	// StaleOverrides counts launchd overrides, other than Apple's, for a label
	// that has no plist and no service. They do nothing now.
	StaleOverrides int  `json:"stale_overrides"`
	StaleKnown     bool `json:"stale_overrides_known"`
	// OpenAtLogin says why Open at Login entries are not listed.
	OpenAtLogin string `json:"open_at_login"`
	// IndexIncomplete says why the app index is not complete, when it is not.
	IndexIncomplete []string `json:"index_incomplete,omitempty"`
	// LoginRecordsUnread counts the records of launchd's login helper file that
	// could not be read.
	LoginRecordsUnread int `json:"login_records_unread"`
	// Lines say in a sentence what could not be read.
	Lines []string `json:"lines,omitempty"`
}

// Snapshot is one reading of the list. Nothing in it is refreshed later: a
// later action names a row of a snapshot.
type Snapshot struct {
	ID    string    `json:"id"`
	Taken time.Time `json:"taken"`
	Rows  []Row     `json:"rows"`
	Notes Notes     `json:"notes"`
	// seq orders the snapshots of this engine: a later one has a higher number.
	seq uint64
}

const openAtLoginNote = "Open at Login entries are kept by macOS where only an administrator can read them, so they are not listed here. Open System Settings, General, Login Items to see and change them."
