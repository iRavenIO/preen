package agentlog

import (
	"context"
	"errors"
	"time"
)

// The limits. Session files are data from outside.
const (
	// FirstRead is how far back the first start reads.
	FirstRead = 7 * 24 * time.Hour

	// MaxTarget and MaxDetail are the most bytes of those fields.
	MaxTarget = 4 << 10
	MaxDetail = 512
	// maxName bounds a tool or version name.
	maxName = 256
	// maxID bounds a session or call id.
	maxID = 128

	// MaxString is what is kept of one string of a line. The rest of a longer
	// one is read and dropped, so a result of many MB still closes its call.
	MaxString = 64 << 10
	// MaxLine is the most a line may be after its long strings were cut. A
	// longer one is skipped and counted.
	MaxLine = 1 << 20
	// MaxDepth is the deepest nesting of a line.
	MaxDepth = 64
	// MaxBlocks is the most content blocks read of one line.
	MaxBlocks = 256
	// MaxOpen is the most open calls kept for a session file. The oldest goes
	// first and stays open for whoever stored it.
	MaxOpen = 256
	// MaxClosed is how many ended calls are remembered, so that a line written
	// twice makes one action.
	MaxClosed = 1024
	// MaxBatch is about how many actions and updates one Read returns, and
	// about how many entries.
	MaxBatch = 500
	// MaxText is the most bytes of one text of an entry.
	MaxText = 16 << 10
	// MaxEntryBytes is about how many bytes of entries one Read returns. The
	// line that passes it is read to its end.
	MaxEntryBytes = 4 << 20
	// MaxFiles is the most session files one Discover returns, newest first.
	MaxFiles = 4096
	// maxEntries bounds the folder entries one Discover looks at.
	maxEntries = 100_000
	// MaxSeen is how many parts of a rewritten file are remembered one by one.
	MaxSeen = 8192
	// maxFolderDepth bounds the folders below subagents.
	maxFolderDepth = 4
)

// ErrNotPlain says that a session file is not a plain file of the person, or
// is reached through a link. It was not read.
var ErrNotPlain = errors.New("agentlog: not a plain file of the person")

// ErrPath says that a path is not one of the agent's session files.
var ErrPath = errors.New("agentlog: not a session file path")

// File is one session file of an agent.
type File struct {
	// Path is below the home folder.
	Path    string
	Size    int64
	ModTime time.Time
}

// Found is the result of Discover.
type Found struct {
	// Files are newest first.
	Files []File
	// Unreadable are paths below home that are links, or no plain file of the
	// person. They were not opened.
	Unreadable []string
	// Cut says that a limit ended the search.
	Cut bool
}

// OpenCall is a call whose result was not read yet.
type OpenCall struct {
	Call   string `json:"call"`
	Action Action `json:"action"`
}

// Cursor is where the reading of one file stopped. The zero value reads from
// the start.
type Cursor struct {
	Dev    uint64     `json:"dev"`
	Ino    uint64     `json:"ino"`
	Offset int64      `json:"offset"`
	Open   []OpenCall `json:"open,omitempty"`
	Closed []string   `json:"closed,omitempty"`

	// Session, Project and Version are what earlier lines said of the session,
	// for the agents that do not say it on every line. Project is masked.
	Session       string `json:"session,omitempty"`
	Project       string `json:"project,omitempty"`
	ProjectMasked bool   `json:"project_masked,omitempty"`
	Version       string `json:"version,omitempty"`

	// The fields below are for a file that is written again as a whole, where
	// an offset does not say what is new: the size and change time it had, what
	// was given, and Within, how deep in its list of messages a full batch
	// stopped. Every part not in Seen and as old as Mark counts as given.
	Size    int64   `json:"size,omitempty"`
	Changed int64   `json:"changed,omitempty"`
	Within  int     `json:"within,omitempty"`
	Seen    []Given `json:"seen,omitempty"`
	Mark    int64   `json:"mark,omitempty"`

	// Counted are the last calls of the model that were given. Total and Model
	// are the running sum and the model Codex last named.
	Counted []Counted `json:"counted,omitempty"`
	Total   []int64   `json:"total,omitempty"`
	Model   string    `json:"model,omitempty"`
	// Compacted is the session whose context was compacted and has had no call
	// since.
	Compacted string `json:"compacted,omitempty"`

	// Skipping says that the offset stands inside a line too long to be read:
	// the rest of it is passed over.
	Skipping bool `json:"skipping,omitempty"`
}

// Given is one part of a session that was already returned: a hash of its
// names, and the time of its message.
type Given struct {
	Key uint64 `json:"k"`
	At  int64  `json:"t,omitempty"`
}

// Keep says how much of a session file one Read gives.
type Keep int

// The choices. The zero value gives the least.
const (
	// ActionsOnly gives the tool calls and no entry.
	ActionsOnly Keep = iota
	// Everything also gives an Entry for what was asked, answered and changed.
	Everything
)

// Batch is what one Read found.
type Batch struct {
	// New are actions not returned before from this cursor, with their result
	// when it was read in the same call.
	New []Action
	// Updates are earlier actions that have ended.
	Updates []Action
	// Entries are in the order of the file. ActionsOnly gives none.
	Entries []Entry
	// Usages are calls of the model, ActionsOnly included. One whose ID was
	// given before replaces it.
	Usages []Usage
	Cursor Cursor
	// Unreadable counts lines, or parts of lines, that could not be read.
	Unreadable int
	// More says that the batch was full: read again from Cursor.
	More bool
}

// Readers gives a reader for every agent that is known. One that is not
// installed has no files and gives no error.
func Readers() []Reader {
	return []Reader{NewClaude(), NewCodex(), NewCopilot(), NewGemini(), NewOpencode()}
}

// Reader reads the session files of one agent.
type Reader interface {
	// Agent is the name in Action.Agent.
	Agent() string
	// Discover lists the session files under home changed at or after since.
	// The zero time lists all.
	Discover(ctx context.Context, home string, since time.Time) (Found, error)
	// Read reads what is new in one file, given as a File.Path. A file that
	// was replaced or became shorter is read from the start, with the same IDs.
	// When ctx ends, the batch holds what was read up to then, beside the error.
	Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error)
}
