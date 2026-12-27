package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
)

// The allowances of the cleanup sources. Each is the one
// way a group may name a path inside a place the ordinary check protects:
// Mail, a Photos library, an app folder outside the home. Each has its own
// function, an exact shape, a walk with no link and one device, and the
// ordinary check with only its own entry taken out. The plan and the executor
// call the function of the group that owns the item and no other.

const (
	mailEntry = "~/Library/Mail"

	ReasonMailShape     Reason = "mail-shape"
	ReasonPhotosShape   Reason = "photos-shape"
	ReasonLanguageShape Reason = "language-shape"
	// ReasonNotYours is an app or folder that the person does not own: only an
	// administrator could change it.
	ReasonNotYours Reason = "not-yours"
)

var mailVersionRE = regexp.MustCompile(`^V[0-9]+$`)

// skipMailboxName is a mailbox whose mail may be the only copy: On My Mac,
// the drafts and the outbox. The scan skips them and the allowance refuses them.
func skipMailboxName(name string) bool {
	l := strings.ToLower(name)
	return strings.HasPrefix(l, "on my mac") || l == "drafts.mbox" || l == "outbox.mbox"
}

// without returns a snapshot of c whose subtree list lacks the entry called
// name, in every spelling. Everything else is kept.
func (c *Checker) without(name string) *Checker {
	d := *c
	d.subtree = nil
	for _, e := range c.subtree {
		if e.name != name {
			d.subtree = append(d.subtree, e)
		}
	}
	return &d
}

// cleanShape is the text test every allowance starts with.
func cleanShape(path string, shape Reason) Verdict {
	switch {
	case !filepath.IsAbs(path):
		return refuse(ReasonNotAbsolute, "")
	case !isClean(path):
		return refuse(ReasonUnresolvable, "")
	case !utf8.ValidString(path):
		return refuse(shape, "")
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return refuse(shape, "")
		}
	}
	return Verdict{Allowed: true}
}

// walkReal looks at each of steps with lstat: every one must exist, must not
// be a link, must be a folder (the last may be a file too when lastFile is
// set) and must be on the device of the one before it. With mine set, each
// step must belong to the person running the program.
func walkReal(steps []string, lastFile, mine bool, entry string, shape Reason) Verdict {
	var dev uint64
	for i, p := range steps {
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				return refuse(ReasonGone, entry)
			}
			return refuse(ReasonUnresolvable, entry)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		switch {
		case !ok:
			return refuse(ReasonUnresolvable, entry)
		case fi.Mode()&fs.ModeSymlink != 0:
			return refuse(shape, entry)
		case !fi.IsDir() && !(lastFile && i == len(steps)-1 && fi.Mode().IsRegular()):
			return refuse(ReasonNotDirectory, entry)
		case i > 0 && uint64(st.Dev) != dev:
			return refuse(ReasonOtherDevice, entry)
		case mine && int(st.Uid) != os.Getuid():
			return refuse(ReasonNotYours, entry)
		}
		dev = uint64(st.Dev)
	}
	return Verdict{Allowed: true}
}

// underHome splits path into the home spelling it starts with and the
// components below it.
func underHome(c *Checker, path string) (home string, comps []string, ok bool) {
	for _, h := range []string{c.plain, c.resolved} {
		if strings.HasPrefix(path, h+"/") {
			return h, strings.Split(path[len(h)+1:], "/"), true
		}
	}
	return "", nil, false
}

// stepsOf lists home + each prefix of comps from the nth component on.
func stepsOf(home string, comps []string, from int) []string {
	var out []string
	cur := home
	for i, c := range comps {
		cur += "/" + c
		if i >= from {
			out = append(out, cur)
		}
	}
	return out
}

// resolvedOK checks that the parent of path, resolved, is the resolved home
// plus the same components.
func resolvedOK(c *Checker, comps []string, shape Reason, entry string) Verdict {
	parent := c.resolved + "/" + strings.Join(comps[:len(comps)-1], "/")
	got, err := filepath.EvalSymlinks(c.plain + "/" + strings.Join(comps[:len(comps)-1], "/"))
	if err != nil {
		return refuse(ReasonUnresolvable, entry)
	}
	if got != parent {
		return refuse(shape, entry)
	}
	return Verdict{Allowed: true}
}

// CheckMailAttachment decides whether path may be offered as one item of an
// Attachments folder of Mail: exactly
// <home>/Library/Mail/V<digits>/<account>/.../Attachments/<item>, where the
// account folder is not MailData and no part is hidden. Only the mail
// attachments group may use it. Nothing else under ~/Library/Mail is allowed.
func CheckMailAttachment(path string) Verdict {
	if v := cleanShape(path, ReasonMailShape); !v.Allowed {
		return v
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	home, comps, ok := underHome(c, path)
	// Library, Mail, V10, account, Attachments, item at the least.
	if !ok || len(comps) < 6 || comps[0] != "Library" || comps[1] != "Mail" || !mailVersionRE.MatchString(comps[2]) ||
		strings.EqualFold(comps[3], "MailData") || comps[len(comps)-2] != "Attachments" {
		return refuse(ReasonMailShape, mailEntry)
	}
	for _, p := range comps[3:] {
		if p == "" || strings.HasPrefix(p, ".") || strings.EqualFold(p, "MailData") || skipMailboxName(p) {
			return refuse(ReasonMailShape, mailEntry)
		}
	}
	if v := walkReal(stepsOf(home, comps, 0), true, false, mailEntry, ReasonMailShape); !v.Allowed {
		return v
	}
	if v := resolvedOK(c, comps, ReasonMailShape, mailEntry); !v.Allowed {
		return v
	}
	return c.without(mailEntry).Check(path)
}

// CheckPhotosCache decides whether path may be offered as one item of the
// caches of a Photos library: exactly
// <home>/Pictures/<name>.photoslibrary/resources/caches/<item>.
// Only the Photos caches group may use it. Nothing else in a library is
// allowed, the derivatives and the masters included: with iCloud Photos on,
// they cannot always be made again.
func CheckPhotosCache(path string) Verdict {
	const entry = "*.photoslibrary"
	if v := cleanShape(path, ReasonPhotosShape); !v.Allowed {
		return v
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	home, comps, ok := underHome(c, path)
	if !ok || len(comps) < 5 || comps[0] != "Pictures" || !strings.HasSuffix(strings.ToLower(comps[1]), ".photoslibrary") ||
		len(comps[1]) <= len(".photoslibrary") || comps[2] != "resources" {
		return refuse(ReasonPhotosShape, entry)
	}
	if len(comps) != 5 || comps[3] != "caches" {
		return refuse(ReasonPhotosShape, entry)
	}
	for _, p := range comps[2:] {
		if protectedSuffix(p) != "" {
			return refuse(ReasonPhotosShape, entry)
		}
	}
	for _, p := range comps {
		if p == "" || strings.HasPrefix(p, ".") {
			return refuse(ReasonPhotosShape, entry)
		}
	}
	if v := walkReal(stepsOf(home, comps, 0), true, false, entry, ReasonPhotosShape); !v.Allowed {
		return v
	}
	if v := resolvedOK(c, comps, ReasonPhotosShape, entry); !v.Allowed {
		return v
	}
	d := *c
	d.libOK = true
	return d.Check(path)
}

// CheckLanguageFolder decides whether path may be offered as one language
// folder of an app: exactly <approot>/<name>.app/Contents/Resources/<lang>.lproj
// where approot is /Applications or ~/Applications and the app is one of the
// bundles CheckBundle allows. The app and every folder below it belong to the
// person running the program; one that does not is refused with ReasonNotYours.
// Base (in any case), English, every en, en_* and en-* folder and the
// development region named by the caller are never allowed. Only the language
// files group may use it.
func CheckLanguageFolder(path, devRegion string) Verdict {
	const entry = "app language folder"
	if v := cleanShape(path, ReasonLanguageShape); !v.Allowed {
		return v
	}
	lp := filepath.Base(path)
	lang, ok := strings.CutSuffix(lp, ".lproj")
	res := filepath.Dir(path)
	contents := filepath.Dir(res)
	app := filepath.Dir(contents)
	if !ok || lang == "" || keptLanguage(lang, devRegion) || strings.HasPrefix(lp, ".") ||
		filepath.Base(res) != "Resources" || filepath.Base(contents) != "Contents" {
		return refuse(ReasonLanguageShape, entry)
	}
	if v := CheckBundle(app); !v.Allowed {
		return v
	}
	// Top level apps only: the folder of the app is an app root itself.
	uh, uhr := root()
	sp, sr := sysRoot()
	parent := filepath.Dir(app)
	top := false
	for _, b := range []string{sp, sr, uh, uhr} {
		if b != "" && parent == filepath.Join(b, "Applications") {
			top = true
		}
	}
	if !top {
		return refuse(ReasonLanguageShape, entry)
	}
	if v := walkReal([]string{app, contents, res, path}, false, true, entry, ReasonLanguageShape); !v.Allowed {
		return v
	}
	// An app inside the home also passes the ordinary check.
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	for _, h := range []string{c.plain, c.resolved} {
		if strings.HasPrefix(path, h+"/") {
			return c.Check(path)
		}
	}
	return Verdict{Allowed: true}
}

// legacyNames are the old language names that .lproj folders and development
// regions may still carry, and that macOS still accepts.
var legacyNames = map[string]string{
	"english": "en", "french": "fr", "german": "de", "japanese": "ja",
	"spanish": "es", "dutch": "nl", "italian": "it", "swedish": "sv",
	"korean": "ko", "chinese": "zh", "portuguese": "pt", "danish": "da",
	"finnish": "fi", "norwegian": "no", "russian": "ru", "polish": "pl",
	"turkish": "tr", "greek": "el", "hebrew": "he", "arabic": "ar",
	"thai": "th", "hungarian": "hu", "czech": "cs", "slovak": "sk",
	"ukrainian": "uk", "romanian": "ro", "catalan": "ca", "croatian": "hr",
	"vietnamese": "vi", "indonesian": "id", "malay": "ms", "hindi": "hi",
}

var languageCodeRE = regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]+)*$`)

// LanguageCode gives the language of a folder name or a region: "en-GB" and
// "en_GB" give "en", and an old name such as "Swedish" gives "sv". ok is false
// for a name that is neither a code nor an old name known here. "nb" gives
// "no". The scanner and the allowance both use this one function.
func LanguageCode(name string) (code string, ok bool) {
	if l, found := legacyNames[strings.ToLower(name)]; found {
		return l, true
	}
	if !languageCodeRE.MatchString(name) {
		return "", false
	}
	if i := strings.IndexAny(name, "-_"); i >= 0 {
		name = name[:i]
	}
	code = strings.ToLower(name)
	if code == "nb" {
		// macOS writes Norwegian Bokmål as nb, and many apps still name the
		// folder no: one language.
		code = "no"
	}
	return code, true
}

// keptLanguage says whether a folder name is one the allowance never offers:
// Base, any English, the development region of the app, and every folder when
// the development region is not a language that is known. An empty region means
// that the caller knows of none; then only Base and English are kept.
func keptLanguage(lang, devRegion string) bool {
	if strings.EqualFold(lang, "Base") {
		return true
	}
	l, ok := LanguageCode(lang)
	if ok && l == "en" {
		return true
	}
	if devRegion == "" {
		return false
	}
	d, dok := LanguageCode(devRegion)
	return !dok || ok && d == l
}
