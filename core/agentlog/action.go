// Package agentlog reads what AI agents did on this Mac from their own session
// files. It only reads. Nothing the person wrote, nothing the model answered or
// thought, no file content and no command output goes into an Action. They go
// into an Entry, and only when the caller asks for Everything.
package agentlog

import (
	"time"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

// Kind is what sort of action it was.
type Kind string

// The kinds of action.
const (
	KindCommand     Kind = "command"
	KindFileRead    Kind = "file_read"
	KindFileChange  Kind = "file_change"
	KindWeb         Kind = "web"
	KindToolServer  Kind = "tool_server"
	KindHelperAgent Kind = "helper_agent"
	KindQuestion    Kind = "question"
	KindOther       Kind = "other"
)

// Result is how an action ended.
type Result string

// The results of an action.
const (
	ResultOpen    Result = "open"
	ResultDone    Result = "done"
	ResultFailed  Result = "failed"
	ResultRefused Result = "refused"
)

// Refuser is who refused an action. It is empty when the file does not say.
type Refuser string

// Who can refuse.
const (
	RefusedByPerson Refuser = "person"
	RefusedByRule   Refuser = "rule"
)

// Action is one tool call of an agent. Every string in it is free of control
// and bidi characters, and Project, Target and Detail are masked.
type Action struct {
	// ID is the same however often the file is read: agent, session and call.
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Version string `json:"version,omitempty"`
	Session string `json:"session"`
	// ParentSession is the session that started a helper agent.
	ParentSession string `json:"parent_session,omitempty"`
	Project       string `json:"project,omitempty"`
	Kind          Kind   `json:"kind"`
	Tool          string `json:"tool"`
	Target        string `json:"target,omitempty"`
	Detail        string `json:"detail,omitempty"`
	// Start and End are zero when the file has no time for them.
	Start  time.Time `json:"start,omitzero"`
	End    time.Time `json:"end,omitzero"`
	Result Result    `json:"result"`
	// RefusedBy is set only when the result is refused.
	RefusedBy Refuser `json:"refused_by,omitempty"`
	Masked    bool    `json:"masked,omitempty"`
	// Look says why the action needs a look. A result does not take it away.
	Look []look.Mark `json:"look,omitempty"`
	// Created are the paths that the agent's own log says the call made new,
	// masked. Empty means that the log says nothing, never that it did not.
	Created []string `json:"created,omitempty"`

	unjudged unjudged
}
