package catalogue

import (
	"errors"
	"fmt"
)

// ErrSource is wrapped by the load-time checks of an entry that names a
// source (see Entry.Source).
var ErrSource = errors.New("invalid source entry")

// Sources: code that finds the items of an entry whose rule a path pattern
// cannot state (an account type, a code signature, a property list that does
// not parse, a folder deep inside a package). Each source has one group and
// one entry, and the scanner knows how to read it.
const (
	SourceMailAttachments = "mail-attachments"
	SourceLanguageFiles   = "language-files"
	SourceBrokenPrefs     = "broken-preferences"
	SourcePhotosCaches    = "photos-caches"
	// The browser sources belong to the privacy module. Their items are
	// never-auto and name the owners of their own browser.
	SourceBrowserHistory = "browser-history"
	SourceBrowserCookies = "browser-cookies"
	// SourceRecentItems is the lists of recent items of the same module.
	SourceRecentItems = "recent-items"
	// SourcePlugins is the plug-ins in the folders of a Library: the person's,
	// or /Library for the entry of scope root.
	SourcePlugins     = "plug-ins"
	sourceMailOwner   = "com.apple.mail"
	sourcePhotosOwner = "com.apple.Photos"
)

// sourceRule is what a source entry must look like. Every source is Trash
// only, with no paths; only plug-ins may have scope root.
var sourceRules = map[string]struct {
	module string
	risk   Risk
	owners []string
}{
	SourceMailAttachments: {"cleanup", RiskReview, []string{sourceMailOwner}},
	SourceLanguageFiles:   {"cleanup", RiskReview, nil},
	SourceBrokenPrefs:     {"cleanup", RiskReview, nil},
	SourcePhotosCaches:    {"cleanup", RiskReview, []string{sourcePhotosOwner}},
	SourceBrowserHistory:  {"privacy", RiskNeverAuto, nil},
	SourceBrowserCookies:  {"privacy", RiskNeverAuto, nil},
	SourceRecentItems:     {"privacy", RiskNeverAuto, nil},
	SourcePlugins:         {"extensions", RiskNeverAuto, nil},
}

// IsSource reports whether name is a known source.
func IsSource(name string) bool { _, ok := sourceRules[name]; return ok }

// checkSource refuses a source entry that is not exactly what its source
// needs. A source widens nothing: the entry has the risk of its rule, goes to the Trash,
// cannot be deleted for good and is never preselected.
func checkSource(file string, r rawEntry, e *Entry) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrSource, file, e.ID, fmt.Sprintf(format, args...))
	}
	rule, ok := sourceRules[r.Source]
	if !ok {
		return fail("unknown source %q", r.Source)
	}
	switch {
	case len(r.Paths) > 0 || r.List != nil || r.FoundInRoots != nil:
		return fail("a source entry has no paths, list or found_in_roots")
	case r.Tool != "" || len(r.Args) > 0 || r.ValueFrom != "" || r.ValuePattern != "" || r.NeedsRunning:
		return fail("a source entry has no command")
	case r.Marker != "" || r.KeepNewest || len(r.Requires) > 0 || r.MinAgeDays != 0 || r.OutsideRoot != "":
		return fail("a source entry has no marker, requires, min_age_days, keep_newest or outside_root")
	case e.Scope == ScopeRoot && r.Source != SourcePlugins:
		return fail("only the plug-ins have a source entry of scope root")
	case r.Tie != "" || e.Scope != ScopeRoot && len(r.ExpectedOwners) > 0:
		return fail("a source entry of the person's scope has no tie and no owners")
	case r.Preselect != nil, r.CanDeletePermanently:
		return fail("a source entry is never preselected and never deleted for good")
	case e.Module != rule.module:
		return fail("source %q is in the %s module", r.Source, rule.module)
	case e.Group != r.Source:
		return fail("the group of source %q is %q, not %q", r.Source, r.Source, e.Group)
	case e.Risk != rule.risk:
		return fail("source %q is risk: %s", r.Source, rule.risk)
	case e.Remove != RemoveTrash:
		return fail("a source entry is remove: trash")
	case e.Kind != KindAny:
		return fail("a source entry sets no kind")
	}
	if len(e.Owners) != len(rule.owners) {
		return fail("owners must be %v", rule.owners)
	}
	for i, o := range rule.owners {
		if e.Owners[i] != o {
			return fail("owners must be %v", rule.owners)
		}
	}
	e.Source = r.Source
	e.NoPreselect = true
	return nil
}

// checkSources runs across the whole entry set: one entry per source, and no
// ordinary entry in the group of a source, so that a source group holds only
// what its code found.
func checkSources(entries []Entry) error {
	seen := map[string]string{}
	for _, e := range entries {
		if e.Source != "" {
			key := e.Source + "/" + string(e.Scope)
			if prev, dup := seen[key]; dup {
				return fmt.Errorf("%w: entries %q and %q both use source %q", ErrSource, prev, e.ID, e.Source)
			}
			seen[key] = e.ID
			continue
		}
		if IsSource(e.Group) {
			return fmt.Errorf("%w: entry %q is in group %q, which only its source may fill", ErrSource, e.ID, e.Group)
		}
	}
	return nil
}
