// Package look says which actions of an agent need a look by the person. It
// only marks. It runs nothing, opens nothing and blocks nothing.
package look

import (
	"slices"
	"strings"
)

// The rules. The ids are stored, so they do not change.
const (
	SecretRead       = "secret-read"
	SecretSent       = "secret-sent"
	FileSent         = "file-sent"
	RunDownload      = "run-download"
	BigDelete        = "big-delete"
	WorkDropped      = "work-dropped"
	HistoryRewritten = "history-rewritten"
	Admin            = "admin"
	SecurityOff      = "security-off"
	OwnRules         = "own-rules"
	StartsItself     = "starts-itself"
	NoQuestions      = "no-questions"
	HiddenCode       = "hidden-code"
	Unclear          = "unclear"
)

// The limits of one action.
const (
	MaxMarks = 8
	// maxText is the longest command that is taken apart.
	maxText  = 64 << 10
	maxWords = 16384
	maxDepth = 6
	maxVars  = 16
)

// Mark says why one action needs a look. Why is one sentence made of fixed
// words only, so that no secret and no control character of the input can
// reach it.
type Mark struct {
	Rule string `json:"rule"`
	High bool   `json:"high,omitempty"`
	Why  string `json:"why"`
}

// Input is one action, as it was before its text was cut or masked.
type Input struct {
	Agent, Kind, Tool string
	// Text is the whole command, or the path or address.
	Text string
	// Project is the folder the agent worked in, Home that of the person.
	Project, Home string
	// Dir is the folder a command runs in, when it is not the project.
	Dir string
	// Words are the words of the data file; nil means those of the code.
	Words *Words
}

// Judge gives the marks of one action, the high ones first.
func Judge(in Input) []Mark {
	j := &judge{agent: strings.ToLower(in.Agent), home: clean(in.Home), project: clean(in.Project), w: in.Words}
	if j.w == nil {
		j.w = floor
	}
	switch in.Kind {
	case "command":
		j.command(in.Text, j.resolve(in.Dir, j.project))
	case "file_read":
		// A search for names opens no file.
		switch strings.ToLower(in.Tool) {
		case "glob", "list", "list_directory":
		default:
			j.read(j.resolve(in.Text, j.project))
		}
	case "file_change":
		j.write(j.resolve(in.Text, j.project))
	}
	return j.result()
}

type judge struct {
	agent, home, project string
	// marks are those of the code, data those of the rules of the data file.
	marks, data []Mark
	words       int
	w           *Words
}

// mark notes what a built-in or a data rule saw. id names the one rule, as the
// data file does to silence it; only a caution can be silenced.
func (j *judge) mark(id, rule string, high bool, why string) {
	if !high && j.w.off[id] {
		return
	}
	j.marks = Add(j.marks, Mark{Rule: rule, High: high, Why: why})
}

// Add puts marks into a list that holds one mark for each rule, the high one
// when both are there.
func Add(list []Mark, more ...Mark) []Mark {
	for _, m := range more {
		i := slices.IndexFunc(list, func(o Mark) bool { return o.Rule == m.Rule })
		switch {
		case i < 0:
			list = append(list, m)
		case m.High && !list[i].High:
			list[i] = m
		}
	}
	return list
}

// result drops the weaker of two marks that say the same, and cuts the list.
// The marks of the code stand before those of the data of the same level, so
// that the cut never drops a high mark of the code for one of the data.
func (j *judge) result() []Mark {
	has := func(rule string) bool {
		return slices.ContainsFunc(j.marks, func(m Mark) bool { return m.Rule == rule })
	}
	sent, hidden := has(SecretSent), has(HiddenCode)
	out := slices.DeleteFunc(Add(j.marks, j.data...), func(m Mark) bool {
		return sent && (m.Rule == SecretRead || m.Rule == FileSent) || hidden && m.Rule == RunDownload
	})
	slices.SortStableFunc(out, func(a, b Mark) int {
		switch {
		case a.High == b.High:
			return 0
		case a.High:
			return -1
		}
		return 1
	})
	if len(out) == 0 {
		return nil
	}
	return out[:min(len(out), MaxMarks)]
}
