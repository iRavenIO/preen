package perms

import (
	"context"
	"fmt"

	"gitlab.com/koushamad/preen/core/paths"
)

// Names of the sources of a snapshot.
const (
	SourcePersonTCC        = "tcc-person"
	SourceSystemTCC        = "tcc-system"
	SourceLocation         = "location"
	SourceNotifications    = "notifications"
	SourceSystemExtensions = "system-extensions"
	SourceVPN              = "vpn"
	SourceProfiles         = "profiles"
	SourceStartup          = "startup"
)

// Source says what became of one source.
type Source struct {
	Name  string
	State string // StateOK or StateUnknown
	// Reason and Detail say why a source is unknown, in a fixed sentence.
	Reason string
	Detail string
	// Version is the layout version of a privacy database, 0 for the others.
	Version int64
	// Place says where the person's privacy database was read: legacy or
	// container. It is empty for every other source.
	Place string
	// MayBeBehind is true when changes of the last minutes may be missing.
	MayBeBehind bool
	// Skipped counts entries that were left out because they have no usable id
	// or value.
	Skipped int
	// Note is a fixed sentence about the source, empty when there is none.
	Note string
}

func unknownSource(name, reason string) Source {
	return Source{Name: name, State: StateUnknown, Reason: reason, Detail: ReasonText(reason)}
}

func okSource(name string) Source { return Source{Name: name, State: StateOK} }

// Source gives the state of a privacy database reading.
func (r TCCResult) Source() Source {
	name := SourcePersonTCC
	if r.Which == SystemDB {
		name = SourceSystemTCC
	}
	s := Source{Name: name, State: r.State, Reason: r.Reason, Detail: r.Detail, Version: r.Version,
		Place: r.Place, MayBeBehind: r.MayBeBehind, Skipped: r.Skipped}
	if r.State == StateOK && r.MayBeBehind {
		s.Note = "The list may be a few minutes behind"
	}
	return s
}

// ListedApp is one app of a list that names apps by bundle id.
type ListedApp struct {
	BundleID string
	// State is allowed, denied or unknown for Location Services, and
	// has-settings for the other lists.
	State string
	// Detail is a fixed word: the category of a system extension, empty for
	// the others.
	Detail string
}

// ListResult is what a list gave.
type ListResult struct {
	Source Source
	Apps   []ListedApp
}

// States of an entry that is not a privacy decision.
const (
	StateHasSettings = "has-settings"
)

func skipNote(n int) string {
	if n == 0 {
		return ""
	}
	if n == 1 {
		return "1 entry has no app id and is not listed"
	}
	return fmt.Sprintf("%d entries have no app id and are not listed", n)
}

func parseFail(name string, fail int) Source {
	if fail == parseTooMany {
		return unknownSource(name, ReasonTooLarge)
	}
	return unknownSource(name, ReasonMalformed)
}

// ReadLocation reads the list of Location Services apps, /var/db/locationd/
// clients.plist, read only. An entry counts only with a string BundleId; its
// state is allowed or denied only with a boolean Authorized, else unknown.
func ReadLocation(ctx context.Context) ListResult {
	if err := ctx.Err(); err != nil {
		return ListResult{Source: unknownSource(SourceLocation, ReasonCancelled)}
	}
	p, err := paths.SystemPath("/var/db/locationd/clients.plist")
	if err != nil {
		return ListResult{Source: unknownSource(SourceLocation, ReasonNoHome)}
	}
	data, reason := readFile(p, fileSystem)
	if reason != "" {
		return ListResult{Source: unknownSource(SourceLocation, reason)}
	}
	entries, skipped, fail := parseEntries(data, listLocation)
	if fail != 0 {
		return ListResult{Source: parseFail(SourceLocation, fail)}
	}
	res := ListResult{Source: okSource(SourceLocation)}
	res.Source.Skipped = skipped
	res.Source.Note = skipNote(skipped)
	for _, e := range entries {
		st := AuthUnknown
		switch e.Auth {
		case 1:
			st = AuthAllowed
		case 0:
			st = AuthDenied
		}
		res.Apps = append(res.Apps, ListedApp{BundleID: e.ID, State: st})
	}
	return res
}

// ReadNotifications reads the notification settings of this person,
// ~/Library/Preferences/com.apple.ncprefs.plist, read only. An app counts only
// as an entry of the array "apps" with a string "bundle-id"; its state is only
// "has settings".
func ReadNotifications(ctx context.Context) ListResult {
	if err := ctx.Err(); err != nil {
		return ListResult{Source: unknownSource(SourceNotifications, ReasonCancelled)}
	}
	// From macOS 27 the file is no longer where the settings live; reading it
	// would show old settings as if they were current.
	if macOSMajor() >= firstContainerMajor {
		return ListResult{Source: unknownSource(SourceNotifications, ReasonMoved)}
	}
	p, err := paths.Expand("~/Library/Preferences/com.apple.ncprefs.plist")
	if err != nil {
		return ListResult{Source: unknownSource(SourceNotifications, ReasonNoHome)}
	}
	data, reason := readFile(p, filePerson)
	if reason != "" {
		return ListResult{Source: unknownSource(SourceNotifications, reason)}
	}
	entries, skipped, fail := parseEntries(data, listNotifications)
	if fail != 0 {
		return ListResult{Source: parseFail(SourceNotifications, fail)}
	}
	res := ListResult{Source: okSource(SourceNotifications)}
	res.Source.Skipped = skipped
	res.Source.Note = skipNote(skipped)
	for _, e := range entries {
		res.Apps = append(res.Apps, ListedApp{BundleID: e.ID, State: StateHasSettings})
	}
	return res
}

// runList runs one command and gives its text, or the reason it cannot be
// trusted.
func runList(ctx context.Context, name string, id cmdID) (string, Source, bool) {
	if err := ctx.Err(); err != nil {
		return "", unknownSource(name, ReasonCancelled), false
	}
	out, err := runSystem(ctx, id)
	if err != nil {
		return "", unknownSource(name, ReasonNoProgram), false
	}
	if out.Bad || out.Exit != 0 {
		return "", unknownSource(name, ReasonRunFailed), false
	}
	return out.Stdout, okSource(name), true
}

// ReadSystemExtensions lists the system extensions with "systemextensionsctl
// list". The text is parsed strictly; any other shape is unknown.
func ReadSystemExtensions(ctx context.Context) ListResult {
	text, src, ok := runList(ctx, SourceSystemExtensions, cmdSystemExtensions)
	if !ok {
		return ListResult{Source: src}
	}
	list, ok := parseSystemExtensions(text)
	if !ok {
		return ListResult{Source: unknownSource(SourceSystemExtensions, ReasonMalformed)}
	}
	res := ListResult{Source: src}
	for _, e := range list {
		res.Apps = append(res.Apps, ListedApp{BundleID: e.BundleID, State: StateHasSettings, Detail: e.Category})
	}
	return res
}

// ReadVPN lists the VPN configurations and network extensions with "scutil
// --nc list". The text is parsed strictly; any other shape is unknown.
func ReadVPN(ctx context.Context) ListResult {
	text, src, ok := runList(ctx, SourceVPN, cmdVPN)
	if !ok {
		return ListResult{Source: src}
	}
	ids, skipped, ok := parseVPN(text)
	if !ok {
		return ListResult{Source: unknownSource(SourceVPN, ReasonMalformed)}
	}
	res := ListResult{Source: src}
	res.Source.Skipped = skipped
	for _, id := range ids {
		res.Apps = append(res.Apps, ListedApp{BundleID: id, State: StateHasSettings})
	}
	return res
}

// ProfilesResult is what "profiles list" gave: a count for a note.
type ProfilesResult struct {
	Source Source
	// Count is how many configuration profiles are installed for this person.
	Count int
}

// ReadProfiles asks "profiles list" for the note only. A profile names
// payloads, not bundle ids, so none is tied to an app and none is kept.
func ReadProfiles(ctx context.Context) ProfilesResult {
	text, src, ok := runList(ctx, SourceProfiles, cmdProfiles)
	if !ok {
		return ProfilesResult{Source: src}
	}
	n, ok := parseProfiles(text)
	if !ok {
		return ProfilesResult{Source: unknownSource(SourceProfiles, ReasonMalformed)}
	}
	res := ProfilesResult{Source: src, Count: n}
	switch {
	case n == 1:
		res.Source.Note = "1 configuration profile is installed; profiles are not tied to apps"
	case n > 1:
		res.Source.Note = fmt.Sprintf("%d configuration profiles are installed; profiles are not tied to apps", n)
	}
	return res
}
