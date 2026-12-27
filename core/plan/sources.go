package plan

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// The cleanup sources. An item of one of them is allowed by
// the path function of its own group in package paths and by a second look at
// what made it fit: the account type, the property list, the signature. No
// other item reaches these functions, and these items reach no other check of
// the general path rule.

// Rule ids of the cleanup sources (see core/catalogue/source.go).
const (
	RuleMailAttachments = "cleanup.mail-attachments"
	RuleLanguageFiles   = "cleanup.language-files"
	RuleBrokenPrefs     = "cleanup.broken-preferences"
	RulePhotosCaches    = "cleanup.photos-caches"
)

// sourceOfRule maps the rule id of a source item to its source.
var sourceOfRule = map[string]string{
	RuleMailAttachments: catalogue.SourceMailAttachments,
	RuleLanguageFiles:   catalogue.SourceLanguageFiles,
	RuleBrokenPrefs:     catalogue.SourceBrokenPrefs,
	RulePhotosCaches:    catalogue.SourcePhotosCaches,
}

// IsSource reports whether an item claims to come from a cleanup source.
func IsSource(it scanner.Item) bool { _, ok := sourceOfRule[it.RuleID]; return ok }

// SourceVerdict is the path rule of a source item: the allowance of its own
// group. An item that is not a source item gets a refusal. The executor asks
// the same.
func SourceVerdict(it scanner.Item) paths.Verdict {
	src, ok := sourceOfRule[it.RuleID]
	if !ok || it.Module != "cleanup" || it.Group != src {
		return paths.Verdict{Reason: paths.ReasonUnresolvable}
	}
	return scanner.SourceVerdict(src, it.Path)
}

// sourceRefusal refuses an item that a cleanup source listed and kept (the
// scan marks it, the plan asks again because a mark is for display), and an
// item that claims to be a source item without being one.
func sourceRefusal(it scanner.Item) (Reason, string) {
	switch it.Blocked {
	case scanner.BlockedServerCopy, scanner.BlockedKept, scanner.BlockedPathRule, scanner.BlockedOldLibrary:
		return ReasonBlocked, it.Blocked + ": " + it.BlockedBy
	}
	if src, ok := sourceOfRule[it.RuleID]; ok {
		switch {
		case it.Module != "cleanup" || it.Group != src:
			return ReasonPolicy, "a cleanup source item must be in the cleanup module and the group of its source"
		case it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskReview:
			return ReasonPolicy, "a cleanup source item is review and goes to the Trash"
		case it.Part != "" || it.AppKey != "":
			return ReasonPolicy, "a cleanup source item is not a part of an app"
		}
		return "", ""
	}
	// An item of any other rule may not be in a group of a source.
	if _, ok := sourceOfRule["cleanup."+it.Group]; ok {
		return ReasonPolicy, "the group " + it.Group + " is only for its own source"
	}
	return "", ""
}

// resolvedForm turns a path below the plain home into the same path below the
// resolved home.
func resolvedForm(h Homes, path string) string {
	if rest, ok := strings.CutPrefix(path, h.Plain+"/"); ok {
		return h.Resolved + "/" + rest
	}
	return path
}

// sourceChecks are the checks of a source item, in place of the general path
// check: the allowance of its group, then a second look at its content.
func (p *Planner) sourceChecks(it scanner.Item, st *makeState) (Reason, string) {
	v := SourceVerdict(it)
	switch {
	case v.Allowed:
	case v.Reason == paths.ReasonNotYours:
		return ReasonNeedsAdmin, "needs an administrator: the app is not yours"
	default:
		return ReasonProtected, fmt.Sprintf("%s (%s)", v.Reason, v.Protected)
	}
	h, err := st.homeForms()
	if err != nil {
		return ReasonProtected, "home folder: " + err.Error()
	}
	switch it.RuleID {
	case RuleMailAttachments:
		if !scanner.MailAccountOnServer(h.Resolved, resolvedForm(h, it.Path)) {
			return ReasonBlocked, scanner.BlockedServerCopy + ": " + scanner.TextServerCopy
		}
	case RulePhotosCaches:
		if scanner.PhotosBusy(it.Path) {
			return ReasonOwnerRunning, scanner.TextPhotosBusy
		}
	case RuleBrokenPrefs:
		if strings.HasPrefix(strings.ToLower(filepath.Base(it.Path)), "com.apple.") {
			return ReasonPolicy, "an Apple preference file is never removed here"
		}
		if broken, ok := scanner.PlistBroken(resolvedForm(h, it.Path)); !ok || !broken {
			return ReasonPolicy, "the file is not broken now"
		}
	case RuleLanguageFiles:
		app := filepath.Dir(filepath.Dir(filepath.Dir(it.Path)))
		if why := scanner.AppKeepsItsSignature(app); why != "" {
			return ReasonBlocked, scanner.BlockedKept + ": " + why
		}
	}
	return "", ""
}
