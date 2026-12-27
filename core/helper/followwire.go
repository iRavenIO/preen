package helper

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// What the monitor tells of the processes that are followed.

const (
	opFollowReady = "follow_ready"
	opAgentEvents = "agent_events"

	followExec = "exec"
	followExit = "exit"
	followFile = "file"

	maxFollowArgs      = 64
	maxFollowArgsBytes = 4 << 10
	maxFollowBatch     = 1000
	maxFollowCount     = 1_000_000
)

// followEvent is one event, from the monitor and to the engine. The helper
// takes the versions and uniques out before it passes an event on, and sets
// Start and ParentStart from its own tree.
type followEvent struct {
	Kind         string   `json:"kind"`
	PID          int      `json:"pid"`
	Version      uint32   `json:"version,omitempty"`
	PPID         int      `json:"ppid,omitempty"`
	PVersion     uint32   `json:"pversion,omitempty"`
	Start        int64    `json:"start,omitempty"`
	ParentStart  int64    `json:"parent_start,omitempty"`
	Time         int64    `json:"time"`
	Path         string   `json:"path,omitempty"`
	Folder       string   `json:"folder,omitempty"`
	Args         []string `json:"args,omitempty"`
	ArgsCut      bool     `json:"args_cut,omitempty"`
	Unique       uint64   `json:"unique,omitempty"`
	ParentUnique uint64   `json:"parent_unique,omitempty"`
	// UID is the effective user of an exec, when the monitor says it.
	UID   *uint32 `json:"uid,omitempty"`
	Code  int     `json:"code,omitempty"`
	Op    string  `json:"op,omitempty"`
	To    string  `json:"to,omitempty"`
	Count int     `json:"count,omitempty"`
}

var followFields = map[string]struct{ required, optional []string }{
	followExec: {[]string{"kind", "pid", "version", "ppid", "pversion", "start", "time", "path", "args", "args_cut"},
		[]string{"folder", "unique", "parent_unique", "uid"}},
	followExit: {[]string{"kind", "pid", "version", "time", "code"}, nil},
	followFile: {[]string{"kind", "pid", "version", "time", "op", "path", "count"}, []string{"to"}},
}

func followPath(p string) bool {
	return len(p) <= maxMonitorPath && utf8.ValidString(p) && strings.IndexByte(p, 0) < 0 &&
		filepath.IsAbs(p) && filepath.Clean(p) == p
}

// decodeEvents checks the events of agent_events. A batch with one bad event is
// refused whole.
func decodeEvents(raw []byte, list []json.RawMessage) ([]followEvent, *Error) {
	// No key twice and no null, at any depth.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	// Four levels: the message, the events, one event and its args.
	if _, err := strictValue(dec, maxFilterDepth-4); err != nil {
		return nil, bad("a message has no key twice, no null and no deep nesting")
	}
	if len(list) > maxFollowBatch {
		return nil, bad("events holds at most %d", maxFollowBatch)
	}
	out := make([]followEvent, len(list))
	for i, m := range list {
		keys, err := topKeys(m)
		if err != nil {
			return nil, bad("%v", err)
		}
		e := &out[i]
		d := json.NewDecoder(bytes.NewReader(m))
		d.DisallowUnknownFields()
		if err := d.Decode(e); err != nil {
			return nil, bad("%v", err)
		}
		f, ok := followFields[e.Kind]
		if !ok {
			return nil, bad("kind is exec, exit or file")
		}
		for _, k := range keys {
			if !has(f.required, k) && !has(f.optional, k) {
				return nil, bad("the field %q does not belong to %s", k, e.Kind)
			}
		}
		for _, k := range f.required {
			if !has(keys, k) {
				return nil, bad("the field %q is missing", k)
			}
		}
		if e.PID <= 1 || e.PID > 1<<31-1 || e.Time <= 0 {
			return nil, bad("an event has a pid and a time")
		}
		switch e.Kind {
		case followExec:
			n := 0
			for _, a := range e.Args {
				if strings.IndexByte(a, 0) >= 0 {
					return nil, bad("an argument holds no NUL byte")
				}
				n += len(a)
			}
			if len(e.Args) > maxFollowArgs || n > maxFollowArgsBytes {
				return nil, bad("args holds at most %d arguments and %d bytes", maxFollowArgs, maxFollowArgsBytes)
			}
			if e.PPID < 0 || e.PPID > 1<<31-1 || e.Start <= 0 || !followPath(e.Path) || has(keys, "folder") && !followPath(e.Folder) {
				return nil, bad("an exec has a parent, a start and clean absolute paths")
			}
		case followExit:
			if e.Code < -1<<31 || e.Code > 1<<31-1 {
				return nil, bad("code is out of range")
			}
		case followFile:
			if e.Op != "create" && e.Op != "modify" && e.Op != "rename" && e.Op != "delete" {
				return nil, bad("op is create, modify, rename or delete")
			}
			if !followPath(e.Path) || has(keys, "to") != (e.Op == "rename") || has(keys, "to") && !followPath(e.To) {
				return nil, bad("a file has clean absolute paths, and to with rename")
			}
			if e.Count < 1 || e.Count > maxFollowCount {
				return nil, bad("count is 1 to %d", maxFollowCount)
			}
		}
	}
	return out, nil
}
