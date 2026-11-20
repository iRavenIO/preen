package main

import "gitlab.com/koushamad/preen/core/startup"

// startupReasons holds one sentence for every reason that a startup row, a
// startup action or the root actions disable-daemon and enable-daemon can
// give. The command line prints these sentences; the list of keys is in
// serve/testdata/startup-reasons.txt, which the window reads too. A test makes
// sure that every Reason constant of package startup and of the new root
// actions has a sentence here.
var startupReasons = map[string]string{
	// The locks of a row.
	"apple":            "It belongs to macOS or to Apple, so Preen does not change it.",
	"preen":            "It belongs to Preen or runs Preen, so Preen does not change it.",
	"protected":        "It belongs to a security tool, a password manager or a VPN. Switching it off would weaken this Mac without a sign, so change it in that tool.",
	"this-session":     "It runs this session (Preen itself, or a program above it such as the app or the terminal), or Preen cannot tell whether it runs. Switching it off could end this session.",
	"loaded-elsewhere": "launchd loaded this label from another plist than the one listed, so Preen cannot tell what a change would do.",
	"link":             "The plist is a link, and Preen does not follow links.",
	"state-unknown":    "Preen could not read the state of this item, and it does not act on a guess.",
	"index-unsure":     "The list of installed apps is not complete, so Preen cannot tell whether an app owns this item.",
	"no-session":       "There is no login session for this user, so launchd has no place for this item.",
	"not-yours":        "The plist is not owned by you, so Preen does not move it.",
	"managed":          "An organisation manages this item, so Preen does not change it.",

	// The answers of an action.
	"changed":              "The item is not the one that was listed: it, its plist, its app or its state changed. Look again.",
	"not-offered":          "This action is not offered for this item.",
	"disable-failed":       "The switch was not written: launchd does not show the item as switched off.",
	"stop-failed":          "The program could not be stopped now.",
	"enable-failed":        "launchd did not take the change, so the item is not switched on.",
	"load-failed":          "The item is switched on from the next login, but it could not be loaded now.",
	"unverified":           "Preen could not read the state of launchd afterwards, so it is not known what changed.",
	"cancelled":            "The request was stopped before it finished.",
	"log-failed":           "The operations log could not be written, so nothing was done.",
	"trash-failed":         "The plist could not be moved to the Trash and is where it was.",
	"changed-during-trash": "What is in the Trash is not the plist that was listed, or the plist is still in its place. Look in your Trash.",
	"shape":                "This file is not the one kind of file Preen may move: a plist directly in your LaunchAgents folder.",

	// The new reasons of the root actions.
	"bad-label":        "The label is not one that launchctl may be given.",
	"not-root":         "The plist is not owned by root.",
	"writable":         "The plist can be written by users other than root.",
	"hard-links":       "The plist has more than one hard link.",
	"too-big":          "The plist is larger than Preen reads.",
	"program-unknown":  "Preen cannot tell what the daemon runs, so it cannot judge it.",
	"folder-not-safe":  "A folder on the way to the plist can be changed by someone other than root.",
	"program-not-safe": "The program is not the system's own: it, or its folder, is not owned by root or can be written by others. Preen cannot switch it on again.",

	// The reasons of a startup change through the administrator helper.
	"with-app":      "This item goes with its app. Uninstall the app to remove it.",
	"person-action": "You switch this item on and off for yourself, so the administrator helper does not do it.",
	"unreadable":    "The startup folders of the whole Mac could not be read again, so nothing was changed.",
	"not-loaded":    "The item is not loaded, so there is nothing to stop.",

	// The reasons the relay gives itself, before a Remove goes to the helper
	// (serve/rootstartup.go), and one of the root engine's that the window shows.
	"app-known":       "macOS still knows the app of this item for your account, so Preen does not remove it.",
	"app-unsure":      "Preen cannot tell whether macOS still knows the app of this item, so it does not remove it.",
	"program-present": "The program of this item is still there, so Remove is not offered: switch it off, or uninstall its app.",

	// The reasons of the older root actions that these two also give.
	"needs-root":         "This needs an administrator: run it with sudo.",
	"no-person":          "Preen cannot tell which user ran sudo.",
	"gone":               "There is no such file any more.",
	"wrong-name":         "The plist's file name is not the name the action needs.",
	"plist":              "The plist cannot be read or parsed.",
	"label":              "The Label in the plist is not its file name.",
	"not-file-or-folder": "The entry is not a plain file.",
	"run-error":          "launchctl could not be run.",
	"load-unknown":       "Preen cannot tell whether the daemon is loaded.",
}

// startupReason says a reason in a sentence. A reason without a sentence is
// shown as it is.
func startupReason(reason string) string {
	if s, ok := startupReasons[reason]; ok {
		return s
	}
	return reason
}

// startupResultSentence says the reason of a result in a sentence that fits
// the action and what was read from launchd afterwards. A reason that means
// the same for every action has its sentence in the table.
func startupResultSentence(res startup.Result) string {
	switch res.Reason {
	case startup.ReasonDisableFailed:
		s := startupReason(res.Reason)
		if st := readBackWords(res); st != "" {
			s += " The read afterwards showed: " + st + "."
		}
		return s
	case startup.ReasonStopFailed:
		switch res.Action {
		case startup.ActionOff:
			return "The program could not be stopped now. The item is off from the next login, but it still runs now."
		case startup.ActionRemove:
			return "The program could not be stopped, so the plist was not moved."
		}
	}
	return startupReason(res.Reason)
}

// readBackWords says the state read from launchd after an action, or "".
func readBackWords(res startup.Result) string {
	if res.Enabled == "" && res.Loaded == "" {
		return ""
	}
	enabled := map[string]string{startup.On: "switched on", startup.Off: "switched off"}[res.Enabled]
	if enabled == "" {
		enabled = "switch not known"
	}
	loaded := map[string]string{startup.Yes: "loaded", startup.No: "not loaded"}[res.Loaded]
	if loaded == "" {
		loaded = "load state not known"
	}
	return enabled + ", " + loaded
}
