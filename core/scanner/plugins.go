package scanner

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

// The plug-ins in the folders of the person's Library. Only the Info.plist and the signature of a plug-in are read.

// ExtensionsModule is the id of the module of the plug-ins. It is in no
// Overview and no figure.
const ExtensionsModule = "extensions"

// Words of the developer of a plug-in that has no name to show.
const (
	TextNotSigned    = "Not signed"
	TextBadSignature = "Signature is not valid"
	TextNoSignature  = "Signature could not be checked"
)

const (
	// maxPlugins is how many plug-ins one scan looks at.
	maxPlugins = 512
	// The names come from files of strangers, so they are cut.
	maxPluginName    = 200
	maxPluginID      = 255
	maxPluginVersion = 64
)

// Signing reads the signatures of bundles. Set replaces the real reader. A
// checker whose budget is spent is replaced by a new one. The list of the
// extensions of apps reads them the same way.
type Signing struct {
	Set BundleSigner
	own *codesig.Checker
}

// Bundle gives the signature of the bundle at path.
func (p *Signing) Bundle(path string) (codesig.Facts, error) {
	if p.Set != nil {
		return p.Set.Bundle(path)
	}
	if p.own == nil {
		p.own = codesig.New()
	}
	f, err := p.own.Bundle(path)
	if errors.Is(err, codesig.ErrBudget) {
		p.own = codesig.New()
		f, err = p.own.Bundle(path)
	}
	return f, err
}

// IsApples says whether a bundle is Apple's own, which no list shows. Apple's
// name alone proves nothing: it takes a signature of the system, or the one of
// the App Store, which Apple's own apps from there carry.
func IsApples(id string, f codesig.Facts, err error) bool {
	return err == nil && (f.Kind == codesig.Apple || f.Kind == codesig.AppStore && f.Valid) &&
		strings.HasPrefix(strings.ToLower(id), "com.apple.")
}

func (r *run) scanPlugins(e catalogue.Entry) error {
	signer := &Signing{Set: r.sc.Signer}
	seen := 0
	for _, f := range paths.PluginFolders() {
		rel := filepath.Join("Library", f.Folder)
		d := r.browserDir(e, rel)
		if d == nil {
			continue
		}
		done, err := func() (bool, error) {
			defer d.Close()
			dir := filepath.Join(r.plainHome, rel)
			return r.pluginsIn(e, f, d, dir, &seen, nil, func(n, full string, id fsx.Identity, st unix.Stat_t) error {
				verdict := paths.CheckPlugin(full, r.plainHome)
				if !verdict.Allowed && verdict.Reason != paths.ReasonNotYours {
					r.addNote(RuleNote{RuleID: e.ID, Path: dir, Reason: ReasonProtected,
						Detail: "not listed: " + ShownText(n, maxPluginName)})
					return nil
				}
				it, _, ok, err := r.pluginItem(e, f, d, n, full, filepath.Join(r.resolvedHome, rel, n), id, st, signer)
				if !ok {
					return err
				}
				if !verdict.Allowed {
					it.Blocked, it.BlockedBy = BlockedNeedsAdmin, "needs an administrator: the plug-in is not yours"
				}
				r.offerItem(it)
				return nil
			})
		}()
		// The limit of the person's Library ends this walk only: /Library has
		// its own.
		if done && err != nil {
			return err
		}
		if done {
			break
		}
	}
	return r.scanSystemPluginsAsPerson(e, signer)
}

// pluginsIn gives visit every real folder of d that has the name of a plug-in.
// A link or a folder on another disk goes to odd, or becomes a note when odd is
// nil. It reports true when the walk is to end.
func (r *run) pluginsIn(e catalogue.Entry, f paths.PluginFolder, d *fsx.Dir, dir string, seen *int,
	odd, visit func(n, full string, id fsx.Identity, st unix.Stat_t) error) (bool, error) {
	folder, err := d.Identity()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: dir, Reason: ReasonUnreadable})
		return false, nil
	}
	names, err := d.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: dir, Reason: openReason(err)})
		return false, nil
	}
	slices.Sort(names)
	for _, n := range names {
		if err := r.ctx.Err(); err != nil {
			return true, err
		}
		if !f.Holds(n) {
			continue
		}
		full := filepath.Join(dir, n)
		id, st, err := d.Lstat(n)
		take := visit
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue // gone since the listing
		case err != nil:
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
			continue
		case odd != nil && (id.Type == unix.S_IFLNK || id.Type == unix.S_IFDIR && id.Dev != folder.Dev):
			take = odd
		case id.Type == unix.S_IFLNK:
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonLink})
			continue
		case id.Type != unix.S_IFDIR:
			continue // a plain file is not a plug-in
		case id.Dev != folder.Dev:
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonOtherDevice})
			continue
		}
		if *seen == maxPlugins {
			r.addNote(RuleNote{RuleID: e.ID, Path: dir, Reason: ReasonWalkCap,
				Detail: "only the first " + strconv.Itoa(maxPlugins) + " plug-ins were looked at"})
			return true, nil
		}
		*seen++
		if err := take(n, full, id, st); err != nil {
			return true, err
		}
	}
	return false, nil
}

// pluginRead is what pluginItem learned of a plug-in: its identifier and
// signature, and why there is no row.
type pluginRead struct {
	id    string
	facts codesig.Facts
	err   error
	apple bool
	why   paths.RootReason
}

// pluginItem measures and describes one plug-in. It reports false for one that
// is not listed: unreadable, holding a protected name, or Apple's.
func (r *run) pluginItem(e catalogue.Entry, f paths.PluginFolder, d *fsx.Dir, n, full, resolved string,
	id fsx.Identity, st unix.Stat_t, signer *Signing) (Item, pluginRead, bool, error) {
	use, err := d.Measure(r.ctx, n, paths.ProtectedName)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return Item{}, pluginRead{}, false, cerr
		}
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonUnreadable})
		return Item{}, pluginRead{why: paths.RootReasonUnresolved}, false, nil
	}
	if use.Refused {
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonProtected})
		return Item{}, pluginRead{why: paths.RootReasonProtected}, false, nil
	}
	info := ReadBundleInfo(d, n)
	facts, serr := signer.Bundle(resolved)
	if IsApples(info.ID, facts, serr) {
		return Item{}, pluginRead{apple: true}, false, nil
	}
	it := Item{
		ID: newID(), Session: r.sess.id, Path: full,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: use.Partial,
		Identity: id, LastUsed: use.Newest,
		Label:      ShownText(info.Name, maxPluginName),
		Version:    ShownText(info.Version, maxPluginVersion),
		Identifier: ShownText(info.ID, maxPluginID),
		Developer:  DeveloperText(facts, serr),
	}
	it.Kind = string(f.Kind)
	if it.Label == "" {
		it.Label = ShownText(n, maxPluginName)
	}
	if m := mtimeOf(st); m.After(it.LastUsed) {
		it.LastUsed = m
	}
	return it, pluginRead{id: info.ID, facts: facts, err: serr}, true, nil
}

// BundleInfo is what the Info.plist of a bundle says of itself.
type BundleInfo struct{ ID, Name, Version string }

// ReadBundleInfo reads Contents/Info.plist of the bundle name in d, with no
// link followed. A missing or broken file gives nothing: the bundle is then
// listed by its folder name.
func ReadBundleInfo(d *fsx.Dir, name string) BundleInfo {
	sub, err := d.OpenDir(name)
	if err != nil {
		return BundleInfo{}
	}
	defer sub.Close()
	contents, err := sub.OpenDir("Contents")
	if err != nil {
		return BundleInfo{}
	}
	defer contents.Close()
	if id, _, err := contents.Lstat("Info.plist"); err != nil || id.Type != unix.S_IFREG {
		return BundleInfo{}
	}
	v, _, err := readPlist(contents, "Info.plist")
	if err != nil {
		return BundleInfo{}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return BundleInfo{}
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	return BundleInfo{
		ID:      str("CFBundleIdentifier"),
		Name:    str("CFBundleDisplayName", "CFBundleName"),
		Version: str("CFBundleShortVersionString", "CFBundleVersion"),
	}
}

// DeveloperText says who signed a bundle: the name and Team ID of a valid
// signature, or why there is none.
func DeveloperText(f codesig.Facts, err error) string {
	switch {
	case err != nil || f.Kind == codesig.Unknown:
		return TextNoSignature
	case f.Kind == codesig.Unsigned || f.Kind == codesig.AdHoc:
		return TextNotSigned
	case f.Kind == codesig.Broken || !f.Valid:
		return TextBadSignature
	}
	name, team := ShownText(f.SignedBy, maxPluginName), ShownText(f.Team(), maxPluginVersion)
	switch {
	case name != "" && team != "":
		return name + " (" + team + ")"
	case name+team != "":
		return name + team
	}
	return TextNoSignature
}

// KeptMark reports a format character that real names need: the zero-width
// non-joiner and joiner of Persian and of emoji sequences, and the plain
// left-to-right and right-to-left marks. The window keeps the same ones.
func KeptMark(r rune) bool {
	switch r {
	case 0x200C, 0x200D, 0x200E, 0x200F, 0x061C:
		return true
	}
	return false
}

// ShownText is a stranger's string made fit to show: no control or format
// characters but the KeptMark ones, and at most limit characters. A string of
// marks alone would be a blank row, so it gives "".
func ShownText(s string, limit int) string {
	var b strings.Builder
	n, seen := 0, false
	for _, r := range strings.TrimSpace(s) {
		if n == limit {
			break
		}
		if !KeptMark(r) && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)) {
			r = '?'
		}
		seen = seen || !KeptMark(r) && !unicode.IsSpace(r)
		b.WriteRune(r)
		n++
	}
	if !seen {
		return ""
	}
	return b.String()
}
