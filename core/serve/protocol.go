package serve

import (
	"encoding/json"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/scanner"
)

// ProtocolVersion is the version of the line protocol. The app sends its own
// in hello; a difference ends the conversation.
const ProtocolVersion = 1

// maxLine is the longest request line that is read. A longer line is dropped.
const maxLine = 5 << 20

// maxPlainLine is the longest request line of every type but root_reply: the
// helper's startup_rows reply is up to 4 MiB and comes in a root_reply.
const maxPlainLine = 1 << 20

// Error codes sent in error events.
const (
	codeBadRequest       = "bad-request"
	codeUnknownRequest   = "unknown-request"
	codeHelloRequired    = "hello-required"
	codeProtocolMismatch = "protocol-mismatch"
	codeUnknownTarget    = "unknown-target"
	codeUnknownModule    = "unknown-module"
	codeBusy             = "busy"
	codeScanFailed       = "scan-failed"
	codeUnknownSession   = "unknown-session"
	codeScanNotFinished  = "scan-not-finished"
	codeScanExpired      = "scan-expired"
	codeEmpty            = "empty"
	codePlanFailed       = "plan-failed"
	codeUnknownPlan      = "unknown-plan"
	codePlanUsed         = "plan-used"
	codePlanExpired      = "plan-expired"
	codeRunFailed        = "run-failed"
	codeIgnoreFailed     = "ignore-failed"
	codeRootsFailed      = "roots-failed"
	codeUnknownSnapshot  = "unknown-snapshot"
	codeUnknownRow       = "unknown-row"
	codeMemoryFailed     = "memory-failed"
	codeVitalsFailed     = "vitals-failed"
	codeNetFailed        = "net-failed"
	codeProtectFailed    = "protect-failed"
	codeQuitFailed       = "quit-failed"
	codeFreeFailed       = "free-failed"
	codeStartupFailed    = "startup-failed"
	codeChangeFailed     = "startup-change-failed"
	codeCancelled        = "cancelled"
	// Codes of the Protection plan and run.
	codeProtectPlanFailed = "protect-plan-failed"
	codeProtectRunFailed  = "protect-run-failed"
	// Codes of the Files module: a plan of too many items, and a real run of a
	// plan that needs the person's count without it.
	codeTooMany       = "too-many-items"
	codeCountMismatch = "count-mismatch"
	// Codes of the choice to delete permanently.
	codeRemovalMismatch = "removal-mismatch"
	codeConfirmMismatch = "confirm-mismatch"
	codePermanentAsRoot = "permanent-as-root"
	// Codes of the quit to uninstall and of the permissions.
	codeQuitMismatch     = "quit-mismatch"
	codeSettingsMismatch = "settings-mismatch"
	codeNoPendingQuit    = "no-pending-quit"
	codeForceNotAllowed  = "force-not-allowed"
	codeTryAgainUsed     = "try-again-used"
	codePermissionsFail  = "permissions-failed"
	codeResetFailed      = "permissions-reset-failed"
	// Codes of the relay to the root helper.
	codeUnknownCall = "unknown-call"
	codeBadEvent    = "bad-event"
	codeBadReply    = "bad-reply"
	codeRootFailed  = "root-failed"
	codeTooLarge    = "too-large"
	// codeRootMismatch refuses a run whose person's plan and root plan do not name
	// the same apps, bundles and stops any more.
	codeRootMismatch = "root-plan-mismatch"
)

// request is every request type in one struct. Fields that a type does not
// use stay zero, and unknown fields in the input are ignored.
type request struct {
	// The filter of the agentlog requests, their page token and the format of
	// an export. They share session, action, limit, path, keep and on.
	Agent     string `json:"agent"`
	Project   string `json:"project"`
	Kind      string `json:"kind"`
	Result    string `json:"result"`
	From      string `json:"from"`
	To        string `json:"to"`
	Text      string `json:"text"`
	InEntries bool   `json:"in_entries"`
	NeedsLook bool   `json:"needs_look"`
	// Runs asks agentlog_sessions for each run once, by page.
	Runs   bool    `json:"runs"`
	Page   *string `json:"page"`
	Format string  `json:"format"`
	// The filter of agentlog_steps. ID (below) names the step of agentlog_step.
	Kinds    []string `json:"kinds"`
	Failed   bool     `json:"failed"`
	Look     bool     `json:"look"`
	InOutput bool     `json:"in_output"`
	Helpers  bool     `json:"helpers"`
	// Codes names the countries of a net_shapes request; Query is the text
	// of a geo_search.
	Codes     []string        `json:"codes"`
	Query     *string         `json:"query"`
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Protocol  json.Number     `json:"protocol"`
	Modules   []string        `json:"modules"`
	Target    string          `json:"target"`
	Session   string          `json:"session"`
	Items     []string        `json:"items"`
	Confirmed map[string]bool `json:"confirmed"`
	Plan      string          `json:"plan"`
	// IDs and Apply belong to agentlog_hold: the files of the list named by
	// Plan, and whether they are moved or only said.
	IDs    []string `json:"ids"`
	Apply  *bool    `json:"apply"`
	DryRun *bool    `json:"dry_run"`
	Op     string   `json:"op"`
	Module string   `json:"module"`
	Path   string   `json:"path"`
	// Snapshot and Row name the row of a memory snapshot that a quit is
	// meant for; Force asks for a Force Quit. No request names a pid.
	Snapshot string `json:"snapshot"`
	Row      string `json:"row"`
	Force    bool   `json:"force"`
	// Action is what a startup_change does to the row of a startup snapshot:
	// disable, enable or remove. The row is named by Snapshot and Row, as for
	// a quit; no request names a path, a label or a domain.
	Action string `json:"action"`
	// Removal is "trash" (or absent) or "delete-permanently": the choice of a
	// plan request, which an execute request states again. ConfirmedPermanent
	// is the number of items the person was shown as deleted permanently, as the
	// engine counted them in plan_ready.
	// PlanID is the plan of an agents_execute.
	PlanID             string `json:"plan_id"`
	Removal            string `json:"removal"`
	ConfirmedPermanent *int   `json:"confirmed_permanent"`
	// Overview asks a scan to run the Overview: the engine picks the steps, so
	// Modules must be empty. Skip names steps to skip before they start. A
	// cancel with Step skips that step of the running Overview named by Target.
	Overview bool     `json:"overview"`
	Skip     []string `json:"skip"`
	// Only and Base go together, on an Overview only: Only
	// names the steps to scan again, Base the session the window holds. Every
	// other step is carried from Base. An empty list is not the same as none.
	Only []string `json:"only"`
	Base string   `json:"base"`
	Step string   `json:"step"`
	// Scope limits a plan: "overview" means the four storage modules and the
	// startup rows of the Overview's plan. Startup names those rows. An execute
	// of such a plan states in StartupCount the number of rows the person was
	// shown as accepted.
	Scope        string           `json:"scope"`
	Startup      *startupPlanBody `json:"startup"`
	StartupCount *int             `json:"startup_count"`
	// QuitApps are the app keys the person agreed to quit for an uninstall and
	// SettingsApps those whose permissions and settings are handled with it. A
	// plan request names them, and the execute request states both again; they
	// must be the plan's own. Decision answers a quit_pending of the run named
	// by Plan, AppKey and Pending: force, try-again or skip.
	QuitApps []string `json:"quit_apps"`
	// QuitOwners are the bundle ids of running owners the person agreed to have
	// quit for this clean (quit, clean, reopen design). A plan request names
	// them and the execute request states them again.
	QuitOwners   []string `json:"quit_owners"`
	SettingsApps []string `json:"settings_apps"`
	AppKey       string   `json:"app_key"`
	Decision     string   `json:"decision"`
	// Pending is the number of the quit_pending event that a quit_decision
	// answers; an answer without it, or with an old one, is no-pending-quit.
	Pending int `json:"pending"`
	// App names the app of a permissions list that permissions_reset is for,
	// by its key in the list, and Services the permissions to reset, by the
	// keys of the rows of that app. The list is named by Snapshot.
	App      string   `json:"app"`
	Services []string `json:"services"`
	// Folder, MinSize and RecentDays are the options of a scan of the files
	// module: the folder to look in (absolute, inside the home; the home when
	// absent), the least size on disk of a large file in bytes (50 MB when
	// absent) and the window of the recent rule in days (7 when absent). They are
	// refused for a scan that does not cover the module.
	Folder string `json:"folder"`
	// Duplicates asks a scan of the files module to look for files of equal
	// content too. It reads file contents and is never part of an overview.
	Duplicates bool `json:"duplicates"`
	// Images asks a scan of the files module for its pictures, which the window
	// compares. It is not asked together with duplicates.
	Images bool `json:"images"`
	// Sizes asks a scan of the files module for the tree of folder sizes of the
	// scan's folder. It measures only; no node can be
	// selected.
	Sizes bool `json:"sizes"`
	// Trash asks a vitals request to measure the Trash too (at most once a
	// minute; in between the last value is returned).
	Trash bool `json:"trash"`
	// Names asks a net_snapshot for host names: the helper reads them and
	// fills host on the rows it holds a name for.
	Names bool `json:"names"`
	// Finding is a protect_root_plan in place of picks: the helper's id of one
	// file real-time protection found.
	Finding *string `json:"finding"`
	// Entry is the keep list entry a protect_ignore remove takes off.
	Entry *ignore.Entry `json:"entry"`
	// Projects are the folders an agents_scan also looks into. SHA256 is, with
	// Path and Action, the file an agents_ignore keeps or raises again. Key, in
	// place of both, names a cron line. An agents_text takes Path and SHA256.
	Projects []string `json:"projects"`
	// Access asks an agents_scan to say as well what each agent may do. An app
	// that does not know the answer never asks.
	Access bool   `json:"access"`
	SHA256 string `json:"sha256"`
	Key    string `json:"key"`
	// Scan, Picks, Keeps and DeletePermanently are a protect_plan: the id of
	// the last Protection scan, the findings to act on and to keep (by finding
	// id), and the choice to delete permanently for this plan. No path is sent.
	Scan              string   `json:"scan"`
	Picks             []string `json:"picks"`
	Keeps             []string `json:"keeps"`
	DeletePermanently bool     `json:"delete_permanently"`
	// DupGroup and Keep select the other copies of one group of equal files
	// in a plan request: DupGroup is the group id of an item's dup_group, Keep
	// the copy that stays, by item id or exact path. Both are needed. The engine
	// still refuses a plan that leaves no copy (last-copy).
	DupGroup string `json:"dup_group"`
	Keep     string `json:"keep"`
	// Similar are the groups of a plan of similar photos, by item id of an
	// images scan of this session. It stands alone.
	Similar    []plan.SimilarGroup `json:"similar"`
	MinSize    int64               `json:"min_size"`
	RecentDays int                 `json:"recent_days"`
	// ConfirmedCount is the number of Files items the person typed or was shown
	// as removed. A plan request carries it, and a plan of 25 or more Files items,
	// or of 10 GB or more, cannot be run for real without the plan's own number.
	ConfirmedCount *int `json:"confirmed_count"`

	// The relay to the root helper. State and Build are what helper_state says
	// about the helper. Call names the open call that a root_event or a
	// root_reply is for; Event is one event of the helper and Reply its reply,
	// ErrorCode and Message an error of the app or of the helper in place of a
	// reply. Record names a move of root's log for root_restore. They are kept
	// raw: the helper's messages are decoded strictly, not here.
	State     string          `json:"state"`
	Build     string          `json:"build"`
	Call      string          `json:"call"`
	Event     json.RawMessage `json:"event"`
	Reply     json.RawMessage `json:"reply"`
	ErrorCode string          `json:"error"`
	Message   string          `json:"message"`
	Record    string          `json:"record"`

	// The firewall requests fw_list, fw_change, fw_enable and fw_lists. Change
	// is add, replace or remove; Rule is the rule of add and replace, RuleID the
	// rule of remove; List names a built-in list; On is the new state of
	// fw_enable and fw_lists.
	Change string         `json:"change"`
	Rule   *firewall.Rule `json:"rule"`
	RuleID string         `json:"rule_id"`
	List   string         `json:"list"`
	On     *bool          `json:"on"`
	// Question and Answer are the fields of fw_answer.
	// Looking is that of agent_watch_looking.
	Looking  *bool   `json:"looking"`
	Question *uint64 `json:"question"`
	Answer   string  `json:"answer"`

	// The network history requests: After is the last
	// seq the window holds (net_live); App (above) the key of an app, Before a
	// cursor and Limit the most requests of a page (net_history).
	After  *uint64 `json:"after"`
	Before *string `json:"before"`
	Limit  *int    `json:"limit"`

	// The list requests: ID names a list, Name and
	// Action (above) are those of a new list, Path (above) the file of an
	// import or an export, Category a category, Filter the filter of fw_log.
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Filter   *string `json:"filter"`
	// Offset is the place of the first name a fw_list_search answers with
	// (section 23). It is kept raw so that a bad value gets its own words.
	Offset json.RawMessage `json:"offset"`
	// Task is the maintenance task of maintenance_run.
	Task string `json:"task"`
}

// groupRef names a group of a module.
type groupRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// moduleBody is a module the engine offers.
type moduleBody struct {
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	Summary string     `json:"summary"`
	Groups  []groupRef `json:"groups"`
}

type helloEvent struct {
	Type      string       `json:"type"`
	RequestID string       `json:"request_id"`
	Protocol  int          `json:"protocol"`
	Version   string       `json:"version"`
	Modules   []moduleBody `json:"modules"`
	// LogPath is the operations log the engine writes, as an absolute path.
	LogPath string `json:"log_path"`
	// Capabilities lists what the engine offers besides the catalogue's
	// modules. "memory" means the requests memory, quit and free, and
	// "startup" the requests startup and startup_change, "vitals" the request
	// vitals, "network" the requests net_snapshot and net_map, "protect" the requests protect_scan and protect_ignore,
	// "protect-file" the request protect_file,
	// "protect-root" the requests protect_root_plan and protect_root_execute,
	// "agents" the requests agents_scan, agents_ignore, agents_plan,
	// agents_execute and agents_text (the masked text of one file, which the
	// window gives to the on-device model),
	// "agentlog" the requests agentlog_state, agentlog_set, agentlog_clear,
	// agentlog_list, agentlog_entries, agentlog_usage, agentlog_sessions, agentlog_activity,
	// agentlog_export and agentlog_watch,
	// "protect-root-file" the field finding of protect_root_plan: an engine
	// without it would not see the field, so the client must not send it,
	// "protect-check" the request protect_check, for one file, folder or app,
	// "firewall" the requests fw_list, fw_change, fw_enable, fw_strict,
	// fw_asks, fw_answer and fw_lists,
	// "wifi-networks" the requests wifi_list and wifi_forget,
	// "maintenance" the requests maintenance_state, maintenance_run and
	// snapshots_delete,
	// "similar-photos" the field images of a scan: an engine without it would not
	// see the field and would list no pictures,
	// "extensions-list" the requests extensions_list and extension_set, and
	// "updates-check" the request updates_check.
	Capabilities []string `json:"capabilities"`
}

type locationBody struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"` // readable, not readable or not present
}

type statusEvent struct {
	Type           string         `json:"type"`
	RequestID      string         `json:"request_id"`
	Version        string         `json:"version"`
	FullDiskAccess string         `json:"full_disk_access"` // granted, denied or unknown
	Locations      []locationBody `json:"locations"`
	LogPath        string         `json:"log_path"`
}

type progressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Items     int    `json:"items"`
	Bytes     int64  `json:"bytes"`
	// Stage names the stage a module's scan has reached (app-index, matching
	// or measuring). It is left out of the progress events that only count.
	Stage string `json:"stage,omitempty"`
	// Step, StepItems and StepBytes are the running step's own counts during an
	// Overview, and left out of every other progress event.
	Step      string `json:"step,omitempty"`
	StepItems *int   `json:"step_items,omitempty"`
	StepBytes *int64 `json:"step_bytes,omitempty"`
	// ReadBytes and ReadLeft are sent while the duplicate scan hashes: the bytes
	// read so far and an upper bound of the bytes still to read. They are left
	// out of every other progress event.
	ReadBytes *int64 `json:"read_bytes,omitempty"`
	ReadLeft  *int64 `json:"read_left,omitempty"`
}

type itemBody struct {
	ID          string  `json:"id"`
	Path        string  `json:"path"`
	Rule        string  `json:"rule"`
	Module      string  `json:"module"`
	Group       string  `json:"group"`
	Title       string  `json:"title"`
	Risk        string  `json:"risk"`
	Remove      string  `json:"remove"`
	Preselected bool    `json:"preselected"`
	SizeOnDisk  int64   `json:"size_on_disk"`
	NominalSize int64   `json:"nominal_size"`
	LastUsed    *string `json:"last_used"`
	Partial     bool    `json:"partial"`
	// Blocked is "", "owner-running" or "owner-unknown". BlockedBy names the
	// running app for owner-running.
	Blocked   string `json:"blocked"`
	BlockedBy string `json:"blocked_by"`
	// OwnerID is the bundle id of the running owner and OwnerQuittable says the
	// run can quit it. Both are set only for owner-running.
	OwnerID        string `json:"owner_id,omitempty"`
	OwnerQuittable bool   `json:"owner_quittable,omitempty"`
	OwnerKind      string `json:"owner_kind,omitempty"`
	// ViaFinder is set on an app bundle that only the Finder can move, after
	// the system asks for a password. Note says so in a sentence.
	ViaFinder bool   `json:"via_finder,omitempty"`
	Note      string `json:"note,omitempty"`
	// NeedsHelper is set on an app bundle that root owns and that is not linked to
	// a part of the helper's scan: only the helper can remove it, so the row is
	// listed with its size, blocked, and is not offered to the Finder.
	NeedsHelper bool `json:"needs_helper,omitempty"`
	// Command is the argument list of the owner command that removes the
	// item, only for items whose remove is "command". Label names the listed
	// thing the item stands for (a simulator, a runtime, a model, a project).
	// SizeFromTool says the sizes are what the tool reported. ToolRefuses
	// says the tool will not remove the item.
	Command []string `json:"command,omitempty"`
	// Tool is the id of the tool that owns the command (the catalogue
	// entry's tool), only for items whose remove is "command".
	Tool string `json:"tool,omitempty"`
	// Members names the files of an item that is a set, for the person to see.
	Members      []string `json:"members,omitempty"`
	Label        string   `json:"label"`
	SizeFromTool bool     `json:"size_from_tool"`
	ToolRefuses  bool     `json:"tool_refuses"`

	// The fields below belong to the applications module and are left out of
	// every other item. AppKey ties the items of one bundle together for this
	// scan; a part that several bundles claim has AppKeys instead. App is the
	// bundle id and AppName the name to show. Part is the kind of part, Match
	// how it was tied to the app and Holds why it is not ticked with its app.
	// AppDefault is true for an item that is ticked together with its app.
	AppKey     string   `json:"app_key,omitempty"`
	AppKeys    []string `json:"app_keys,omitempty"`
	App        string   `json:"app,omitempty"`
	AppName    string   `json:"app_name,omitempty"`
	Part       string   `json:"part,omitempty"`
	Match      string   `json:"match,omitempty"`
	Holds      string   `json:"holds,omitempty"`
	AppDefault bool     `json:"app_default,omitempty"`
	// CanDeletePermanently says the person may choose to delete the item for
	// good. It is for display only: the plan decides again.
	CanDeletePermanently bool `json:"can_delete_permanently,omitempty"`
	// Unused is set on an app bundle not opened for six months.
	Unused bool `json:"unused,omitempty"`
	// By is "administrator" for an item that the root helper found. Its id is
	// one that serve made (r1, r2, ...); it is left out for the person's items.
	By string `json:"by,omitempty"`
	// The fields below are set on an item that the root helper found of the
	// applications module (part 8, 6.11). AppPath is the logical path of the app's
	// bundle, Stops the labels of the system jobs that stop first (on the bundle of
	// an app that goes to root), Signature and SignedBy how the bundle is signed.
	AppPath string   `json:"app_path,omitempty"`
	Stops   []string `json:"stops,omitempty"`
	// Version, Identifier and Developer are set for a plug-in only, whose kind
	// is in Kind.
	Version    string `json:"version,omitempty"`
	Identifier string `json:"identifier,omitempty"`
	Developer  string `json:"developer,omitempty"`
	Signature  string `json:"signature,omitempty"`
	SignedBy   string `json:"signed_by,omitempty"`
	// Administrator is set on the row of an app of the person's own list that the
	// root helper uninstalls: its bundle and the files under /Library are removed
	// as administrator (see adminAppBody).
	Administrator *adminAppBody `json:"administrator,omitempty"`

	// The fields below belong to the files module and are left out of every other
	// item. last_used is the date of last opening, and
	// LastOpenedSource says where it comes from: spotlight or modified. Frees is
	// what removing the item alone gives back at once, present when it is known;
	// FreesUnknown is set when it is not. SharesBlocks is none, some or all.
	// HardLinks counts the other names. Synced is icloud, file-provider or unknown
	// (it could not be read, and counts as synced). Locked is locked (the locked
	// flag) or other-owner: such an item is listed and cannot be selected. Recent
	// is set when the item changed within RecentDays of the scan. OpenBy names
	// the app that has the item open, OpenUnknown says nobody can tell. Elsewhere
	// names the module that offers this path in the same scan or owns it by the
	// catalogue's claim, which the item cannot be removed from here;
	// ElsewhereInside says an item of that module lies inside this package.
	Kind             string  `json:"kind,omitempty"`
	Package          bool    `json:"package,omitempty"`
	LastOpenedSource string  `json:"last_opened_source,omitempty"`
	Added            *string `json:"added,omitempty"`
	Modified         *string `json:"modified,omitempty"`
	SharesBlocks     string  `json:"shares_blocks,omitempty"`
	HardLinks        int     `json:"hard_links,omitempty"`
	Synced           string  `json:"synced,omitempty"`
	Locked           string  `json:"locked,omitempty"`
	Recent           bool    `json:"recent,omitempty"`
	RecentDays       int     `json:"recent_days,omitempty"`
	OpenBy           string  `json:"open_by,omitempty"`
	OpenUnknown      bool    `json:"open_unknown,omitempty"`
	Elsewhere        string  `json:"elsewhere,omitempty"`
	ElsewhereInside  bool    `json:"elsewhere_inside,omitempty"`
	Frees            *int64  `json:"frees,omitempty"`
	FreesUnknown     bool    `json:"frees_unknown,omitempty"`
	// Source, Folder and AlsoIn belong to the Downloads review. Source is the app
	// that downloaded the entry (AirDrop, Other when it has no record), text taken
	// from a file and shown, never used as a path. Folder says the entry is a
	// plain folder (Package is true for it too: it is measured and removed whole).
	// AlsoIn lists the other groups whose list shows the same item, with the same id.
	Source string   `json:"source,omitempty"`
	Folder bool     `json:"folder,omitempty"`
	AlsoIn []string `json:"also_in,omitempty"`
	// DupGroup is the opaque id of the group of equal files this item is a copy
	// of (it changes with every scan), DupKeep says it is the copy suggested to
	// stay. Both are left out of an item that is in no group.
	DupGroup string `json:"dup_group,omitempty"`
	DupKeep  bool   `json:"dup_keep,omitempty"`
	// FileID, Shot and Live are set for a picture of Similar photos only: the
	// file that was listed, the id a RAW file shares with its JPEG or HEIC, and
	// whether a .mov of the same name lies beside it.
	FileID *scanner.FileID `json:"file_id,omitempty"`
	Shot   string          `json:"shot,omitempty"`
	Live   bool            `json:"live,omitempty"`
}

// nodeEvent is one node of the tree of folder sizes, sent after the items of a
// scan that asked for sizes and before its scan_done, parents before children.
// Parent is left out for the root, Cloud when no file below is cloud only, and
// Partial when everything below could be read.
type nodeEvent struct {
	Type       string `json:"type"`
	RequestID  string `json:"request_id"`
	ID         int    `json:"id"`
	Parent     int    `json:"parent,omitempty"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	SizeOnDisk int64  `json:"size_on_disk"`
	Size       int64  `json:"size"`
	Cloud      int64  `json:"cloud,omitempty"`
	Entries    int64  `json:"entries"`
	Partial    bool   `json:"partial,omitempty"`
	// ItemID names the item of a node that may go to the Trash. Every other
	// node says why it may not, and OfferedIn names the module that offers it.
	ItemID    string `json:"item_id,omitempty"`
	Why       string `json:"why,omitempty"`
	OfferedIn string `json:"offered_in,omitempty"`
	// Synced is set for a node that also leaves a cloud: "icloud",
	// "file-provider" or "unknown".
	Synced string `json:"synced,omitempty"`
}

type itemEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	Item      itemBody `json:"item"`
}

type noteBody struct {
	Rule   string `json:"rule"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	// Detail is a short plain-text remark and Bytes a size, for the reasons
	// that have one. Both are left out otherwise.
	Detail string `json:"detail,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

type freeBody struct {
	Raw           int64 `json:"raw"`
	WithPurgeable int64 `json:"with_purgeable"`
}

// volumeBody is the size and the free space of one volume.
type volumeBody struct {
	Total         int64 `json:"total"`
	Free          int64 `json:"free"`
	FreePurgeable int64 `json:"free_purgeable"`
}

// runFreeBody is a free space measurement of a real run. It is the raw figure
// that the engine also writes to the operations log.
type runFreeBody struct {
	Raw int64 `json:"raw"`
}

// groupBody is the summary of one group of the scanned modules.
type groupBody struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Rules        []string `json:"rules"`
	Items        int      `json:"items"`
	Size         int64    `json:"size"`
	Selected     int      `json:"selected"`
	SelectedSize int64    `json:"selected_size"`
	State        string   `json:"state"` // ok, empty or no-access
	// Cannot and CannotSize count the items that can never be selected.
	Cannot     int   `json:"cannot,omitempty"`
	CannotSize int64 `json:"cannot_size,omitempty"`
}

type scanDoneEvent struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Session   string      `json:"session"`
	State     string      `json:"state"`
	Notes     []noteBody  `json:"notes"`
	Groups    []groupBody `json:"groups"`
	Free      freeBody    `json:"free"`
	// Volume is the volume of the measured folder, for a finished scan with
	// sizes only. It is left out when it could not be read.
	Volume *volumeBody `json:"volume,omitempty"`
	// Overview is set for a finished Overview: the final steps, the summary and
	// the startup list it took.
	Overview *overviewDoneBody `json:"overview,omitempty"`
}

type acceptedBody struct {
	Item   string `json:"item"`
	Action string `json:"action"`
	// NeedsQuit marks an item of an app that runs and will be asked to quit
	// first. It is left out of every other item.
	NeedsQuit bool `json:"needs_quit,omitempty"`
	// Notes are the sentences the confirmation states for this item.
	Notes []string `json:"notes,omitempty"`
	// By is "administrator" for an item of the root part, and Restore what the
	// root dry run said about putting it back. Both are left out of the
	// person's own items.
	By      string       `json:"by,omitempty"`
	Restore *restoreBody `json:"restore,omitempty"`
	// SizeOnDisk, Entries and Changed are of an item of Folder sizes: what the
	// plan measured, and "Changed 3 days ago" for a folder changed this week.
	SizeOnDisk int64  `json:"size_on_disk,omitempty"`
	Entries    int64  `json:"entries,omitempty"`
	Changed    string `json:"changed,omitempty"`
	// Newest is the latest change below it, in nanoseconds since 1970, and
	// Synced the cloud it also leaves.
	Newest int64  `json:"newest,omitempty"`
	Synced string `json:"synced,omitempty"`
}

type rejectedBody struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	// By is "administrator" for an item of the root part.
	By string `json:"by,omitempty"`
}

// totalBody is the items and the size on disk of one action of a plan.
type totalBody struct {
	Action string `json:"action"`
	Items  int    `json:"items"`
	Bytes  int64  `json:"bytes"`
}

// appTotalBody says for one app how much of it a plan deletes permanently and
// how much goes to the Trash. The row with Shared set holds the parts that
// several apps claim, which always go to the Trash.
type appTotalBody struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Shared      bool   `json:"shared,omitempty"`
	DeleteItems int    `json:"delete_items"`
	DeleteBytes int64  `json:"delete_bytes"`
	TrashItems  int    `json:"trash_items"`
	TrashBytes  int64  `json:"trash_bytes"`
}

// filesBody is the Files part of a plan, for the confirmation: how many items
// (names) and files the plan removes, their size on disk, what they free at once,
// and whether that is "at least" because a figure was not known or the files that
// share blocks cannot all be told. CountRequired says the plan needs the person's
// typed count, which must be CountNeeded; the plan request carries it as
// confirmed_count.
type filesBody struct {
	Items         int   `json:"items"`
	Files         int   `json:"files"`
	OnDisk        int64 `json:"on_disk"`
	Frees         int64 `json:"frees"`
	FreesAtLeast  bool  `json:"frees_at_least"`
	CountRequired bool  `json:"count_required"`
	CountNeeded   int   `json:"count_needed"`
	// OpenNote is the sentence the confirmation says once: programs of other users
	// and of the system cannot be seen, so a file one of them has open may be in
	// use. Show it with the totals.
	OpenNote string `json:"open_note"`
	// SpaceNote says when the space comes back: when the Trash is emptied and,
	// where local snapshots exist, when those end. When FreesAtLeast is set and
	// Frees is 0, the figure is not known: say "not known", never "at least 0 B".
	SpaceNote string `json:"space_note"`
}

// planReadyEvent: Removal, Totals and Apps are set only for a plan made for
// "delete-permanently", the numbers the confirmation shows. The accepted
// items say in Action which of them go for good and which go to the Trash.
type planReadyEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Plan      string         `json:"plan"`
	Accepted  []acceptedBody `json:"accepted"`
	Rejected  []rejectedBody `json:"rejected"`
	Removal   string         `json:"removal,omitempty"`
	Totals    []totalBody    `json:"totals,omitempty"`
	Apps      []appTotalBody `json:"apps,omitempty"`
	// Startup is set for an Overview plan: the startup rows it holds and the
	// ones it left out.
	Startup *planStartupBody `json:"startup,omitempty"`
	// ExpiresIn is set for an Overview plan: the seconds left in which it can be
	// run. It is the scan limit, or less when the startup list its rows name is
	// kept for a shorter time.
	ExpiresIn *int `json:"expires_in_seconds,omitempty"`
	// Quits and Settings are set only for a plan made with quit_apps or
	// settings_apps: what the run will quit and stop, and what it will do about
	// the permissions and settings of each app.
	Quits []quitBody `json:"quits,omitempty"`
	// OwnerQuits are the running owners the run quits and opens again.
	OwnerQuits []ownerQuitBody `json:"owner_quits,omitempty"`
	Settings   []settingsBody  `json:"settings,omitempty"`
	// Files is set for a plan that holds items of the files module.
	Files *filesBody `json:"files,omitempty"`
	// Person and Administrator are set for a plan that also holds items of the
	// root helper: the totals of the person's own part and the root part, with
	// the root dry run's lines. ExpiresIn is then the earlier expiry of the two.
	Person        *partTotalsBody `json:"person,omitempty"`
	Administrator *adminPlanBody  `json:"administrator,omitempty"`
}

type resultEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Item      string `json:"item"`
	Path      string `json:"path"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Bytes     int64  `json:"bytes"`
	DryRun    bool   `json:"dry_run"`
	TrashedTo string `json:"trashed_to"`
	// Detail is a plain word on why a command item failed, when the executor
	// set one.
	Detail string `json:"detail,omitempty"`
	// Action is "delete-permanently" for an item the plan deletes permanently,
	// and left out for every other item.
	Action string `json:"action,omitempty"`
	// StoppedJobs and StoppedText are on the result of an app bundle that did not
	// move, when the run stopped jobs of its app all the same: the labels, and the
	// sentence that says they start again at the next login. Detail holds only the
	// cause.
	StoppedJobs []string `json:"stopped_jobs,omitempty"`
	StoppedText string   `json:"stopped_text,omitempty"`
	// By is "administrator" for an item that the root helper moved or skipped.
	// Restore is what the root engine said about putting it back, and Record
	// the id of its line in root's log, when it gave one.
	By      string       `json:"by,omitempty"`
	Restore *restoreBody `json:"restore,omitempty"`
	Record  string       `json:"record,omitempty"`
}

type summaryBody struct {
	Deleted      int   `json:"deleted"`
	Trashed      int   `json:"trashed"`
	Skipped      int   `json:"skipped"`
	Failed       int   `json:"failed"`
	FreedBytes   int64 `json:"freed_bytes"`
	TrashedBytes int64 `json:"trashed_bytes"`
	DryRun       bool  `json:"dry_run"`
	// DeletedPermanently and its bytes are a part of Deleted and FreedBytes.
	DeletedPermanently      int   `json:"deleted_permanently,omitempty"`
	DeletedPermanentlyBytes int64 `json:"deleted_permanently_bytes,omitempty"`
	// Quits counts the apps that were asked to quit and Settings the apps whose
	// permissions and settings were handled, in a real run; both are left out
	// when 0.
	Quits    int `json:"quits,omitempty"`
	Settings int `json:"settings,omitempty"`
	// Note is a line about the run as a whole that the person must read.
	Note string `json:"note,omitempty"`
}

// errorBody is the code and message of a failure that is reported inside
// another event.
type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// runDoneEvent ends a run. Error is set when the run failed after items were
// reported. FreeBefore and FreeAfter are set for a real run when the
// measurement worked.
type runDoneEvent struct {
	Type       string       `json:"type"`
	RequestID  string       `json:"request_id"`
	Summary    summaryBody  `json:"summary"`
	Error      *errorBody   `json:"error,omitempty"`
	FreeBefore *runFreeBody `json:"free_before,omitempty"`
	FreeAfter  *runFreeBody `json:"free_after,omitempty"`
	// Startup counts the startup rows of an Overview plan by what became of them.
	Startup *startupTotalsBody `json:"startup,omitempty"`
	// Administrator is the root part of a run on its own. Its counts are also
	// in Summary.
	Administrator *adminRunBody `json:"administrator,omitempty"`
	// Rescan says that a real run moved an app as administrator: the window scans
	// again, since its lists are not the Mac any more.
	Rescan bool `json:"rescan,omitempty"`
}

type ignoreEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	Module    string   `json:"module"`
	Paths     []string `json:"paths"`
}

type rootsEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	Module    string   `json:"module"`
	Paths     []string `json:"paths"`
}

type errorEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

// reopenedEvent answers reopen_owed: the apps that were opened again because an
// earlier clean quit them and did not open them.
type reopenedEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	Names     []string `json:"names"`
}
