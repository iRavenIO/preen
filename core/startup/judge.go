package startup

import (
	"path/filepath"

	"gitlab.com/koushamad/preen/core/apps"
)

// This file exports, for the root engine, the pure rules the list uses to tie
// a launch daemon to an app and to lock it. Nothing here asks launchctl, writes
// a file or runs a program. The one thing read from the machine is whether a
// program with spaces in its path exists, as the list reads it.

// AppIndex is what the app tie needs of the list of installed apps. The index
// of package apps is one.
type AppIndex = appView

// ParseDaemonKeys parses the bytes of a launch daemon's plist into the named
// keys, as the list does: an interpreter's script is kept, and the arguments of
// any other program are dropped.
func ParseDaemonKeys(data []byte, where string) (apps.LaunchKeys, error) {
	return apps.ParseLaunchKeysFound(data, where, isInterpreter, programFound)
}

// ParseDisabledOverrides reads the text of the read form of the overrides of a
// domain: label to true for disabled. ok is false when the text is not in a
// shape that is read.
func ParseDisabledOverrides(text string) (overrides map[string]bool, ok bool) {
	return parseDisabled(text)
}

// JudgeProgram says which path a daemon is judged by, and why it cannot be
// judged when it cannot: the one rule the list and the change both use. The
// program and script are the row's, hidden is whether the plist's program was
// left out of the list.
func JudgeProgram(program, script string, hidden bool) (judged, why string) {
	return judgedProgram(Row{Program: program, Script: script, ProgramHidden: hidden})
}

// IsInterpreter says whether the program is one of the fixed interpreters, whose
// first absolute argument is the script they run.
func IsInterpreter(program string) bool { return isInterpreter(program) }

// SystemProgram says whether the path lies in the places that are macOS:
// /System, /usr (but not /usr/local), /bin, /sbin and /Library/Apple.
func SystemProgram(path string) bool { return systemProgram(path) }

// DaemonFacts are everything the tie and the locks of one launch daemon are
// judged from.
type DaemonFacts struct {
	// Label is the plist's Label, which is also its file name without .plist.
	Label string
	// Keys are the named keys of the plist.
	Keys apps.LaunchKeys
	// Index is the list of installed apps.
	Index AppIndex
	// Protected says whether an id is of the protected-apps catalogue.
	Protected func(id string) bool
	// SelfExe is the path of the running engine's own executable, "" when
	// it is not known.
	SelfExe string
}

// DaemonJudgement is what the rules say of one launch daemon.
type DaemonJudgement struct {
	// App, AppName, AppPath, Match and Apps are the app tie of design 3.3.
	App     string
	AppName string
	AppPath string
	Match   string
	Apps    []string
	// Program and Script are what the daemon runs, as the list shows them.
	Program string
	Script  string
	// Judged is the path the daemon is judged by: the script of an interpreter,
	// else the program. ProgramWhy is not empty when what the daemon runs cannot
	// be judged, and says why.
	Judged string
	// JudgedAsWritten is the same path as the plist names it, before a link was
	// followed. A switch on trusts the way to the program, so it walks this one.
	JudgedAsWritten string
	ProgramWhy      string
	// Locks are the locks that hold among apple, preen, protected and
	// index-unsure, in the order of the table of the design.
	Locks []string
	// Complete says whether the list of installed apps was complete after the
	// judgement, which can make lookups of its own.
	Complete bool
}

// JudgeDaemon ties a launch daemon to an app by the exact rules of design 3.3
// and works out the locks of design section 6 that depend on the plist and on
// the list of apps alone. The locks that depend on launchd's state (the
// session, whether it runs, whether it is loaded from another plist, whether
// its state is known) are not part of it.
func JudgeDaemon(f DaemonFacts) DaemonJudgement {
	name := f.Label + ".plist"
	it := plistItem{
		Source: srcDaemons, Folder: "/Library/LaunchDaemons", Name: name,
		Path: "/Library/LaunchDaemons/" + name, Parsed: true, Keys: f.Keys,
	}
	in := input{
		Items:     []plistItem{it},
		LD:        launchdData{GUIState: "unknown", Disabled: map[string]map[string]bool{}, Svc: map[string]svcAnswer{}},
		Index:     f.Index,
		Protected: f.Protected,
		// The state of the program does not enter any of the locks returned
		// here, so it is not looked up.
		ProgramState: func(string) string { return Unknown },
		Resolve:      programResolve,
		Self:         selfInfo{Exe: f.SelfExe},
		PreenID:      apps.PreenID,
	}
	return judgementOf(buildRows(in), f.Index.Complete())
}

// judgementOf makes the judgement of the rows one daemon gave. Anything but
// exactly one row is not believed: the judgement is then marked incomplete, so
// that the caller refuses.
func judgementOf(rows []Row, complete bool) DaemonJudgement {
	out := DaemonJudgement{Complete: complete}
	if len(rows) != 1 {
		out.Complete = false
		return out
	}
	r := rows[0]
	out.App, out.AppName, out.AppPath, out.Match, out.Apps = r.App, r.AppName, r.AppPath, r.Match, r.Apps
	out.Program, out.Script = r.Program, r.Script
	for _, l := range r.Locks {
		switch l {
		case ReasonApple, ReasonPreen, ReasonProtected, ReasonIndexUnsure:
			out.Locks = append(out.Locks, l)
		}
	}
	out.Judged, out.ProgramWhy = judgedProgram(r)
	if isInterpreter(r.Program) {
		out.JudgedAsWritten = r.ScriptAsWritten
	} else {
		out.JudgedAsWritten = r.ProgramAsWritten
	}
	return out
}

// judgedProgram says which path the daemon is judged by: the script when the
// program is an interpreter, else the program. When that path cannot be judged
// it also says why, in a sentence: the plist names no program, hides it, names
// it by something other than an absolute path, runs an interpreter with no
// script that can be found, or the program cannot be looked up.
func judgedProgram(r Row) (judged, why string) {
	switch {
	case r.ProgramHidden:
		return "", "its program is not one that can be shown, so it cannot be judged"
	case r.Program == "":
		return "", "the plist names no program"
	case !filepath.IsAbs(r.Program):
		return "", "its program is not named by an absolute path"
	case isInterpreter(r.Program):
		switch {
		case r.Script == "":
			return "", "it runs " + r.Program + " with no script that can be named, so what it runs cannot be judged"
		case programStateOf(r.Script) != ProgramPresent:
			return r.Script, "it runs " + r.Program + " with a script that cannot be found, so what it runs cannot be judged"
		}
		return r.Script, ""
	}
	if programStateOf(r.Program) == Unknown {
		return r.Program, "whether its program is there cannot be told"
	}
	return r.Program, ""
}

// WalkAncestors lists the processes above start, nearest first, up to and
// including pid 1, from a function that gives the parent of a process. ok is
// false when the chain could not be read in full.
func WalkAncestors(start int, parent func(pid int) (int, error)) (chain []int, ok bool) {
	return walkAncestors(start, parent)
}

// ParseDaemonRun reads the text of the print of one service of the system
// domain and says whether it runs: yes with its pid, no, or unknown when the
// text does not say. ok is false when the text is not the service's block.
func ParseDaemonRun(text, label string) (pid int, running string, ok bool) {
	info, ok := parseService(text, domainSystem, label)
	switch {
	case !ok:
		return 0, Unknown, false
	case info.HasPID:
		return info.PID, Yes, true
	case info.State != "" && info.State != "running":
		return 0, No, true
	}
	return 0, Unknown, true
}
