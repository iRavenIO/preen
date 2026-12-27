package scanner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plistcf"
	"github.com/iRavenIO/preen/core/plistx"
	"github.com/iRavenIO/preen/core/procs"
)

// The sources of the cleanup module: groups whose items a
// path pattern cannot find. Each reads through no-follow handles, offers whole
// folders or files, never descends into what it must keep, and lists what it
// must not select with a reason. The plan and the executor decide again; this
// code only lists.

// Blocked values of the sources.
const (
	// BlockedServerCopy is a mail account that is not known to keep a copy of
	// its mail on a server. BlockedBy says so.
	BlockedServerCopy = "server-copy"
	// BlockedKept is the language files of an app that is signed, or whose
	// signature cannot be read: removing a file breaks the seal.
	BlockedKept = "kept"
	// BlockedPathRule is an item that the path rules of Preen do not allow to
	// be removed, whatever the source says. It is listed, never selectable.
	BlockedPathRule = "path-rule"
	// BlockedPhotosBusy is a Photos item a process holds open now, or one whose open state cannot be read.
	BlockedPhotosBusy = "photos-busy"
	// BlockedOldLibrary is a library that Photos left behind when it took over
	// from iPhoto or Aperture. It holds originals: it is listed with its size,
	// never selectable, and not counted in any figure of what can be freed.
	BlockedOldLibrary = "old-library"
)

// Words of an old library. BlockedBy carries the first two, Note the last.
const (
	TextLeftFromIPhoto   = "Left from iPhoto. " + textCheckPhotos
	TextLeftFromAperture = "Left from Aperture. " + textCheckPhotos
	NoteOldLibraryShared = "Most of it may be shared with the new library, so removing it may free little."
	textCheckPhotos      = "Check that Photos has everything, then remove it in the Finder."
	titleOldLibrary      = "Old photo library"
)

// oldLibraryEndings maps the ending of an old library's name to its words.
var oldLibraryEndings = map[string]string{
	".migratedphotolibrary": TextLeftFromIPhoto,
	".migratedaplibrary":    TextLeftFromAperture,
}

// Texts of BlockedBy.
const (
	TextServerCopy  = "Preen cannot tell if the server keeps a copy"
	TextKeptSigned  = "Kept: removing them would break the app's signature"
	TextKeptUnknown = "Kept: Preen cannot read the app's signature"
)

const (
	photoAnalysisExe = "/System/Library/PrivateFrameworks/PhotoAnalysis.framework/Versions/A/Support/photoanalysisd"
	maxPlistRead     = plistx.MaxInput
	maxMailFolders   = 200_000
	maxMailDepth     = 12
)

// photosDaemons are the names of the programs that write to a Photos library
// with Photos closed. They are not owners (they restart whenever macOS wants
// them). PhotosBusy refuses an item any process holds open.
var photosDaemons = []string{"photoanalysisd", "photolibraryd", "cloudphotod", "mediaanalysisd"}

// TextPhotosBusy is the line shown when a file of a Photos item is open, or
// Preen cannot tell whether one is.
const TextPhotosBusy = "This may be in use now. Try again later."

// photosOpenBy asks which processes hold files open. A test replaces it.
var photosOpenBy = func(t []procs.OpenTarget) []procs.OpenState { return procs.OpenBy(t) }

// PhotosBusy reports whether any process holds a file inside the folder or
// item at path open now, or whether Preen cannot tell. A Photos daemon that
// refused to describe some of its files counts as holding the item. It looks at the open
// files of the person's own processes with one pass. Any holder counts, not
// only the Photos daemons: the list names one holder per target, so a daemon
// could hide behind another. An incomplete list counts as busy unless it names
// the programs that refused and none of them is a Photos daemon (on a Mac a
// few unrelated programs, such as login, always refuse).
func PhotosBusy(path string) bool {
	forms := []string{path}
	if r, err := filepath.EvalSymlinks(path); err == nil && r != path {
		forms = append(forms, r)
	}
	got := photosOpenBy([]procs.OpenTarget{{Paths: forms, Tree: true}})
	if len(got) != 1 {
		return true
	}
	if got[0].By != "" {
		return true
	}
	for _, name := range got[0].SystemRefusedBy {
		if isPhotosDaemon(name) {
			return true
		}
	}
	return got[0].Unknown && !refusersKnownAndNotPhotos(got[0].Why)
}

func isPhotosDaemon(name string) bool {
	for _, d := range photosDaemons {
		if strings.EqualFold(strings.TrimSpace(name), d) {
			return true
		}
	}
	return false
}

// refusersKnownAndNotPhotos reads the "(refused by: a, b)" part of an
// incomplete list's reason. It says true only when that part is there, names
// at least one program, and names no Photos daemon.
func refusersKnownAndNotPhotos(why string) bool {
	const mark = "(refused by: "
	i := strings.LastIndex(why, mark)
	if i < 0 || strings.Count(why, mark) != 1 {
		return false
	}
	rest := why[i+len(mark):]
	j := strings.IndexByte(rest, ')')
	if j <= 0 || strings.TrimSpace(rest[j+1:]) != "" {
		return false
	}
	for _, name := range strings.Split(rest[:j], ",") {
		name = strings.TrimSpace(name)
		// A refuser whose program could not be named may be a daemon.
		if name == "" || strings.HasPrefix(name, "process ") || isPhotosDaemon(name) {
			return false
		}
	}
	return true
}

var (
	mailVersionRE = regexp.MustCompile(`^V[0-9]+$`)
)

// scanSource offers the items of one source entry.
func (r *run) scanSource(e catalogue.Entry) error {
	switch e.Source {
	case catalogue.SourceMailAttachments:
		return r.scanMailAttachments(e)
	case catalogue.SourceLanguageFiles:
		return r.scanLanguageFiles(e)
	case catalogue.SourceBrokenPrefs:
		return r.scanBrokenPreferences(e)
	case catalogue.SourcePhotosCaches:
		return r.scanPhotosCaches(e)
	case catalogue.SourceBrowserHistory, catalogue.SourceBrowserCookies:
		return r.scanBrowserData(e)
	case catalogue.SourceRecentItems:
		return r.scanRecentItems(e)
	case catalogue.SourcePlugins:
		return r.scanPlugins(e)
	}
	return errors.New("scanner: entry " + e.ID + " names an unknown source")
}

// sourceCandidate is one thing a source found, before it is measured.
type sourceCandidate struct {
	dir       *fsx.Dir // the folder that holds it; dev is its device
	dev       uint64
	name      string
	full      string // its absolute path as shown
	label     string
	owners    []string
	blocked   string
	blockedBy string
}

// offerSource measures a candidate and adds it to the session as an item. A
// reason the source gave is kept; otherwise the path rules of the plan are
// asked, and the running owners.
func (r *run) offerSource(e catalogue.Entry, c sourceCandidate) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	key := "src:" + strings.ToLower(c.full)
	if r.seen[key] {
		return nil
	}
	id, st, err := c.dir.Lstat(c.name)
	if err != nil {
		return nil // gone since the listing
	}
	if id.Dev != c.dev {
		r.addNote(RuleNote{RuleID: e.ID, Path: c.full, Reason: ReasonOtherDevice})
		return nil
	}
	if id.Type == unix.S_IFLNK {
		r.addNote(RuleNote{RuleID: e.ID, Path: c.full, Reason: ReasonLink})
		return nil
	}
	use, err := c.dir.Measure(r.ctx, c.name, paths.ProtectedName)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.addNote(RuleNote{RuleID: e.ID, Path: c.full, Reason: ReasonUnreadable})
		return nil
	}
	if use.Refused {
		r.addNote(RuleNote{RuleID: e.ID, Path: c.full, Reason: ReasonProtected})
		return nil
	}
	it := Item{
		ID: newID(), Session: r.sess.id, Path: c.full,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: use.Partial,
		Owners: append([]string(nil), c.owners...), Identity: id, Label: c.label,
		Blocked: c.blocked, BlockedBy: c.blockedBy,
		LastUsed: use.Newest,
	}
	if m := mtimeOf(st); m.After(it.LastUsed) {
		it.LastUsed = m
	}
	if it.Blocked == "" {
		if v := sourceVerdict(e.Source, c.full); !v.Allowed {
			if v.Reason == paths.ReasonNotYours {
				it.Blocked, it.BlockedBy = BlockedNeedsAdmin, "needs an administrator: the app is not yours"
			} else {
				it.Blocked, it.BlockedBy = BlockedPathRule, string(v.Reason)
			}
		}
	}
	r.markBlocked(&it)
	r.seen[key] = true
	r.offerItem(it)
	return nil
}

// SourceVerdict is the path rule of one source: the allowance of its own group
// in package paths. The plan and the executor call it too.
func SourceVerdict(source, path string) paths.Verdict { return sourceVerdict(source, path) }

func sourceVerdict(source, path string) paths.Verdict {
	switch source {
	case catalogue.SourceMailAttachments:
		return paths.CheckMailAttachment(path)
	case catalogue.SourcePhotosCaches:
		return paths.CheckPhotosCache(path)
	case catalogue.SourceLanguageFiles:
		// The app's own development region is the last guard's to refuse too.
		dev, ok := DevRegionOf(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		if !ok {
			return paths.Verdict{Reason: paths.ReasonLanguageShape}
		}
		return paths.CheckLanguageFolder(path, dev)
	case catalogue.SourceBrokenPrefs:
		return paths.CheckPreference(path)
	}
	return paths.Verdict{Reason: paths.ReasonUnresolvable}
}

// offerChildren offers each direct child of the folder called name inside
// dir as an item: the allowances of mail and Photos name an item inside the
// folder, never the folder itself.
func (r *run) offerChildren(e catalogue.Entry, dir *fsx.Dir, dev uint64, name, full string, c sourceCandidate) error {
	sub, err := dir.OpenDir(name)
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
		return nil
	}
	defer sub.Close()
	names, err := sub.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
		return nil
	}
	for _, n := range names {
		cc := c
		cc.dir, cc.dev, cc.name, cc.full = sub, dev, n, filepath.Join(full, n)
		if err := r.offerSource(e, cc); err != nil {
			return err
		}
	}
	return nil
}

// openHomeFolder opens a folder below the home for reading only. The folder is
// reached with no link followed. Reading is not removing: the plan holds the
// path rules for that, and offerSource asks them too.
func (r *run) openHomeFolder(e catalogue.Entry, prefix ...string) (*fsx.Dir, uint64, bool) {
	return r.openFolderWith([]string{e.ID}, prefix, false, func(string) bool { return true })
}

// openSub opens a folder inside dir, or says nothing when it is not there.
func (r *run) openSub(e catalogue.Entry, dir *fsx.Dir, name, full string) *fsx.Dir {
	id, _, err := dir.Lstat(name)
	if err != nil {
		return nil
	}
	switch {
	case id.Type == unix.S_IFLNK:
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonLink})
		return nil
	case id.Type != unix.S_IFDIR:
		return nil
	}
	sub, err := dir.OpenDir(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
		}
		return nil
	}
	return sub
}

// readPlist reads a plain file inside dir, at most the plistx limit, and
// parses it. missing is true when the file is not there.
func readPlist(dir *fsx.Dir, name string) (v any, missing bool, err error) {
	data, missing, err := readBytes(dir, name)
	if err != nil {
		return nil, missing, err
	}
	v, err = plistx.Parse(data)
	return v, false, err
}

// readBytes reads a plain file inside dir, one byte more than the limit so
// that an oversize file is seen.
func readBytes(dir *fsx.Dir, name string) (data []byte, missing bool, err error) {
	f, err := dir.OpenFile(name)
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist), err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxPlistRead+1))
	return data, false, err
}

// classifyPlist says whether the bytes of a preference file are broken. A file
// is broken when it has no bytes, or when Preen's reader and CoreFoundation
// both refuse it. known is false when it cannot be told (too large, or
// CoreFoundation cannot be asked): such a file is not called broken.
func classifyPlist(data []byte) (broken, known bool) {
	if len(data) == 0 {
		return true, true
	}
	if len(data) > maxPlistRead {
		return false, false
	}
	_, err := plistx.Parse(data)
	switch {
	case err == nil:
		return false, true
	case errors.Is(err, plistx.ErrTooLarge):
		return false, false
	}
	ok, cerr := plistcf.Reads(data)
	if cerr != nil {
		return false, false
	}
	return !ok, true
}

// appInfo is what the language scan needs from Contents/Info.plist.
type appInfo struct {
	id, exe, devRegion string
	localizations      []string
}

// readInfo reads Info.plist of an app. ok is false when it cannot be read.
func readInfo(contents *fsx.Dir) (appInfo, bool) {
	v, _, err := readPlist(contents, "Info.plist")
	if err != nil {
		return appInfo{}, false
	}
	d, ok := v.(map[string]any)
	if !ok {
		return appInfo{}, false
	}
	var in appInfo
	in.id, _ = d["CFBundleIdentifier"].(string)
	in.exe, _ = d["CFBundleExecutable"].(string)
	in.devRegion, _ = d["CFBundleDevelopmentRegion"].(string)
	if in.devRegion == "" {
		in.devRegion = "en"
	}
	if l, ok := d["CFBundleLocalizations"].([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				in.localizations = append(in.localizations, s)
			}
		}
	}
	return in, true
}

// DevRegionOf reads the development region of an app, for the language
// allowance. ok is false when the Info.plist cannot be read.
func DevRegionOf(appPath string) (string, bool) {
	real, err := filepath.EvalSymlinks(appPath)
	if err != nil || filepath.Base(real) != filepath.Base(appPath) {
		return "", false
	}
	dir, err := fsx.OpenRoot(filepath.Join(real, "Contents"))
	if err != nil {
		return "", false
	}
	defer dir.Close()
	in, ok := readInfo(dir)
	return in.devRegion, ok
}

// ---- mail attachments -----------------------------------------------------

// mailAccountOK is the account types that keep their mail on a server, as
// Mail writes them in Accounts.plist.
var mailAccountOK = map[string]bool{"IMAPAccount": true, "EWSAccount": true, "ExchangeAccount": true}

// mailAccount is what Accounts.plist says of one account.
type mailAccount struct {
	server bool // the account keeps its mail on a server
	// unsent are the names, as mailboxKey gives them, of the mailboxes the
	// account names for drafts, for mail waiting to be sent and for sent mail.
	unsent map[string]bool
}

// mailboxKeys are the keys of an account that name such a mailbox.
var mailboxKeys = []string{"DraftsMailboxName", "OutboxMailboxName", "SentMessagesMailboxName"}

// mailboxKey is the form two spellings of one mailbox name share: the last
// part, without .mbox, composed, in lower case.
func mailboxKey(name string) string {
	name = norm.NFC.String(strings.ToLower(name[strings.LastIndexByte(name, '/')+1:]))
	return strings.TrimSuffix(name, ".mbox")
}

// mailAccounts reads the accounts of one Mail version folder, by account
// folder name. ok is false when the list cannot be read, which blocks every
// account of that version.
func mailAccounts(vdir *fsx.Dir) (map[string]mailAccount, bool) {
	md, err := vdir.OpenDir("MailData")
	if err != nil {
		return nil, false
	}
	defer md.Close()
	v, _, err := readPlist(md, "Accounts.plist")
	if err != nil {
		return nil, false
	}
	root, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	list, ok := root["MailAccounts"].([]any)
	if !ok {
		return nil, false
	}
	out := map[string]mailAccount{}
	for _, a := range list {
		d, ok := a.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := d["AccountType"].(string)
		folder, _ := d["UniqueId"].(string)
		if p, _ := d["AccountPath"].(string); folder == "" && p != "" {
			folder = filepath.Base(filepath.Clean(p))
		}
		if folder == "" || strings.ContainsAny(folder, "/\x00") {
			continue
		}
		acc, dup := out[folder]
		if !dup {
			acc = mailAccount{server: true, unsent: map[string]bool{}}
		}
		acc.server = acc.server && mailAccountOK[typ]
		for _, k := range mailboxKeys {
			if name, _ := d[k].(string); name != "" {
				acc.unsent[mailboxKey(name)] = true
			}
		}
		out[folder] = acc
	}
	return out, true
}

func (r *run) scanMailAttachments(e catalogue.Entry) error {
	root, dev, ok := r.openHomeFolder(e, "Library", "Mail")
	if !ok {
		return nil
	}
	defer root.Close()
	names, err := root.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, "Library", "Mail"), Reason: openReason(err)})
		return nil
	}
	budget := maxMailFolders
	for _, vn := range names {
		if !mailVersionRE.MatchString(vn) {
			continue
		}
		vpath := filepath.Join(r.plainHome, "Library", "Mail", vn)
		vdir := r.openSub(e, root, vn, vpath)
		if vdir == nil {
			continue
		}
		accounts, known := mailAccounts(vdir)
		accs, err := vdir.Names()
		if err != nil {
			r.addNote(RuleNote{RuleID: e.ID, Path: vpath, Reason: openReason(err)})
			vdir.Close()
			continue
		}
		for _, an := range accs {
			if isMailData(an) || strings.HasPrefix(an, ".") {
				continue
			}
			apath := filepath.Join(vpath, an)
			adir := r.openSub(e, vdir, an, apath)
			if adir == nil {
				continue
			}
			blocked, by := "", ""
			if !known || !accounts[an].server {
				blocked, by = BlockedServerCopy, TextServerCopy
			}
			err := r.walkAttachments(e, adir, dev, apath, an, accounts[an].unsent, blocked, by, 0, &budget)
			adir.Close()
			if err != nil {
				vdir.Close()
				if errors.Is(err, errMailCap) {
					return nil // the note is written; no account is walked further
				}
				return err
			}
		}
		vdir.Close()
	}
	return nil
}

// skipMailbox is a mailbox whose mail may be the only copy: the local ones
// (On My Mac), the drafts and outbox that are not yet on a server, and the
// ones the account names as unsent.
func skipMailbox(name string, unsent map[string]bool) bool {
	l := strings.ToLower(name)
	if strings.HasPrefix(l, "on my mac") || l == "drafts.mbox" || l == "outbox.mbox" {
		return true
	}
	return strings.HasSuffix(l, ".mbox") && unsent[mailboxKey(name)]
}

// isMailData is the folder of Mail's own store, in any case.
func isMailData(name string) bool { return strings.EqualFold(name, "MailData") }

// errMailCap ends the walk once the limit of folders is reached.
var errMailCap = errors.New("scanner: mail folder cap")

// walkAttachments finds the folders called Attachments below an account
// folder. A found folder is an item and is not entered. The walk is bounded in
// depth and in the number of folders, and follows no link.
func (r *run) walkAttachments(e catalogue.Entry, dir *fsx.Dir, dev uint64, path, account string, unsent map[string]bool, blocked, by string, depth int, budget *int) error {
	if depth > maxMailDepth {
		r.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: ReasonDepthLimit,
			Detail: fmt.Sprintf("folders deeper than %d levels were not searched", maxMailDepth)})
		return nil
	}
	names, err := dir.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: openReason(err)})
		return nil
	}
	for _, n := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		id, _, err := dir.Lstat(n)
		if err != nil || id.Type != unix.S_IFDIR {
			continue
		}
		full := filepath.Join(path, n)
		if id.Dev != dev {
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonOtherDevice})
			continue
		}
		if n == "Attachments" {
			if err := r.offerChildren(e, dir, dev, n, full, sourceCandidate{label: account,
				owners: e.Owners, blocked: blocked, blockedBy: by}); err != nil {
				return err
			}
			continue
		}
		*budget--
		if *budget < 0 {
			r.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: ReasonWalkCap,
				Detail: fmt.Sprintf("stopped after %d folders", maxMailFolders)})
			return errMailCap
		}
		if skipMailbox(n, unsent) {
			continue
		}
		sub, err := dir.OpenDir(n)
		if err != nil {
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
			continue
		}
		err = r.walkAttachments(e, sub, dev, full, account, unsent, blocked, by, depth+1, budget)
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ---- language files -------------------------------------------------------

// languagePart is the language of a code: "en-GB" and "en_GB" give "en", and
// the old names (English, French, ...) give their code. ok is false for a name
// that is no language code, which the scan keeps.
func languagePart(name string) (string, bool) { return paths.LanguageCode(name) }

// personLanguages reads AppleLanguages from the person's global preferences.
// ok is false when they cannot be read in full: nothing is then offered.
func (r *run) personLanguages() (map[string]bool, bool) {
	dir, _, ok := r.openFolderWith(nil, []string{"Library", "Preferences"}, false, func(string) bool { return true })
	if !ok {
		return nil, false
	}
	defer dir.Close()
	v, _, err := readPlist(dir, ".GlobalPreferences.plist")
	if err != nil {
		return nil, false
	}
	d, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	list, ok := d["AppleLanguages"].([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	out := map[string]bool{}
	for _, x := range list {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		l, ok := languagePart(s)
		if !ok {
			return nil, false
		}
		out[l] = true
	}
	return out, true
}

func (r *run) scanLanguageFiles(e catalogue.Entry) error {
	langs, ok := r.personLanguages()
	if !ok {
		// Without the person's languages nothing can be judged: keep everything.
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, "Library", "Preferences", ".GlobalPreferences.plist"), Reason: ReasonUnreadable})
		return nil
	}
	roots, err := apps.Roots()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: "/Applications", Reason: ReasonUnreadable})
		return nil
	}
	sig := codesig.New()
	for _, rt := range roots {
		if rt.Name != apps.RootApplications && rt.Name != apps.RootHomeApplications {
			continue
		}
		if err := r.languageRoot(e, rt, langs, sig); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) languageRoot(e catalogue.Entry, rt apps.Root, langs map[string]bool, sig *codesig.Checker) error {
	dir, err := fsx.OpenRoot(rt.Path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.addNote(RuleNote{RuleID: e.ID, Path: rt.Path, Reason: openReason(err)})
		}
		return nil
	}
	defer dir.Close()
	rid, err := dir.Identity()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: rt.Path, Reason: ReasonUnreadable})
		return nil
	}
	names, err := dir.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: rt.Path, Reason: openReason(err)})
		return nil
	}
	for _, n := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(n), ".app") {
			continue
		}
		if err := r.languageApp(e, dir, rid.Dev, filepath.Join(rt.Path, n), n, langs, sig); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) languageApp(e catalogue.Entry, parent *fsx.Dir, dev uint64, appPath, name string, langs map[string]bool, sig *codesig.Checker) error {
	app := r.openSub(e, parent, name, appPath)
	if app == nil {
		return nil
	}
	defer app.Close()
	contents := r.openSub(e, app, "Contents", filepath.Join(appPath, "Contents"))
	if contents == nil {
		return nil
	}
	defer contents.Close()
	// An App Store app is never touched, nor one that cannot be asked.
	if _, _, err := contents.Lstat("_MASReceipt"); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	info, ok := readInfo(contents)
	if !ok {
		// Without the Info.plist the development region is unknown: offer nothing.
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(appPath, "Contents", "Info.plist"), Reason: ReasonUnreadable})
		return nil
	}
	if strings.HasPrefix(strings.ToLower(info.id), "com.apple.") {
		return nil
	}
	devLang, devOK := languagePart(info.devRegion)
	if !devOK {
		// A development region that is no known language: offer nothing.
		return nil
	}
	res := r.openSub(e, contents, "Resources", filepath.Join(appPath, "Contents", "Resources"))
	if res == nil {
		return nil
	}
	defer res.Close()
	names, err := res.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(appPath, "Contents", "Resources"), Reason: openReason(err)})
		return nil
	}
	var drop []string
	readable := false // a folder is left that the person can read
	for _, n := range names {
		base, ok := strings.CutSuffix(n, ".lproj")
		if !ok {
			continue
		}
		if id, _, err := res.Lstat(n); err != nil || id.Type != unix.S_IFDIR {
			continue
		}
		l, ok := languagePart(base)
		switch {
		case base == "Base" || ok && (l == "en" || langs[l]):
			readable = true
		case !ok || l == devLang:
			// Not a language code, or the development region: kept.
		default:
			drop = append(drop, n)
		}
	}
	// The localizations the app declares: when none is one the person reads, the
	// app has no fallback for this person and nothing is offered.
	if len(info.localizations) > 0 {
		declared := false
		for _, d := range info.localizations {
			if l, ok := languagePart(d); d == "Base" || ok && (l == "en" || langs[l]) {
				declared = true
			}
		}
		if !declared {
			return nil
		}
	}
	// If no folder the person can read would be left, offer none for this app.
	if len(drop) == 0 || !readable {
		return nil
	}
	owners := runningOwners(appPath, info)
	// One look at the signature of the app. Apple's own and the App Store's are
	// never touched; any other signature keeps the files; so does a signature
	// that cannot be read.
	blocked, by := "", ""
	facts, err := sig.Bundle(appPath)
	switch {
	case err == nil && (facts.Kind == codesig.Apple || facts.Kind == codesig.AppStore):
		return nil
	case err == nil && facts.Kind == codesig.Unsigned:
	case err == nil:
		blocked, by = BlockedKept, TextKeptSigned
	default:
		blocked, by = BlockedKept, TextKeptUnknown
	}
	for _, n := range drop {
		if err := r.offerSource(e, sourceCandidate{dir: res, dev: dev, name: n,
			full: filepath.Join(appPath, "Contents", "Resources", n), label: strings.TrimSuffix(name, ".app"),
			owners: owners, blocked: blocked, blockedBy: by}); err != nil {
			return err
		}
	}
	return nil
}

// runningOwners names the app as the owner of its language folders: its bundle
// id and its program, so that a running app refuses the item.
func runningOwners(appPath string, in appInfo) []string {
	var out []string
	if bundRE.MatchString(in.id) {
		out = append(out, in.id)
	}
	if in.exe != "" && !strings.ContainsAny(in.exe, "/\x00") && in.exe != "." && in.exe != ".." {
		out = append(out, filepath.Join(appPath, "Contents", "MacOS", in.exe))
	}
	return out
}

var bundRE = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// bundleID reads CFBundleIdentifier from Contents/Info.plist, or "".
func bundleID(contents *fsx.Dir) string {
	v, _, err := readPlist(contents, "Info.plist")
	if err != nil {
		return ""
	}
	d, _ := v.(map[string]any)
	s, _ := d["CFBundleIdentifier"].(string)
	return s
}

// ---- broken preferences ---------------------------------------------------

func (r *run) scanBrokenPreferences(e catalogue.Entry) error {
	dir, dev, ok := r.openHomeFolder(e, "Library", "Preferences")
	if !ok {
		return nil
	}
	defer dir.Close()
	base := filepath.Join(r.plainHome, "Library", "Preferences")
	list, err := dir.List()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: base, Reason: openReason(err)})
		return nil
	}
	unjudged := 0
	for _, ent := range list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		n := ent.Name
		stem, isPlist := strings.CutSuffix(n, ".plist")
		if !isPlist || stem == "" || strings.HasPrefix(n, ".") || ent.Type != unix.S_IFREG {
			continue
		}
		if strings.HasPrefix(strings.ToLower(n), "com.apple.") {
			continue
		}
		id, st, err := dir.Lstat(n)
		if err != nil || id.Type != unix.S_IFREG {
			continue
		}
		if st.Size > maxPlistRead {
			unjudged++
			continue // too large to judge: not called broken
		}
		broken := st.Size == 0
		if !broken {
			data, _, err := readBytes(dir, n)
			if err != nil {
				r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(base, n), Reason: openReason(err)})
				continue
			}
			var known bool
			if broken, known = classifyPlist(data); !known {
				unjudged++
			}
		}
		if !broken {
			continue
		}
		var owners []string
		if bundleLike.MatchString(stem) {
			owners = []string{stem}
		}
		if err := r.offerSource(e, sourceCandidate{dir: dir, dev: dev, name: n, full: filepath.Join(base, n), owners: owners}); err != nil {
			return err
		}
	}
	if unjudged > 0 {
		r.addNote(RuleNote{RuleID: e.ID, Path: base, Reason: ReasonCheckIncomplete,
			Detail: fmt.Sprintf("%d preference files could not be checked", unjudged)})
	}
	return nil
}

// ---- Photos library caches ------------------------------------------------

func (r *run) scanPhotosCaches(e catalogue.Entry) error {
	dir, dev, ok := r.openHomeFolder(e, "Pictures")
	if !ok {
		return nil
	}
	defer dir.Close()
	names, err := dir.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, "Pictures"), Reason: openReason(err)})
		return nil
	}
	for _, n := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if words, ok := oldLibraryEndings[strings.ToLower(filepath.Ext(n))]; ok {
			if err := r.oldLibrary(e, dir, dev, n, words); err != nil {
				return err
			}
			continue
		}
		if !strings.HasSuffix(strings.ToLower(n), ".photoslibrary") {
			continue
		}
		lpath := filepath.Join(r.plainHome, "Pictures", n)
		lib := r.openSub(e, dir, n, lpath)
		if lib == nil {
			continue
		}
		err := r.photosLibrary(e, lib, dev, lpath)
		lib.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// oldLibrary lists one old library, directly in Pictures: a real folder of the
// person on the home volume, never a link. It is only measured, no file is
// opened, and it is never offered for removal.
func (r *run) oldLibrary(e catalogue.Entry, dir *fsx.Dir, dev uint64, name, words string) error {
	full := filepath.Join(r.plainHome, "Pictures", name)
	key := "src:" + strings.ToLower(full)
	id, st, err := dir.Lstat(name)
	if err != nil || r.seen[key] {
		return nil
	}
	var home unix.Stat_t
	switch {
	case id.Type == unix.S_IFLNK:
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonLink})
		return nil
	case id.Type != unix.S_IFDIR || st.Uid != uint32(os.Getuid()):
		return nil
	case unix.Lstat(r.resolvedHome, &home) != nil || id.Dev != dev || id.Dev != uint64(uint32(home.Dev)):
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonOtherDevice})
		return nil
	}
	// No name is refused: the library's own name is a protected one.
	use, err := dir.Measure(r.ctx, name, nil)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonUnreadable})
		return nil
	}
	it := Item{
		ID: newID(), Session: r.sess.id, Path: full,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: titleOldLibrary,
		Risk: e.Risk, Remove: e.Remove,
		SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: use.Partial,
		Identity: id, Label: name,
		Blocked: BlockedOldLibrary, BlockedBy: words, Note: NoteOldLibraryShared,
		LastUsed: use.Newest,
	}
	if m := mtimeOf(st); m.After(it.LastUsed) {
		it.LastUsed = m
	}
	r.seen[key] = true
	r.offerItem(it)
	return nil
}

// photosLibrary offers what lies directly in resources/caches of one library.
// It looks at nothing else there.
func (r *run) photosLibrary(e catalogue.Entry, lib *fsx.Dir, dev uint64, lpath string) error {
	res := r.openSub(e, lib, "resources", filepath.Join(lpath, "resources"))
	if res == nil {
		return nil
	}
	defer res.Close()
	if id, _, err := res.Lstat("caches"); err == nil && id.Type == unix.S_IFDIR {
		cpath := filepath.Join(lpath, "resources", "caches")
		c := sourceCandidate{label: strings.TrimSuffix(filepath.Base(lpath), filepath.Ext(lpath)), owners: e.Owners}
		if PhotosBusy(cpath) {
			c.blocked, c.blockedBy = BlockedPhotosBusy, TextPhotosBusy
		}
		if err := r.offerChildren(e, res, dev, "caches", cpath, c); err != nil {
			return err
		}
	}
	return nil
}

// ---- looks the plan takes again --------------------------------------------

// MailAccountOnServer reads Accounts.plist again, with no link followed, and
// says whether the account folder of a mail item is an IMAP or Exchange
// account now. Anything that cannot be read says false.
func MailAccountOnServer(resolvedHome, itemPath string) bool {
	pre := resolvedHome + "/Library/Mail/"
	rest, ok := strings.CutPrefix(itemPath, pre)
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 3 || !mailVersionRE.MatchString(parts[0]) {
		return false
	}
	vdir, err := fsx.OpenRoot(pre + parts[0])
	if err != nil {
		return false
	}
	defer vdir.Close()
	accounts, known := mailAccounts(vdir)
	account := accounts[parts[1]]
	unsent := slices.ContainsFunc(parts[2:len(parts)-1], func(n string) bool { return skipMailbox(n, account.unsent) })
	return known && account.server && !unsent
}

// PlistBroken reads the file at a resolved path again and says whether it is
// broken now: zero bytes, or a property list that does not parse. readable is
// false when it could not be read at all.
func PlistBroken(resolvedPath string) (broken, readable bool) {
	dir, err := fsx.OpenRoot(filepath.Dir(resolvedPath))
	if err != nil {
		return false, false
	}
	defer dir.Close()
	name := filepath.Base(resolvedPath)
	id, _, err := dir.Lstat(name)
	if err != nil || id.Type != unix.S_IFREG {
		return false, false
	}
	data, _, err := readBytes(dir, name)
	if err != nil {
		return false, false
	}
	return classifyPlist(data)
}

// AppKeepsItsSignature looks at the app of a language folder again and returns
// a reason to keep its files, or "" when the app is unsigned, not Apple's and
// not from the App Store.
func AppKeepsItsSignature(appPath string) string {
	if real, err := filepath.EvalSymlinks(appPath); err != nil || filepath.Base(real) != filepath.Base(appPath) {
		return "the app cannot be read"
	} else {
		appPath = real
	}
	dir, err := fsx.OpenRoot(filepath.Join(appPath, "Contents"))
	if err != nil {
		return "the app cannot be read"
	}
	defer dir.Close()
	switch _, _, err := dir.Lstat("_MASReceipt"); {
	case err == nil:
		return "an App Store app"
	case !errors.Is(err, fs.ErrNotExist):
		return "the app cannot be read"
	}
	if strings.HasPrefix(strings.ToLower(bundleID(dir)), "com.apple.") {
		return "an Apple app"
	}
	facts, err := codesig.New().Bundle(appPath)
	switch {
	case err != nil:
		return TextKeptUnknown
	case facts.Kind == codesig.Unsigned:
		return ""
	}
	return TextKeptSigned
}
