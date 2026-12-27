package scanner

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

// The plug-ins in the folders of /Library. Both engines list
// them by the same walk and the same check. Only the root engine can move one,
// so the rows of the person's engine say that the helper is needed. A plug-in
// there that the person owns goes the same way: the person's engine acts on
// nothing below /Library.

// Why a plug-in of /Library is never removed. The words go to the person.
const (
	BlockedWordsAppleName   = "It names itself as Apple's and its signature does not show whose it is."
	BlockedWordsAppleSigned = "It is signed by Apple, so Preen never removes it."
	blockedWordsWritable    = "A folder above it can be written by everybody."
	blockedWordsAccount     = "It belongs to another account."
	blockedWordsLink        = "It is reached through a link."
	blockedWordsProtected   = "macOS or Preen protects it."
	blockedWordsDevice      = "It is on another disk than its folder."
	blockedWordsName        = "Preen does not act on a name like this."
	blockedWordsUnread      = "Preen could not check it."
)

// pluginRefusal is what a row says when the check of a plug-in of /Library
// refuses it.
func pluginRefusal(v paths.RootVerdict) (code, words string) {
	switch v.Reason {
	case paths.RootReasonWritable:
		return BlockedNotAllowed, blockedWordsWritable
	case paths.RootReasonNotAllowed:
		return BlockedOwnerUnexpected, blockedWordsAccount
	case paths.RootReasonLink:
		return BlockedNotAllowed, blockedWordsLink
	case paths.RootReasonProtected, paths.RootReasonRestricted:
		return BlockedNotAllowed, blockedWordsProtected
	case paths.RootReasonOtherDevice:
		return BlockedNotAllowed, blockedWordsDevice
	case paths.RootReasonShape:
		return BlockedNotAllowed, blockedWordsName
	}
	return BlockedNotAllowed, blockedWordsUnread
}

// pluginOwner reads who owns a plug-in of /Library. A test replaces it.
var pluginOwner = func(st *unix.Stat_t) uint32 { return st.Uid }

// NeedsHelperPlugin is what a row of the person's scan says of a plug-in in
// /Library.
const NeedsHelperPlugin = "an administrator must remove this plug-in; switch on Preen's helper, then scan again"

// systemPlugins gives visit every plug-in folder of /Library. Its paths are the
// logical ones; resolved is where the folder lies on disk.
func (r *run) systemPlugins(e catalogue.Entry, visit func(f paths.PluginFolder, d *fsx.Dir, n, full, resolved string,
	id fsx.Identity, st unix.Stat_t) error) error {
	root, err := paths.SystemRoot()
	if err != nil {
		return nil // no system to read, as in a test with none
	}
	unread := filepath.Join(root, "Library")
	if root, err = filepath.EvalSymlinks(root); err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: unread, Reason: ReasonUnreadable})
		return nil
	}
	seen := 0
	for _, f := range paths.PluginFolders() {
		logical := filepath.Join("/Library", f.Folder)
		d, err := fsx.OpenRoot(filepath.Join(root, logical))
		if err != nil {
			switch {
			case errors.Is(err, fsx.ErrLink):
				r.addNote(RuleNote{RuleID: e.ID, Path: logical, Reason: ReasonLink})
			case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
			default:
				r.addNote(RuleNote{RuleID: e.ID, Path: logical, Reason: openReason(err)})
			}
			continue
		}
		give := func(n, full string, id fsx.Identity, st unix.Stat_t) error {
			return visit(f, d, n, full, filepath.Join(root, full), id, st)
		}
		// A link and another disk are rows too: nothing is hidden.
		done, err := r.pluginsIn(e, f, d, logical, &seen, give, give)
		d.Close()
		if done {
			return err
		}
	}
	return nil
}

func (r *run) scanSystemPluginsAsPerson(e catalogue.Entry, signer *Signing) error {
	checker, err := paths.NewRootChecker()
	if err != nil {
		if root, rerr := paths.SystemRoot(); rerr == nil {
			r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(root, "Library"), Reason: ReasonUnreadable})
		}
		return nil
	}
	uid := uint32(os.Getuid())
	others := map[uint32]int{}
	err = r.systemPlugins(e, func(f paths.PluginFolder, d *fsx.Dir, n, full, resolved string, id fsx.Identity, st unix.Stat_t) error {
		// The rule for other persons is the root engine's: counted, not shown.
		if owner := pluginOwner(&st); owner >= 500 && owner != uid {
			others[owner]++
			return nil
		}
		v := checker.CheckPlugin(full, uid)
		if v.Allowed && pluginOwner(&st) != 0 && pluginOwner(&st) != uid {
			v = paths.RootVerdict{Reason: paths.RootReasonNotAllowed}
		}
		it, ok, err := r.systemItem(e, f, d, n, full, resolved, id, st, signer, v)
		if !ok {
			return err
		}
		if it.Blocked == "" {
			it.Blocked, it.BlockedBy, it.NeedsHelper = BlockedNeedsAdmin, NeedsHelperPlugin, true
		}
		r.offerItem(it)
		return nil
	})
	for _, u := range slices.Sorted(maps.Keys(others)) {
		words := fmt.Sprintf("%d plug-ins of another user (user %d) are not shown", others[u], u)
		if others[u] == 1 {
			words = fmt.Sprintf("1 plug-in of another user (user %d) is not shown", u)
		}
		r.addNote(RuleNote{RuleID: e.ID, Reason: ReasonOtherUser, Detail: words})
	}
	return err
}

// systemItem is the row of a plug-in of /Library, blocked with its reason when
// it is never removed. v is what the check of its path said. A link and a
// plug-in on another disk are described by their name alone.
func (r *run) systemItem(e catalogue.Entry, f paths.PluginFolder, d *fsx.Dir, n, full, resolved string,
	id fsx.Identity, st unix.Stat_t, signer *Signing, v paths.RootVerdict) (Item, bool, error) {
	var it Item
	var facts codesig.Facts
	var serr error
	var rawID string
	ok := false
	if v.Reason != paths.RootReasonLink && v.Reason != paths.RootReasonOtherDevice && id.Type == unix.S_IFDIR {
		var err error
		var seen pluginRead
		it, seen, ok, err = r.pluginItem(e, f, d, n, full, resolved, id, st, signer)
		if err != nil || seen.apple {
			return Item{}, false, err
		}
		facts, serr, rawID = seen.facts, seen.err, seen.id
		if !ok && v.Allowed {
			// It could not be measured, or holds a protected name.
			v = paths.RootVerdict{Reason: seen.why}
		}
	}
	if !ok {
		it = Item{ID: newID(), Session: r.sess.id, Path: full, RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
			Risk: e.Risk, Remove: e.Remove, Identity: id, LastUsed: mtimeOf(st), Label: ShownText(n, maxPluginName), Kind: string(f.Kind)}
	}
	proven := serr == nil && facts.Valid && facts.Kind == codesig.DeveloperID
	switch {
	case !v.Allowed:
		it.Blocked, it.BlockedBy = pluginRefusal(v)
	case serr == nil && facts.Kind == codesig.Apple:
		it.Blocked, it.BlockedBy = BlockedNotAllowed, BlockedWordsAppleSigned
	case strings.HasPrefix(strings.ToLower(rawID), "com.apple.") && !proven:
		it.Blocked, it.BlockedBy = BlockedNotAllowed, BlockedWordsAppleName
	}
	return it, true, nil
}

// scanPlugins is the root engine's scan of the plug-ins.
func (r *rootRun) scanPlugins(e catalogue.Entry) error {
	signer := &Signing{Set: r.sc.Signer}
	return r.run.systemPlugins(e, func(f paths.PluginFolder, d *fsx.Dir, n, full, resolved string, id fsx.Identity, st unix.Stat_t) error {
		uid := st.Uid
		if r.sc.OwnerOf != nil {
			uid = r.sc.OwnerOf(&st)
		}
		if r.sc.OtherPerson != nil && r.sc.OtherPerson(uid) {
			if r.others == nil {
				r.others = map[uint32]int{}
			}
			r.others[uid]++
			return nil
		}
		// A row carries its path to the person's engine, which takes plain text
		// only. The person's own scan shows such a plug-in.
		if strings.ContainsFunc(n, unicode.IsControl) || !utf8.ValidString(n) {
			r.note(e, full, ReasonProtected, blockedWordsName)
			return nil
		}
		v := r.checker.CheckPlugin(full, r.sc.PluginOwner)
		if v.Allowed && uid != 0 && uid != r.sc.PluginOwner {
			v = paths.RootVerdict{Reason: paths.RootReasonNotAllowed}
		}
		it, ok, err := r.run.systemItem(e, f, d, n, full, resolved, id, st, signer, v)
		if !ok {
			return err
		}
		r.run.offerItem(it)
		return nil
	})
}
