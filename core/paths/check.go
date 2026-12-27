package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/text/unicode/norm"
)

// Reason says why a path was refused. It is empty when the path is allowed.
type Reason string

const (
	ReasonNone            Reason = ""
	ReasonNotAbsolute     Reason = "not-absolute"
	ReasonOutsideHome     Reason = "outside-home"
	ReasonSubtreeEqual    Reason = "subtree-equal"
	ReasonSubtreeContains Reason = "subtree-contains"
	ReasonSubtreeInside   Reason = "subtree-inside"
	ReasonRootEqual       Reason = "root-equal"
	ReasonRootContains    Reason = "root-contains"
	ReasonUnresolvable    Reason = "unresolvable"

	// Reasons of CheckBundle.
	ReasonOutsideAppRoots Reason = "outside-app-roots"
	ReasonBundleShape     Reason = "bundle-shape"
	ReasonBundleLink      Reason = "bundle-link"
	ReasonBundleSystem    Reason = "bundle-system"
	ReasonNotDirectory    Reason = "not-directory"
	ReasonGone            Reason = "gone"
	ReasonOtherDevice     Reason = "other-device"

	// Reasons of CheckPreference.
	ReasonPreferenceShape Reason = "preference-shape"
	ReasonPreferenceLink  Reason = "preference-link"
	ReasonNotRegular      Reason = "not-regular"

	// Reasons of CheckLaunchAgent.
	ReasonLaunchAgentShape Reason = "launchagent-shape"
	ReasonLaunchAgentLink  Reason = "launchagent-link"
)

// Verdict is the answer of Check. Protected names the list entry that
// caused a refusal, as written in the list.
type Verdict struct {
	Allowed   bool
	Reason    Reason
	Protected string
}

// Relation describes how path a stands to path b.
type Relation int

const (
	None     Relation = iota // unrelated
	Equal                    // same path
	Inside                   // a is inside b
	Contains                 // a contains b
)

// foldRepl maps the characters that the Mac file system treats as other
// letters to those letters. Unicode normalisation alone does not do it.
var foldRepl = strings.NewReplacer(
	"ß", "ss", // sharp s
	"ẞ", "ss", // capital sharp s
	"ſ", "s", // long s
	"K", "k", // Kelvin sign
	"Å", "å", // Angstrom sign
	"ﬀ", "ff",
	"ﬁ", "fi",
	"ﬂ", "fl",
	"ﬃ", "ffi",
	"ﬄ", "ffl",
	"ﬅ", "st",
	"ﬆ", "st",
	"\u0149", "\u02bcn", // n after an apostrophe
	"\u0587", "\u0565\u0582", // Armenian ech yiwn
	"\u1e9a", "a\u02be", // a with right half ring
	"\ufb13", "\u0574\u0576", // Armenian ligatures
	"\ufb14", "\u0574\u0565",
	"\ufb15", "\u0574\u056b",
	"\ufb16", "\u057e\u0576",
	"\ufb17", "\u0574\u056d",
	";", ";", // Greek question mark
	"`", "`", // Greek varia
)

// fold turns a file name into the form used to compare names. It is at
// least as loose as APFS: two names that APFS treats as one fold equal.
// It may fold a few extra names together, which only refuses more. Names
// are compared with strings.EqualFold on the folded form.
func fold(name string) string {
	ascii := true
	for i := 0; i < len(name); i++ {
		if name[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return name
	}
	return norm.NFD.String(foldRepl.Replace(name))
}

// sameName reports whether two names are the same file name.
func sameName(a, b string) bool { return strings.EqualFold(fold(a), fold(b)) }

// protectedSuffixes are the endings of photo library bundle names. The two
// "migrated" ones are what Photos leaves of an iPhoto or Aperture library: the
// dot is part of each ending, so ".photolibrary" does not cover them.
var protectedSuffixes = []string{".photoslibrary", ".photolibrary", ".aplibrary", ".migratedphotolibrary", ".migratedaplibrary"}

// protectedSuffix returns the photo library ending a name has, or "".
func protectedSuffix(name string) string {
	f := fold(name)
	for _, s := range protectedSuffixes {
		if len(f) >= len(s) && strings.EqualFold(f[len(f)-len(s):], s) {
			return s
		}
	}
	return ""
}

// ProtectedName reports whether name is a photo library bundle name. The
// scanner refuses an item whose walk meets one.
func ProtectedName(name string) bool { return protectedSuffix(name) != "" }

// split returns the folded components of a cleaned path, without empty ones.
func split(p string) []string {
	var out []string
	for _, c := range strings.Split(filepath.Clean(p), "/") {
		if c != "" {
			out = append(out, fold(c))
		}
	}
	return out
}

// relateComps compares folded component lists.
func relateComps(a, b []string) Relation {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if !strings.EqualFold(a[i], b[i]) {
			return None
		}
	}
	switch {
	case len(a) == len(b):
		return Equal
	case len(a) > len(b):
		return Inside
	default:
		return Contains
	}
}

// Relate reports how a stands to b, by whole components, ignoring case
// and Unicode spelling the way the Mac file system does. Both paths are
// cleaned first. Paths that differ in being absolute are unrelated.
func Relate(a, b string) Relation {
	if filepath.IsAbs(a) != filepath.IsAbs(b) {
		return None
	}
	return relateComps(split(a), split(b))
}

// fid is the identity of a file: device and inode.
type fid struct{ dev, ino uint64 }

// statID returns the identity of p, following links. ok is false when p
// does not exist (or cannot, because a parent is a file).
func statID(p string) (id fid, ok bool, err error) {
	fi, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return fid{}, false, nil
		}
		return fid{}, false, err
	}
	st, isSys := fi.Sys().(*syscall.Stat_t)
	if !isSys {
		return fid{}, false, errors.New("paths: no file identity")
	}
	return fid{uint64(st.Dev), uint64(st.Ino)}, true, nil
}

type entry struct {
	name   string   // as written in the list
	comps  []string // folded components of one spelling of the path
	id     fid
	exists bool
	anc    []fid // identities of the existing ancestors
}

// Checker holds the protected lists expanded, resolved and stat-ed once.
// A Checker is a snapshot of the file system: do not keep one longer than
// one scan or one plan, because links and folders may change after it.
type Checker struct {
	plain, resolved string
	subtree, root   []entry
	// libOK lifts the Photos library suffix rule, for CheckPhotosCache only.
	libOK bool
}

// NewChecker expands and resolves the protected lists. It fails only if
// the home folder is unknown; an entry that cannot be resolved keeps its
// plain spelling instead.
func NewChecker() (*Checker, error) {
	plain, resolved := root()
	if plain == "" || resolved == "" {
		return nil, errors.New("paths: home folder unknown")
	}
	c := &Checker{plain: plain, resolved: resolved}
	c.subtree = c.expand(append(channelFolders(plain), subtreeProtected...))
	c.root = c.expand(rootProtected)
	return c, nil
}

// resolveEntry resolves a protected path. A path below a file cannot
// exist, so it stays as written; any other failure is returned.
func resolveEntry(p string) (string, error) {
	r, err := resolvePath(p)
	if err != nil && errors.Is(err, syscall.ENOTDIR) {
		return p, nil
	}
	return r, err
}

// linkTarget returns the lexical target of the link at p, made absolute
// against the link's folder and cleaned, or "" if p is not a readable link.
func linkTarget(p string) string {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return ""
	}
	t, err := os.Readlink(p)
	if err != nil || t == "" {
		return ""
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(filepath.Dir(p), t)
	}
	return filepath.Clean(t)
}

// expand turns list entries into spellings. An entry that cannot be
// resolved (a dangling link, no permission) is not an error: its plain
// spelling stays, and so does the target of the link if it can be read,
// both without file identity. One bad entry must not stop the tool.
func (c *Checker) expand(list []string) []entry {
	var out []entry
	seen := map[string]bool{}
	ids := map[string]fid{}
	have := map[string]bool{}
	stat := func(p string) (fid, bool) {
		if v, ok := ids[p]; ok {
			return v, have[p]
		}
		id, ok, err := statID(p)
		if err != nil {
			ok = false
		}
		ids[p], have[p] = id, ok
		return id, ok
	}
	for _, name := range list {
		rel := strings.TrimPrefix(strings.TrimPrefix(name, "~"), "/")
		for _, base := range []string{c.plain, c.resolved} {
			p := base
			if rel != "" {
				p = filepath.Join(base, rel)
			}
			forms := []string{p}
			if r, err := resolveEntry(p); err != nil {
				if t := linkTarget(p); t != "" {
					forms = append(forms, t)
				}
			} else if r != p {
				forms = append(forms, r)
			}
			for _, f := range forms {
				if seen[name+"\x00"+f] {
					continue
				}
				seen[name+"\x00"+f] = true
				e := entry{name: name, comps: split(f)}
				e.id, e.exists = stat(f)
				for a := filepath.Dir(f); ; a = filepath.Dir(a) {
					if id, ok := stat(a); ok {
						e.anc = append(e.anc, id)
					}
					if a == "/" || a == "." {
						break
					}
				}
				out = append(out, e)
			}
		}
	}
	return out
}

// resolvePath resolves symbolic links. If the path does not exist, the
// longest existing ancestor is resolved and the rest is re-attached. A
// dangling link, a loop, a file used as a folder, or a ".." in the part
// that does not exist all count as failures.
func resolvePath(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// Split by hand: filepath.Dir would clean away ".." and hide a link
	// that the kernel follows first.
	rest := ""
	cur := strings.TrimRight(p, "/")
	for {
		i := strings.LastIndex(cur, "/")
		if cur == "" || i < 0 {
			return "", err
		}
		base := cur[i+1:]
		if base == ".." {
			return "", errors.New("paths: .. in a path that does not exist")
		}
		// A link that exists but points nowhere is not "missing".
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", errors.New("paths: dangling link: " + cur)
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return "", lerr
		}
		rest = "/" + base + rest
		cur = strings.TrimRight(cur[:i], "/")
		probe := cur
		if probe == "" {
			probe = "/"
		}
		r, rerr := filepath.EvalSymlinks(probe)
		if rerr == nil {
			return filepath.Clean(r + rest), nil
		}
		if !errors.Is(rerr, fs.ErrNotExist) {
			return "", rerr
		}
	}
}

// isClean reports whether p is already in the form filepath.Clean gives,
// has no NUL byte, and is not "." or "..".
func isClean(p string) bool {
	if strings.IndexByte(p, 0) >= 0 || filepath.Clean(p) != p {
		return false
	}
	return true
}

// Check decides whether path may be touched. The path must be absolute.
// It is checked in its cleaned form and in its symlink-resolved form,
// against the protected lists in their plain and resolved forms, by name
// and by file identity. It builds a fresh Checker; code that checks many
// paths should use NewChecker.
func Check(path string) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	return c.Check(path)
}

// CheckResolved is Check for a path the caller has already resolved: the
// path itself is not resolved, and it must be clean (no ".", "..", doubled
// or trailing slash, or NUL byte) or it is refused as unresolvable. The
// protected lists are still resolved.
func CheckResolved(path string) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	return c.CheckResolved(path)
}

// Check is the package function Check using this snapshot.
func (c *Checker) Check(path string) Verdict { return c.check(path, true) }

// CheckResolved is the package function CheckResolved using this snapshot.
func (c *Checker) CheckResolved(path string) Verdict { return c.check(path, false) }

func refuse(r Reason, protected string) Verdict {
	return Verdict{Allowed: false, Reason: r, Protected: protected}
}

// idChain holds the identity of a path and of its existing ancestors.
type idChain struct {
	self   fid
	exists bool
	anc    []fid
}

func chainOf(p string) (idChain, error) {
	var ch idChain
	var err error
	if ch.self, ch.exists, err = statID(p); err != nil {
		return ch, err
	}
	for a := filepath.Dir(p); ; a = filepath.Dir(a) {
		id, ok, err := statID(a)
		if err != nil {
			return ch, err
		}
		if ok {
			ch.anc = append(ch.anc, id)
		}
		if a == "/" || a == "." {
			break
		}
	}
	return ch, nil
}

// byIdentity compares a chain with the list by file identity.
// Inside counts only when inside is set (the subtree list).
func byIdentity(ch idChain, list []entry, inside bool) (Relation, string) {
	for _, e := range list {
		if !e.exists {
			continue
		}
		if ch.exists && ch.self == e.id {
			return Equal, e.name
		}
		if inside {
			for _, a := range ch.anc {
				if a == e.id {
					return Inside, e.name
				}
			}
		}
		if ch.exists {
			for _, a := range e.anc {
				if a == ch.self {
					return Contains, e.name
				}
			}
		}
	}
	return None, ""
}

func (c *Checker) check(path string, follow bool) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	forms := []string{path}
	if follow {
		lex := filepath.Clean(path)
		r, err := resolvePath(path)
		if err != nil {
			return refuse(ReasonUnresolvable, "")
		}
		forms = []string{lex}
		if r != lex {
			forms = append(forms, r)
		}
	} else if !isClean(path) {
		return refuse(ReasonUnresolvable, "")
	}
	last := forms[len(forms)-1]

	for _, form := range forms {
		comps := strings.Split(filepath.Clean(form), "/")
		for i, comp := range comps {
			if s := protectedSuffix(comp); s != "" && !(c.libOK && s == ".photoslibrary") {
				if i == len(comps)-1 {
					return refuse(ReasonSubtreeEqual, "*"+s)
				}
				return refuse(ReasonSubtreeInside, "*"+s)
			}
		}
		f := split(form)
		for _, e := range c.subtree {
			switch relateComps(f, e.comps) {
			case Equal:
				return refuse(ReasonSubtreeEqual, e.name)
			case Inside:
				return refuse(ReasonSubtreeInside, e.name)
			case Contains:
				return refuse(ReasonSubtreeContains, e.name)
			}
		}
	}

	// File identity of each form: the typed path and the resolved path have
	// different ancestors when the last part is a link.
	var chains []idChain
	for _, form := range forms {
		ch, err := chainOf(form)
		if err != nil {
			return refuse(ReasonUnresolvable, "")
		}
		chains = append(chains, ch)
	}
	for _, ch := range chains {
		switch rel, name := byIdentity(ch, c.subtree, true); rel {
		case Equal:
			return refuse(ReasonSubtreeEqual, name)
		case Inside:
			return refuse(ReasonSubtreeInside, name)
		case Contains:
			return refuse(ReasonSubtreeContains, name)
		}
	}

	for _, form := range forms {
		f := split(form)
		for _, e := range c.root {
			switch relateComps(f, e.comps) {
			case Equal:
				return refuse(ReasonRootEqual, e.name)
			case Contains:
				return refuse(ReasonRootContains, e.name)
			}
		}
	}
	for _, ch := range chains {
		switch rel, name := byIdentity(ch, c.root, false); rel {
		case Equal:
			return refuse(ReasonRootEqual, name)
		case Contains:
			return refuse(ReasonRootContains, name)
		}
	}

	// With links followed, the resolved form is where the item really is, so
	// it alone decides "outside home": the home itself may be reached by a
	// path through a link. Both forms still met the lists above.
	f := split(last)
	for _, b := range [][]string{split(c.plain), split(c.resolved)} {
		if r := relateComps(f, b); r == Equal || r == Inside {
			return Verdict{Allowed: true}
		}
	}
	return refuse(ReasonOutsideHome, "~")
}
