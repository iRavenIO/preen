// Package act acts on the findings of the Protection scan for the person's
// own engine: it plans a choice per finding, stops the programs, switches off
// the launch agent that starts them and then moves the file to Preen's
// quarantine or deletes it. It never takes a path from a caller: the plan is
// made from a scan result, and every step looks at the object again by handle
// right before it acts.
package act

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// Choice is what the person picked for one finding.
type Choice string

// The three choices a finding can get.
const (
	Quarantine Choice = "quarantine"
	Delete     Choice = "delete-permanently"
	Keep       Choice = "keep"
)

// Reason says why a finding was refused or stopped. The first eight are the
// reasons of a result.
type Reason string

const (
	ReasonNeedsHelper Reason = "needs-helper"
	ReasonProtected   Reason = "protected"
	ReasonNoFile      Reason = "no-file"
	ReasonOtherVolume Reason = "other-volume"
	ReasonApple       Reason = "apple"
	ReasonStopFailed  Reason = "stop-failed"
	ReasonChanged     Reason = "changed"
	ReasonModesPart   Reason = "modes-partial"

	// ReasonLink: the target or a folder of the quarantine is a link.
	ReasonLink Reason = "link"
	// ReasonTurnOffFailed: the launch agent could not be switched off.
	ReasonTurnOffFailed Reason = "turn-off-failed"
	// ReasonMoveFailed: the move to the quarantine failed. The file stays.
	ReasonMoveFailed Reason = "move-failed"
	// ReasonDeleteFailed: the removal failed or was only partly done.
	ReasonDeleteFailed Reason = "delete-failed"
	// ReasonRoot: a permanent delete is never done as root.
	ReasonRoot Reason = "root"
	// ReasonNotRemovable: a part of a delete target cannot be removed, so none
	// of it is.
	ReasonNotRemovable Reason = "not-removable"
	// ReasonBrowserOpen: the browser that owns an extension runs.
	ReasonBrowserOpen Reason = "browser-open"
	// ReasonNoHash: a finding has no hash to keep it by.
	ReasonNoHash Reason = "no-hash"
	// ReasonStranded: another object was swapped in and could not be put back;
	// it is in a quarantine entry with its own record.
	ReasonStranded Reason = "stranded"
	// ReasonPartly: Restore put back some parts of an entry and not all.
	ReasonPartly Reason = "partly-restored"
	// ReasonNotRoot: the target is the person's own, in their home, so the
	// person's engine removes it and the helper does not.
	ReasonNotRoot Reason = "not-root"
)

// Reasons lists the reasons of a result, in a fixed order.
func Reasons() []Reason {
	return []Reason{ReasonNeedsHelper, ReasonProtected, ReasonNoFile, ReasonOtherVolume, ReasonApple,
		ReasonStopFailed, ReasonChanged, ReasonModesPart}
}

// Limits.
const (
	// PlanLife is how long a plan may be run.
	PlanLife = 10 * time.Minute
	// MaxModeWalk is the most entries one item's modes walk visits.
	MaxModeWalk = 100_000
	// StopGrace is how long a program has to end after SIGTERM.
	StopGrace = 5 * time.Second
	// maxRecordBytes is the largest record.json that is read.
	maxRecordBytes = 64 << 20
)

// Errors of the whole plan or run, not of one finding.
var (
	ErrExpired  = errors.New("The plan is too old (10 minutes). Make a new one.")
	ErrUsed     = errors.New("The plan was already run. Make a new one.")
	ErrDigest   = errors.New("The plan does not match its digest. Nothing was run.")
	ErrAsRoot   = errors.New("Deleting permanently is never done as root. Nothing was run.")
	ErrNoCount  = errors.New("Deleting permanently needs the typed count. Nothing was run.")
	ErrBadCount = errors.New("The count does not match the plan. Nothing was run.")
)

// Ident is what Preen knows about one object, taken by handle without
// following a link.
type Ident struct {
	Dev       uint64 `json:"dev"`
	Ino       uint64 `json:"ino"`
	Type      uint32 `json:"type"`
	BirthSec  int64  `json:"birth_sec"`
	BirthNsec int64  `json:"birth_nsec"`
	Size      int64  `json:"size"`
	MtimeSec  int64  `json:"mtime_sec"`
	MtimeNsec int64  `json:"mtime_nsec"`
	UID       uint32 `json:"uid"`
}

// Proc names a process by pid, start time and path.
type Proc struct {
	PID   int    `json:"pid"`
	Start int64  `json:"start_unix_nano"`
	Path  string `json:"path"`
}

// Item is one finding in a plan.
type Item struct {
	FindingID string `json:"finding_id"`
	Path      string `json:"path"` // the finding's own path, for the line
	Family    string `json:"family,omitempty"`
	RuleID    string `json:"rule_id,omitempty"`
	Group     string `json:"group"`
	Choice    Choice `json:"choice"`
	// Offers is what the person may choose for it. A finding with no file
	// offers Keep only.
	Offers []Choice `json:"offers"`
	// Refused is set when the finding cannot be acted on; Line says why.
	Refused Reason `json:"refused,omitempty"`
	Line    string `json:"line,omitempty"`

	// Target is the file, folder or outermost .app that is acted on.
	Target   string `json:"target,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Name     string `json:"name,omitempty"`
	ParentID Ident  `json:"parent_id"`
	ItemID   Ident  `json:"item_id"`
	SHA256   string `json:"sha256,omitempty"` // of the target when it is a file
	// InnerPath, InnerID and InnerSHA256 name the flagged part inside a target
	// that is a bundle or a folder: the hash is the one the scan recorded for that
	// file, empty when it had none. The part is looked at again, by handle, before
	// anything is stopped and right before the move.
	InnerPath   string `json:"inner_path,omitempty"`
	InnerID     Ident  `json:"inner_id"`
	InnerSHA256 string `json:"inner_sha256,omitempty"`
	Size        int64  `json:"size"`
	// FindingSHA256 is the finding's own hash, for Keep.
	FindingSHA256 string `json:"finding_sha256,omitempty"`
	Procs         []Proc `json:"procs,omitempty"`
	// Agent is the plist of a launch agent of the person that starts it.
	Agent       string `json:"agent,omitempty"`
	AgentParent Ident  `json:"agent_parent_id"`
	AgentID     Ident  `json:"agent_id"`
	// Key keeps a finding that has no hash or no file.
	Key string `json:"key,omitempty"`
	// Browser names the browser that owns an extension target, as the
	// bundle id that procs looks for; BrowserName is its name for a line.
	Browser     string `json:"browser,omitempty"`
	BrowserName string `json:"browser_name,omitempty"`
	// Note is a line for a starter Preen does not switch off.
	Note string `json:"note,omitempty"`
	// Origin is set for a file of a session of an agent.
	Origin *Origin `json:"origin,omitempty"`
}

// Plan is made from one scan, expires and runs once.
type Plan struct {
	ID      string    `json:"id"`
	Digest  string    `json:"digest"`
	Home    string    `json:"home"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Delete  bool      `json:"delete_permanently"`
	Items   []Item    `json:"items"`
}

// Counts of what a plan would delete permanently.
func (p *Plan) DeleteCount() (n int, size int64) {
	for _, it := range p.Items {
		if it.Refused == "" && it.Choice == Delete {
			n++
			size += it.Size
		}
	}
	return n, size
}

func digestOf(p *Plan) string {
	q := *p
	q.Digest = ""
	b, _ := json.Marshal(q)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
